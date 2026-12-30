package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestContents(t *testing.T) {
	made := func(file []byte) string {
		return fmt.Sprint(makeContents(&window{r: bytes.NewReader(file), size: int64(len(file))}))
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

	mp4 := func(kind string, body ...[]byte) []byte {
		b := join(body...)
		return join(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), []byte(kind), b)
	}
	piece := func(time uint32) []byte {
		return join(mp4("moof", mp4("traf", mp4("tfhd", []byte{0, 0, 0, 0, 0, 0, 0, 1}), mp4("tfdt", make([]byte, 4), binary.BigEndian.AppendUint32(nil, time)))), mp4("mdat", make([]byte, 100)))
	}
	start := join(mp4("ftyp", make([]byte, 4)), mp4("moov", mp4("mvex")))
	if got, want := made(join(start, piece(0), piece(500))), "map[1:[0 28 500 184]]"; got != want {
		t.Errorf("MP4 in pieces: got %s, want %s", got, want)
	}
	if got := made(join(mp4("ftyp", make([]byte, 4)), mp4("mdat", make([]byte, 50)), mp4("moov", mp4("trak")))); got != "map[]" {
		t.Errorf("ordinary MP4: got %s", got)
	}
	if got := made(join(start, piece(0), piece(500)[:30])); got != "map[1:[0 28]]" {
		t.Errorf("MP4 that breaks off: got %s", got)
	}

	mkv := func(id []byte, body ...[]byte) []byte {
		b := join(body...)
		return join(id, []byte{0x40 | byte(len(b)>>8), byte(len(b))}, b)
	}
	cluster, clock, block := []byte{0x1F, 0x43, 0xB6, 0x75}, []byte{0xE7}, []byte{0xA3}
	head := join(mkv([]byte{0x1A, 0x45, 0xDF, 0xA3}), []byte{0x18, 0x53, 0x80, 0x67, 0xFF}) // the segment's size isn't stated
	one, two := mkv(cluster, mkv(clock, []byte{0}), mkv(block, make([]byte, 90))), mkv(cluster, mkv(clock, []byte{4, 0}), mkv(block, make([]byte, 90)))
	if got, want := made(join(head, one, two)), fmt.Sprintf("map[:[0 %d 1024 %d]]", len(head), len(head)+len(one)); got != want {
		t.Errorf("MKV: got %s, want %s", got, want)
	}
	open := join(cluster, []byte{0xFF}, mkv(clock, []byte{7}), mkv(block, make([]byte, 90)))
	if got, want := made(join(head, open, open)), fmt.Sprintf("map[:[7 %d 7 %d]]", len(head), len(head)+len(open)); got != want {
		t.Errorf("MKV made live: got %s, want %s", got, want)
	}
	if got := made(join(head, one, mkv([]byte{0x1C, 0x53, 0xBB, 0x6B}))); got != "map[]" {
		t.Errorf("MKV with its own: got %s", got)
	}
}
