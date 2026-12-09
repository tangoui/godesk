//go:build linux && !android

package display

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/tangoui/godesk/internal/core/gst"
)

var displaySinks = [...]string{"gtkglsink", "gtksink"}

var errDisplayWaiting = errors.New("GTK video widget is waiting to be mounted")

func displayPipeline(sink string) string {
	path := "glupload ! glcolorconvert ! "
	if sink == "gtksink" {
		path = "videoconvert ! "
	}
	return "appsrc name=in is-live=true format=time max-buffers=2 max-bytes=0 leaky-type=downstream ! " +
		path + sink + " name=video sync=false async=false force-aspect-ratio=true"
}

type View struct {
	mu                sync.Mutex
	api               *gst.API
	gtk               *gtkAPI
	box               uintptr
	pipe, src, widget uintptr
	sink              string
	id                uintptr
	source            uint32
	started           bool
	err               error
	width, height     int
}

func New() (*View, error) {
	a, err := gst.Load()
	if err != nil {
		return nil, err
	}
	g, err := loadGTK()
	if err != nil {
		return nil, err
	}
	box := g.newBox(1, 0) // GTK_ORIENTATION_VERTICAL
	if box == 0 {
		return nil, errors.New("gtk_box_new failed")
	}
	g.refSink(box)
	v := &View{api: a, gtk: g, box: box}
	var failures []error
	for _, sink := range displaySinks {
		err := v.makePipeline(sink)
		if err == nil {
			v.id = uintptr(nextGTKView.Add(1))
			gtkViews.Store(v.id, v)
			v.source = g.timeout(20, gtkViewTick(), v.id)
			return v, nil
		}
		failures = append(failures, err)
	}
	g.unref(box)
	return nil, fmt.Errorf("请安装 gstreamer1.0-gtk3 和 gstreamer1.0-gl: %w", errors.Join(failures...))
}

// makePipeline keeps our own reference to the sink's widget. The box keeps
// a separate container reference and is the stable handle given to Tango.
func (v *View) makePipeline(sink string) error {
	p, err := v.api.Parse(displayPipeline(sink))
	if err != nil {
		return fmt.Errorf("%s: %w", sink, err)
	}
	src, s := v.api.Element(p, "in"), v.api.Element(p, "video")
	var widget uintptr
	if s != 0 {
		v.gtk.get(s, "widget", &widget, 0)
		v.api.Unref(s)
	}
	if widget == 0 || src == 0 {
		if widget != 0 {
			v.gtk.unref(widget)
		}
		if src != 0 {
			v.api.Unref(src)
		}
		v.api.Unref(p)
		return fmt.Errorf("%s: 无法创建 GTK 视频组件", sink)
	}
	v.pipe, v.src, v.widget, v.sink = p, src, widget, sink
	v.gtk.pack(v.box, widget, 1, 1, 0)
	v.gtk.show(widget)
	return nil
}

func (v *View) closePipeline() {
	if v.pipe == 0 {
		return
	}
	v.started = false
	v.api.Stop(v.pipe)
	v.gtk.remove(v.box, v.widget)
	v.gtk.unref(v.widget)
	v.api.Unref(v.src)
	v.api.Unref(v.pipe)
	v.pipe, v.src, v.widget = 0, 0, 0
}

func (v *View) tick() int32 {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pipe == 0 {
		return 0
	}
	if v.gtk.parent(v.box) == 0 {
		return 1 // NativeHost has not mounted the box yet.
	}
	var err error
	if v.started {
		err = v.api.Error(v.pipe)
	} else {
		err = v.api.Start(v.pipe)
		if err == nil {
			v.started = true
			log.Printf("godesk viewer: display: GStreamer %s (GTK widget mounted)", v.sink)
		}
	}
	if err != nil {
		log.Printf("godesk viewer: display: %s: %v", v.sink, err)
		v.closePipeline()
		if v.sink == "gtkglsink" {
			if fallbackErr := v.makePipeline("gtksink"); fallbackErr == nil {
				return 1
			} else {
				err = errors.Join(err, fallbackErr)
			}
		}
		v.err = fmt.Errorf("GStreamer 视频显示失败: %w", err)
		v.source = 0
		return 0
	}
	return 1
}

func (v *View) Handle() uintptr { return v.box }

func (v *View) Enqueue(sample uintptr, captureAt time.Time) (time.Time, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err != nil {
		return time.Time{}, v.err
	}
	if !v.started {
		return time.Time{}, errDisplayWaiting
	}
	// appsrc takes its own reference to the sample's buffer and copies only
	// the caps reference. The decoder can drop its sample after Enqueue.
	if flow := v.api.PushSample(v.src, sample); flow != 0 {
		return time.Time{}, fmt.Errorf("显示 appsrc flow %d", flow)
	}
	if w, h := v.api.Size(sample); w > 0 && h > 0 {
		v.width, v.height = w, h
	}
	return time.Now(), nil
}

func (v *View) DisplayError() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

func (v *View) NextVsync(after time.Time) time.Time { return after.Add(time.Second / 60) }

func (v *View) FrameSize() (int, int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.width, v.height
}

func (v *View) Release() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.box == 0 {
		return
	}
	gtkViews.Delete(v.id)
	if v.source != 0 {
		v.gtk.removeSource(v.source)
		v.source = 0
	}
	v.closePipeline()
	v.gtk.unref(v.box)
	v.box = 0
}
