package stats

import (
	"io"
	"testing"
	"time"
)

func BenchmarkViewerFrameStats(b *testing.B) {
	now := time.Unix(1, 0)
	f := FrameTimes{
		Capture:   now,
		Received:  now.Add(8 * time.Millisecond),
		Decoded:   now.Add(9 * time.Millisecond),
		Enqueued:  now.Add(10 * time.Millisecond),
		Presented: now.Add(16 * time.Millisecond),
		Clock:     Clock{Remote: true, Synced: true},
	}
	r := NewSessionRecorder(io.Discard, "viewer", nil)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r.Frame(f)
		if (i+1)%60 == 0 {
			now = now.Add(time.Second)
			if _, err := r.Flush(now); err != nil {
				b.Fatal(err)
			}
		}
	}
}
