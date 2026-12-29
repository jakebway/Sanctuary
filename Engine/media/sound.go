package media

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/bits"
	"os"
	"path/filepath"
)

// Takes stretches of sound out of an MKV file as plain AAC or Dolby files, without decoding them.

type soundTrack struct {
	number uint64
	codec  string
	setup  []byte // AAC's two-byte description
	rate   float64
	strip  []byte
	usable bool
}

func mkvSoundTrack(entry []byte) (soundTrack, bool) {
	t, kind, packed := soundTrack{rate: 8000}, uint64(0), false
	inner(entry, func(id uint32, d []byte) {
		switch id {
		case 0xD7:
			t.number = number(d)
		case 0x83:
			kind = number(d)
		case 0x86:
			t.codec = string(bytes.TrimRight(d, "\x00"))
		case 0x63A2:
			t.setup = d
		case 0xE1:
			inner(d, func(id uint32, d []byte) {
				if id == 0xB5 && len(d) == 4 {
					t.rate = float64(math.Float32frombits(binary.BigEndian.Uint32(d)))
				} else if id == 0xB5 && len(d) == 8 {
					t.rate = math.Float64frombits(binary.BigEndian.Uint64(d))
				}
			})
		case 0x6D80:
			packed = true
			inner(d, func(id uint32, d []byte) {
				inner(d, func(id uint32, d []byte) {
					if id != 0x5034 {
						return
					}
					method := uint64(0)
					inner(d, func(id uint32, d []byte) {
						if id == 0x4254 {
							method = number(d)
						} else if id == 0x4255 {
							t.strip = d
						}
					})
					packed = method != 3
				})
			})
		}
	})
	switch t.codec {
	case "A_AC3", "A_EAC3":
		t.usable = true
	case "A_AAC":
		t.usable = len(t.setup) >= 2
	}
	return t, kind == 2 && !packed
}

func (t soundTrack) ending() string {
	return map[string]string{"A_AC3": ".ac3", "A_EAC3": ".ec3", "A_AAC": ".aac"}[t.codec]
}

// adts is the header that turns a bare AAC frame into one that can stand on its own.
func (t soundTrack) adts(size int) []byte {
	if t.codec != "A_AAC" {
		return nil
	}
	kind, rate, channels := t.setup[0]>>3, (t.setup[0]&7)<<1|t.setup[1]>>7, t.setup[1]>>3&15
	if kind == 5 || kind == 29 || kind < 1 || kind > 4 { // high-efficiency kinds: describe the plain AAC inside
		kind = 2
	}
	size += 7
	return []byte{0xFF, 0xF1, (kind-1)<<6 | rate<<2 | channels>>2, channels<<6 | byte(size>>11), byte(size >> 3), byte(size<<5) | 0x1F, 0xFC}
}

func mkvSound(w *window, scratch string) ([]soundPart, error) {
	scale, length := uint64(1_000_000), 0.0
	var track soundTrack
	var spans [][2]float64
	var parts []soundPart
	var out *os.File
	var pending []byte
	span, cluster := 0, uint64(0)
	finish := func() {
		if out != nil {
			out.Write(pending)
			pending = pending[:0]
			out.Close()
			out = nil
		}
	}
	defer finish()
	for at := int64(0); at < w.size; {
		id, body, size, err := element(w, at)
		if err != nil {
			break
		}
		if id == mkvSegment || id == mkvCluster || id == mkvGroup {
			if id == mkvCluster && spans == nil {
				if !track.usable {
					return nil, errNoSound
				}
				length *= float64(scale) / 1e9
				if length <= 0 {
					length = 3 * 3600
				}
				spans = windows(length)
			}
			at = body
			continue
		}
		if size < 0 {
			break
		}
		switch id {
		case mkvInfo:
			children(w, body, body+size, func(id uint32, d []byte) {
				if id == mkvScale && number(d) > 0 {
					scale = number(d)
				} else if id == 0x4489 && len(d) == 4 {
					length = float64(math.Float32frombits(binary.BigEndian.Uint32(d)))
				} else if id == 0x4489 && len(d) == 8 {
					length = math.Float64frombits(binary.BigEndian.Uint64(d))
				}
			})
		case mkvTracksID:
			children(w, body, body+size, func(id uint32, d []byte) {
				if id == mkvEntry && !track.usable {
					if t, ok := mkvSoundTrack(d); ok && t.usable {
						track = t
					}
				}
			})
		case mkvClusterTime:
			if d, err := w.bytes(body, int(min(size, 8))); err == nil {
				cluster = number(d)
			}
		case mkvSimple, mkvBlock:
			head, err := w.bytes(body, int(min(size, 12)))
			if err != nil || len(head) < 4 {
				break
			}
			n := bits.LeadingZeros8(head[0]) + 1
			if n > 8 || len(head) < n+3 {
				break
			}
			num := uint64(head[0]) & (1<<(8-n) - 1)
			for _, c := range head[1:n] {
				num = num<<8 | uint64(c)
			}
			if num != track.number || size > 1<<20 || span >= len(spans) {
				break
			}
			when := float64(int64(cluster)+int64(int16(binary.BigEndian.Uint16(head[n:])))) * float64(scale) / 1e9
			lacing := head[n+2] >> 1 & 3
			if out != nil && when >= spans[span][0]+spans[span][1] {
				finish()
				span++
			}
			if span >= len(spans) || when < spans[span][0] {
				break
			}
			data, err := w.bytes(body+int64(n+3), int(size)-n-3)
			if err != nil {
				break
			}
			if out == nil {
				if out, err = os.CreateTemp(scratch, "sound-*"+track.ending()); err != nil {
					return parts, err
				}
				parts = append(parts, soundPart{path: out.Name(), length: spans[span][1] + 5, at: when, temporary: true})
			}
			for _, frame := range unlace(data, lacing) {
				frame = append(bytes.Clone(track.strip), frame...)
				pending = append(append(pending, track.adts(len(frame))...), frame...)
			}
			if len(pending) > 256<<10 {
				out.Write(pending)
				pending = pending[:0]
			}
		}
		if spans != nil && span >= len(spans) {
			break
		}
		at = body + size
	}
	return parts, nil
}

