//go:build linux && !android

package display

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/internal/core/gst"
)

func TestLinuxDisplayPipeline(t *testing.T) {
	if !slices.Equal(displaySinks[:], []string{"gtkglsink", "gtksink"}) {
		t.Fatal(displaySinks)
	}
	for sink, chain := range map[string]string{
		"gtkglsink": "glupload ! glcolorconvert ! gtkglsink",
		"gtksink":   "videoconvert ! gtksink",
	} {
		if desc := displayPipeline(sink); !strings.Contains(desc, chain) || !strings.Contains(desc, "appsrc name=in") {
			t.Errorf("%s pipeline: %s", sink, desc)
		}
	}
}

func TestLinuxSampleHandoffSharesBuffer(t *testing.T) {
	if os.Getenv("GODESK_TEST_GSTREAMER") == "" {
		t.Skip("requires GStreamer")
	}
	a, err := gst.Load()
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Parse("appsrc name=in is-live=true format=time ! appsink name=out sync=false async=false")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unref(p)
	defer a.Stop(p)
	in, out := a.Element(p, "in"), a.Element(p, "out")
	defer a.Unref(in)
	defer a.Unref(out)
	if err := a.Start(p); err != nil {
		t.Fatal(err)
	}
	source, err := a.RawSample(make([]byte, 96), "video/x-raw,format=I420,width=8,height=8,framerate=0/1", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.SampleUnref(source)
	if flow := a.PushSample(in, source); flow != 0 {
		t.Fatalf("push_sample flow = %d", flow)
	}
	dest := a.Pull(out, uint64(time.Second))
	if dest == 0 {
		t.Fatal("no sample")
	}
	defer a.SampleUnref(dest)
	lib, err := purego.Dlopen("libgstreamer-1.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var peekMemory func(*gst.Buffer, uint32) uintptr
	purego.RegisterLibFunc(&peekMemory, lib, "gst_buffer_peek_memory")
	// GstBaseSrc can clone the buffer header to set DISCONT on the first
	// frame. The two buffers must still reference the same pixel storage.
	if before, after := peekMemory(a.SampleBuffer(source), 0), peekMemory(a.SampleBuffer(dest), 0); before == 0 || before != after {
		t.Fatalf("pixel storage changed: %#x -> %#x", before, after)
	}
}
