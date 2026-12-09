//go:build !linux || android

package codec

// Prepare does nothing: the platform codecs load quickly on demand.
func Prepare() {}
