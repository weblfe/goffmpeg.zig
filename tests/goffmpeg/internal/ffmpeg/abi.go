// Package ffmpeg contains a small purego binding for the FFmpeg DLL built by
// this repository.
//
// 本包只覆盖“读取/压缩 MP4 与图片”所需的最小 API 子集。
// The package intentionally covers only the minimal API subset needed by the
// test tool: demux/decode, encode, mux and scale.
package ffmpeg

import "unsafe"

// AVRational 对应 FFmpeg 的 AVRational（两个 int32，共 8 字节）。
// AVRational mirrors FFmpeg's struct AVRational (two int32, 8 bytes).
type AVRational struct {
	Num int32
	Den int32
}

// 结构体偏移来自 layout/probe.c，对应本仓库构建的 FFmpeg 9.0.1。
// These offsets come from layout/probe.c and match this repository's FFmpeg
// 9.0.1 build. Re-run the probe after upgrading FFmpeg.
const (
	offFrameData     = 0
	offFrameLinesize = 64
	offFrameWidth    = 104
	offFrameHeight   = 108
	offFrameFormat   = 116
	offFramePts      = 136
	offFrameTimeBase = 152

	offPacketPts         = 8
	offPacketDts         = 16
	offPacketData        = 24
	offPacketSize        = 32
	offPacketStreamIndex = 36
	offPacketFlags       = 40
	offPacketDuration    = 64
	offPacketTimeBase    = 96

	offCodecBitRate       = 56
	offCodecFlags         = 64
	offCodecTimeBase      = 84
	offCodecFramerate     = 100
	offCodecWidth         = 112
	offCodecHeight        = 116
	offCodecPixFmt        = 136
	offCodecMaxBFrames    = 200
	offCodecGopSize       = 332
	offCodecGlobalQuality = 420
	offCodecQMin          = 436
	offCodecQMax          = 440
	offCodecThreadCount   = 656

	offFormatPB        = 32
	offFormatNBStreams = 44
	offFormatStreams   = 48
	offFormatDuration  = 104

	offStreamCodecPar     = 16
	offStreamTimeBase     = 32
	offStreamAvgFrameRate = 88
)

// 常用 FFmpeg 常量（由 layout/probe.c 打印确认）。
// Common FFmpeg constants confirmed by layout/probe.c.
const (
	AVMediaTypeVideo = 0
	AVMediaTypeAudio = 1
	AVPixFmtYUV420P  = 0
	AVPixFmtRGB24    = 2
	AVPixFmtPAL8     = 11
	AVPixFmtYUVJ420P = 12
	AVPixFmtARGB     = 27
	AVPixFmtRGBA     = 28
	AVPixFmtABGR     = 29
	AVPixFmtBGRA     = 30

	AVIOFlagWrite           = 2
	AVCodecFlagQScale       = 1 << 1
	AVCodecFlagGlobalHeader = 1 << 22

	AVErrorEAGAIN = -11
	AVErrorEOF    = -541478725

	SwsBilinear = 2
	FFQP2Lambda = 118
)

func i32At(p unsafe.Pointer, off uintptr) *int32 {
	return (*int32)(unsafe.Add(p, off))
}

func i64At(p unsafe.Pointer, off uintptr) *int64 {
	return (*int64)(unsafe.Add(p, off))
}

func ptrAt(p unsafe.Pointer, off uintptr) *unsafe.Pointer {
	return (*unsafe.Pointer)(unsafe.Add(p, off))
}

func rationalAt(p unsafe.Pointer, off uintptr) AVRational {
	return AVRational{
		Num: *i32At(p, off),
		Den: *i32At(p, off+4),
	}
}

func setRationalAt(p unsafe.Pointer, off uintptr, v AVRational) {
	*i32At(p, off) = v.Num
	*i32At(p, off+4) = v.Den
}

// AVFrame accessors ---------------------------------------------------------

func frameWidth(f unsafe.Pointer) int32  { return *i32At(f, offFrameWidth) }
func frameHeight(f unsafe.Pointer) int32 { return *i32At(f, offFrameHeight) }
func frameFormat(f unsafe.Pointer) int32 { return *i32At(f, offFrameFormat) }
func framePts(f unsafe.Pointer) int64    { return *i64At(f, offFramePts) }

func setFrameWidth(f unsafe.Pointer, v int32)  { *i32At(f, offFrameWidth) = v }
func setFrameHeight(f unsafe.Pointer, v int32) { *i32At(f, offFrameHeight) = v }
func setFrameFormat(f unsafe.Pointer, v int32) { *i32At(f, offFrameFormat) = v }
func setFramePts(f unsafe.Pointer, v int64)    { *i64At(f, offFramePts) = v }

// frameDataArray / frameLinesizeArray 返回 data/linesize 数组首地址，供 sws_scale 使用。
// frameDataArray / frameLinesizeArray return the address of the data/linesize
// arrays, which is exactly what sws_scale expects.
func frameDataArray(f unsafe.Pointer) unsafe.Pointer {
	return unsafe.Add(f, offFrameData)
}

