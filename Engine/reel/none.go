//go:build !reel

package reel

import (
	"context"
	"errors"
	"unsafe"
)

// Without the "reel" tag there is no FFmpeg, so that the rest of the server builds and tests anywhere.
const Available = false

var errNone = errors.New("not in this build")

func look(string, bool) (*film, error) { return nil, errNone }

func (f *film) free() {}

func (f *film) cut(context.Context, *track, int, func(head, piece []byte)) error { return errNone }

func SetPress(unsafe.Pointer) {}

func Pressed(lane, data unsafe.Pointer, size int32, time int64, fresh int32, extra unsafe.Pointer, extraSize int32) {
}
