//go:build linux && !android

package codec

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/tangoui/godesk/internal/core/gst"
)

var encoderElements = [...]string{"vah264enc", "vaapih264enc", "x264enc", "openh264enc"}

func bgraCaps(w, h, fps int) string {
	return fmt.Sprintf("video/x-raw,format=BGRA,width=%d,height=%d,framerate=%d/1", w, h, fps)
}

func encoderPipeline(name string, w, h, fps, bps int) string {
	var config, format string
	kbps := max(1, bps/1000)
	switch name {
	case "vah264enc":
		format = "NV12"
		config = fmt.Sprintf("bitrate=%d key-int-max=%d b-frames=0", kbps, 2*fps)
	case "vaapih264enc":
		format = "NV12"
		config = fmt.Sprintf("bitrate=%d keyframe-period=%d max-bframes=0 rate-control=cbr", kbps, 2*fps)
	case "x264enc":
		format = "I420"
		config = fmt.Sprintf("tune=zerolatency speed-preset=ultrafast bitrate=%d key-int-max=%d bframes=0", kbps, 2*fps)
	case "openh264enc":
		format = "I420"
		config = fmt.Sprintf("complexity=low rate-control=bitrate bitrate=%d gop-size=%d", bps, 2*fps)
	}
	return fmt.Sprintf("%s caps=%s ! videoconvert ! video/x-raw,format=%s ! %s name=encoder %s ! h264parse config-interval=-1 ! %s ! %s",
		codecSource, bgraCaps(w, h, fps), format, name, config, h264Caps, codecSink)
}

type gstEncoder struct {
	mu sync.Mutex
	gstCodec
	name      string
	element   uintptr
	w, h, fps int
	out       EncodeOutput
	clock     sampleClock
	sets      paramSets
	closed    bool
	startErr  error
	force     bool
}

func NewEncoder(w, h, fps, bps int, out EncodeOutput) (Encoder, error) {
	return newLinuxEncoder(context.Background(), w, h, fps, bps, out)
}

func NewSessionEncoder(done <-chan struct{}, w, h, fps, bps int, out EncodeOutput) (Encoder, error) {
	ctx, cancel := cancelOnDone(done)
	defer cancel()
	return newLinuxEncoder(ctx, w, h, fps, bps, out)
}

func newLinuxEncoder(ctx context.Context, w, h, fps, bps int, out EncodeOutput) (Encoder, error) {
	if w < 2 || h < 2 || w > 16384 || h > 16384 || w%2 != 0 || h%2 != 0 || out == nil {
		return nil, errors.New("invalid H.264 encoder dimensions or callback")
	}
	if fps <= 0 {
		fps = 30
	}
	if bps <= 0 {
		bps = 8_000_000
	}
	enc, err := newGStreamerEncoder(w, h, fps, bps, out)
	if err == nil {
		return enc, nil
	}
	log.Printf("godesk codec: system encoder unavailable: %v", err)
	return newCiscoEncoder(ctx, w, h, fps, bps, out)
}

func newGStreamerEncoder(w, h, fps, bps int, out EncodeOutput) (Encoder, error) {
	a, err := gst.Load()
	if err != nil {
		return nil, err
	}
	var probe []byte
	enc, err := chooseElement(encoderElements[:], a.HasCodec, func(name string) (*gstEncoder, error) {
		c, err := newGSTCodec(a, encoderPipeline(name, w, h, fps, bps))
		if err != nil {
			log.Printf("godesk codec: %s: %v", name, err)
			return nil, err
		}
		e := &gstEncoder{gstCodec: c, name: name, element: a.Element(c.pipe, "encoder"), w: w, h: h, fps: fps, out: out, force: true}
		// A factory may exist even when hardware or negotiation is unusable.
		// Verify output before selecting it.
		{
			if probe == nil {
				probe = make([]byte, w*h*4)
			}
			err := a.PushBytes(c.src, probe, 0, uint64(time.Second)/uint64(fps))
			if err == nil {
				// Software encoders on a busy machine can take a few
				// seconds for the first frame.
				sample, pullErr := c.pull(5 * time.Second)
				switch {
				case pullErr != nil:
					err = pullErr
				case sample == 0:
					err = errors.New("encoder produced no frame")
				default:
					a.SampleUnref(sample)
				}
			}
			if err != nil {
				e.Close()
				log.Printf("godesk codec: %s: %v", name, err)
				return nil, err
			}
		}
		return e, nil
	})
	if err != nil {
		return nil, fmt.Errorf("H.264 编码不可用，请安装 gstreamer1.0-plugins-ugly 或 gstreamer1.0-plugins-bad: %w", err)
	}
	return enc, nil
}

func (e *gstEncoder) Info() string { return "GStreamer " + e.name }

func (e *gstEncoder) SetBitrate(bps int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	if bps <= 0 {
		bps = 8_000_000
	}
	if e.name != "openh264enc" {
		bps = max(1, bps/1000)
	}
	e.api.SetProperty(e.element, "bitrate", strconv.Itoa(bps))
}

func (e *gstEncoder) SetFPS(fps int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || fps <= 0 || fps == e.fps {
		return
	}
	// Encoder GOP properties can be set only in NULL/READY.
	e.api.Stop(e.pipe)
	e.api.SetCaps(e.src, bgraCaps(e.w, e.h, fps))
	prop := "key-int-max"
	switch e.name {
	case "openh264enc":
		prop = "gop-size"
	case "vaapih264enc":
		prop = "keyframe-period"
	}
	e.api.SetProperty(e.element, prop, strconv.Itoa(2*fps))
	e.fps, e.force = fps, true
	e.startErr = e.api.Start(e.pipe)
}

func (e *gstEncoder) Encode(f Frame, forceKey bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("H.264 encoder closed")
	}
	if e.startErr != nil {
		return e.startErr
	}
	if len(f.BGRA) != e.w*e.h*4 {
		return errors.New("invalid BGRA frame length")
	}
	if forceKey || e.force {
		e.api.ForceKey(e.element) // each fresh encoder starts with an IDR
	}
	e.force = false
	ticks := e.clock.stamp(f.CaptureAt)
	if err := e.api.PushBytes(e.src, f.BGRA, uint64(ticks)*100+100, uint64(time.Second)/uint64(e.fps)); err != nil {
		return err
	}
	sample, err := e.pull(500 * time.Millisecond)
	if err != nil {
		return err
	}
	if sample == 0 {
		return errors.New("GStreamer encoder did not produce an access unit")
	}
	defer e.api.SampleUnref(sample)
	b, err := e.api.Bytes(sample)
	if err != nil {
		return err
	}
	b, err = normalizeAnnexB(b)
	if err != nil {
		return err
	}
	b, key := e.sets.fix(b)
	at := f.CaptureAt
	if pts := e.api.RunningPTS(sample); pts != gst.ClockNone && pts >= 100 {
		for _, stamp := range e.clock.ring {
			if stamp.ticks == int64(pts/100)-1 {
				at = stamp.at
				break
			}
		}
	}
	e.out(b, at, key)
	return nil
}

func (e *gstEncoder) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	e.close()
	e.api.Unref(e.element)
}
