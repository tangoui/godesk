//go:build linux && !android

package linuxx11

import (
	"errors"
	"testing"
)

func TestRequireX11UsesSessionType(t *testing.T) {
	for _, tt := range []struct {
		session, display string
		wantWayland      bool
	}{
		{"wayland", ":99", true},
		{"WAYLAND", "", true},
		{"x11", "", false},
		{"", ":99", false},
	} {
		t.Run(tt.session+tt.display, func(t *testing.T) {
			t.Setenv("XDG_SESSION_TYPE", tt.session)
			t.Setenv("DISPLAY", tt.display)
			if err := RequireX11(); errors.Is(err, ErrWayland) != tt.wantWayland {
				t.Fatalf("RequireX11() = %v, want Wayland = %t", err, tt.wantWayland)
			}
		})
	}
}
