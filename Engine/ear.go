package main

/*
#include <stdint.h>
#include <stdlib.h>
typedef int32_t (*SanctuaryEar)(char *path, double start, double length, int32_t job);
static inline int32_t callEar(SanctuaryEar ear, char *path, double start, double length, int32_t job) {
	return ear(path, start, length, job);
}
*/
import "C"

import (
	"sync"
	"unsafe"
)

// Auto sync needs to hear the movie, and only the iPhone's own code can decode sound. So Swift hands over an "ear":
// a function that decodes part of a file and passes the samples back through SanctuaryHear before it returns.

var (
	earMu   sync.Mutex
	ear     C.SanctuaryEar
	hearing func([]int16)
	job     int32
)

//export SanctuarySetEar
func SanctuarySetEar(f C.SanctuaryEar) {
	earMu.Lock()
	defer earMu.Unlock()
	ear = f
}

//export SanctuaryHear
func SanctuaryHear(j C.int32_t, samples *C.int16_t, count C.int32_t) {
	if int32(j) == job && hearing != nil && count > 0 {
		hearing(unsafe.Slice((*int16)(unsafe.Pointer(samples)), int(count)))
	}
}

func listenTo(path string, start, length float64, hear func([]int16)) bool {
	earMu.Lock()
	defer earMu.Unlock()
	if ear == nil {
		return false
	}
	job++
	hearing = hear
	defer func() { hearing = nil }()
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	return C.callEar(ear, p, C.double(start), C.double(length), C.int32_t(job)) != 0
}
