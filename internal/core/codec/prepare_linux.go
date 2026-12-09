//go:build linux && !android

package codec

import (
	"log"
	"time"

	"github.com/tangoui/godesk/internal/core/gst"
)

// Prepare loads GStreamer in the background so its one-time plugin scan
// happens at startup rather than when the first session needs a codec.
func Prepare() {
	preparing.Store(true)
	go func() {
		defer preparing.Store(false)
		start := time.Now()
		if _, err := gst.Load(); err != nil {
			log.Printf("godesk codec: GStreamer: %v", err)
			return
		}
		if d := time.Since(start); d > 2*time.Second {
			log.Printf("godesk codec: GStreamer ready after %s", d.Round(100*time.Millisecond))
		}
	}()
}
