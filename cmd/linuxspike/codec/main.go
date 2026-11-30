//go:build linux && !android && linuxspike

package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/ebitengine/purego"
	"github.com/tangoui/kkdesk/cmd/linuxspike/internal/probe"
)

const width, height = 1280, 800

const encoder = "appsrc name=in is-live=true format=time do-timestamp=true " +
	"caps=video/x-raw,format=BGRA,width=1280,height=800,framerate=60/1 ! " +
	"videoconvert ! video/x-raw,format=I420 ! " +
	"x264enc tune=zerolatency speed-preset=ultrafast bitrate=4000 key-int-max=60 ! " +
	"h264parse config-interval=-1 ! video/x-h264,stream-format=byte-stream,alignment=au ! appsink name=out sync=false"

const decoder = "appsrc name=in is-live=true format=time do-timestamp=true " +
	"caps=video/x-h264,stream-format=byte-stream,alignment=au,framerate=60/1 ! " +
	"h264parse ! avdec_h264 max-threads=2 thread-type=slice ! appsink name=out sync=false"

type codecAPI struct {
	probe.GST
	allocate     func(uintptr, uintptr, uintptr) uintptr
	fill         func(uintptr, uintptr, []byte, uintptr) uintptr
	push         func(uintptr, uintptr) int32
	pull         func(uintptr, uint64) uintptr
	sampleBuffer func(uintptr) uintptr
	sampleCaps   func(uintptr) uintptr
	sampleUnref  func(uintptr)
	bufferUnref  func(uintptr)
	bufferSize   func(uintptr) uintptr
	extract      func(uintptr, uintptr, []byte, uintptr) uintptr
	structure    func(uintptr, uint32) uintptr
	fieldInt     func(uintptr, string, *int32) int32
	fieldString  func(uintptr, string) string
}

func loadAPI() codecAPI {
	c := codecAPI{GST: probe.NewGST()}
	app := probe.Open("libgstapp-1.0.so.0")
	purego.RegisterLibFunc(&c.allocate, c.Lib, "gst_buffer_new_allocate")
	purego.RegisterLibFunc(&c.fill, c.Lib, "gst_buffer_fill")
	purego.RegisterLibFunc(&c.push, app, "gst_app_src_push_buffer")
	purego.RegisterLibFunc(&c.pull, app, "gst_app_sink_try_pull_sample")
	purego.RegisterLibFunc(&c.sampleBuffer, c.Lib, "gst_sample_get_buffer")
	purego.RegisterLibFunc(&c.sampleCaps, c.Lib, "gst_sample_get_caps")
	purego.RegisterLibFunc(&c.sampleUnref, c.Lib, "gst_sample_unref")
	purego.RegisterLibFunc(&c.bufferUnref, c.Lib, "gst_buffer_unref")
	purego.RegisterLibFunc(&c.bufferSize, c.Lib, "gst_buffer_get_size")
	purego.RegisterLibFunc(&c.extract, c.Lib, "gst_buffer_extract")
	purego.RegisterLibFunc(&c.structure, c.Lib, "gst_caps_get_structure")
	purego.RegisterLibFunc(&c.fieldInt, c.Lib, "gst_structure_get_int")
	purego.RegisterLibFunc(&c.fieldString, c.Lib, "gst_structure_get_string")
	return c
}

type pipeline struct {
	api               codecAPI
	handle, src, sink uintptr
}

func (c codecAPI) start(description string) pipeline {
	handle, err := c.Parse(description)
	probe.Require(err == nil, "%v", err)
	p := pipeline{c, handle, c.Element(handle, "in"), c.Element(handle, "out")}
	probe.Require(p.src != 0 && p.sink != 0, "missing appsrc or appsink")
	if c.SetState(handle, probe.Playing) == 0 {
		probe.Require(false, "set PLAYING failed: %v", c.WaitError(handle, 0))
	}
	return p
}

func (p pipeline) close() {
	p.api.SetState(p.handle, probe.Null)
	p.api.Unref(p.sink)
	p.api.Unref(p.src)
	p.api.Unref(p.handle)
}

func (p pipeline) frame(data []byte) uintptr {
	c := p.api
	size := uintptr(len(data))
	buffer := c.allocate(0, size, 0)
	probe.Require(buffer != 0, "allocate GstBuffer failed")
	if c.fill(buffer, 0, data, size) != size {
		c.bufferUnref(buffer)
		probe.Require(false, "fill GstBuffer failed")
	}
	// gst_app_src_push_buffer takes ownership even when it returns an error.
	probe.Require(c.push(p.src, buffer) == 0, "appsrc push failed")
	sample := c.pull(p.sink, uint64(3*time.Second))
	if sample == 0 {
		probe.Require(false, "appsink timed out: %v", c.WaitError(p.handle, 0))
	}
	return sample
}

