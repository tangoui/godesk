//go:build linux && !android

package input

import "testing"

func TestXorgKeycode(t *testing.T) {
	for hid, want := range map[uint16]uint8{
		0x04: 38, 0x1d: 52, 0x1e: 10, 0x28: 36, 0x48: 127, 0x50: 113,
		0x64: 94, 0x73: 202, 0x87: 97, 0x8a: 100, 0x91: 131, 0xe4: 105, 0xe7: 134,
		0: 0, 0xffff: 0,
	} {
		if got := XorgKeycode(hid); got != want {
			t.Errorf("XorgKeycode(%#x) = %d, want %d", hid, got, want)
		}
	}
}
