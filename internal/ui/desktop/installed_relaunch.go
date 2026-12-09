package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tangoui/godesk/internal/ui/lockscreen"
	"github.com/tangoui/tango/sys/autostart"
)

var errInstalledRelaunchUnconfirmed = errors.New("上次切换未能打开安装版 GoDesk，请手动重试")

type InstalledAppPlatform interface {
	Component() (lockscreen.ComponentInfo, error)
	StartInstalled(path string) error
}

type WindowsDesktopInstall struct {
	Protected bool
	UserExe   string
	Stale     bool
}

type InstalledRelaunch struct {
	Platform InstalledAppPlatform
	Pending  string
}

func WantsAutomaticInstalledRelaunch(args []string, configured bool, devRole string, handoff bool) bool {
	return !configured && devRole == "" && !handoff &&
		(len(args) == 0 || (len(args) == 1 && args[0] == autostart.LoginArg))
}

func (r *InstalledRelaunch) Attempt(automatic bool) (bool, error) {
	info, err := r.Platform.Component()
	if err != nil || !info.NeedsInstalledLaunch() {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(r.Pending), 0700); err != nil {
		return false, err
	}
	mode := os.O_CREATE | os.O_WRONLY
	if automatic {
		mode |= os.O_EXCL
	}
	f, err := os.OpenFile(r.Pending, mode, 0600)
	if automatic && errors.Is(err, os.ErrExist) {
		return false, errInstalledRelaunchUnconfirmed
	}
	if err != nil {
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if err := r.Platform.StartInstalled(info.InstalledPath); err != nil {
		return false, fmt.Errorf("无法从安装位置重新启动 GoDesk：%w", err)
	}
	return true, nil
}

// Confirm acknowledges the handoff when the replacement reaches the main window.
func (r *InstalledRelaunch) Confirm() error {
	if _, err := os.Stat(r.Pending); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	info, _ := r.Platform.Component()
	if info.UsingInstall {
		return os.Remove(r.Pending)
	}
	return nil
}
