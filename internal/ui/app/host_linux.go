//go:build linux && !android

package app

import (
	"os"

	"github.com/tangoui/godesk/internal/core/linuxx11"
	"github.com/tangoui/godesk/internal/core/stats"
)

// PrepareProcess selects XWayland before GTK initializes.
func PrepareProcess() {
	linuxx11.Init()
	if linuxx11.RequireX11() != nil {
		os.Setenv("GDK_BACKEND", "x11")
	}
}

// CaptureHelp returns the X11 login instructions on Wayland.
func CaptureHelp() string {
	if err := linuxx11.RequireX11(); err != nil {
		return err.Error()
	}
	return ""
}

// InjectHelp returns the X11 login instructions on Wayland.
func InjectHelp() string { return CaptureHelp() }

func InjectLimits() string { return "" }

func captureExcludeApp(remote string) string { return "" }

func hostCPU() func() map[string]float64 { return stats.ProcessCPU() }
