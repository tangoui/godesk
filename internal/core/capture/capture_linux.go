//go:build linux && !android

package capture

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/tangoui/godesk/internal/core/linuxx11"
)

type linuxCapture struct {
	x      *linuxx11.Xlib
	d      uintptr
	root   uint64
	screen int32
	region linuxx11.Rect
	api    *shmAPI
	image  *shmImage
	pixels []byte
	out    func(Frame)
	maxW   int

	fps      atomic.Int32
	size     atomic.Uint64
	complete atomic.Uint64
	other    atomic.Uint64
	reopened atomic.Uint64
	acquire  atomic.Int64
	stop     chan struct{}
	done     chan struct{}
	close    sync.Once
}

// Start captures an X11 root window using MIT-SHM.
func Start(opts Options, out func(Frame)) (Session, error) {
	if err := linuxx11.RequireX11(); err != nil {
		return nil, err
	}
	api, err := loadSHM()
	if err != nil {
		return nil, fmt.Errorf("加载 X11 MIT-SHM 失败: %w", err)
	}
	x, d, err := linuxx11.Open()
	if err != nil {
		return nil, err
	}
	if api.query(d) == 0 {
		x.CloseDisplay(d)
		return nil, errors.New("X11 服务器未启用 MIT-SHM，无法共享屏幕")
	}
	s := &linuxCapture{x: x, d: d, root: x.DefaultRootWindow(d), screen: x.DefaultScreen(d),
		api: api, out: out, maxW: opts.MaxWidth, stop: make(chan struct{}), done: make(chan struct{})}
	s.SetFPS(opts.FPS)
	if _, err := s.refresh(); err != nil {
		x.CloseDisplay(d)
		return nil, err
	}
	go s.run()
	return s, nil
}

// HasPermission reports whether the login session allows X11 capture.
func HasPermission() bool { return linuxx11.RequireX11() == nil }

// RequestPermission does nothing because X11 has no per-app request.
func RequestPermission() {}

func (s *linuxCapture) SetFPS(fps int) {
	if fps <= 0 {
		fps = 30
	}
	s.fps.Store(int32(min(fps, 1000)))
}

func (s *linuxCapture) Size() (w, h int) {
	size := s.size.Load()
	return int(size >> 32), int(uint32(size))
}

func (s *linuxCapture) Stats() Stats {
	return Stats{Complete: s.complete.Load(), Other: s.other.Load(), Reopened: s.reopened.Load(),
		AcquireTotal: time.Duration(s.acquire.Load())}
}

func (s *linuxCapture) Close() {
	s.close.Do(func() { close(s.stop) })
	<-s.done
}

func (s *linuxCapture) refresh() (bool, error) {
	region := s.x.Primary(s.d)
	w, h := int(region.Width), int(region.Height)
	if w < 1 || h < 1 {
		return false, errors.New("无法读取 X11 主显示器尺寸")
	}
	s.region = region
	if s.image != nil && w == int(s.image.image.width) && h == int(s.image.image.height) {
		return false, nil
	}
	im, err := newSHMImage(s.api, s.x, s.d, s.screen, w, h)
	if err != nil {
		return false, fmt.Errorf("初始化 X11 屏幕采集失败: %w", err)
	}
	if s.image != nil {
		s.image.close(s.x, s.d)
		s.reopened.Add(1)
	}
	s.image = im
	ow, oh := scaledSize(w, h, s.maxW)
	s.pixels = make([]byte, ow*oh*4)
	s.size.Store(uint64(ow)<<32 | uint64(oh))
	return true, nil
}

func (s *linuxCapture) run() {
	defer close(s.done)
	defer s.x.CloseDisplay(s.d)
	defer func() { s.image.close(s.x, s.d) }()
	timer := time.NewTimer(0)
	defer timer.Stop()
	var nextGeometry time.Time
	logged := false
	for {
		select {
		case <-s.stop:
			return
		case <-timer.C:
		}
		now := time.Now()
		if !now.Before(nextGeometry) {
			if _, err := s.refresh(); err != nil && !logged {
				log.Printf("godesk capture: %v", err)
				logged = true
			}
			nextGeometry = now.Add(500 * time.Millisecond)
		}
		start := time.Now()
		im := s.image
		ok := checkedSHM(s.x, s.d, func() bool {
			return s.api.getImage(s.d, s.root, im.image, s.region.X, s.region.Y, ^uint64(0)) != 0
		})
		arrived := time.Now()
		if ok {
			w, h := int(im.image.width), int(im.image.height)
			ow, oh := s.Size()
			src := unsafe.Slice((*byte)(im.image.data), im.format.stride*h)
			im.format.copyBGRA(s.pixels, src, w, h, ow, oh)
			s.acquire.Add(int64(arrived.Sub(start)))
			s.complete.Add(1)
			s.out(Frame{BGRA: s.pixels, CaptureAt: start, ArrivedAt: arrived, Width: ow, Height: oh})
			logged = false
		} else {
			s.other.Add(1)
			nextGeometry = time.Time{}
			if !logged {
				log.Printf("godesk capture: XShmGetImage failed")
				logged = true
			}
		}
		timer.Reset(max(0, time.Second/time.Duration(s.fps.Load())-time.Since(now)))
	}
}
