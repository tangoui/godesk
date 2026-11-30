//go:build linux && !android

// Package gst provides the Linux desktop's GStreamer bindings.
package gst

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type gError struct {
	domain  uint32
	code    int32
	message *byte
}

type miniObject struct {
	typ                 uintptr
	refcount, lockstate int32
	flags               uint32
	copy, dispose, free uintptr
	priv                uint32
	data                uintptr
}

// Buffer is the public timestamp prefix of GstBuffer on LP64.
type Buffer struct {
	mini               miniObject
	pool               uintptr
	PTS, DTS, Duration uint64
}

const ClockNone = ^uint64(0)

type API struct {
	parse         func(string, **gError) uintptr
	freeError     func(*gError)
	state         func(uintptr, int32) int32
	Element       func(uintptr, string) uintptr
	Unref         func(uintptr)
	bus           func(uintptr) uintptr
	pop           func(uintptr, uint64, uint32) uintptr
	parseError    func(uintptr, **gError, uintptr)
	messageUnref  func(uintptr)
	find          func(string) uintptr
	rank          func(uintptr) uint32
	allocate      func(uintptr, uintptr, uintptr) *Buffer
	fill          func(*Buffer, uintptr, []byte, uintptr) uintptr
	bufferUnref   func(*Buffer)
	Push          func(uintptr, *Buffer) int32
	PushSample    func(uintptr, uintptr) int32
	Pull          func(uintptr, uint64) uintptr
	SampleBuffer  func(uintptr) *Buffer
	SampleCaps    func(uintptr) uintptr
	SampleSegment func(uintptr) uintptr
	SampleUnref   func(uintptr)
	size          func(*Buffer) uintptr
	extract       func(*Buffer, uintptr, []byte, uintptr) uintptr
	caps          func(string) uintptr
	CapsUnref     func(uintptr)
	setCaps       func(uintptr, uintptr)
	structure     func(uintptr, uint32) uintptr
	fieldInt      func(uintptr, string, *int32) int32
	argument      func(uintptr, string, string)
	pad           func(uintptr, string) uintptr
	sendEvent     func(uintptr, uintptr) int32
	keyEvent      func(uint64, int32, uint32) uintptr
	runningTime   func(uintptr, int32, uint64) uint64
	NewSample     func(*Buffer, uintptr, uintptr, uintptr) uintptr
	Free          func(unsafe.Pointer)
}

var Load = sync.OnceValues(func() (*API, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil, errors.New("GStreamer desktop bindings require a 64-bit Linux process")
	}
	var libs []uintptr
	bind := func(name string, symbols map[string]any) error {
		lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return err
		}
		libs = append(libs, lib)
		for symbol, dst := range symbols {
			p, err := purego.Dlsym(lib, symbol)
			if err != nil {
				return err
			}
			purego.RegisterFunc(dst, p)
		}
		return nil
	}
	a := new(API)
	var init func(uintptr, uintptr, **gError) int32
	var err error
	defer func() {
		if err != nil {
			for i := len(libs) - 1; i >= 0; i-- {
				purego.Dlclose(libs[i])
			}
		}
	}()
	err = bind("libglib-2.0.so.0", map[string]any{"g_error_free": &a.freeError, "g_free": &a.Free})
	if err == nil {
		err = bind("libgstreamer-1.0.so.0", map[string]any{
			"gst_init_check": &init, "gst_parse_launch": &a.parse, "gst_element_set_state": &a.state,
			"gst_bin_get_by_name": &a.Element, "gst_object_unref": &a.Unref, "gst_element_get_bus": &a.bus,
			"gst_bus_timed_pop_filtered": &a.pop, "gst_message_parse_error": &a.parseError, "gst_message_unref": &a.messageUnref,
			"gst_element_factory_find": &a.find, "gst_plugin_feature_get_rank": &a.rank,
			"gst_buffer_new_allocate": &a.allocate, "gst_buffer_fill": &a.fill, "gst_buffer_unref": &a.bufferUnref,
			"gst_sample_get_buffer": &a.SampleBuffer, "gst_sample_get_caps": &a.SampleCaps,
			"gst_sample_get_segment": &a.SampleSegment, "gst_segment_to_running_time": &a.runningTime,
			"gst_sample_unref": &a.SampleUnref, "gst_buffer_get_size": &a.size, "gst_buffer_extract": &a.extract,
			"gst_caps_from_string": &a.caps, "gst_caps_unref": &a.CapsUnref, "gst_caps_get_structure": &a.structure,
			"gst_structure_get_int": &a.fieldInt, "gst_util_set_object_arg": &a.argument, "gst_element_get_static_pad": &a.pad,
			"gst_pad_send_event": &a.sendEvent, "gst_sample_new": &a.NewSample,
		})
	}
	if err == nil {
		err = bind("libgstapp-1.0.so.0", map[string]any{
			"gst_app_src_push_buffer": &a.Push, "gst_app_src_push_sample": &a.PushSample,
			"gst_app_src_set_caps": &a.setCaps, "gst_app_sink_try_pull_sample": &a.Pull,
		})
	}
	if err == nil {
		err = bind("libgstvideo-1.0.so.0", map[string]any{"gst_video_event_new_upstream_force_key_unit": &a.keyEvent})
	}
	if err != nil {
		return nil, fmt.Errorf("加载 GStreamer 失败，请安装 gstreamer1.0-plugins-base: %w", err)
	}
	var detail *gError
	if init(0, 0, &detail) == 0 {
		err = errors.New("GStreamer 初始化失败: " + a.errorText(detail))
		return nil, err
	}
	return a, nil
})

