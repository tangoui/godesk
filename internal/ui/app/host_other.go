//go:build !darwin && !windows && (!linux || android)

package app

import "github.com/tangoui/godesk/internal/core/stats"

// PrepareProcess does nothing on this platform.
func PrepareProcess() {}

// CaptureHelp reports that this platform cannot share its screen.
func CaptureHelp() string { return "此平台暂不支持共享屏幕。" }

// InjectHelp reports that this platform cannot inject input.
func InjectHelp() string { return "此平台暂不支持远程输入。" }

// InjectLimits returns "".
func InjectLimits() string { return "" }

func captureExcludeApp(remote string) string { return "" }

func hostCPU() func() map[string]float64 { return stats.ProcessCPU() }
