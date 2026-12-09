//go:build linux && !android

package inject

import (
	"errors"
	"os"
	"testing"

	"github.com/tangoui/godesk/internal/core/input"
	"github.com/tangoui/godesk/internal/core/linuxx11"
)

func TestX11WheelTicks(t *testing.T) {
	var remainder float64
	if n := wheelTicks(&remainder, 15); n != 0 {
		t.Fatalf("fraction posted %d", n)
	}
	if n := wheelTicks(&remainder, 25); n != 1 || remainder != 0 {
		t.Fatalf("remainder=%g ticks=%d", remainder, n)
	}
	if n := wheelTicks(&remainder, -85); n != -2 || remainder != -5 {
		t.Fatalf("remainder=%g ticks=%d", remainder, n)
	}
	for index, want := range []uint32{1, 3, 2, 8, 9} {
		if got := x11Button(uint8(index)); got != want {
			t.Errorf("button %d -> %d, want %d", index, got, want)
		}
	}
}

func TestInjectRejectsWayland(t *testing.T) {
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("DISPLAY", ":99")
	if _, err := New(); !errors.Is(err, linuxx11.ErrWayland) {
		t.Fatalf("New = %v, want ErrWayland", err)
	}
}

func TestXTestInjection(t *testing.T) {
	if os.Getenv("GODESK_TEST_X11") == "" {
		t.Skip("requires an X11 server or Xvfb")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	in, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if b := in.Bounds(); b.W < 2 || b.H < 2 {
		t.Fatalf("bounds %v", b)
	}
	for _, e := range []input.Event{
		{Kind: input.Move, X: .12, Y: .18},
		{Kind: input.Button, X: .12, Y: .18, Down: true},
		{Kind: input.Button, X: .12, Y: .18},
		{Kind: input.Wheel, DX: 40, DY: 40},
		{Kind: input.Wheel, DX: -40, DY: -40},
		{Kind: input.Key, HID: 4, Down: true},
		{Kind: input.Key, HID: 4},
	} {
		if err := in.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
}