func frameLinesizeArray(f unsafe.Pointer) unsafe.Pointer {
	return unsafe.Add(f, offFrameLinesize)
}

// AVPacket accessors --------------------------------------------------------

func packetData(p unsafe.Pointer) unsafe.Pointer {
	return *ptrAt(p, offPacketData)
}
func packetSize(p unsafe.Pointer) int32 { return *i32At(p, offPacketSize) }
func packetPts(p unsafe.Pointer) int64  { return *i64At(p, offPacketPts) }
func packetDts(p unsafe.Pointer) int64  { return *i64At(p, offPacketDts) }
func packetDuration(p unsafe.Pointer) int64 {
	return *i64At(p, offPacketDuration)
}
func packetStreamIndex(p unsafe.Pointer) int32 { return *i32At(p, offPacketStreamIndex) }

func setPacketStreamIndex(p unsafe.Pointer, v int32) { *i32At(p, offPacketStreamIndex) = v }
func setPacketPts(p unsafe.Pointer, v int64)         { *i64At(p, offPacketPts) = v }
func setPacketDts(p unsafe.Pointer, v int64)         { *i64At(p, offPacketDts) = v }
func setPacketDuration(p unsafe.Pointer, v int64)    { *i64At(p, offPacketDuration) = v }

// AVCodecContext accessors -------------------------------------------------

func codecID(c unsafe.Pointer) int32                { return *i32At(c, 24) }
func codecPrivData(c unsafe.Pointer) unsafe.Pointer { return *ptrAt(c, 32) }
func codecWidth(c unsafe.Pointer) int32             { return *i32At(c, offCodecWidth) }
func codecHeight(c unsafe.Pointer) int32            { return *i32At(c, offCodecHeight) }
func codecPixFmt(c unsafe.Pointer) int32            { return *i32At(c, offCodecPixFmt) }
func codecBitRate(c unsafe.Pointer) int64           { return *i64At(c, offCodecBitRate) }
func codecFlags(c unsafe.Pointer) int32             { return *i32At(c, offCodecFlags) }
func codecTimeBase(c unsafe.Pointer) AVRational     { return rationalAt(c, offCodecTimeBase) }
func codecFramerate(c unsafe.Pointer) AVRational    { return rationalAt(c, offCodecFramerate) }

func setCodecWidth(c unsafe.Pointer, v int32)         { *i32At(c, offCodecWidth) = v }
func setCodecHeight(c unsafe.Pointer, v int32)        { *i32At(c, offCodecHeight) = v }
func setCodecPixFmt(c unsafe.Pointer, v int32)        { *i32At(c, offCodecPixFmt) = v }
func setCodecBitRate(c unsafe.Pointer, v int64)       { *i64At(c, offCodecBitRate) = v }
func setCodecFlags(c unsafe.Pointer, v int32)         { *i32At(c, offCodecFlags) = v }
func setCodecTimeBase(c unsafe.Pointer, v AVRational) { setRationalAt(c, offCodecTimeBase, v) }
func setCodecFramerate(c unsafe.Pointer, v AVRational) {
	setRationalAt(c, offCodecFramerate, v)
}
func setCodecGopSize(c unsafe.Pointer, v int32)       { *i32At(c, offCodecGopSize) = v }
func setCodecMaxBFrames(c unsafe.Pointer, v int32)    { *i32At(c, offCodecMaxBFrames) = v }
func setCodecQMin(c unsafe.Pointer, v int32)          { *i32At(c, offCodecQMin) = v }
func setCodecQMax(c unsafe.Pointer, v int32)          { *i32At(c, offCodecQMax) = v }
func setCodecGlobalQuality(c unsafe.Pointer, v int32) { *i32At(c, offCodecGlobalQuality) = v }
func setCodecThreadCount(c unsafe.Pointer, v int32)   { *i32At(c, offCodecThreadCount) = v }

// AVFormatContext / AVStream accessors ------------------------------------

func formatPB(f unsafe.Pointer) unsafe.Pointer { return *ptrAt(f, offFormatPB) }
func setFormatPB(f, pb unsafe.Pointer)         { *ptrAt(f, offFormatPB) = pb }
func formatDuration(f unsafe.Pointer) int64    { return *i64At(f, offFormatDuration) }

func formatStream(f unsafe.Pointer, index int) unsafe.Pointer {
	streams := *ptrAt(f, offFormatStreams)
	if streams == nil {
		return nil
	}
	return *(*unsafe.Pointer)(unsafe.Add(streams, uintptr(index)*unsafe.Sizeof(uintptr(0))))
}

func streamCodecPar(s unsafe.Pointer) unsafe.Pointer { return *ptrAt(s, offStreamCodecPar) }
func streamIndex(s unsafe.Pointer) int32             { return *i32At(s, 8) }
func streamTimeBase(s unsafe.Pointer) AVRational     { return rationalAt(s, offStreamTimeBase) }
func setStreamTimeBase(s unsafe.Pointer, v AVRational) {
	setRationalAt(s, offStreamTimeBase, v)
}
func streamAvgFrameRate(s unsafe.Pointer) AVRational {
	return rationalAt(s, offStreamAvgFrameRate)
}
