//go:build linux && !android

package openh264

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Structures follow Cisco OpenH264 2.6.0 codec_api.h and codec_app_def.h.
type encoderVTable struct {
	initialize, initializeExt, getDefaultParams, uninitialize, encodeFrame uintptr
	encodeParameterSets, forceIntraFrame, setOption, getOption             uintptr
}

type encParams struct {
	usage, width, height, bitrate, rcMode int32
	fps                                   float32
}

type sourcePicture struct {
	colorFormat         int32
	stride              [4]int32
	data                [4]*byte
	width, height       int32
	timestamp           int64
	psnrY, psnrU, psnrV bool
}

type layerInfo struct {
	temporalID, spatialID, qualityID uint8
	frameType                        int32
	layerType                        uint8
	subSequenceID, nalCount          int32
	nalSizes                         *int32
	bitstream                        *byte
	psnr                             [3]float32
}

type frameInfo struct {
	layerCount      int32
	layers          [128]layerInfo
	frameType, size int32
	timestamp       int64
}

type Encoder struct {
	lib       uintptr
	handle    **encoderVTable
	destroy   func(**encoderVTable)
	uninit    func(**encoderVTable) int32
	encode    func(**encoderVTable, *sourcePicture, *frameInfo) int32
	force     func(**encoderVTable, bool, int32) int32
	setOption func(**encoderVTable, int32, unsafe.Pointer) int32
	w, h      int
	pixels    []byte
	frame     frameInfo
}

func openLibrary(path string) (uintptr, error) {
	lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return 0, fmt.Errorf("加载思科 OpenH264 失败: %w", err)
	}
	var version func(*[4]uint32)
	purego.RegisterLibFunc(&version, lib, "WelsGetCodecVersionEx")
	var release [4]uint32
	version(&release)
	if release[0] != 2 || release[1] != 6 || release[2] != 0 {
		purego.Dlclose(lib)
		return 0, fmt.Errorf("思科 OpenH264 版本错误: %v", release)
	}
	return lib, nil
}

func NewEncoder(path string, w, h, fps, bps int) (*Encoder, error) {
	lib, err := openLibrary(path)
	if err != nil {
		return nil, err
	}
	e := &Encoder{lib: lib, w: w, h: h, pixels: make([]byte, w*h*3/2)}
	var create func(***encoderVTable) int32
	purego.RegisterLibFunc(&create, lib, "WelsCreateSVCEncoder")
	purego.RegisterLibFunc(&e.destroy, lib, "WelsDestroySVCEncoder")
	if status := create(&e.handle); status != 0 || e.handle == nil {
		e.Close()
		return nil, fmt.Errorf("WelsCreateSVCEncoder: %d", status)
	}
	v := *e.handle
	var init func(**encoderVTable, *encParams) int32
	purego.RegisterFunc(&init, v.initialize)
	purego.RegisterFunc(&e.uninit, v.uninitialize)
	purego.RegisterFunc(&e.encode, v.encodeFrame)
	purego.RegisterFunc(&e.force, v.forceIntraFrame)
	purego.RegisterFunc(&e.setOption, v.setOption)
	p := encParams{usage: 0, width: int32(w), height: int32(h), bitrate: int32(bps), rcMode: 1, fps: float32(min(fps, 30))}
	if status := init(e.handle, &p); status != 0 {
		e.Close()
		return nil, fmt.Errorf("OpenH264 encoder initialize: %d", status)
	}
	e.SetFPS(fps)
	return e, nil
}

func (e *Encoder) SetFPS(fps int) {
	const optionIDRInterval, optionFrameRate = 1, 4
	rate := float32(min(fps, 30))
	period := int32(2 * fps)
	e.setOption(e.handle, optionFrameRate, unsafe.Pointer(&rate))
	e.setOption(e.handle, optionIDRInterval, unsafe.Pointer(&period))
}

func (e *Encoder) SetBitrate(bps int) {
	const optionBitrate, allLayers = 5, 4
	p := [2]int32{allLayers, int32(bps)}
	e.setOption(e.handle, optionBitrate, unsafe.Pointer(&p))
}

func (e *Encoder) Encode(bgra []byte, timestamp int64, forceKey bool) ([]byte, error) {
	w, h := e.w, e.h
	ySize := w * h
	if len(bgra) != ySize*4 {
		return nil, errors.New("invalid BGRA frame length")
	}
	if forceKey {
		e.force(e.handle, true, -1)
	}
	bgraToI420(e.pixels, bgra, w, h)
	p := sourcePicture{colorFormat: 23, stride: [4]int32{int32(w), int32(w / 2), int32(w / 2)},
		data:  [4]*byte{&e.pixels[0], &e.pixels[ySize], &e.pixels[ySize+ySize/4]},
		width: int32(w), height: int32(h), timestamp: timestamp}
	e.frame.layerCount, e.frame.size = 0, 0
	status := e.encode(e.handle, &p, &e.frame)
	runtime.KeepAlive(p)
	if status != 0 {
		return nil, fmt.Errorf("OpenH264 EncodeFrame: %d", status)
	}
	if e.frame.size == 0 {
		return nil, nil
	}
	if e.frame.layerCount < 1 || e.frame.layerCount > int32(len(e.frame.layers)) || e.frame.size < 0 {
		return nil, errors.New("invalid OpenH264 frame info")
	}
	au := make([]byte, 0, e.frame.size)
	for _, layer := range e.frame.layers[:e.frame.layerCount] {
		if layer.nalCount < 0 || layer.nalCount > e.frame.size || (layer.nalCount != 0 && layer.nalSizes == nil) {
			return nil, errors.New("invalid OpenH264 NAL count")
		}
		remaining := int(e.frame.size) - len(au)
		size := 0
		for _, n := range unsafe.Slice(layer.nalSizes, layer.nalCount) {
			if n < 0 || int(n) > remaining-size {
				return nil, errors.New("invalid OpenH264 NAL size")
			}
			size += int(n)
		}
		if size != 0 && layer.bitstream == nil {
			return nil, errors.New("missing OpenH264 bitstream")
		}
		au = append(au, unsafe.Slice(layer.bitstream, size)...)
	}
	return au, nil
}

func (e *Encoder) Close() {
	if e.handle != nil {
		if e.uninit != nil {
			e.uninit(e.handle)
		}
		e.destroy(e.handle)
		e.handle = nil
	}
	if e.lib != 0 {
		purego.Dlclose(e.lib)
		e.lib = 0
	}
}

func bgraToI420(dst, src []byte, w, h int) {
	luma := w * h
	u, v := dst[luma:luma+luma/4], dst[luma+luma/4:]
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			var red, green, blue int
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					i := (y+dy)*w + x + dx
					p := src[4*i:]
					b, g, r := int(p[0]), int(p[1]), int(p[2])
					dst[i] = byte((66*r+129*g+25*b+128)>>8 + 16)
					red, green, blue = red+r, green+g, blue+b
				}
			}
			i := (y/2)*(w/2) + x/2
			u[i] = byte((-38*red-74*green+112*blue+512)>>10 + 128)
			v[i] = byte((112*red-94*green-18*blue+512)>>10 + 128)
		}
	}
}
