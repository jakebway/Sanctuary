package media

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
)

// Contents is a table of contents for a video that came without one: where to look in the file for each moment.
// Without it, a browser has to hop through the whole film over the network just to learn how long it is.
// The numbers are pairs of time (in the track's own units) and position. The key is the track's number, or "" for all.
type Contents map[string][]int64

const mostPoints = 1500 // per track, plenty for jumping around in a long film

func (s *Server) contents(w http.ResponseWriter, r *http.Request) {
	it, path, ok := s.Library.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	key := fmt.Sprint(it.ID, info.Size(), info.ModTime().UnixNano())
	s.contentsMu.Lock() // whoever asks for the same video meanwhile gets the finished one
	defer s.contentsMu.Unlock()
	if s.contentsKey != key {
		s.contentsKey, s.contentsMade = key, makeContents(&window{r: f, size: info.Size()})
	}
	reply(w, s.contentsMade)
}

// makeContents returns an empty table if the file has its own.
func makeContents(w *window) Contents {
	head, err := w.bytes(0, 8)
	if err != nil {
		return Contents{}
	}
	var made Contents
	if binary.BigEndian.Uint32(head) == 0x1A45DFA3 {
		made = mkvContents(w)
	} else {
		made = mp4Contents(w)
	}
	for track, points := range made {
		if step := (len(points)/2 + mostPoints - 1) / mostPoints; step > 1 {
			fewer := points[:0]
			for i := 0; i < len(points); i += 2 * step {
				fewer = append(fewer, points[i], points[i+1])
			}
			made[track] = fewer
		}
	}
	return made
}

func mkvContents(w *window) Contents {
	const cues = 0x1C53BB6B
	points, open := []int64{}, int64(-1)
	for at := int64(0); at < w.size; {
		id, body, size, err := element(w, at)
		if err != nil {
			break
		}
		switch id {
		case cues:
			return Contents{}
		case mkvCluster:
			open = at
			if size < 0 {
				at = body // its end isn't stated, so go through what's in it
				continue
			}
			for in := body; in < body+size; { // the time is one of the first things in it
				id, b, n, err := element(w, in)
				if err != nil || n < 0 || id == mkvSimple || id == mkvGroup {
					break
				}
				if d, err := w.bytes(b, int(min(n, 8))); id == mkvClusterTime && err == nil {
					points = append(points, int64(number(d)), open)
					break
				}
				in = b + n
			}
		case mkvClusterTime:
			if d, err := w.bytes(body, int(min(size, 8))); err == nil && open >= 0 {
				points = append(points, int64(number(d)), open)
			}
		case mkvSegment:
			at = body
			continue
		}
		if size < 0 {
			break
		}
		at = body + size
	}
	return Contents{"": points}
}

func mp4Contents(w *window) Contents {
	made := Contents{}
	for at := int64(0); at+8 <= w.size; {
		b, err := w.bytes(at, int(min(16, w.size-at)))
		if err != nil {
			break
		}
		size, head := int64(binary.BigEndian.Uint32(b)), int64(8)
		if size == 1 && len(b) == 16 {
			size, head = int64(binary.BigEndian.Uint64(b[8:])), 16
		} else if size == 0 {
			size = w.size - at
		}
		kind := string(b[4:8])
		if size < head || at+size > w.size {
			break
		}
		if size <= 64<<20 && (kind == "moov" || kind == "moof") {
			d, err := w.bytes(at+head, int(size-head))
			if err != nil {
				break
			}
			if kind == "moov" && box(d, "mvex") == nil {
				return Contents{} // everything is listed in there
			}
			if kind == "moof" {
				boxes(d, func(kind string, traf []byte) {
					if kind != "traf" {
						return
					}
					track, start := box(traf, "tfhd"), box(traf, "tfdt")
					if len(track) < 8 || len(start) < 8 {
						return
					}
					time := int64(binary.BigEndian.Uint32(start[4:]))
					if start[0] == 1 && len(start) >= 12 {
						time = int64(binary.BigEndian.Uint64(start[4:]))
					}
					key := fmt.Sprint(binary.BigEndian.Uint32(track[4:]))
					made[key] = append(made[key], time, at)
				})
			}
		}
		at += size
	}
	return made
}
