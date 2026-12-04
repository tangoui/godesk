//go:build linux && !android && linuxspike

package main

import (
	"flag"
	"fmt"
	"runtime"
	"time"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/cmd/linuxspike/internal/probe"
)

func main() {
	x := flag.Int("x", -1, "root x within the focused test window")
	y := flag.Int("y", -1, "root y within the focused test window")
	flag.Parse()
	probe.Require(*x >= 0 && *y >= 0, "set -x and -y within the test window")
	runtime.LockOSThread()

	x11, xtst := probe.Open("libX11.so.6"), probe.Open("libXtst.so.6")
	var openDisplay func(uintptr) uintptr
	var closeDisplay func(uintptr) int32
	var syncDisplay func(uintptr, int32) int32
	var keysym func(string) uint64
	var keycode func(uintptr, uint64) uint8
	var query func(uintptr, *int32, *int32, *int32, *int32) int32
	var motion func(uintptr, int32, int32, int32, uint64) int32
	var button, key func(uintptr, uint32, int32, uint64) int32
	purego.RegisterLibFunc(&openDisplay, x11, "XOpenDisplay")
	purego.RegisterLibFunc(&closeDisplay, x11, "XCloseDisplay")
	purego.RegisterLibFunc(&syncDisplay, x11, "XSync")
	purego.RegisterLibFunc(&keysym, x11, "XStringToKeysym")
	purego.RegisterLibFunc(&keycode, x11, "XKeysymToKeycode")
	purego.RegisterLibFunc(&query, xtst, "XTestQueryExtension")
	purego.RegisterLibFunc(&motion, xtst, "XTestFakeMotionEvent")
	purego.RegisterLibFunc(&button, xtst, "XTestFakeButtonEvent")
	purego.RegisterLibFunc(&key, xtst, "XTestFakeKeyEvent")

	display := openDisplay(0)
	probe.Require(display != 0, "XOpenDisplay failed")
	defer closeDisplay(display)
	var event, failure, major, minor int32
	probe.Require(query(display, &event, &failure, &major, &minor) != 0, "X server has no XTEST extension")
	fmt.Printf("XTEST %d.%d\n", major, minor)

	probe.Require(motion(display, -1, int32(*x), int32(*y), 0) != 0, "XTestFakeMotionEvent failed")
	syncDisplay(display, 0)
	fmt.Printf("move root=(%d,%d)\n", *x, *y)
	time.Sleep(60 * time.Millisecond)

	for _, b := range []uint32{1, 4, 5, 6, 7} {
		probe.Require(button(display, b, 1, 0) != 0 && button(display, b, 0, 0) != 0, "XTestFakeButtonEvent failed: %d", b)
		syncDisplay(display, 0)
		fmt.Printf("button %d press/release\n", b)
		time.Sleep(30 * time.Millisecond)
	}
	code := keycode(display, keysym("a"))
	probe.Require(code != 0, "no X keycode for keysym a")
	probe.Require(key(display, uint32(code), 1, 0) != 0 && key(display, uint32(code), 0, 0) != 0, "XTestFakeKeyEvent failed")
	syncDisplay(display, 0)
	fmt.Printf("key a (code=%d) press/release\n", code)
}
