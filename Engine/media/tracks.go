package media

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"strings"
	"time"
)

// Finds and reads text captions stored inside MKV/WebM and MP4/MOV files. Picture-based ones (PGS, VobSub) are skipped.

type textTrack struct {
	name, lang string
	codec      string

	// MKV
	number uint64
	scale  uint64 // nanoseconds per tick
	zip    bool
	strip  []byte // bytes left off the start of every block
	// MP4
	table []byte // the track's "stbl" box
	rate  uint32 // ticks per second
}

var errDamaged = errors.New("damaged file")

// window reads small pieces of a big file without a system call for each.
type window struct {
	r    io.ReaderAt
	size int64
	buf  []byte
	at   int64
}

func (w *window) bytes(at int64, n int) ([]byte, error) {
	if n < 0 || at < 0 || at+int64(n) > w.size {
		return nil, io.ErrUnexpectedEOF
	}
	if at < w.at || at+int64(n) > w.at+int64(len(w.buf)) {
		w.buf = make([]byte, min(int64(max(n, 4096)), w.size-at))
		if _, err := w.r.ReadAt(w.buf, at); err != nil && err != io.EOF {
			w.buf = nil
			return nil, err
		}
		w.at = at
	}
	return w.buf[at-w.at:][:n], nil
}

func findTextTracks(r io.ReaderAt, size int64) ([]textTrack, error) {
	w := &window{r: r, size: size}
	head, err := w.bytes(0, 12)
	if err != nil {
		return nil, err
	}
	if binary.BigEndian.Uint32(head) == 0x1A45DFA3 {
		return mkvTracks(w)
	}
	return mp4Tracks(w)
}

func readTextTrack(r io.ReaderAt, size int64, t textTrack) ([]cue, error) {
	w := &window{r: r, size: size}
	if t.table != nil {
		return mp4Cues(w, t)
	}
	return mkvCues(w, t)
}

// ---- MKV

const (
	mkvSegment, mkvInfo, mkvScale                             = 0x18538067, 0x1549A966, 0x2AD7B1
	mkvTracksID, mkvEntry                                     = 0x1654AE6B, 0xAE
	mkvCluster, mkvClusterTime, mkvSimple, mkvGroup, mkvBlock = 0x1F43B675, 0xE7, 0xA3, 0xA0, 0xA1
	mkvDuration                                               = 0x9B
)

// element reads one MKV element header: its id, where its content starts, and its size (-1 if not stated).
func element(w *window, at int64) (id uint32, body, size int64, err error) {
	b, err := w.bytes(at, int(min(12, w.size-at)))
	if err != nil || len(b) < 2 || b[0] == 0 {
		return 0, 0, 0, errDamaged
	}
	n := bits.LeadingZeros8(b[0]) + 1
	if n > 4 || len(b) < n+1 || b[n] == 0 {
		return 0, 0, 0, errDamaged
	}
	for _, c := range b[:n] {
		id = id<<8 | uint32(c)
	}
	m := bits.LeadingZeros8(b[n]) + 1
	if len(b) < n+m {
		return 0, 0, 0, errDamaged
	}
	v := uint64(b[n]) & (1<<(8-m) - 1)
	for _, c := range b[n+1 : n+m] {
		v = v<<8 | uint64(c)
	}
	body = at + int64(n+m)
	if v == 1<<(7*m)-1 {
		return id, body, -1, nil
	}
	if v > uint64(w.size) {
		return 0, 0, 0, errDamaged
	}
	return id, body, int64(v), nil
}

// children calls f for each element between from and to.
func children(w *window, from, to int64, f func(id uint32, data []byte)) {
	for at := from; at < to; {
		id, body, size, err := element(w, at)
		if err != nil || size < 0 || body+size > to {
			return
		}
		if size <= 1<<20 {
			data, err := w.bytes(body, int(size))
			if err != nil {
				return
			}
			f(id, bytes.Clone(data))
		}
		at = body + size
	}
}

func inner(data []byte, f func(id uint32, data []byte)) {
	children(&window{r: bytes.NewReader(data), size: int64(len(data))}, 0, int64(len(data)), f)
}