func (c codecAPI) bytes(sample uintptr) []byte {
	buffer := c.sampleBuffer(sample)
	data := make([]byte, c.bufferSize(buffer))
	probe.Require(c.extract(buffer, 0, data, uintptr(len(data))) == uintptr(len(data)), "short GstBuffer read")
	return data
}

func (c codecAPI) checkDecoded(sample uintptr, w, h int) (string, uintptr) {
	caps := c.structure(c.sampleCaps(sample), 0)
	var gotW, gotH int32
	c.fieldInt(caps, "width", &gotW)
	c.fieldInt(caps, "height", &gotH)
	probe.Require(int(gotW) == w && int(gotH) == h, "decoded %dx%d, expected %dx%d", gotW, gotH, w, h)
	size := c.bufferSize(c.sampleBuffer(sample))
	probe.Require(size >= uintptr(w*h), "decoded buffer too small: %d bytes", size)
	return c.fieldString(caps, "format"), size
}

func nalTypes(data []byte) []byte {
	var types []byte
	for i := 2; i+1 < len(data); i++ {
		if data[i-2] == 0 && data[i-1] == 0 && data[i] == 1 {
			types = append(types, data[i+1]&31)
		}
	}
	return types
}

func main() {
	count := flag.Int("frames", 120, "number of timed frames after warmup")
	firstAU := flag.String("annexb", "", "optional output for the first x264 access unit")
	openh264 := flag.String("openh264", "", "path to an extracted Cisco OpenH264 v2.6.0 shared library")
	flag.Parse()
	probe.Require(*count > 0, "frames must be positive")

	c := loadAPI()
	fmt.Println(encoder)
	fmt.Println(decoder)
	enc := c.start(encoder)
	defer enc.close()
	dec := c.start(decoder)
	defer dec.close()

	pixels := make([]byte, width*height*4)
	encodeTimes := make([]time.Duration, 0, *count)
	decodeTimes := make([]time.Duration, 0, *count)
	totalTimes := make([]time.Duration, 0, *count)
	const warmup = 10
	for i := 0; i < warmup+*count; i++ {
		// Move the gradient on every frame, outside the measured interval.
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				j := (y*width + x) * 4
				pixels[j], pixels[j+1], pixels[j+2], pixels[j+3] = byte(x+i*3), byte(y), byte(x/2+y/2), 255
			}
		}
		start := time.Now()
		encoded := enc.frame(pixels)
		data := c.bytes(encoded)
		if i == 0 {
			caps := c.structure(c.sampleCaps(encoded), 0)
			format := c.fieldString(caps, "stream-format")
			alignment := c.fieldString(caps, "alignment")
			probe.Require(format == "byte-stream" && alignment == "au", "unexpected H.264 caps: %s alignment=%s", format, alignment)
		}
		c.sampleUnref(encoded)
		middle := time.Now()
		decoded := dec.frame(data)
		end := time.Now()
		format, size := c.checkDecoded(decoded, width, height)
		c.sampleUnref(decoded)

		if i == 0 {
			types := nalTypes(data)
			probe.Require(slices.Contains(types, 7) && slices.Contains(types, 8) && slices.Contains(types, 5),
				"first access unit lacks SPS/PPS/IDR: %v", types)
			fmt.Printf("first Annex-B AU bytes=%d NALs=%v decoded=%dx%d %s buffer=%d encode=%s decode=%s\n",
				len(data), types, width, height, format, size, middle.Sub(start), end.Sub(middle))
			if *firstAU != "" {
				err := os.WriteFile(*firstAU, data, 0644)
				probe.Require(err == nil, "write Annex-B: %v", err)
			}
		}
		if i >= warmup {
			encodeTimes = append(encodeTimes, middle.Sub(start))
			decodeTimes = append(decodeTimes, end.Sub(middle))
			totalTimes = append(totalTimes, end.Sub(start))
		}
	}
	probe.Timing("BGRA appsrc to Annex-B bytes", encodeTimes)
	probe.Timing("Annex-B appsrc to decoded sample", decodeTimes)
	probe.Timing("Round trip", totalTimes)

	if *openh264 != "" {
		const w, h = 320, 192
		au := encodeCisco(*openh264, w, h)
		// The new SPS changes resolution. A fresh decoder represents a new stream.
		ciscoDec := c.start(decoder)
		defer ciscoDec.close()
		decoded := ciscoDec.frame(au)
		format, size := c.checkDecoded(decoded, w, h)
		c.sampleUnref(decoded)
		fmt.Printf("Cisco Annex-B decoded=%dx%d %s buffer=%d\n", w, h, format, size)
	}
}
