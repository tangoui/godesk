//go:build !windows || !amd64 || !cgo

package desktop

func NewInstalledAppPlatform() InstalledAppPlatform { return nil }

func DesktopInstall() WindowsDesktopInstall { return WindowsDesktopInstall{} }

func WaitForInstalledParent(args []string) ([]string, bool, error) { return args, false, nil }
