//go:build linux && !android && linuxspike

package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"runtime"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/tangoui/kkdesk/cmd/linuxspike/internal/probe"
)

// Prefix of XImage and all of XShmSegmentInfo from the X11 headers (LP64).
type xImage struct {
	width, height, xoffset, format                   int32
	data                                             unsafe.Pointer
	byteOrder, bitmapUnit, bitmapBitOrder, bitmapPad int32
	depth, stride, bitsPerPixel                      int32
	redMask, greenMask, blueMask                     uint64
}

type segment struct {
	xid      uint64
	id       int32
	address  unsafe.Pointer
	readOnly int32
}

func main() {
	output := flag.String("png", "xshm.png", "output PNG")
	n := flag.Int("frames", 200, "number of timed frames after warmup")
	flag.Parse()
	probe.Require(*n > 0, "frames must be positive")
	probe.Require(unsafe.Sizeof(uintptr(0)) == 8, "X11 bindings require an LP64 architecture")
	runtime.LockOSThread()

	x11 := probe.Open("libX11.so.6")
	xext := probe.Open("libXext.so.6")
	libc := probe.Open("libc.so.6")
	var openDisplay func(uintptr) uintptr
	var closeDisplay func(uintptr) int32
	var defaultScreen func(uintptr) int32
	var rootWindow func(uintptr) uint64
	var visual func(uintptr, int32) uintptr
	var depth, width, height func(uintptr, int32) int32
	var syncDisplay func(uintptr, int32) int32
	var destroyImage func(*xImage) int32
	purego.RegisterLibFunc(&openDisplay, x11, "XOpenDisplay")
	purego.RegisterLibFunc(&closeDisplay, x11, "XCloseDisplay")
	purego.RegisterLibFunc(&defaultScreen, x11, "XDefaultScreen")
	purego.RegisterLibFunc(&rootWindow, x11, "XDefaultRootWindow")
	purego.RegisterLibFunc(&visual, x11, "XDefaultVisual")
	purego.RegisterLibFunc(&depth, x11, "XDefaultDepth")
	purego.RegisterLibFunc(&width, x11, "XDisplayWidth")
	purego.RegisterLibFunc(&height, x11, "XDisplayHeight")
	purego.RegisterLibFunc(&syncDisplay, x11, "XSync")
	purego.RegisterLibFunc(&destroyImage, x11, "XDestroyImage")

	var query func(uintptr) int32
	var createImage func(uintptr, uintptr, uint32, int32, uintptr, *segment, uint32, uint32) *xImage
	var attach, detach func(uintptr, *segment) int32
	var getImage func(uintptr, uint64, *xImage, int32, int32, uint64) int32
	purego.RegisterLibFunc(&query, xext, "XShmQueryExtension")
	purego.RegisterLibFunc(&createImage, xext, "XShmCreateImage")
	purego.RegisterLibFunc(&attach, xext, "XShmAttach")
	purego.RegisterLibFunc(&detach, xext, "XShmDetach")
	purego.RegisterLibFunc(&getImage, xext, "XShmGetImage")

	var shmget func(int32, uintptr, int32) int32
	var shmat func(int32, uintptr, int32) unsafe.Pointer
	var shmdt func(unsafe.Pointer) int32
	var shmctl func(int32, int32, uintptr) int32
	purego.RegisterLibFunc(&shmget, libc, "shmget")
	purego.RegisterLibFunc(&shmat, libc, "shmat")
	purego.RegisterLibFunc(&shmdt, libc, "shmdt")
	purego.RegisterLibFunc(&shmctl, libc, "shmctl")

	display := openDisplay(0)
	probe.Require(display != 0, "XOpenDisplay failed")
	defer closeDisplay(display)
	probe.Require(query(display) != 0, "X server has no MIT-SHM extension")
	screen := defaultScreen(display)
	root := rootWindow(display)
	w, h := width(display, screen), height(display, screen)

	const zPixmap = 2
	info := new(segment) // XImage retains its address until XDestroyImage.
	frame := createImage(display, visual(display, screen), uint32(depth(display, screen)), zPixmap, 0, info, uint32(w), uint32(h))
	probe.Require(frame != nil, "XShmCreateImage failed")
	defer func() {
		frame.data = nil
		destroyImage(frame)
		runtime.KeepAlive(info)
	}()
	fmt.Printf("root=%#x %dx%d depth=%d bpp=%d stride=%d byteOrder=%d masks=%#x/%#x/%#x\n",
		root, w, h, frame.depth, frame.bitsPerPixel, frame.stride, frame.byteOrder, frame.redMask, frame.greenMask, frame.blueMask)
	probe.Require(frame.bitsPerPixel == 32 && frame.byteOrder == 0 && frame.redMask == 0xff0000 &&
		frame.greenMask == 0xff00 && frame.blueMask == 0xff, "probe PNG conversion expects BGRX8888")

	const ipcPrivate, ipcCreate, ipcRemove = 0, 01000, 0
	size := int(frame.stride) * int(h)
	info.id = shmget(ipcPrivate, uintptr(size), ipcCreate|0600)
	probe.Require(info.id >= 0, "shmget failed")
	info.address = shmat(info.id, 0, 0)
	if uintptr(info.address) == ^uintptr(0) {
		shmctl(info.id, ipcRemove, 0)
		probe.Require(false, "shmat failed")
	}
	defer shmdt(info.address)
	frame.data = info.address
	// Linux can attach a segment marked for deletion. It is freed when both sides detach.
	probe.Require(shmctl(info.id, ipcRemove, 0) == 0, "shmctl(IPC_RMID) failed")
	probe.Require(attach(display, info) != 0, "XShmAttach failed")
	syncDisplay(display, 0)
	defer func() {
		detach(display, info)
		syncDisplay(display, 0)
	}()

	times := make([]time.Duration, 0, *n)
	for i := -10; i < *n; i++ {
		start := time.Now()
		ok := getImage(display, root, frame, 0, 0, ^uint64(0))
		elapsed := time.Since(start)
		probe.Require(ok != 0, "XShmGetImage failed at frame %d", i)
		if i >= 0 {
			times = append(times, elapsed)
		}
	}
	probe.Timing("XShmGetImage", times)

	pixels := unsafe.Slice((*byte)(frame.data), size)
	img := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
	for y := 0; y < int(h); y++ {
		for x := 0; x < int(w); x++ {
			src, dst := y*int(frame.stride)+4*x, y*img.Stride+4*x
			img.Pix[dst] = pixels[src+2]
			img.Pix[dst+1] = pixels[src+1]
			img.Pix[dst+2] = pixels[src]
			img.Pix[dst+3] = 255
		}
	}
	file, err := os.Create(*output)
	probe.Require(err == nil, "create PNG: %v", err)
	err = png.Encode(file, img)
	closeErr := file.Close()
	probe.Require(err == nil && closeErr == nil, "write PNG: encode=%v close=%v", err, closeErr)
	fmt.Printf("saved %s\n", *output)
}
