//go:build linux && !android

package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/godesk/internal/core/session"
)

func TestPrepareProcessUsesXWayland(t *testing.T) {
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("GDK_BACKEND", "wayland")
	PrepareProcess()
	if got := os.Getenv("GDK_BACKEND"); got != "x11" {
		t.Errorf("GDK_BACKEND = %q, want x11", got)
	}
	for _, help := range []string{CaptureHelp(), InjectHelp()} {
		if !strings.Contains(help, "切换到 X11") {
			t.Errorf("Wayland help = %q", help)
		}
	}
}

func TestWaylandHostShowsX11Instructions(t *testing.T) {
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	h := NewHost(HostConfig{
		Addr: "127.0.0.1:0", Password: "123456", Pairing: testHostIdentity(t), AutoAccept: true,
		screenLocked: func() (bool, error) { return false, nil },
		startDesktop: noCapture(t),
	}, nil)
	t.Cleanup(h.Close)
	if err := h.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if msg := h.State().Err; !strings.Contains(msg, "切换到 X11") {
		t.Errorf("Wayland startup message = %q", msg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := session.Dial(ctx, h.ListenAddr(), "123456")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	waitFor(t, "Wayland disconnect", func() bool {
		select {
		case <-p.Done():
			return true
		default:
			return false
		}
	})
	for _, msg := range []string{h.State().Err, p.Reason()} {
		if !strings.Contains(msg, "切换到 X11") {
			t.Errorf("Wayland host message = %q", msg)
		}
	}
}