// unlace splits a block that holds several frames.
func unlace(d []byte, kind byte) [][]byte {
	if kind == 0 || len(d) < 1 {
		return [][]byte{d}
	}
	count := int(d[0]) + 1
	d = d[1:]
	sizes := make([]int, 0, count)
	switch kind {
	case 1: // sizes counted in 255s
		for range count - 1 {
			size := 0
			for len(d) > 0 {
				b := d[0]
				d = d[1:]
				size += int(b)
				if b != 255 {
					break
				}
			}
			sizes = append(sizes, size)
		}
	case 2: // all the same
		for range count - 1 {
			sizes = append(sizes, len(d)/count)
		}
	case 3: // the first size, then differences
		size := 0
		for i := range count - 1 {
			if len(d) == 0 {
				return nil
			}
			n := bits.LeadingZeros8(d[0]) + 1
			if n > 8 || len(d) < n {
				return nil
			}
			v := int(d[0]) & (1<<(8-n) - 1)
			for _, c := range d[1:n] {
				v = v<<8 | int(c)
			}
			d = d[n:]
			if i == 0 {
				size = v
			} else {
				size += v - (1<<(7*n-1) - 1)
			}
			sizes = append(sizes, size)
		}
	}
	out := [][]byte{}
	for _, size := range sizes {
		if size < 0 || size > len(d) {
			return out
		}
		out = append(out, d[:size])
		d = d[size:]
	}
	return append(out, d)
}

// mp4Length is the movie's length in seconds.
func mp4Length(w *window) float64 {
	for at := int64(0); at+16 <= w.size; {
		b, err := w.bytes(at, 16)
		if err != nil {
			return 0
		}
		size, head := int64(binary.BigEndian.Uint32(b)), int64(8)
		if size == 1 {
			size, head = int64(binary.BigEndian.Uint64(b[8:])), 16
		} else if size == 0 {
			size = w.size - at
		}
		if size < head {
			return 0
		}
		if string(b[4:8]) == "moov" { // its first box is the general description
			d, err := w.bytes(at+head, int(min(size-head, 120)))
			if err != nil || len(d) < 40 || string(d[4:8]) != "mvhd" {
				return 0
			}
			d = d[8:]
			rate, length := uint64(binary.BigEndian.Uint32(d[12:])), uint64(binary.BigEndian.Uint32(d[16:]))
			if d[0] == 1 {
				if len(d) < 32 {
					return 0
				}
				rate, length = uint64(binary.BigEndian.Uint32(d[20:])), binary.BigEndian.Uint64(d[24:])
			}
			if rate == 0 {
				return 0
			}
			return float64(length) / float64(rate)
		}
		at += size
	}
	return 0
}

// tidyScratch removes sound files left over if the app was closed while listening.
func tidyScratch(dir string) {
	left, _ := filepath.Glob(filepath.Join(dir, "sound-*"))
	for _, f := range left {
		os.Remove(f)
	}
}
