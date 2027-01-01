//go:build reel

// Package reel lets Apple's player play files it can't open: MKV, AVI, WMV, WebM and so on. It serves them to the
// player in the same app, and to nobody else, as short MP4 pieces made on the spot (HLS). See reel.h.
package reel

/*
#include <stdlib.h>
#include <libavutil/error.h>
#include "reel.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Available says whether this build has the parts that do the work.
const Available = true

var press C.SanctuaryPress

// SetPress takes a pointer to a SanctuaryPress.
func SetPress(p unsafe.Pointer) { press = *(*C.SanctuaryPress)(p) }

// Pressed hands over a packed frame. Called by the press during a cut.
func Pressed(lane, data unsafe.Pointer, size int32, time int64, fresh int32, extra unsafe.Pointer, extraSize int32) {
	C.lanePressed(lane, (*C.uint8_t)(data), C.int32_t(size), C.int64_t(time), C.int32_t(fresh), (*C.uint8_t)(extra), C.int32_t(extraSize))
}

func explain(code C.int) error {
	if code == 0 {
		return nil
	}
	switch code {
	case C.AVERROR_DECODER_NOT_FOUND:
		return errors.New("It's made in a way that this iPhone can't play.")
	case C.AVERROR_INVALIDDATA, C.AVERROR_STREAM_NOT_FOUND:
		return errors.New("The file seems damaged, or it isn't a video or song.")
	}
	var text [200]C.char
	C.reelExplain(code, &text[0], 200)
	return errors.New(C.GoString(&text[0]))
}

// look reads what's in a file and plans the pieces.
func look(path string, av1 bool) (*film, error) {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	info := (*C.ReelInfo)(C.calloc(1, C.sizeof_ReelInfo))
	flag := C.int(0)
	if av1 {
		flag = 1
	}
	if e := C.reelLook(name, flag, info, nil); e != 0 {
		C.free(unsafe.Pointer(info))
		return nil, explain(e)
	}
	f := &film{path: path, info: unsafe.Pointer(info), length: float64(info.length), heads: map[string][]byte{}}
	if info.video >= 0 {
		f.picture = &track{name: "v", stream: int(info.video), copied: info.copied != 0, codec: C.GoString(&info.codec[0])}
		f.width, f.height, f.fps, f.transfer = int(info.width), int(info.height), float64(info.fps), int(info.transfer)
		f.profile, f.level, f.dolby = int(info.profile), int(info.level), info.dolby != 0
	}
	for i := 0; i < int(info.sounds); i++ {
		s := &info.sound[i]
		f.sounds = append(f.sounds, &track{name: fmt.Sprintf("a%d", i), stream: int(s.index), copied: s.copied != 0, codec: C.GoString(&s.codec[0]),
			language: C.GoString(&s.language[0]), title: C.GoString(&s.title[0]), channels: int(s.channels), chosen: s.chosen != 0})
	}
	f.ctx, f.stop = context.WithCancel(context.Background())
	var marks []float64
	if info.marks > 0 {
		for _, m := range unsafe.Slice(info.mark, int(info.marks)) {
			marks = append(marks, float64(m))
		}
	}
	f.plan(marks)
	return f, nil
}

func (f *film) free() {
	f.stop()
	for _, t := range append([]*track{f.picture}, f.sounds...) {
		if t != nil {
			t.mu.Lock()
			if t.lane != nil {
				C.laneClose((*C.Lane)(t.lane))
				t.lane = nil
			}
			t.closed = true
			t.mu.Unlock()
		}
	}
	info := (*C.ReelInfo)(f.info)
	C.free(unsafe.Pointer(info.mark))
	C.free(unsafe.Pointer(info))
	f.info = nil
}

// cut makes piece n of a track. The video chip can be taken away for a moment, such as when the app changes places with
// another one, so a picture that has to be packed gets more than one chance.
func (f *film) cut(ctx context.Context, t *track, n int, use func(head, piece []byte)) error {
	err := f.cutOnce(ctx, t, n, use)
	for try := 0; err != nil && try < 3 && t == f.picture && !t.copied; try++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		err = f.cutOnce(ctx, t, n, use)
	}
	return err
}

// cutOnce makes piece n of a track and passes it on. The bytes are only valid during the call.
func (f *film) cutOnce(ctx context.Context, t *track, n int, use func(head, piece []byte)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errors.New("closed")
	}
	if ctx.Err() != nil { // the player moved on while this waited its turn
		return ctx.Err()
	}
	if t.lane == nil {
		name := C.CString(f.path)
		defer C.free(unsafe.Pointer(name))
		copied := C.int(0)
		if t.copied {
			copied = 1
		}
		var e C.int
		machine := (*C.SanctuaryPress)(C.malloc(C.sizeof_SanctuaryPress))
		defer C.free(unsafe.Pointer(machine))
		*machine = press
		lane := C.laneOpen(name, (*C.ReelInfo)(f.info), C.int(t.stream), copied, machine, &e)
		if lane == nil {
			return explain(e)
		}
		t.lane = unsafe.Pointer(lane)
	}
	lane := (*C.Lane)(t.lane)
	stop := (*C.int)(C.calloc(1, C.sizeof_int))
	defer C.free(unsafe.Pointer(stop))
	var once sync.WaitGroup
	once.Add(1)
	done := context.AfterFunc(ctx, func() {
		defer once.Done()
		atomic.StoreInt32((*int32)(unsafe.Pointer(stop)), 1)
	})
	start, end, last := f.starts[0], f.starts[0]+0.2, C.int(0)
	if n != justHead {
		start, end = f.starts[n], f.end(n)
		if n == len(f.starts)-1 {
			last = 1
		}
	}
	e := C.laneCut(lane, C.double(start), C.double(end), last, stop)
	if !done() {
		once.Wait()
	}
	if e != 0 {
		return explain(e)
	}
	var head, piece *C.uint8_t
	var headSize, pieceSize C.int
	C.laneMade(lane, &head, &headSize, &piece, &pieceSize)
	use(unsafe.Slice((*byte)(head), int(headSize)), unsafe.Slice((*byte)(piece), int(pieceSize)))
	return nil
}
