//go:build linux && !android

package linuxx11

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Rect is a monitor rectangle in X11 root coordinates.
type Rect struct{ X, Y, Width, Height int32 }

// XRRMonitorInfo from Xrandr.h, LP64.
type monitorInfo struct {
	name                     uint64
	primary, automatic, nout int32
	x, y, width, height      int32
	mwidth, mheight          int32
	outputs                  unsafe.Pointer
}

type randr struct {
	query func(uintptr, *int32, *int32) int32
	get   func(uintptr, uint64, int32, *int32) *monitorInfo
	free  func(*monitorInfo)
}

var loadRandR = sync.OnceValue(func() *randr {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil
	}
	lib, err := purego.Dlopen("libXrandr.so.2", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	if _, err := purego.Dlsym(lib, "XRRGetMonitors"); err != nil {
		purego.Dlclose(lib)
		return nil
	}
	r := new(randr)
	purego.RegisterLibFunc(&r.query, lib, "XRRQueryVersion")
	purego.RegisterLibFunc(&r.get, lib, "XRRGetMonitors")
	purego.RegisterLibFunc(&r.free, lib, "XRRFreeMonitors")
	return r
})

// Primary returns the active primary monitor or the root geometry when RandR
// monitor information is unavailable.
func (x *Xlib) Primary(d uintptr) Rect {
	root := x.DefaultRootWindow(d)
	if r := loadRandR(); r != nil {
		var major, minor int32
		if r.query(d, &major, &minor) != 0 && (major > 1 || major == 1 && minor >= 5) {
			var n int32
			if monitors := r.get(d, root, 1, &n); monitors != nil {
				defer r.free(monitors)
				for _, m := range unsafe.Slice(monitors, n) {
					if m.primary != 0 && m.width > 0 && m.height > 0 {
						return Rect{m.x, m.y, m.width, m.height}
					}
				}
				if n > 0 && monitors.width > 0 && monitors.height > 0 {
					return Rect{monitors.x, monitors.y, monitors.width, monitors.height}
				}
			}
		}
	}
	var window uint64
	var rx, ry int32
	var w, h, border, depth uint32
	if x.GetGeometry(d, root, &window, &rx, &ry, &w, &h, &border, &depth) == 0 {
		return Rect{}
	}
	return Rect{Width: int32(w), Height: int32(h)}
}
