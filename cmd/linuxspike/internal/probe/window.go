//go:build linux && !android && linuxspike

package probe

import (
	"log"

	"github.com/tangoui/tango"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/uihost"
)

func Window(title string, opts uihost.NativeHostOptions, observe func(*ui.Context, *uihost.NativeHostW)) {
	app := tango.New(tango.Options{Name: title, ID: "com.godesk.linuxspike"})
	app.OnReady(func() {
		_, _, err := uihost.Open(app, uihost.Options{Surface: tango.SurfaceOptions{
			Title: title, Width: 672, Height: 432, Resizable: true, Centered: true,
		}}, func(c *ui.Context) {
			ui.Column(c, func() {
				w := uihost.NativeHost(c, "widget", opts, layout.Fill())
				if err := w.Err(); err != nil {
					log.Fatal(err)
				}
				observe(c, w)
			}, layout.Fill(), layout.Pad(24))
		}, ui.RunnerOptions{})
		if err != nil {
			log.Fatal(err)
		}
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
