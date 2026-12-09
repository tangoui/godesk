package app

import (
	"context"
	"time"

	"github.com/tangoui/godesk/internal/core/capture"
	"github.com/tangoui/godesk/internal/core/codec"
	"github.com/tangoui/godesk/internal/core/stats"
)

type encoderWarmup struct {
	width, height, fps, bps int
	ready                   chan codec.Encoder
	cancel                  context.CancelFunc
}

// Keep at most one speculative native initialization in flight. VideoToolbox
// cannot cancel an outstanding call to create an encoder.
var encoderWarmupSlot = make(chan struct{}, 1)

func (v *videoSender) warmEncoder(fps, bps, maxWidth int) context.CancelFunc {
	select {
	case encoderWarmupSlot <- struct{}{}:
	default:
		return nil
	}
	width, height := capture.MainDisplaySize(maxWidth)
	if width == 0 || height == 0 {
		<-encoderWarmupSlot
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	warm := &encoderWarmup{width: width, height: height, fps: fps, bps: bps, ready: make(chan codec.Encoder), cancel: cancel}
	v.warm = warm
	go func() {
		defer func() { <-encoderWarmupSlot }()
		defer close(warm.ready)
		// There is no capture or call to Encode here. The callback can
		// produce output only once the admitted session attaches a source.
		stats.Trace("host-encoder-warm-start", time.Now())
		enc, err := codec.NewSessionEncoder(ctx.Done(), width, height, fps, bps, v.encoded)
		stats.Trace("host-encoder-warm-end", time.Now())
		if err != nil {
			return
		}
		select {
		case warm.ready <- enc:
		case <-ctx.Done():
			enc.Close()
			stats.Trace("host-encoder-warm-closed", time.Now())
		case <-v.peer.Done():
			enc.Close()
			stats.Trace("host-encoder-warm-closed", time.Now())
		}
	}()
	return cancel
}

// encoderForFrame runs under the video sender lock. A display mode or
// quality change while waiting for approval can invalidate the warmup.
func (v *videoSender) encoderForFrame(width, height int) (codec.Encoder, error) {
	if warm := v.warm; warm != nil {
		v.warm = nil
		defer warm.cancel()
		if width == warm.width && height == warm.height && v.fps == warm.fps && v.bps == warm.bps {
			select {
			case enc := <-warm.ready:
				if enc != nil {
					stats.Trace("host-encoder-warm-used", time.Now())
					return enc, nil
				}
			case <-v.peer.Done():
				return nil, context.Canceled
			}
		}
		warm.cancel()
	}
	stats.Trace("host-encoder-create-start", time.Now())
	enc, err := codec.NewSessionEncoder(v.peer.Done(), width, height, v.fps, v.bps, v.encoded)
	stats.Trace("host-encoder-create-end", time.Now())
	return enc, err
}
