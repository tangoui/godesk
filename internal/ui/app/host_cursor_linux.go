//go:build linux && !android

package app

import (
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/internal/core/linuxx11"
	"github.com/tangoui/godesk/internal/core/session"
)

// XFixesCursorImage, LP64.
type xCursorImage struct {
	x, y                      int16
	width, height, xhot, yhot uint16
	serial                    uint64
	pixels                    *uint64
	atom                      uint64
	name                      *byte
}

type xfixesAPI struct {
	query func(uintptr, *int32, *int32) int32
	image func(uintptr) *xCursorImage
	free  func(*xCursorImage) int32
}

var loadXFixes = sync.OnceValue(func() *xfixesAPI {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil
	}
	lib, err := purego.Dlopen("libXfixes.so.3", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	x11, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		purego.Dlclose(lib)
		return nil
	}
	a := new(xfixesAPI)
	purego.RegisterLibFunc(&a.query, lib, "XFixesQueryExtension")
	purego.RegisterLibFunc(&a.image, lib, "XFixesGetCursorImage")
	purego.RegisterLibFunc(&a.free, x11, "XFree")
	return a
})

func openHostCursor() (func() (session.CursorShape, bool), func()) {
	if linuxx11.RequireX11() == nil {
		if a := loadXFixes(); a != nil {
			x, d, err := linuxx11.Open()
			if err == nil {
				var event, firstError int32
				if a.query(d, &event, &firstError) != 0 {
					return func() (session.CursorShape, bool) {
						im := a.image(d)
						if im == nil {
							return session.CursorDefault, false
						}
						defer a.free(im)
						return linuxCursorShape(cursorName(im.name)), true
					}, func() { x.CloseDisplay(d) }
				}
				x.CloseDisplay(d)
			}
		}
	}
	return func() (session.CursorShape, bool) { return session.CursorDefault, false }, func() {}
}

func cursorName(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

func linuxCursorShape(name string) session.CursorShape {
	switch strings.ReplaceAll(strings.ToLower(name), "_", "-") {
	case "pointer", "hand", "hand1", "hand2", "pointing-hand":
		return session.CursorPointer
	case "text", "ibeam", "i-beam", "xterm", "vertical-text":
		return session.CursorText
	case "not-allowed", "no-drop", "forbidden", "crossed-circle", "dnd-none":
		return session.CursorNotAllowed
	case "ew-resize", "e-resize", "w-resize", "col-resize", "sb-h-double-arrow", "h-double-arrow", "left-side", "right-side", "size-hor":
		return session.CursorResizeEW
	case "ns-resize", "n-resize", "s-resize", "row-resize", "sb-v-double-arrow", "v-double-arrow", "top-side", "bottom-side", "size-ver":
		return session.CursorResizeNS
	case "move", "fleur", "all-scroll", "size-all":
		return session.CursorMove
	case "grab", "open-hand", "openhand":
		return session.CursorGrab
	case "grabbing", "closed-hand", "closedhand":
		return session.CursorGrabbing
	default:
		return session.CursorDefault
	}
}
