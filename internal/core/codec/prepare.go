package codec

import "sync/atomic"

var preparing atomic.Bool

// Preparing reports whether Prepare is still loading the platform codecs.
// On Linux the first GStreamer start scans every plugin, which can take
// minutes on a fresh install; the UI tells the user instead of looking stuck.
func Preparing() bool { return preparing.Load() }
