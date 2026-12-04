//go:build linux && !android && linuxspike

package main

import (
	"flag"
	"log"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/cmd/linuxspike/internal/probe"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/uihost"
)

func main() {
	pass := flag.Bool("pass-input", true, "enable Tango NativeHost PassInput")
	flag.Parse()

	log.Printf("PassInput=%t", *pass)
	var unref func(uintptr)
	var focused bool
	var previous geom.Rect
	probe.Window("godesk PassInput", uihost.NativeHostOptions{
		PassInput: *pass,
		Create: func() (uintptr, error) {
			gtk := probe.Open("libgtk-3.so.0")
			gobject := probe.Open("libgobject-2.0.so.0")
			cairo := probe.Open("libcairo.so.2")
			var newArea func() uintptr
			var addEvents func(uintptr, int32)
			var refSink func(uintptr) uintptr
			var connect func(uintptr, string, uintptr, uintptr, uintptr, int32) uint64
			var setRGB func(uintptr, float64, float64, float64)
			var paint func(uintptr)
			purego.RegisterLibFunc(&newArea, gtk, "gtk_drawing_area_new")
			purego.RegisterLibFunc(&addEvents, gtk, "gtk_widget_add_events")
			purego.RegisterLibFunc(&refSink, gobject, "g_object_ref_sink")
			purego.RegisterLibFunc(&unref, gobject, "g_object_unref")
			purego.RegisterLibFunc(&connect, gobject, "g_signal_connect_data")
			purego.RegisterLibFunc(&setRGB, cairo, "cairo_set_source_rgb")
			purego.RegisterLibFunc(&paint, cairo, "cairo_paint")
			area := refSink(newArea())
			// GDK_POINTER_MOTION_MASK, BUTTON_PRESS_MASK, BUTTON_RELEASE_MASK, SCROLL_MASK.
			addEvents(area, 1<<2|1<<8|1<<9|1<<21)
			connect(area, "draw", purego.NewCallback(func(_ uintptr, cr uintptr, _ uintptr) int32 {
				setRGB(cr, 0.10, 0.50, 0.64)
				paint(cr)
				return 1
			}), 0, 0, 0)
			for _, signal := range []string{"motion-notify-event", "button-press-event", "button-release-event", "scroll-event"} {
				connect(area, signal, purego.NewCallback(func(_, _, _ uintptr) int32 {
					log.Printf("GTK %s", signal)
					return 1
				}), 0, 0, 0)
			}
			log.Print("GtkDrawingArea created")
			return area, nil
		},
		Release: func(view uintptr) { unref(view) },
	}, func(c *ui.Context, w *uihost.NativeHostW) {
		id := w.ID()
		w.Focusable(true)
		if !focused || w.Clicked() {
			c.SetFocus(id)
			focused = true
		}
		box, ok := c.RectOf(id)
		if ok && box != previous {
			log.Printf("Tango box=%+v", box)
			previous = box
		}
		for _, p := range c.PointerEvents() {
			if box.Contains(p.Pos) {
				log.Printf("Tango PointerEvents kind=%v x=%.0f y=%.0f button=%d", p.Kind, p.Pos.X, p.Pos.Y, p.Button)
			}
		}
		if dx, dy, ok := c.WheelFor(id); ok {
			log.Printf("Tango WheelFor dx=%.1f dy=%.1f", dx, dy)
		}
		for _, event := range c.EventsFor(id) {
			if key, ok := event.(input.KeyEvent); ok {
				log.Printf("Tango EventsFor key=%v hid=%#x down=%t", key.Key, key.HID, key.Down)
			}
		}
	})
}
