//go:build linux && !android

package openh264

import (
	"errors"
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
)

type decoderVTable struct {
	initialize, uninitialize, decode, decodeNoDelay uintptr
}

type decodeParams struct {
	file         uintptr
	cpuLoad      uint32
	targetLayer  uint8
	concealment  int32
	parseOnly    bool
	propertySize uint32
	streamType   int32
}

type decodedPicture struct {
	ready                           int32
	inputTimestamp, outputTimestamp uint64
	width, height, format           int32
	stride                          [2]int32
	planes                          [3]*byte
}

type Decoder struct {
	lib     uintptr
	handle  **decoderVTable
	destroy func(**decoderVTable)
	uninit  func(**decoderVTable) int64
	decode  func(**decoderVTable, []byte, int32, *[3]*byte, *decodedPicture) int32
}

func NewDecoder(path string) (*Decoder, error) {
	lib, err := openLibrary(path)
	if err != nil {
		return nil, err
	}
	d := &Decoder{lib: lib}
	var create func(***decoderVTable) int32
	purego.RegisterLibFunc(&create, lib, "WelsCreateDecoder")
	purego.RegisterLibFunc(&d.destroy, lib, "WelsDestroyDecoder")
	if status := create(&d.handle); status != 0 || d.handle == nil {
		d.Close()
		return nil, fmt.Errorf("WelsCreateDecoder: %d", status)
	}
	v := *d.handle
	var init func(**decoderVTable, *decodeParams) int64
	purego.RegisterFunc(&init, v.initialize)
	purego.RegisterFunc(&d.uninit, v.uninitialize)
	purego.RegisterFunc(&d.decode, v.decodeNoDelay)
	params := decodeParams{targetLayer: 255, concealment: 1, propertySize: 8, streamType: 0}
	if status := init(d.handle, &params); status != 0 {
		d.Close()
		return nil, fmt.Errorf("OpenH264 decoder initialize: %d", status)
	}
	return d, nil
}

// Decode copies a decoded picture to GStreamer's default I420 layout. The
// decoder owns the source planes until the next call.
func (d *Decoder) Decode(au []byte, pts uint64) (data []byte, w, h int, stamp uint64, err error) {
	var p decodedPicture
	p.inputTimestamp = pts
	var planes [3]*byte
	status := d.decode(d.handle, au, int32(len(au)), &planes, &p)
	if p.ready == 0 {
		if status != 0 {
			err = fmt.Errorf("OpenH264 DecodeFrameNoDelay: %#x", status)
		}
		return
	}
	w, h = int(p.width), int(p.height)
	if w < 2 || h < 2 || w > 16384 || h > 16384 || p.format != 23 {
		return nil, 0, 0, 0, errors.New("invalid OpenH264 I420 dimensions or format")
	}
	// GstVideoInfo defaults to 4-byte strides and an even luma height.
	lumaStride := (w + 3) &^ 3
	chromaW, chromaH := (w+1)/2, (h+1)/2
	chromaStride := (chromaW + 3) &^ 3
	lumaSize, chromaSize := lumaStride*(2*chromaH), chromaStride*chromaH
	data = make([]byte, lumaSize+2*chromaSize)
	for i, plane := range planes {
		dst, rowWidth, rowCount, dstStride, srcStride := data, w, h, lumaStride, int(p.stride[0])
		if i != 0 {
			dst = data[lumaSize+(i-1)*chromaSize:]
			rowWidth, rowCount, dstStride, srcStride = chromaW, chromaH, chromaStride, int(p.stride[1])
		}
		if plane == nil || srcStride < rowWidth || srcStride > 65536 {
			return nil, 0, 0, 0, errors.New("invalid OpenH264 plane")
		}
		src := unsafe.Slice(plane, (rowCount-1)*srcStride+rowWidth)
		for row := range rowCount {
			copy(dst[row*dstStride:row*dstStride+rowWidth], src[row*srcStride:row*srcStride+rowWidth])
		}
	}
	return data, w, h, p.outputTimestamp, nil
}

func (d *Decoder) Close() {
	if d.handle != nil {
		if d.uninit != nil {
			d.uninit(d.handle)
		}
		d.destroy(d.handle)
		d.handle = nil
	}
	if d.lib != 0 {
		purego.Dlclose(d.lib)
		d.lib = 0
	}
}
