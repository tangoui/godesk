//go:build linux && !android

package capture

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/internal/core/linuxx11"
)

// XImage prefix and XShmSegmentInfo from the LP64 X11 headers.
type xImage struct {
	width, height, xoffset, format                   int32
	data                                             unsafe.Pointer
	byteOrder, bitmapUnit, bitmapBitOrder, bitmapPad int32
	depth, stride, bitsPerPixel                      int32
	redMask, greenMask, blueMask                     uint64
}

type shmSegment struct {
	xid      uint64
	id       int32
	address  unsafe.Pointer
	readOnly int32
}

type shmAPI struct {
	query        func(uintptr) int32
	create       func(uintptr, uintptr, uint32, int32, uintptr, *shmSegment, uint32, uint32) *xImage
	attach       func(uintptr, *shmSegment) int32
	detach       func(uintptr, *shmSegment) int32
	getImage     func(uintptr, uint64, *xImage, int32, int32, uint64) int32
	destroyImage func(*xImage) int32
	shmget       func(int32, uintptr, int32) int32
	shmat        func(int32, uintptr, int32) unsafe.Pointer
	shmdt        func(unsafe.Pointer) int32
	shmctl       func(int32, int32, uintptr) int32
}

var loadSHM = sync.OnceValues(func() (*shmAPI, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil, ErrUnsupported
	}
	x11, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	xext, err := purego.Dlopen("libXext.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		purego.Dlclose(x11)
		return nil, err
	}
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		purego.Dlclose(xext)
		purego.Dlclose(x11)
		return nil, err
	}
	s := new(shmAPI)
	purego.RegisterLibFunc(&s.query, xext, "XShmQueryExtension")
	purego.RegisterLibFunc(&s.create, xext, "XShmCreateImage")
	purego.RegisterLibFunc(&s.attach, xext, "XShmAttach")
	purego.RegisterLibFunc(&s.detach, xext, "XShmDetach")
	purego.RegisterLibFunc(&s.getImage, xext, "XShmGetImage")
	purego.RegisterLibFunc(&s.destroyImage, x11, "XDestroyImage")
	purego.RegisterLibFunc(&s.shmget, libc, "shmget")
	purego.RegisterLibFunc(&s.shmat, libc, "shmat")
	purego.RegisterLibFunc(&s.shmdt, libc, "shmdt")
	purego.RegisterLibFunc(&s.shmctl, libc, "shmctl")
	return s, nil
})

type shmImage struct {
	api      *shmAPI
	image    *xImage
	segment  shmSegment
	pin      runtime.Pinner
	attached bool
	format   pixelFormat
}

// The error handler is process-wide. Scope it to a single synchronous XShm
// operation. Errors from GTK and other X11 connections go to the prior handler.
type xErrorTrap struct {
	display uintptr
	prior   atomic.Uintptr
	failed  atomic.Bool
}

var (
	trapMu      sync.Mutex
	activeTrap  atomic.Pointer[xErrorTrap]
	trapHandler = sync.OnceValue(func() uintptr {
		return purego.NewCallback(func(display, event uintptr) int32 {
			if trap := activeTrap.Load(); trap != nil {
				if display == trap.display {
					trap.failed.Store(true)
				} else if prior := trap.prior.Load(); prior != 0 {
					purego.SyscallN(prior, display, event)
				}
			}
			return 0
		})
	})
)

func checkedSHM(x *linuxx11.Xlib, display uintptr, operation func() bool) bool {
	trapMu.Lock()
	defer trapMu.Unlock()
	trap := &xErrorTrap{display: display}
	activeTrap.Store(trap)
	prior := x.SetErrorHandler(trapHandler())
	trap.prior.Store(prior)
	ok := operation()
	x.SetErrorHandler(prior)
	return ok && !trap.failed.Load()
}

func newSHMImage(api *shmAPI, x *linuxx11.Xlib, d uintptr, screen int32, w, h int) (_ *shmImage, err error) {
	m := &shmImage{api: api, segment: shmSegment{id: -1}}
	m.pin.Pin(&m.segment) // XImage stores the segment address.
	defer func() {
		if err != nil {
			m.close(x, d)
		}
	}()
	const zPixmap = 2
	m.image = api.create(d, x.DefaultVisual(d, screen), uint32(x.DefaultDepth(d, screen)), zPixmap, 0, &m.segment, uint32(w), uint32(h))
	if m.image == nil {
		return nil, errors.New("XShmCreateImage failed")
	}
	im := m.image
	m.format, err = newPixelFormat(w, int(im.stride), int(im.bitsPerPixel), int(im.byteOrder), [3]uint64{im.redMask, im.greenMask, im.blueMask})
	if err != nil {
		return nil, err
	}
	const ipcCreate = 01000
	m.segment.id = api.shmget(0, uintptr(m.format.stride*h), ipcCreate|0600)
	if m.segment.id < 0 {
		return nil, errors.New("shmget failed")
	}
	addr := api.shmat(m.segment.id, 0, 0)
	if uintptr(addr) == ^uintptr(0) {
		return nil, errors.New("shmat failed")
	}
	m.segment.address, im.data = addr, addr
	m.attached = checkedSHM(x, d, func() bool {
		ok := api.attach(d, &m.segment) != 0
		x.Sync(d, 0)
		return ok
	})
	if !m.attached {
		return nil, errors.New("X11 服务器拒绝 MIT-SHM 共享内存")
	}
	// Linux retains the segment while either side still has it attached.
	if api.shmctl(m.segment.id, 0, 0) == 0 {
		m.segment.id = -1
	}
	return m, nil
}

func (m *shmImage) close(x *linuxx11.Xlib, d uintptr) {
	if m.attached {
		m.api.detach(d, &m.segment)
		x.Sync(d, 0)
	}
	if m.image != nil {
		m.image.data = nil
		m.api.destroyImage(m.image)
	}
	if m.segment.address != nil {
		m.api.shmdt(m.segment.address)
	}
	if m.segment.id >= 0 {
		m.api.shmctl(m.segment.id, 0, 0)
	}
	m.pin.Unpin()
}