func number(b []byte) (v uint64) {
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

func mkvTracks(w *window) ([]textTrack, error) {
	scale := uint64(1_000_000)
	var found []textTrack
	for at := int64(0); at < w.size; {
		id, body, size, err := element(w, at)
		if err != nil {
			break
		}
		switch id {
		case mkvSegment:
			at = body // step inside
			continue
		case mkvCluster:
			at = w.size // the tracks are listed before the movie
			continue
		case mkvInfo:
			children(w, body, body+size, func(id uint32, d []byte) {
				if id == mkvScale && number(d) > 0 {
					scale = number(d)
				}
			})
		case mkvTracksID:
			children(w, body, body+size, func(id uint32, d []byte) {
				if id == mkvEntry {
					if t, ok := mkvTrack(d); ok {
						found = append(found, t)
					}
				}
			})
		}
		if size < 0 {
			break
		}
		at = body + size
	}
	for i := range found {
		found[i].scale = scale
	}
	return found, nil
}

func mkvTrack(entry []byte) (textTrack, bool) {
	t := textTrack{lang: "eng"} // what the format says to assume
	kind, locked := uint64(0), false
	inner(entry, func(id uint32, d []byte) {
		switch id {
		case 0xD7:
			t.number = number(d)
		case 0x83:
			kind = number(d)
		case 0x86:
			t.codec = strings.TrimRight(string(d), "\x00")
		case 0x22B59C:
			t.lang = strings.TrimRight(string(d), "\x00")
		case 0x536E:
			t.name = strings.TrimRight(string(d), "\x00")
		case 0x6D80: // ContentEncodings > ContentEncoding > ContentCompression
			inner(d, func(id uint32, d []byte) {
				inner(d, func(id uint32, d []byte) {
					switch id {
					case 0x5035:
						locked = true
					case 0x5034:
						method := uint64(0)
						inner(d, func(id uint32, d []byte) {
							if id == 0x4254 {
								method = number(d)
							} else if id == 0x4255 {
								t.strip = d
							}
						})
						t.zip = method == 0
						locked = locked || (method != 0 && method != 3)
					}
				})
			})
		}
	})
	return t, kind == 0x11 && !locked && (strings.HasPrefix(t.codec, "S_TEXT/") || strings.HasPrefix(t.codec, "D_WEBVTT/"))
}

func mkvCues(w *window, t textTrack) ([]cue, error) {
	var cues []cue
	timed := []bool{} // whether each cue came with its own length
	cluster := uint64(0)
	open := -1 // the cue whose duration may follow
	for at := int64(0); at < w.size; {
		id, body, size, err := element(w, at)
		if err != nil {
			break // a cut-off file still gives the captions up to there
		}
		if id == mkvSegment || id == mkvCluster || id == mkvGroup {
			at = body
			if id != mkvSegment {
				open = -1
			}
			continue
		}
		if size < 0 {
			break
		}
		switch id {
		case mkvClusterTime:
			if d, err := w.bytes(body, int(min(size, 8))); err == nil {
				cluster = number(d)
			}
		case mkvDuration:
			if d, err := w.bytes(body, int(min(size, 8))); err == nil && open >= 0 {
				cues[open].end = cues[open].start + time.Duration(number(d)*t.scale)
				timed[open] = true
			}
		case mkvSimple, mkvBlock:
			open = -1
			head, err := w.bytes(body, int(min(size, 12)))
			if err != nil || len(head) < 4 {
				break
			}
			n := bits.LeadingZeros8(head[0]) + 1
			if n > 8 || len(head) < n+3 {
				break
			}
			track := uint64(head[0]) & (1<<(8-n) - 1)
			for _, c := range head[1:n] {
				track = track<<8 | uint64(c)
			}
			if track != t.number || size > 1<<20 {
				break
			}
			ticks := int64(cluster) + int64(int16(binary.BigEndian.Uint16(head[n:])))
			data, err := w.bytes(body+int64(n+3), int(size)-n-3)
			if err != nil {
				break
			}
			text, ok := t.unpack(data)
			if !ok || ticks < 0 {
				break
			}
			cues = append(cues, cue{start: time.Duration(uint64(ticks) * t.scale), text: text})
			timed = append(timed, false)
			open = len(cues) - 1
		}
		at = body + size
	}
	fillEnds(cues, timed)
	return cues, nil
}

func (t textTrack) unpack(data []byte) (string, bool) {
	if t.zip {
		z, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return "", false
		}
		if data, err = io.ReadAll(io.LimitReader(z, 1<<20)); err != nil {
			return "", false
		}
	} else if len(t.strip) > 0 {
		data = append(bytes.Clone(t.strip), data...)
	}
	text := strings.ToValidUTF8(strings.TrimRight(string(data), "\x00"), "?")
	if t.codec == "S_TEXT/ASS" || t.codec == "S_TEXT/SSA" {
		f := strings.SplitN(text, ",", 9)
		if len(f) < 9 {
			return "", false
		}
		text = assText(f[8])
	}
	return text, true
}

// fillEnds gives captions without a stated length up to five seconds, or until the next one.
func fillEnds(cues []cue, timed []bool) {
	for i := range cues {
		if timed[i] {
			continue
		}
		cues[i].end = cues[i].start + 5*time.Second
		if i+1 < len(cues) && cues[i+1].start > cues[i].start {
			cues[i].end = min(cues[i].end, cues[i+1].start)
		}
	}
}

// ---- MP4

// box looks for the first box called name and returns what's in it.
func box(data []byte, path ...string) []byte {
	for _, name := range path {
		var hit []byte
		boxes(data, func(kind string, body []byte) {
			if hit == nil && kind == name {
				hit = body
			}
		})
		if hit == nil {
			return nil
		}
		data = hit
	}
	return data
}

