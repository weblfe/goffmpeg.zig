package ffmpeg

import (
	"bytes"
	"fmt"
	"os"
	"time"
	"unsafe"
)

// ImageOptions 控制图片压缩参数。
// ImageOptions controls image compression.
type ImageOptions struct {
	// Quality 是 MJPEG 量化参数：1（最好）~ 31（最小），仅 JPEG 输出使用。
	// Quality is the MJPEG quantizer: 1 (best) .. 31 (smallest), JPEG only.
	Quality int

	// PNGCompressionLevel 是 PNG 的 zlib 压缩级别 0..9；小于 0 时使用默认 9。
	// PNGCompressionLevel is the PNG zlib level 0..9; negative means default 9.
	PNGCompressionLevel int
}

// ImageResult 描述一次图片压缩的结果。
// ImageResult describes one image compression run.
type ImageResult struct {
	Input            string
	Output           string
	InputSize        int64
	OutputSize       int64
	Width            int32
	Height           int32
	Quality          int
	CompressionLevel int
	Decoder          string
	Encoder          string
	Elapsed          time.Duration
}

// CompressImage 解码 JPEG/PNG，并按相同格式重新编码：
// JPEG 使用 mjpeg（有损），PNG 使用 png（无损 + zlib 压缩）。
//
// CompressImage decodes a JPEG/PNG and re-encodes it in the same format:
// mjpeg for JPEG and png for PNG.
func (a *API) CompressImage(input, output string, opt ImageOptions) (*ImageResult, error) {
	if opt.Quality <= 0 {
		opt.Quality = 8
	}
	if opt.Quality < 1 || opt.Quality > 31 {
		return nil, fmt.Errorf("quality must be in 1..31, got %d", opt.Quality)
	}
	if opt.PNGCompressionLevel < 0 {
		opt.PNGCompressionLevel = 9
	}
	if opt.PNGCompressionLevel > 9 {
		return nil, fmt.Errorf("png compression level must be in 0..9, got %d", opt.PNGCompressionLevel)
	}
	start := time.Now()

	data, err := os.ReadFile(input)
	if err != nil {
		return nil, err
	}
	decoderName, err := imageDecoderName(data)
	if err != nil {
		return nil, err
	}

	// ---- 解码 / decode ---------------------------------------------------
	dec := a.FindDecoderByName(decoderName)
	if dec == nil {
		return nil, fmt.Errorf("decoder %q is not available in ffmpeg.dll", decoderName)
	}
	decCtx := a.AllocContext3(dec)
	if decCtx == nil {
		return nil, fmt.Errorf("avcodec_alloc_context3(%s) failed", decoderName)
	}
	defer a.FreeContext(&decCtx)
	if ret := a.Open2(decCtx, dec, 0); ret < 0 {
		return nil, fmt.Errorf("avcodec_open2(%s): %w", decoderName, a.FFError(ret))
	}

	pkt := a.PacketAlloc()
	if pkt == nil {
		return nil, fmt.Errorf("av_packet_alloc failed")
	}
	defer a.PacketFree(&pkt)
	if ret := a.NewPacket(pkt, int32(len(data))); ret < 0 {
		return nil, fmt.Errorf("av_new_packet: %w", a.FFError(ret))
	}
	dst := packetData(pkt)
	if dst == nil {
		return nil, fmt.Errorf("av_new_packet returned nil data")
	}
	copy(unsafe.Slice((*byte)(dst), len(data)), data)

	if ret := a.SendPacket(decCtx, pkt); ret < 0 {
		return nil, fmt.Errorf("avcodec_send_packet(image): %w", a.FFError(ret))
	}
	// 单张图片，发送 NULL 冲刷解码器 / flush the decoder for a single image.
	_ = a.SendPacket(decCtx, nil)

	frame := a.FrameAlloc()
	if frame == nil {
		return nil, fmt.Errorf("av_frame_alloc(decoded) failed")
	}
	defer a.FrameFree(&frame)

	var got bool
	for {
		r := a.ReceiveFrame(decCtx, frame)
		if r == AVErrorEAGAIN || r == AVErrorEOF {
			break
		}
		if r < 0 {
			return nil, fmt.Errorf("avcodec_receive_frame: %w", a.FFError(r))
		}
		got = true
		break
	}
	if !got {
		return nil, fmt.Errorf("no image frame decoded from %s", input)
	}

	w, h, srcFmt := frameWidth(frame), frameHeight(frame), frameFormat(frame)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid decoded image size %dx%d", w, h)
	}

	// ---- 编码 / encode ---------------------------------------------------
	// 输出格式跟随输入：JPEG -> mjpeg，PNG -> png（无损）。
	// Output follows input: JPEG -> mjpeg, PNG -> png (lossless).
	encoderName := "mjpeg"
	dstFmt := int32(AVPixFmtYUVJ420P)
	if decoderName == "png" {
		encoderName = "png"
		dstFmt = pngPixelFormat(srcFmt)
	}

	enc := a.FindEncoderByName(encoderName)
	if enc == nil {
		return nil, fmt.Errorf("encoder %q is not available in ffmpeg.dll", encoderName)
	}
	encCtx := a.AllocContext3(enc)
	if encCtx == nil {
		return nil, fmt.Errorf("avcodec_alloc_context3(%s) failed", encoderName)
	}
	defer a.FreeContext(&encCtx)

	setCodecWidth(encCtx, w)
	setCodecHeight(encCtx, h)
	setCodecPixFmt(encCtx, dstFmt)
	setCodecTimeBase(encCtx, AVRational{Num: 1, Den: 25})
	setCodecFramerate(encCtx, AVRational{Num: 25, Den: 1})

	if encoderName == "mjpeg" {
		setCodecQMin(encCtx, int32(opt.Quality))
		setCodecQMax(encCtx, int32(opt.Quality))
		setCodecGlobalQuality(encCtx, int32(opt.Quality*FFQP2Lambda))
		setCodecFlags(encCtx, codecFlags(encCtx)|AVCodecFlagQScale)
	} else {
		// PNG 的 compression_level 是 AVCodecContext 上的选项。
		// PNG's compression_level is an AVCodecContext option.
		_ = a.OptSetInt(encCtx, "compression_level", int64(opt.PNGCompressionLevel), 0)
	}

	if ret := a.Open2(encCtx, enc, 0); ret < 0 {
		return nil, fmt.Errorf("avcodec_open2(%s): %w", encoderName, a.FFError(ret))
	}

	ef := a.FrameAlloc()
	if ef == nil {
		return nil, fmt.Errorf("av_frame_alloc(encoder) failed")
	}
	defer a.FrameFree(&ef)
	setFrameWidth(ef, w)
	setFrameHeight(ef, h)
	setFrameFormat(ef, dstFmt)
	if ret := a.FrameGetBuffer(ef, 32); ret < 0 {
		return nil, fmt.Errorf("av_frame_get_buffer: %w", a.FFError(ret))
	}

	sws := a.SwsGetContext(w, h, srcFmt, w, h, dstFmt, SwsBilinear, 0, 0, 0)
	if sws == nil {
		return nil, fmt.Errorf("sws_getContext failed")
	}
	defer a.SwsFreeContext(sws)

	if ret := a.SwsScale(
		sws,
		frameDataArray(frame), frameLinesizeArray(frame),
		0, h,
		frameDataArray(ef), frameLinesizeArray(ef),
	); ret <= 0 {
		return nil, fmt.Errorf("sws_scale returned %d", ret)
	}
	setFramePts(ef, 0)

	outPkt := a.PacketAlloc()
	if outPkt == nil {
		return nil, fmt.Errorf("av_packet_alloc(output) failed")
	}
	defer a.PacketFree(&outPkt)

	var out bytes.Buffer
	drain := func() error {
		for {
			r := a.ReceivePacket(encCtx, outPkt)
			if r == AVErrorEAGAIN || r == AVErrorEOF {
				return nil
			}
			if r < 0 {
				return a.FFError(r)
			}
			n := int(packetSize(outPkt))
			if n > 0 {
				p := packetData(outPkt)
				if p == nil {
					a.PacketUnref(outPkt)
					return fmt.Errorf("encoder packet has nil data")
				}
				out.Write(unsafe.Slice((*byte)(p), n))
			}
			a.PacketUnref(outPkt)
		}
	}

	for {
		ret := a.SendFrame(encCtx, ef)
		if ret == AVErrorEAGAIN {
			if err := drain(); err != nil {
				return nil, err
			}
			continue
		}
		if ret < 0 {
			return nil, fmt.Errorf("avcodec_send_frame: %w", a.FFError(ret))
		}
		break
	}
	_ = a.SendFrame(encCtx, nil) // 冲刷编码器 / flush the encoder
	if err := drain(); err != nil {
		return nil, err
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("%s encoder produced no packet", encoderName)
	}
	if err := os.WriteFile(output, out.Bytes(), 0o644); err != nil {
		return nil, err
	}

	return &ImageResult{
		Input:            input,
		Output:           output,
		InputSize:        int64(len(data)),
		OutputSize:       int64(out.Len()),
		Width:            w,
		Height:           h,
		Quality:          opt.Quality,
		CompressionLevel: opt.PNGCompressionLevel,
		Decoder:          decoderName,
		Encoder:          encoderName,
		Elapsed:          time.Since(start),
	}, nil
}

// pngPixelFormat 选择 PNG 编码器支持的像素格式：带透明通道的输入保留 alpha。
// pngPixelFormat picks a PNG-compatible pixel format, keeping alpha when present.
func pngPixelFormat(src int32) int32 {
	switch src {
	case AVPixFmtRGBA, AVPixFmtARGB, AVPixFmtABGR, AVPixFmtBGRA, AVPixFmtPAL8:
		return AVPixFmtRGBA
	default:
		return AVPixFmtRGB24
	}
}

// imageDecoderName 通过文件头魔数判断解码器。
// imageDecoderName detects the decoder from the file magic bytes.
func imageDecoderName(data []byte) (string, error) {
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "mjpeg", nil
	}
	pngMagic := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	if len(data) >= len(pngMagic) && bytes.Equal(data[:len(pngMagic)], pngMagic) {
		return "png", nil
	}
	return "", fmt.Errorf("unsupported image format in %d bytes (expected JPEG or PNG)", len(data))
}
