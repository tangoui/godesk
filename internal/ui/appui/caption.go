package appui

import (
	"runtime"

	"github.com/tangoui/tango"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"

	"github.com/tangoui/tango/ui/icon"
)

// captionHeight matches the brand row the sidebar has under a system title
// bar, so the navigation starts at the same place on every platform.
const captionHeight = 44

// ownCaption reports whether the main window draws its own title bar.
// macOS keeps the system one; on Windows and Linux the system bar (an
// Openbox or GNOME strip in a different style) is replaced by captionBar.
func ownCaption() bool { return runtime.GOOS == "windows" || runtime.GOOS == "linux" }

func mainAppearance() tango.Appearance {
	if ownCaption() {
		return tango.Appearance{TitleBar: tango.TitleBarHidden}
	}
	return tango.Appearance{}
}

// captionBar is the title bar on Windows and Linux: the brand on the left,
// the window buttons on the right; empty space moves the window and a
// double click maximizes it.
func (m *Main) captionBar(c *ui.Context) {
	th := c.Theme
	tk := th.Components.TitleBar
	tk.Height, tk.Bg, tk.BorderColor = captionHeight, th.BgContainer, th.Split
	tk.PaddingInline = 0
	ui.ConfigProvider(c).Components(theme.Components{TitleBar: tk}).Body(func() {
		ui.TitleBar(c).Controls(ui.WindowControlsCaption).
			Menu(func() { brandRow(c) }).
			Layout(layout.Shrink(0))
	})
}

// brandRow is the GoDesk mark and name.
func brandRow(c *ui.Context) {
	th := c.Theme
	ui.Row(c, func() {
		if mark := brandMark(); mark != nil {
			ui.Image(c, mark).Size(24, 24) // its own blue plate: fine on light and dark
		} else {
			ui.Row(c, func() {
				ui.Icon(c, icon.Monitor).Size(14).Color(th.TextOnPrimary)
			}, layout.Size(24, 24), layout.Center()).Bg(th.Primary.Base).Radius(6)
		}
		ui.Text(c, "GoDesk").Strong().NoWrap()
	}, layout.Gap(8), layout.Middle(), layout.PadVH(4, 16))
}
