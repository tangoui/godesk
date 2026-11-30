//go:build !linux || android

package codec

// NewSessionEncoder creates the encoder for a live session.
func NewSessionEncoder(done <-chan struct{}, w, h, fps, bps int, out EncodeOutput) (Encoder, error) {
	return NewEncoder(w, h, fps, bps, out)
}

func NewSessionDecoder(done <-chan struct{}, out DecodeOutput) (Decoder, error) {
	return NewDecoder(out)
}
