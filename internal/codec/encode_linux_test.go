//go:build linux && !android

package codec

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ebitengine/purego"
)

func TestLinuxEncoderSelection(t *testing.T) {
	var tried []string
	got, err := chooseElement(encoderElements[:], func(name string) bool {
		return name != "vaapih264enc"
	}, func(name string) (string, error) {
		tried = append(tried, name)
		if name == "vah264enc" {
			return "", errors.New("cannot open VA device")
		}
		return name, nil
	})
	if err != nil || got != "x264enc" || !slices.Equal(tried, []string{"vah264enc", "x264enc"}) {
		t.Fatalf("choice = %q, %v, tried %v", got, err, tried)
	}
}

func TestLinuxEncoderPipeline(t *testing.T) {
	desc := encoderPipeline("x264enc", 320, 192, 60, 1_500_000)
	for _, part := range []string{"format=BGRA", "width=320", "height=192", "framerate=60/1", "tune=zerolatency", "bitrate=1500", "key-int-max=120", "stream-format=byte-stream,alignment=au"} {
		if !strings.Contains(desc, part) {
			t.Errorf("pipeline lacks %q: %s", part, desc)
		}
	}
}

func TestLinuxGStreamerEncode(t *testing.T) {
	if os.Getenv("KKDESK_TEST_GSTREAMER") == "" {
		t.Skip("requires GStreamer H.264 plugins")
	}
	var keyframes []bool
	now := time.Now()
	enc, err := NewEncoder(320, 192, 30, 1_000_000, func(au []byte, captureAt time.Time, key bool) {
		keyframes = append(keyframes, key)
		if captureAt.Before(now) {
			t.Errorf("output timestamp %v is earlier than first input %v", captureAt, now)
		}
		if key {
			p := splitAnnexB(au)
			for _, n := range []int{nalSPS, nalPPS, nalIDR} {
				if !slices.ContainsFunc(p, func(b []byte) bool { return nalType(b) == n }) {
					t.Errorf("keyframe lacks NAL %d", n)
				}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	f := Frame{BGRA: make([]byte, 320*192*4)}
	for i := range 4 {
		if i == 2 {
			enc.SetBitrate(2_000_000)
			enc.SetFPS(60)
		}
		f.CaptureAt = now.Add(time.Duration(i) * time.Second / 30)
		if err := enc.Encode(f, i == 0 || i == 2); err != nil {
			t.Fatal(err)
		}
	}
	if len(keyframes) != 4 || !keyframes[0] || keyframes[1] || !keyframes[2] {
		t.Fatalf("keyframes = %v", keyframes)
	}
}

func TestLinuxCiscoEncode(t *testing.T) {
	if os.Getenv("KKDESK_TEST_CISCO") == "" {
		t.Skip("requires consent to download Cisco OpenH264")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	var prompts int
	SetOpenH264Consent(func(context.Context) bool {
		prompts++
		return true
	})
	t.Cleanup(func() { SetOpenH264Consent(nil) })
	TestLinuxGStreamerEncode(t)
	if prompts != 1 {
		t.Fatalf("Cisco download prompts = %d, expected one", prompts)
	}
}

func TestLinuxEncoderUpdatesGOP(t *testing.T) {
	if os.Getenv("KKDESK_TEST_GSTREAMER") == "" {
		t.Skip("requires GStreamer H.264 plugins")
	}
	enc, err := NewEncoder(320, 192, 30, 1_000_000, func([]byte, time.Time, bool) {})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	e, ok := enc.(*gstEncoder)
	if !ok || e.name != "x264enc" {
		t.Skip("requires x264enc")
	}
	lib, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var get func(uintptr, string, *uint32, uintptr)
	purego.RegisterLibFunc(&get, lib, "g_object_get")
	enc.SetFPS(60)
	var keyInterval uint32
	get(e.element, "key-int-max", &keyInterval, 0)
	if keyInterval != 120 {
		t.Fatalf("x264enc GOP = %d, want 120", keyInterval)
	}
}
