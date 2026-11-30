//go:build linux && !android

package codec

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/kkdesk/internal/gst"
)

func TestLinuxDecoderPipeline(t *testing.T) {
	if !slices.Equal(decoderElements[:], []string{"vah264dec", "vaapih264dec", "avdec_h264", "openh264dec"}) {
		t.Fatal(decoderElements)
	}
	desc := decoderPipeline("avdec_h264")
	for _, part := range []string{"stream-format=byte-stream,alignment=au", "max-threads=2 thread-type=slice", "appsink"} {
		if !strings.Contains(desc, part) {
			t.Errorf("pipeline lacks %q: %s", part, desc)
		}
	}
}

func TestLinuxDecodeRoundTrip(t *testing.T) {
	if os.Getenv("KKDESK_TEST_GSTREAMER") == "" {
		t.Skip("requires GStreamer")
	}
	if os.Getenv("KKDESK_TEST_CISCO") != "" {
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		SetOpenH264Consent(func(context.Context) bool { return true })
		t.Cleanup(func() { SetOpenH264Consent(nil) })
	}
	const w, h = 322, 194
	var encoded []byte
	enc, err := NewEncoder(w, h, 30, 1500000, func(au []byte, _ time.Time, _ bool) { encoded = append(encoded[:0], au...) })
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	a, err := gst.Load()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	var expected time.Time
	d, err := NewDecoder(func(sample uintptr, at time.Time) {
		seen++
		i, j := a.Size(sample)
		if i != w || j != h || !at.Equal(expected) || a.SampleBuffer(sample) == nil {
			t.Errorf("decoded %dx%d at %v, want %dx%d at %v", i, j, at, w, h, expected)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pix := make([]byte, w*h*4)
	now := time.Now()
	for i := range 3 {
		expected = now.Add(time.Duration(i) * time.Second / 30)
		if err := enc.Encode(Frame{BGRA: pix, CaptureAt: expected}, i == 0); err != nil {
			t.Fatal(err)
		}
		if err := d.Decode(encoded, expected); err != nil {
			t.Fatal(err)
		}
	}
	if seen != 3 {
		t.Fatalf("decoded %d frames", seen)
	}
	if os.Getenv("KKDESK_TEST_CISCO") != "" && !strings.Contains(d.(interface{ Info() string }).Info(), "Cisco") {
		t.Fatal("Cisco decoder was not selected")
	}
}
