// The Go half of Sanctuary, linked into the iPhone app. Swift calls the functions below.
// Every text that comes back is JSON and must be released with SanctuaryFree.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"runtime/debug"
	"sync"
	"unsafe"

	"sanctuary/media"
	"sanctuary/node"
)

var (
	mu      sync.Mutex
	current *node.Node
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
		current = node.Start(c)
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

// SanctuaryLibrary lists a media folder. It works whether or not the server is on.
//
//export SanctuaryLibrary
func SanctuaryLibrary(mediaDir, artDir *C.char) *C.char {
	if n := running(); n != nil {
		n.Site().Library.Refresh()
	}
	l := media.Library{Root: C.GoString(mediaDir), ArtDir: C.GoString(artDir)}
	return text(l.Items())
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
