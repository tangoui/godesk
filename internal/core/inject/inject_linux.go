//go:build linux && !android

package inject

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/internal/core/input"
	"github.com/tangoui/godesk/internal/core/linuxx11"
)

type xtestAPI struct {
	query       func(uintptr, *int32, *int32, *int32, *int32) int32
	move        func(uintptr, int32, int32, int32, uint64) int32
	button, key func(uintptr, uint32, int32, uint64) int32
	flush       func(uintptr) int32
}

var loadXTest = sync.OnceValues(func() (*xtestAPI, error) {
	lib, err := purego.Dlopen("libXtst.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	x11, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		purego.Dlclose(lib)
		return nil, err
	}
	a := new(xtestAPI)
	purego.RegisterLibFunc(&a.query, lib, "XTestQueryExtension")
	purego.RegisterLibFunc(&a.move, lib, "XTestFakeMotionEvent")
	purego.RegisterLibFunc(&a.button, lib, "XTestFakeButtonEvent")
	purego.RegisterLibFunc(&a.key, lib, "XTestFakeKeyEvent")
	purego.RegisterLibFunc(&a.flush, x11, "XFlush")
	return a, nil
})

type Injector struct {
	mu             sync.Mutex
	x              *linuxx11.Xlib
	d              uintptr
	a              *xtestAPI
	screen         int32
	bounds         Rect
	lastBounds     time.Time
	wheelX, wheelY float64
}

func HasPermission() bool { return linuxx11.RequireX11() == nil }

func RequestPermission() {}

func New() (*Injector, error) {
	if err := linuxx11.RequireX11(); err != nil {
		return nil, err
	}
	a, err := loadXTest()
	if err != nil {
		return nil, fmt.Errorf("加载 libXtst 失败: %w", err)
	}
	x, d, err := linuxx11.Open()
	if err != nil {
		return nil, err
	}
	var event, firstError, major, minor int32
	if a.query(d, &event, &firstError, &major, &minor) == 0 {
		x.CloseDisplay(d)
		return nil, errors.New("X11 服务器未启用 XTEST，无法注入键鼠")
	}
	in := &Injector{x: x, d: d, a: a, screen: x.DefaultScreen(d)}
	in.Refresh()
	return in, nil
}

func (in *Injector) Close() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.d != 0 {
		in.x.CloseDisplay(in.d)
		in.d = 0
	}
}

func (in *Injector) Refresh() {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.refresh()
}

func (in *Injector) refresh() {
	if in.d != 0 {
		m := in.x.Primary(in.d)
		in.bounds = Rect{float64(m.X), float64(m.Y), float64(m.Width), float64(m.Height)}
		in.lastBounds = time.Now()
	}
}

func (in *Injector) Bounds() Rect {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.bounds
}

func (in *Injector) Apply(e input.Event) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.d == 0 {
		return errors.New("XTest input connection closed")
	}
	var down int32
	if e.Down {
		down = 1
	}
	if e.Kind == input.Move || e.Kind == input.Button {
		if time.Since(in.lastBounds) > 500*time.Millisecond {
			in.refresh()
		}
		x, y := toGlobal(e.X, e.Y, in.bounds)
		if in.a.move(in.d, in.screen, int32(x), int32(y), 0) == 0 {
			return errors.New("XTest could not move the pointer")
		}
	}
	switch e.Kind {
	case input.Move:
	case input.Button:
		b := x11Button(e.Button)
		if in.a.button(in.d, b, down, 0) == 0 {
			return fmt.Errorf("XTest button %d failed", b)
		}
	case input.Key:
		if k := input.XorgKeycode(e.HID); k != 0 && in.a.key(in.d, uint32(k), down, 0) == 0 {
			return fmt.Errorf("XTest key %d failed", k)
		}
	case input.Wheel:
		if !in.scroll(wheelTicks(&in.wheelX, e.DX), 6, 7) || !in.scroll(wheelTicks(&in.wheelY, e.DY), 4, 5) {
			return errors.New("XTest scroll failed")
		}
	}
	in.a.flush(in.d)
	return nil
}

func x11Button(b uint8) uint32 {
	switch b {
	case 0:
		return 1
	case 1:
		return 3
	case 2:
		return 2
	default:
		return uint32(b) + 5
	}
}

func wheelTicks(remainder *float64, delta float32) int {
	const pixelsPerTick = 40
	*remainder += float64(delta)
	n := int(*remainder / pixelsPerTick)
	*remainder -= float64(n * pixelsPerTick)
	return n
}

func (in *Injector) scroll(ticks int, positive, negative uint32) bool {
	button := positive
	if ticks < 0 {
		button, ticks = negative, -ticks
	}
	for range ticks {
		if in.a.button(in.d, button, 1, 0) == 0 || in.a.button(in.d, button, 0, 0) == 0 {
			return false
		}
	}
	return true
}
