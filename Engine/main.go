// The Go half of Sanctuary, linked into the iPhone app. Swift calls the functions below.
// Every text that comes back is JSON and must be released with SanctuaryFree.
package main

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"errors"
	"runtime/debug"
	"sync"
	"unsafe"

	"sanctuary/media"
	"sanctuary/node"
	"sanctuary/reel"
)

var (
	mu      sync.Mutex
	current *node.Node
	offline *media.Server // answers the app while the server is off
)

func main() {}

func init() {
	// iOS closes background apps that use a lot of memory first, so stay small.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(90 << 20)
}

//export SanctuaryStart
func SanctuaryStart(config *C.char) {
	var c media.Config
	if json.Unmarshal([]byte(C.GoString(config)), &c) != nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if current == nil {
		current, offline = node.Start(c, listenTo), nil
	}
}

//export SanctuaryStop
func SanctuaryStop() {
	mu.Lock()
	defer mu.Unlock()
	if current != nil {
		current.Stop()
		current = nil
	}
}

//export SanctuaryStatus
func SanctuaryStatus() *C.char {
	if n := running(); n != nil {
		return text(n.Status())
	}
	return text(node.Status{Phase: "off"})
}

// SanctuaryLibrary lists the media. It works whether or not the server is on.
//
//export SanctuaryLibrary
func SanctuaryLibrary(config *C.char) *C.char {
	l, ok := library(config)
	if !ok {
		return text([]media.Item{})
	}
	return text(l.Items())
}

//export SanctuaryRename
func SanctuaryRename(config, id, title *C.char) {
	if l, ok := library(config); ok {
		l.Rename(C.GoString(id), C.GoString(title))
	}
}

// library is the running server's, or a fresh one while it's off.
func library(config *C.char) (*media.Library, bool) {
	if n := running(); n != nil {
		n.Site().Library.Refresh()
		return n.Site().Library, true
	}
	var c media.Config
	if json.Unmarshal([]byte(C.GoString(config)), &c) != nil {
		return nil, false
	}
	return &media.Library{Config: c}, true
}

// SanctuaryKeepCaptions saves the captions inside a video as files. It returns how many there were, or -1 if that
// didn't work.
//
//export SanctuaryKeepCaptions
func SanctuaryKeepCaptions(config, id *C.char) C.int {
	s := site(config)
	if s == nil {
		return -1
	}
	return C.int(s.KeepInside(C.GoString(id)))
}

// SanctuaryAsk does what the website does, for the app's own player. It works whether or not the server is on, and
// can take a while. The answer is {"code": 200, "text": "..."}.
//
//export SanctuaryAsk
func SanctuaryAsk(config, method, path, body *C.char) *C.char {
	s := site(config)
	if s == nil {
		return text(map[string]any{"code": 500, "text": ""})
	}
	code, answer := s.Ask(C.GoString(method), C.GoString(path), C.GoString(body))
	return text(map[string]any{"code": code, "text": answer})
}

// site is the running website, or one that nobody can reach while the server is off.
func site(config *C.char) *media.Server {
	mu.Lock()
	defer mu.Unlock()
	if current != nil {
		return current.Site()
	}
	if offline == nil {
		var c media.Config
		if json.Unmarshal([]byte(C.GoString(config)), &c) != nil {
			return nil
		}
		offline = media.New(c)
		offline.Ear = listenTo
	}
	return offline
}

// SanctuaryReelOpen gets a file ready for Apple's player, when it can't open it itself or there are captions for its
// menu. av1 is 1 if this iPhone plays AV1. captions is a list like [{"key": "...", "name": "English", "language": "en",
// "chosen": true, "apart": false, "shift": 0}] of what SanctuaryAsk gives for this id, and may have ones without a key.
// The answer is {"url": "..."} for the player, or {"error": "..."}. It can take a while for files without an index.
//
//export SanctuaryReelOpen
func SanctuaryReelOpen(config, id, path *C.char, av1 C.int, captions *C.char) *C.char {
	var list []struct {
		Key, Name, Language string
		Chosen, Apart       bool
		Shift               float64
	}
	json.Unmarshal([]byte(C.GoString(captions)), &list)
	s, item, texts := site(config), C.GoString(id), []reel.Text{}
	for _, c := range list {
		texts = append(texts, reel.Text{Name: c.Name, Language: c.Language, Chosen: c.Chosen, Apart: c.Apart, Shift: c.Shift, Read: func() (string, error) {
			if c.Key == "" || s == nil {
				return "WEBVTT\n", nil
			}
			code, words := s.Ask("GET", "/captions/"+item+"/"+c.Key, "")
			if code != 200 {
				return "", errors.New(words)
			}
			return words, nil
		}})
	}
	url, err := reel.Open(C.GoString(path), av1 != 0, texts)
	if err != nil {
		return text(map[string]string{"error": err.Error()})
	}
	return text(map[string]string{"url": url})
}

//export SanctuaryReelClose
func SanctuaryReelClose() { reel.Close() }

// SanctuarySetPress lends the iPhone's video chip, as a SanctuaryPress.
//
//export SanctuarySetPress
func SanctuarySetPress(press unsafe.Pointer) { reel.SetPress(press) }

// SanctuaryPressed takes a packed frame from the press.
//
//export SanctuaryPressed
func SanctuaryPressed(lane, data unsafe.Pointer, size C.int32_t, time C.int64_t, fresh C.int32_t, extra unsafe.Pointer, extraSize C.int32_t) {
	reel.Pressed(lane, data, int32(size), int64(time), int32(fresh), extra, int32(extraSize))
}

//export SanctuarySetPassword
func SanctuarySetPassword(secret, password *C.char) {
	if n := running(); n != nil {
		n.Site().SetPassword(C.GoString(secret), C.GoString(password))
	}
}

//export SanctuaryNetworkChanged
func SanctuaryNetworkChanged(iface *C.char) {
	name := C.GoString(iface)
	if n := running(); n != nil {
		go n.NetworkChanged(name)
	}
}

//export SanctuaryReconnect
func SanctuaryReconnect() {
	if n := running(); n != nil {
		n.Reconnect()
	}
}

//export SanctuaryFree
func SanctuaryFree(p *C.char) { C.free(unsafe.Pointer(p)) }

func running() *node.Node {
	mu.Lock()
	defer mu.Unlock()
	return current
}

func text(v any) *C.char {
	data, err := json.Marshal(v)
	if err != nil {
		return C.CString("{}")
	}
	return C.CString(string(data))
}
