//go:build linux && !android && linuxspike

package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/ebitengine/purego"
	"github.com/tangoui/kkdesk/cmd/linuxspike/internal/probe"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/uihost"
)

type allocation struct {
	X, Y, Width, Height int32
}

func main() {
	sinkType := flag.String("sink", "gtkglsink", "gtkglsink or gtksink")
	earlyStart := flag.Bool("early-start", false, "reproduce sink startup before the widget is parented")
	flag.Parse()

	const source = "videotestsrc is-live=true pattern=smpte ! video/x-raw,format=I420,width=320,height=180,framerate=30/1 ! "
	var description string
	switch *sinkType {
	case "gtkglsink":
		description = source + "glupload ! glcolorconvert ! gtkglsink name=video sync=false"
	case "gtksink":
		description = source + "videoconvert ! gtksink name=video sync=false"
	default:
		log.Fatalf("unknown sink %q", *sinkType)
	}
	var gst probe.GST
	var pipeline uintptr
	var unref func(uintptr)
	var removeSource func(uint32) int32
	var startSource uint32
	var previous geom.Rect
	probe.Window("kkdesk "+*sinkType, uihost.NativeHostOptions{
		PassInput: true,
		Create: func() (uintptr, error) {
			gst = probe.NewGST()
			log.Print(description)
			var err error
			pipeline, err = gst.Parse(description)
			if err != nil {
				return 0, err
			}
			sink := gst.Element(pipeline, "video")
			defer gst.Unref(sink)
			gobject := probe.Open("libgobject-2.0.so.0")
			glib := probe.Open("libglib-2.0.so.0")
			gtk := probe.Open("libgtk-3.so.0")
			var get func(uintptr, string, *uintptr, uintptr)
			var connect func(uintptr, string, uintptr, uintptr, uintptr, int32) uint64
			var ref func(uintptr) uintptr
			var idle func(uintptr, uintptr) uint32
			var parent func(uintptr) uintptr
			purego.RegisterLibFunc(&get, gobject, "g_object_get")
			purego.RegisterLibFunc(&connect, gobject, "g_signal_connect_data")
			purego.RegisterLibFunc(&ref, gobject, "g_object_ref")
			purego.RegisterLibFunc(&unref, gobject, "g_object_unref")
			purego.RegisterLibFunc(&idle, glib, "g_idle_add")
			purego.RegisterLibFunc(&removeSource, glib, "g_source_remove")
			purego.RegisterLibFunc(&parent, gtk, "gtk_widget_get_parent")
			var widget uintptr
			get(sink, "widget", &widget, 0)
			if widget == 0 {
				gst.Unref(pipeline)
				return 0, fmt.Errorf("%s did not return a GtkWidget", *sinkType)
			}
			connect(widget, "size-allocate", purego.NewCallback(func(_ uintptr, a *allocation, _ uintptr) {
				log.Printf("GTK allocation=%+v", *a)
			}), 0, 0, 0)
			start := func(_ uintptr) int32 {
				startSource = 0
				log.Printf("start PLAYING parented=%t", parent(widget) != 0)
				if gst.SetState(pipeline, probe.Playing) == 0 {
					log.Fatalf("set PLAYING failed: %v", gst.WaitError(pipeline, 0))
				}
				// Let GTK process events while the sink starts negotiating.
				retained := ref(pipeline)
				go func() {
					defer gst.Unref(retained)
					if err := gst.WaitError(retained, 3*time.Second); err != nil {
						log.Fatal(err)
					}
				}()
				return 0 // G_SOURCE_REMOVE
			}
			if *earlyStart {
				start(0)
			} else {
				// NativeHost parents the widget after Create returns.
				startSource = idle(purego.NewCallback(start), 0)
			}
			return widget, nil
		},
		Release: func(widget uintptr) {
			if startSource != 0 {
				removeSource(startSource)
			}
			gst.SetState(pipeline, probe.Null)
			gst.Unref(pipeline)
			unref(widget)
		},
	}, func(c *ui.Context, w *uihost.NativeHostW) {
		if box, ok := c.RectOf(w.ID()); ok && box != previous {
			log.Printf("Tango box=%+v", box)
			previous = box
		}
	})
}
