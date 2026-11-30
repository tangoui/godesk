//go:build linux && !android

package linuxx11

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

// Xlib contains the common bindings used by the independent X11 connections.
type Xlib struct {
	OpenDisplay       func(uintptr) uintptr
	CloseDisplay      func(uintptr) int32
	DefaultScreen     func(uintptr) int32
	DefaultRootWindow func(uintptr) uint64
	DefaultVisual     func(uintptr, int32) uintptr
	DefaultDepth      func(uintptr, int32) int32
	DisplayWidth      func(uintptr, int32) int32
	DisplayHeight     func(uintptr, int32) int32
	GetGeometry       func(uintptr, uint64, *uint64, *int32, *int32, *uint32, *uint32, *uint32, *uint32) int32
	Sync              func(uintptr, int32) int32
	SetErrorHandler   func(uintptr) uintptr
}

var loadXlib = sync.OnceValues(func() (*Xlib, error) {
	handle, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("加载 libX11 失败: %w", err)
	}
	x := new(Xlib)
	purego.RegisterLibFunc(&x.OpenDisplay, handle, "XOpenDisplay")
	purego.RegisterLibFunc(&x.CloseDisplay, handle, "XCloseDisplay")
	purego.RegisterLibFunc(&x.DefaultScreen, handle, "XDefaultScreen")
	purego.RegisterLibFunc(&x.DefaultRootWindow, handle, "XDefaultRootWindow")
	purego.RegisterLibFunc(&x.DefaultVisual, handle, "XDefaultVisual")
	purego.RegisterLibFunc(&x.DefaultDepth, handle, "XDefaultDepth")
	purego.RegisterLibFunc(&x.DisplayWidth, handle, "XDisplayWidth")
	purego.RegisterLibFunc(&x.DisplayHeight, handle, "XDisplayHeight")
	purego.RegisterLibFunc(&x.GetGeometry, handle, "XGetGeometry")
	purego.RegisterLibFunc(&x.Sync, handle, "XSync")
	purego.RegisterLibFunc(&x.SetErrorHandler, handle, "XSetErrorHandler")
	var initThreads func() int32
	purego.RegisterLibFunc(&initThreads, handle, "XInitThreads")
	initThreads()
	return x, nil
})

// Init initializes Xlib threading before GTK initializes.
func Init() { _, _ = loadXlib() }

// Open opens an independent connection to the current display.
func Open() (*Xlib, uintptr, error) {
	x, err := loadXlib()
	if err != nil {
		return nil, 0, err
	}
	d := x.OpenDisplay(0)
	if d == 0 {
		return nil, 0, errors.New("无法连接 X11 显示服务器，请检查 DISPLAY 和登录会话")
	}
	return x, d, nil
}
