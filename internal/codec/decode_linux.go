//go:build linux && !android

package codec

func NewDecoder(out DecodeOutput) (Decoder, error) { return nil, ErrUnsupported }
