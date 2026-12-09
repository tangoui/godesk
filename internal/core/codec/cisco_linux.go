//go:build linux && !android

package codec

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/tangoui/godesk/internal/core/openh264"
)

var confirmOpenH264 func(context.Context) bool

// SetOpenH264Consent installs the desktop confirmation callback before the
// app starts listening for connections.
func SetOpenH264Consent(confirm func(context.Context) bool) { confirmOpenH264 = confirm }

type ciscoEncoder struct {
	mu      sync.Mutex
	encoder *openh264.Encoder
	out     EncodeOutput
	sets    paramSets
}

func (e *ciscoEncoder) Info() string { return "Cisco OpenH264 2.6.0 (software)" }

func (e *ciscoEncoder) Encode(frame Frame, forceKey bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.encoder == nil {
		return errors.New("H.264 encoder closed")
	}
	au, err := e.encoder.Encode(frame.BGRA, frame.CaptureAt.UnixMilli(), forceKey)
	if err != nil || len(au) == 0 {
		return err
	}
	au, err = normalizeAnnexB(au)
	if err != nil {
		return err
	}
	au, key := e.sets.fix(au)
	e.out(au, frame.CaptureAt, key)
	return nil
}

func (e *ciscoEncoder) SetBitrate(bps int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.encoder != nil {
		if bps <= 0 {
			bps = 8_000_000
		}
		e.encoder.SetBitrate(bps)
	}
}

func (e *ciscoEncoder) SetFPS(fps int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.encoder != nil && fps > 0 {
		e.encoder.SetFPS(fps)
	}
}

func (e *ciscoEncoder) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.encoder != nil {
		e.encoder.Close()
		e.encoder = nil
	}
}

// newCiscoEncoder is only called after system encoder probing fails.
func newCiscoEncoder(ctx context.Context, w, h, fps, bps int, out EncodeOutput) (Encoder, error) {
	path, err := openh264.Library(ctx, confirmOpenH264)
	if err != nil {
		return nil, err
	}
	enc, err := openh264.NewEncoder(path, w, h, fps, bps)
	if err != nil {
		return nil, err
	}
	return &ciscoEncoder{encoder: enc, out: out}, nil
}

// cancelOnDone bounds UI confirmation and downloads by a connection lifetime.
func cancelOnDone(done <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
