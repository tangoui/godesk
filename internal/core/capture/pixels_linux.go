//go:build linux && !android

package capture

import (
	"fmt"
	"math/bits"
)

type channelMask struct {
	mask, max uint64
	shift     int
}

type pixelFormat struct {
	bytes, order, stride int
	channels             [3]channelMask
	bgrx                 bool
}

func newPixelFormat(width, stride, bpp, order int, masks [3]uint64) (pixelFormat, error) {
	if width < 1 || (bpp != 8 && bpp != 16 && bpp != 24 && bpp != 32) ||
		stride < width*(bpp/8) || (order != 0 && order != 1) {
		return pixelFormat{}, fmt.Errorf("XImage: invalid layout (width=%d stride=%d bpp=%d byte order=%d)", width, stride, bpp, order)
	}
	f := pixelFormat{bytes: bpp / 8, order: order, stride: stride,
		bgrx: bpp == 32 && order == 0 && masks == [3]uint64{0xff0000, 0xff00, 0xff}}
	var used uint64
	for i, mask := range masks {
		shift := bits.TrailingZeros64(mask)
		top := mask >> shift
		if mask == 0 || mask&used != 0 || mask>>bpp != 0 || top&(top+1) != 0 {
			return pixelFormat{}, fmt.Errorf("XImage: invalid RGB masks %x", masks)
		}
		f.channels[i] = channelMask{mask: mask, max: top, shift: shift}
		used |= mask
	}
	return f, nil
}

func (f pixelFormat) copyBGRA(dst, src []byte, width, height, outW, outH int) {
	for dy := range outH {
		srcRow := src[dy*height/outH*f.stride:]
		dstRow := dst[dy*outW*4:]
		if f.bgrx && width == outW {
			copy(dstRow[:outW*4], srcRow[:outW*4])
			for x := 3; x < outW*4; x += 4 {
				dstRow[x] = 255
			}
			continue
		}
		for dx := range outW {
			i, j := dx*width/outW*f.bytes, dx*4
			if f.bgrx {
				copy(dstRow[j:j+3], srcRow[i:i+3])
			} else {
				pixel := srcRow[i : i+f.bytes]
				var value uint64
				for k, b := range pixel {
					shift := k * 8
					if f.order == 1 {
						shift = (f.bytes - 1 - k) * 8
					}
					value |= uint64(b) << shift
				}
				for k, channel := range f.channels {
					component := (value & channel.mask) >> channel.shift
					dstRow[j+2-k] = byte((component*255 + channel.max/2) / channel.max)
				}
			}
			dstRow[j+3] = 255
		}
	}
}
