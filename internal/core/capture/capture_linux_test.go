//go:build linux && !android

package capture

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/tangoui/godesk/internal/core/linuxx11"
)

func TestXImageBGRA(t *testing.T) {
	for _, tc := range []struct {
		name               string
		bpp, order, stride int
		masks              [3]uint64
		src                []byte
	}{
		{"BGRX with padding", 32, 0, 8, [3]uint64{0xff0000, 0xff00, 0xff}, []byte{255, 0, 255, 23, 1, 2, 3, 4}},
		{"big endian RGB24", 24, 1, 3, [3]uint64{0xff0000, 0xff00, 0xff}, []byte{255, 0, 255}},
		{"little endian RGB565", 16, 0, 2, [3]uint64{0xf800, 0x7e0, 0x1f}, []byte{0x1f, 0xf8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format, err := newPixelFormat(1, tc.stride, tc.bpp, tc.order, tc.masks)
			if err != nil {
				t.Fatal(err)
			}
			dst := make([]byte, 8)
			format.copyBGRA(dst, append(append([]byte{}, tc.src...), tc.src...), 1, 2, 1, 2)
			if want := []byte{255, 0, 255, 255, 255, 0, 255, 255}; !bytes.Equal(dst, want) {
				t.Fatalf("BGRA = %v, want %v", dst, want)
			}
		})
	}
	for _, masks := range [][3]uint64{{0, 0xff00, 0xff}, {0xffff00, 0xff00, 0xff}, {0x00f50000, 0xff00, 0xff}} {
		if _, err := newPixelFormat(1, 4, 32, 0, masks); err == nil {
			t.Errorf("accepted masks %x", masks)
		}
	}
}

func TestStartRejectsWayland(t *testing.T) {
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("DISPLAY", ":99")
	if _, err := Start(Options{}, func(Frame) {}); !errors.Is(err, linuxx11.ErrWayland) {
		t.Fatalf("Start = %v, want ErrWayland", err)
	}
}

func TestXShmCapture(t *testing.T) {
	if os.Getenv("GODESK_TEST_X11") == "" {
		t.Skip("requires an X11 desktop with MIT-SHM")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	frames := make(chan Frame, 2)
	s, err := Start(Options{FPS: 30, MaxWidth: 320}, func(f Frame) {
		f.BGRA = append([]byte(nil), f.BGRA...)
		select {
		case frames <- f:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, h := s.Size()
	s.SetFPS(60)
	select {
	case f := <-frames:
		if f.Width != w || w > 320 || f.Height != h || len(f.BGRA) != w*h*4 || f.BGRA[3] != 255 {
			t.Fatalf("invalid frame %dx%d, %d bytes, session %dx%d", f.Width, f.Height, len(f.BGRA), w, h)
		}
	case <-time.After(time.Second):
		t.Fatal("no capture")
	}
	s.Close()
	if s.Stats().Complete == 0 {
		t.Fatal("capture did not count its frames")
	}
}
