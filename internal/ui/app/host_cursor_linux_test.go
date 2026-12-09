//go:build linux && !android

package app

import (
	"os"
	"testing"

	"github.com/tangoui/godesk/internal/core/session"
)

func TestLinuxCursorName(t *testing.T) {
	for name, want := range map[string]session.CursorShape{
		"left_ptr": session.CursorDefault, "unnamed": session.CursorDefault, "xterm": session.CursorText,
		"ibeam": session.CursorText, "hand2": session.CursorPointer, "col-resize": session.CursorResizeEW,
		"sb_v_double_arrow": session.CursorResizeNS, "fleur": session.CursorMove,
		"closed_hand": session.CursorGrabbing, "openhand": session.CursorGrab, "crossed_circle": session.CursorNotAllowed,
	} {
		if got := linuxCursorShape(name); got != want {
			t.Errorf("shape(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestLinuxXFixesCursor(t *testing.T) {
	if os.Getenv("GODESK_TEST_X11") == "" {
		t.Skip("requires an X11 desktop with XFixes")
	}
	sample, close := openHostCursor()
	defer close()
	if _, ok := sample(); !ok {
		t.Fatal("XFixes did not return a cursor image")
	}
}