func boxes(data []byte, f func(kind string, body []byte)) {
	for len(data) >= 8 {
		size, head := uint64(binary.BigEndian.Uint32(data)), uint64(8)
		if size == 1 && len(data) >= 16 {
			size, head = binary.BigEndian.Uint64(data[8:]), 16
		} else if size == 0 {
			size = uint64(len(data))
		}
		if size < head || size > uint64(len(data)) {
			return
		}
		f(string(data[4:8]), data[head:size])
		data = data[size:]
	}
}

func mp4Tracks(w *window) ([]textTrack, error) {
	for at := int64(0); at+8 <= w.size; {
		b, err := w.bytes(at, int(min(16, w.size-at)))
		if err != nil {
			return nil, err
		}
		size, head := int64(binary.BigEndian.Uint32(b)), int64(8)
		if size == 1 && len(b) == 16 {
			size, head = int64(binary.BigEndian.Uint64(b[8:])), 16
		} else if size == 0 {
			size = w.size - at
		}
		if size < head || size > w.size-at {
			return nil, errDamaged
		}
		if string(b[4:8]) == "moov" {
			if size > 64<<20 {
				return nil, errDamaged
			}
			moov := make([]byte, size-head)
			if _, err := w.r.ReadAt(moov, at+head); err != nil && err != io.EOF {
				return nil, err
			}
			return mp4TextTracks(moov), nil
		}
		at += size
	}
	return nil, nil
}

func mp4TextTracks(moov []byte) []textTrack {
	var found []textTrack
	boxes(moov, func(kind string, trak []byte) {
		if kind != "trak" {
			return
		}
		mdia := box(trak, "mdia")
		mdhd, stbl := box(mdia, "mdhd"), box(mdia, "minf", "stbl")
		stsd := box(stbl, "stsd")
		if len(stsd) < 16 || string(stsd[12:16]) != "tx3g" || len(mdhd) < 24 {
			return
		}
		rate, lang := binary.BigEndian.Uint32(mdhd[12:]), binary.BigEndian.Uint16(mdhd[20:])
		if mdhd[0] == 1 {
			if len(mdhd) < 36 {
				return
			}
			rate, lang = binary.BigEndian.Uint32(mdhd[20:]), binary.BigEndian.Uint16(mdhd[32:])
		}
		if rate == 0 {
			return
		}
		t := textTrack{codec: "tx3g", rate: rate, table: bytes.Clone(stbl)}
		if code := []byte{byte(lang>>10&31) + 0x60, byte(lang>>5&31) + 0x60, byte(lang&31) + 0x60}; string(code) != "und" && lang >= 0x400 {
			t.lang = string(code)
		}
		if name := box(trak, "udta", "name"); len(name) > 0 {
			t.name = strings.Trim(strings.ToValidUTF8(string(name), ""), "\x00 ")
		}
		found = append(found, t)
	})
	return found
}

func mp4Cues(w *window, t textTrack) ([]cue, error) {
	u32 := func(b []byte, i int) uint32 {
		if i < 0 || i+4 > len(b) {
			return 0
		}
		return binary.BigEndian.Uint32(b[i:])
	}
	stts, stsc, stsz := box(t.table, "stts"), box(t.table, "stsc"), box(t.table, "stsz")
	offsets, wide := box(t.table, "stco"), 4
	if offsets == nil {
		offsets, wide = box(t.table, "co64"), 8
	}
	count, chunks := int(u32(stsz, 8)), int(u32(offsets, 4))
	if len(stsz) < 12 || len(offsets) < 8 || count > 1<<20 || chunks > 1<<20 {
		return nil, errDamaged
	}
	var cues []cue
	sample, clock, run, left, group := 0, uint64(0), 0, u32(stts, 8), 0
	for c := 0; c < chunks && sample < count; c++ {
		for group+1 < int(u32(stsc, 4)) && int(u32(stsc, 8+12*(group+1))) <= c+1 {
			group++
		}
		at := int64(u32(offsets, 8+4*c))
		if wide == 8 {
			at = int64(uint64(u32(offsets, 8+8*c))<<32 | uint64(u32(offsets, 12+8*c)))
		}
		for range min(int(u32(stsc, 12+12*group)), count-sample) {
			size := int(u32(stsz, 4))
			if size == 0 {
				size = int(u32(stsz, 12+4*sample))
			}
			for left == 0 && run+1 < int(u32(stts, 4)) {
				run++
				left = u32(stts, 8+8*run)
			}
			length := uint64(u32(stts, 12+8*run))
			if left > 0 {
				left--
			}
			if size > 2 && size < 1<<20 {
				if d, err := w.bytes(at, size); err == nil {
					n := int(binary.BigEndian.Uint16(d))
					if n > 0 && n <= size-2 {
						tick := func(v uint64) time.Duration {
							return time.Duration(float64(v) / float64(t.rate) * float64(time.Second))
						}
						cues = append(cues, cue{tick(clock), tick(clock + length), decodeText(d[2 : 2+n])})
					}
				}
			}
			clock += length
			at += int64(size)
			sample++
		}
	}
	return cues, nil
}
