//go:build linux && !android && linuxspike

package main

import (
	"fmt"
	"runtime"
	"slices"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/tangoui/godesk/cmd/linuxspike/internal/probe"
)

// LP64 layouts from OpenH264 v2.6.0 codec_api.h and codec_app_def.h.
type encoderVTable struct {
	initialize, initializeExt, getDefaultParams, uninitialize, encodeFrame uintptr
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
	layers          [128]layerInfo // MAX_LAYER_NUM_OF_FRAME
	frameType, size int32
	timestamp       int64
}

func encodeCisco(path string, w, h int) []byte {
	probe.Require(unsafe.Sizeof(uintptr(0)) == 8, "OpenH264 bindings require an LP64 architecture")
	lib := probe.Open(path)
	defer purego.Dlclose(lib)
	var version func(*[4]uint32)
	purego.RegisterLibFunc(&version, lib, "WelsGetCodecVersionEx")
	// The object is a pointer to its vtable, and WelsCreateSVCEncoder
	// receives the address of the object pointer.
	var newEncoder func(***encoderVTable) int32
	var destroyEncoder func(**encoderVTable)
	purego.RegisterLibFunc(&newEncoder, lib, "WelsCreateSVCEncoder")
	purego.RegisterLibFunc(&destroyEncoder, lib, "WelsDestroySVCEncoder")

	var release [4]uint32
	version(&release)
	probe.Require(release[0] == 2 && release[1] == 6 && release[2] == 0, "OpenH264 ABI expected v2.6.0, got %v", release)

	var enc **encoderVTable
	probe.Require(newEncoder(&enc) == 0 && enc != nil, "WelsCreateSVCEncoder failed")
	defer destroyEncoder(enc)
	var initialize func(**encoderVTable, *encParams) int32
	var uninitialize func(**encoderVTable) int32
	var encode func(**encoderVTable, *sourcePicture, *frameInfo) int32
	purego.RegisterFunc(&initialize, (*enc).initialize)
	purego.RegisterFunc(&uninitialize, (*enc).uninitialize)
	purego.RegisterFunc(&encode, (*enc).encodeFrame)

	const cameraRealtime, rcBitrate, i420 = 0, 1, 23
	params := encParams{usage: cameraRealtime, width: int32(w), height: int32(h), bitrate: 500_000, rcMode: rcBitrate, fps: 30}
	status := initialize(enc, &params)
	probe.Require(status == 0, "OpenH264 Initialize returned %d", status)
	defer uninitialize(enc)

	y := make([]byte, w*h)
	u, v := make([]byte, w*h/4), make([]byte, w*h/4)
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			y[row*w+col] = 32 + byte(160*col/w)
		}
	}
	for i := range u {
		u[i], v[i] = 128, 128
	}
	picture := sourcePicture{
		colorFormat: i420,
		stride:      [4]int32{int32(w), int32(w / 2), int32(w / 2)},
		data:        [4]*byte{&y[0], &u[0], &v[0]},
		width:       int32(w),
		height:      int32(h),
	}
	var frame frameInfo
	start := time.Now()
	status = encode(enc, &picture, &frame)
	elapsed := time.Since(start)
	runtime.KeepAlive(picture)
	probe.Require(status == 0, "OpenH264 EncodeFrame returned %d", status)
	probe.Require(frame.layerCount > 0 && frame.layerCount <= int32(len(frame.layers)) && frame.size > 0,
		"invalid frame: layers=%d bytes=%d", frame.layerCount, frame.size)

	au := make([]byte, 0, frame.size)
	for _, layer := range frame.layers[:frame.layerCount] {
		var size int
		for _, nalSize := range unsafe.Slice(layer.nalSizes, layer.nalCount) {
			size += int(nalSize)
		}
		au = append(au, unsafe.Slice(layer.bitstream, size)...)
	}
	probe.Require(len(au) == int(frame.size), "frame length mismatch: %d vs %d", len(au), frame.size)
	types := nalTypes(au)
	probe.Require(slices.Contains(types, 7) && slices.Contains(types, 8) && slices.Contains(types, 5),
		"OpenH264 access unit lacks SPS/PPS/IDR: %v", types)
	fmt.Printf("Cisco OpenH264 %d.%d.%d %dx%d I420 -> Annex-B bytes=%d layers=%d NALs=%v encode=%s\n",
		release[0], release[1], release[2], w, h, len(au), frame.layerCount, types, elapsed)
	return au
}
