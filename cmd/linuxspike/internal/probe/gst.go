//go:build linux && !android && linuxspike

package probe

import (
	"fmt"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

type gError struct {
	domain  uint32
	code    int32
	message *byte
}

type GST struct {
	Lib       uintptr
	parse     func(string, **gError) uintptr
	freeError func(*gError)
	SetState  func(uintptr, int32) int32
	Element   func(uintptr, string) uintptr
	Unref     func(uintptr)
	bus       func(uintptr) uintptr
	pop       func(uintptr, uint64, uint32) uintptr
	parseErr  func(uintptr, **gError, uintptr)
	msgUnref  func(uintptr)
}

const (
	Null    = 1
	Playing = 4
)

func NewGST() GST {
	gst := GST{Lib: Open("libgstreamer-1.0.so.0")}
	glib := Open("libglib-2.0.so.0")
	purego.RegisterLibFunc(&gst.freeError, glib, "g_error_free")
	var init func(uintptr, uintptr)
	purego.RegisterLibFunc(&init, gst.Lib, "gst_init")
	purego.RegisterLibFunc(&gst.parse, gst.Lib, "gst_parse_launch")
	purego.RegisterLibFunc(&gst.SetState, gst.Lib, "gst_element_set_state")
	purego.RegisterLibFunc(&gst.Element, gst.Lib, "gst_bin_get_by_name")
	purego.RegisterLibFunc(&gst.Unref, gst.Lib, "gst_object_unref")
	purego.RegisterLibFunc(&gst.bus, gst.Lib, "gst_element_get_bus")
	purego.RegisterLibFunc(&gst.pop, gst.Lib, "gst_bus_timed_pop_filtered")
	purego.RegisterLibFunc(&gst.parseErr, gst.Lib, "gst_message_parse_error")
	purego.RegisterLibFunc(&gst.msgUnref, gst.Lib, "gst_message_unref")
	init(0, 0)
	return gst
}

func (g GST) errorText(err *gError) string {
	defer g.freeError(err)
	var length int
	for *(*byte)(unsafe.Add(unsafe.Pointer(err.message), length)) != 0 {
		length++
	}
	return string(unsafe.Slice(err.message, length))
}

func (g GST) Parse(description string) (uintptr, error) {
	var err *gError
	pipeline := g.parse(description, &err)
	if err != nil {
		if pipeline != 0 {
			g.Unref(pipeline)
		}
		return 0, fmt.Errorf("gst_parse_launch: %s", g.errorText(err))
	}
	if pipeline == 0 {
		return 0, fmt.Errorf("gst_parse_launch returned no pipeline")
	}
	return pipeline, nil
}

func (g GST) WaitError(pipeline uintptr, timeout time.Duration) error {
	bus := g.bus(pipeline)
	defer g.Unref(bus)
	const messageError = 1 << 1
	msg := g.pop(bus, uint64(timeout), messageError)
	if msg == 0 {
		return nil
	}
	defer g.msgUnref(msg)
	var err *gError
	g.parseErr(msg, &err, 0)
	return fmt.Errorf("GStreamer bus: %s", g.errorText(err))
}
