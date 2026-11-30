//go:build linux && !android

package app

import (
	"os"
	"strings"
	"testing"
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