func (a *API) errorText(e *gError) string {
	if e == nil {
		return "unknown error"
	}
	defer a.freeError(e)
	return String(e.message)
}

// String copies a NUL-terminated native string.
func String(s *byte) string {
	if s == nil {
		return ""
	}
	p := unsafe.Pointer(s)
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice(s, n))
}

func (a *API) HasCodec(name string) bool {
	f := a.find(name)
	if f == 0 {
		return false
	}
	defer a.Unref(f)
	return a.rank(f) != 0
}

func (a *API) Parse(desc string) (uintptr, error) {
	var e *gError
	p := a.parse(desc, &e)
	if e != nil {
		if p != 0 {
			a.Unref(p)
		}
		return 0, errors.New(a.errorText(e))
	}
	if p == 0 {
		return 0, errors.New("GStreamer returned no pipeline")
	}
	return p, nil
}

func (a *API) Start(p uintptr) error {
	if a.state(p, 4) == 0 {
		if err := a.Error(p); err != nil {
			return err
		}
		return errors.New("GStreamer failed to enter PLAYING")
	}
	return nil
}

func (a *API) Stop(p uintptr) { a.state(p, 1) }

func (a *API) Error(p uintptr) error {
	bus := a.bus(p)
	if bus == 0 {
		return nil
	}
	defer a.Unref(bus)
	message := a.pop(bus, 0, 1<<1)
	if message == 0 {
		return nil
	}
	defer a.messageUnref(message)
	var e *gError
	a.parseError(message, &e, 0)
	return errors.New(a.errorText(e))
}

func (a *API) PushBytes(src uintptr, data []byte, pts, duration uint64) error {
	b, err := a.Buffer(data, pts, duration)
	if err != nil {
		return err
	}
	// Push takes ownership even if it returns an error.
	if flow := a.Push(src, b); flow != 0 {
		return fmt.Errorf("GStreamer appsrc flow %d", flow)
	}
	return nil
}

func (a *API) Buffer(data []byte, pts, duration uint64) (*Buffer, error) {
	n := uintptr(len(data))
	b := a.allocate(0, n, 0)
	if b == nil {
		return nil, errors.New("GStreamer buffer allocation failed")
	}
	if a.fill(b, 0, data, n) != n {
		a.bufferUnref(b)
		return nil, errors.New("GStreamer buffer fill failed")
	}
	b.PTS, b.DTS, b.Duration = pts, ClockNone, duration
	return b, nil
}

func (a *API) Bytes(sample uintptr) ([]byte, error) {
	b := a.SampleBuffer(sample)
	if b == nil {
		return nil, errors.New("GStreamer sample has no buffer")
	}
	n := a.size(b)
	data := make([]byte, n)
	if a.extract(b, 0, data, n) != n {
		return nil, errors.New("GStreamer buffer read failed")
	}
	return data, nil
}

func (a *API) RunningPTS(sample uintptr) uint64 {
	b := a.SampleBuffer(sample)
	s := a.SampleSegment(sample)
	if b == nil || s == 0 {
		return ClockNone
	}
	const formatTime = 3
	return a.runningTime(s, formatTime, b.PTS)
}

func (a *API) SetCaps(src uintptr, desc string) {
	c := a.caps(desc)
	if c != 0 {
		a.setCaps(src, c)
		a.CapsUnref(c)
	}
}

func (a *API) SetProperty(obj uintptr, name, value string) { a.argument(obj, name, value) }

func (a *API) ForceKey(encoder uintptr) bool {
	pad := a.pad(encoder, "src")
	if pad == 0 {
		return false
	}
	defer a.Unref(pad)
	return a.sendEvent(pad, a.keyEvent(ClockNone, 1, 0)) != 0
}

func (a *API) Size(sample uintptr) (int, int) {
	caps := a.SampleCaps(sample)
	if caps == 0 {
		return 0, 0
	}
	s := a.structure(caps, 0)
	if s == 0 {
		return 0, 0
	}
	var w, h int32
	a.fieldInt(s, "width", &w)
	a.fieldInt(s, "height", &h)
	return int(w), int(h)
}

// RawSample wraps a copy of a software-decoded frame with its raw video caps.
func (a *API) RawSample(data []byte, desc string, pts uint64) (uintptr, error) {
	caps := a.caps(desc)
	if caps == 0 {
		return 0, errors.New("invalid GStreamer raw video caps")
	}
	defer a.CapsUnref(caps)
	buffer, err := a.Buffer(data, pts, ClockNone)
	if err != nil {
		return 0, err
	}
	defer a.bufferUnref(buffer)
	sample := a.NewSample(buffer, caps, 0, 0)
	if sample == 0 {
		return 0, errors.New("GStreamer sample allocation failed")
	}
	return sample, nil
}
