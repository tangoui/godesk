package stats

import (
	"fmt"
	"os"
	"time"
)

// TraceEnabled enables local timing markers for the performance scripts.
var TraceEnabled = os.Getenv("GODESK_PERF_TRACE") == "1"

// Trace marks an event using the same wall clock as the two loopback peers.
func Trace(event string, at time.Time) {
	if TraceEnabled {
		fmt.Fprintf(os.Stderr, "godesk-perf %s %d\n", event, at.UnixNano())
	}
}
