//go:build linux && !android

package codec

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/tangoui/kkdesk/internal/gst"
	"github.com/tangoui/kkdesk/internal/openh264"
)

var decoderElements = [...]string{"vah264dec", "vaapih264dec", "avdec_h264", "openh264dec"}

func decoderPipeline(name string) string {
	var options string
	if name == "avdec_h264" {
		options = " max-threads=2 thread-type=slice"
	}
	return fmt.Sprintf("%s caps=%s ! h264parse ! %s%s ! video/x-raw ! %s", codecSource, h264Caps, name, options, codecSink)
}

type linuxDecoder struct {
	mu     sync.Mutex
	api    *gst.API
	out    DecodeOutput
	done   <-chan struct{}
	gst    *gstCodec
	cisco  *openh264.Decoder
	info   string
	clock  sampleClock
	closed bool
}

func NewDecoder(out DecodeOutput) (Decoder, error) { return NewSessionDecoder(nil, out) }

func NewSessionDecoder(done <-chan struct{}, out DecodeOutput) (Decoder, error) {
	a, err := gst.Load()
	if err != nil {
		return nil, err
	}
	return &linuxDecoder{api: a, out: out, done: done}, nil
}

func (d *linuxDecoder) choose(au []byte, pts uint64) (uintptr, error) {
	var idr bool
	for _, nal := range splitAnnexB(au) {
		idr = idr || nalType(nal) == nalIDR
	}
	if !idr {
		return 0, errors.New("waiting for an H.264 keyframe")
	}
	var sample uintptr
	c, err := chooseElement(decoderElements[:], d.api.HasCodec, func(name string) (gstCodec, error) {
		c, err := newGSTCodec(d.api, decoderPipeline(name))
		if err == nil {
			err = d.api.PushBytes(c.src, au, pts, gst.ClockNone)
			if err == nil {
				sample, err = c.pull(350 * time.Millisecond)
			}
			if err == nil && sample != 0 {
				d.info = "GStreamer " + name
				return c, nil
			}
			c.close()
		}
		if err == nil {
			err = errors.New("no decoded keyframe")
		}
		return gstCodec{}, err
	})
	if err == nil {
		d.gst = &c
		log.Printf("kkdesk viewer: decoder: %s", d.info)
		return sample, nil
	}
	log.Printf("kkdesk codec: system decoder unavailable: %v", err)
	ctx, cancel := cancelOnDone(d.done)
	defer cancel()
	path, err := openh264.Library(ctx, confirmOpenH264)
	if err == nil {
		d.cisco, err = openh264.NewDecoder(path)
	}
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrDecoderUnavailable, err)
	}
	d.info = "Cisco OpenH264 2.6.0 (software)"
	log.Printf("kkdesk viewer: decoder: %s", d.info)
	return d.decodeCisco(au, pts)
}

func (d *linuxDecoder) decodeCisco(au []byte, pts uint64) (uintptr, error) {
	data, w, h, stamp, err := d.cisco.Decode(au, pts)
	if err != nil || len(data) == 0 {
		return 0, err
	}
	return d.api.RawSample(data, fmt.Sprintf("video/x-raw,format=I420,width=%d,height=%d,framerate=0/1", w, h), stamp)
}

func (d *linuxDecoder) Decode(au []byte, at time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("H.264 decoder closed")
	}
	if len(au) == 0 {
		return errors.New("empty H.264 access unit")
	}
	pts := uint64(d.clock.stamp(at)) * 100
	var sample uintptr
	var err error
	switch {
	case d.gst != nil:
		err = d.api.PushBytes(d.gst.src, au, pts, gst.ClockNone)
		if err == nil {
			sample, err = d.gst.pull(30 * time.Millisecond)
		}
	case d.cisco != nil:
		sample, err = d.decodeCisco(au, pts)
	default:
		sample, err = d.choose(au, pts)
	}
	if sample == 0 {
		return err
	}
	d.output(sample, at)
	// Process a backlog if the decoder produced more than one delayed frame.
	// Normal low-delay streams have exactly one output per access unit.
	if d.gst != nil {
		for {
			next := d.api.Pull(d.gst.sink, 0)
			if next == 0 {
				break
			}
			d.output(next, at)
		}
	}
	return err
}

func (d *linuxDecoder) output(sample uintptr, at time.Time) {
	defer d.api.SampleUnref(sample)
	stamp := d.api.SampleBuffer(sample).PTS
	for _, s := range d.clock.ring {
		if uint64(s.ticks)*100 == stamp {
			at = s.at
			break
		}
	}
	d.out(sample, at)
}

func (d *linuxDecoder) Info() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.info
}

func (d *linuxDecoder) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gst != nil {
		d.gst.close()
		d.gst = nil
	}
	if d.cisco != nil {
		d.cisco.Close()
		d.cisco = nil
	}
	d.closed = true
}
