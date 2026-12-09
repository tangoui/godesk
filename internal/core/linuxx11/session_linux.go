//go:build linux && !android

// Package linuxx11 provides the Linux desktop's X11 bindings.
package linuxx11

import (
	"errors"
	"os"
	"strings"
)

// ErrWayland is returned when an X11-only host feature is requested on Wayland.
var ErrWayland = errors.New("当前是 Wayland 会话，请在登录界面切换到 X11（如 Ubuntu on Xorg）后再试")

// RequireX11 checks the login session type. A Wayland session may also set
// DISPLAY for XWayland clients.
func RequireX11() error {
	if strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		return ErrWayland
	}
	return nil
}
