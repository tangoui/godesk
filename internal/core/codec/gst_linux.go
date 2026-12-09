//go:build linux && !android

package codec

import (
	"errors"
	"fmt"
	"time"

	"github.com/tangoui/godesk/internal/core/gst"
)

const h264Caps = "video/x-h264,stream-format=byte-stream,alignment=au"

const codecSource = "appsrc name=in is-live=true format=time block=true"
const codecSink = "appsink name=out sync=false async=false enable-last-sample=false"

type gstCodec struct {
	api             *gst.API
	pipe, src, sink uintptr
}

func newGSTCodec(a *gst.API, desc string) (gstCodec, error) {
	p, err := a.Parse(desc)
	if err != nil {
		return gstCodec{}, err
	}
	c := gstCodec{api: a, pipe: p, src: a.Element(p, "in"), sink: a.Element(p, "out")}
	if c.src == 0 || c.sink == 0 {
		c.close()
		return gstCodec{}, errors.New("GStreamer pipeline missing appsrc or appsink")
	}
	if err := a.Start(p); err != nil {
		c.close()
		return gstCodec{}, err
	}
	return c, nil
}

func (c gstCodec) close() {
	c.api.Stop(c.pipe)
	if c.src != 0 {
		c.api.Unref(c.src)
	}
	if c.sink != 0 {
		c.api.Unref(c.sink)
	}
	c.api.Unref(c.pipe)
}

func (c gstCodec) pull(timeout time.Duration) (uintptr, error) {
	if sample := c.api.Pull(c.sink, uint64(timeout)); sample != 0 {
		return sample, nil
	}
	return 0, c.api.Error(c.pipe)
}

func chooseElement[T any](names []string, available func(string) bool, open func(string) (T, error)) (T, error) {
	var errs []error
	for _, name := range names {
		if available(name) {
			v, err := open(name)
			if err == nil {
				return v, nil
			}
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	var zero T
	if len(errs) == 0 {
		return zero, errors.New("未找到可用的 GStreamer H.264 插件")
	}
	return zero, errors.Join(errs...)
}
