package ffmpeg

import (
	"fmt"
	"os"
	"time"
	"unsafe"
)

// VideoOptions 控制 MP4 压缩参数。
// VideoOptions controls MP4 compression.
type VideoOptions struct {
	// Bitrate 目标码率（bit/s）；0 表示按分辨率自动选择。
	// Bitrate is the target bitrate; 0 picks a resolution-based default.
	Bitrate int64

	// MaxWidth 最大输出宽度；0 表示默认 1280。高度按比例缩放并取偶数。
	// MaxWidth is the maximum output width; 0 means 1280.
	MaxWidth int

	// Encoder 编码器名称，默认 libopenh264。
	// Encoder is the encoder name, default libopenh264.
	Encoder string
}

// Result 描述一次压缩的结果。
// Result describes one compression run.
type Result struct {
	Input      string
	Output     string
	InputSize  int64
	OutputSize int64
	Width      int32
	Height     int32
	FPS        AVRational
	Frames     int64
	Bitrate    int64
	Audio      bool
	Encoder    string
	Elapsed    time.Duration
}

// CompressVideo 使用 FFmpeg C API 解码输入视频，缩放到目标尺寸后重新编码为 H.264 MP4。
//
// 当前实现会丢弃音轨，只输出视频轨；这足以验证 ffmpeg.dll 的解码、swscale
// 与 libopenh264 编码链路。
//
// CompressVideo decodes the first video stream, scales it and re-encodes it as
// H.264 MP4 with libopenh264. Audio is intentionally dropped in this test.
func (a *API) CompressVideo(input, output string, opt VideoOptions) (*Result, error) {
	if opt.Encoder == "" {
		opt.Encoder = "libopenh264"
	}
	if opt.MaxWidth <= 0 {
		opt.MaxWidth = 1280
	}
	start := time.Now()

	// ---- 输入 / input ----------------------------------------------------
	var inFmt unsafe.Pointer
	if ret := a.FormatOpenInput(&inFmt, input, nil, 0); ret < 0 {
		return nil, fmt.Errorf("avformat_open_input(%q): %w", input, a.FFError(ret))
	}
	defer a.FormatCloseInput(&inFmt)

	if ret := a.FormatFindStreamInfo(inFmt, 0); ret < 0 {
		return nil, fmt.Errorf("avformat_find_stream_info: %w", a.FFError(ret))
	}

	var decoder unsafe.Pointer
	streamIdx := a.FindBestStream(inFmt, AVMediaTypeVideo, -1, -1, &decoder, 0)
	if streamIdx < 0 {
		return nil, fmt.Errorf("no video stream in %q: %w", input, a.FFError(streamIdx))
	}
	inStream := formatStream(inFmt, int(streamIdx))
	if inStream == nil {
		return nil, fmt.Errorf("video stream %d not found", streamIdx)
	}

	// 音轨只做 remux（不重新编码），保留原始 AAC/其它编码。
	// Audio is remuxed as-is (no re-encoding).
	var audioDec unsafe.Pointer
	audioIdx := a.FindBestStream(inFmt, AVMediaTypeAudio, -1, -1, &audioDec, 0)
	if decoder == nil {
		decoder = a.FindDecoderByName("h264")
	}
	if decoder == nil {
		return nil, fmt.Errorf("no decoder available for video stream")
	}

	decCtx := a.AllocContext3(decoder)
	if decCtx == nil {
		return nil, fmt.Errorf("avcodec_alloc_context3(decoder) failed")
	}
	defer a.FreeContext(&decCtx)

	if ret := a.ParametersToContext(decCtx, streamCodecPar(inStream)); ret < 0 {
		return nil, fmt.Errorf("avcodec_parameters_to_context: %w", a.FFError(ret))
	}
	if ret := a.Open2(decCtx, decoder, 0); ret < 0 {
		return nil, fmt.Errorf("avcodec_open2(decoder): %w", a.FFError(ret))
	}
	fmt.Printf("decoder    : %s (codec_id=%d)\n", a.GetCodecName(codecID(decCtx)), codecID(decCtx))

	decW, decH := codecWidth(decCtx), codecHeight(decCtx)
	decFmt := codecPixFmt(decCtx)
	if decW <= 0 || decH <= 0 {
		return nil, fmt.Errorf("invalid input dimensions %dx%d", decW, decH)
	}

	fps := streamAvgFrameRate(inStream)
	if fps.Num <= 0 || fps.Den <= 0 {
		fps = codecFramerate(decCtx)
	}
	if fps.Num <= 0 || fps.Den <= 0 {
		fps = AVRational{Num: 25, Den: 1}
	}

	outW, outH := fitEven(decW, decH, int32(opt.MaxWidth))

	// ---- 编码器 / encoder ------------------------------------------------
	enc := a.FindEncoderByName(opt.Encoder)
	if enc == nil {
		return nil, fmt.Errorf("encoder %q is not available in ffmpeg.dll", opt.Encoder)
	}
	encCtx := a.AllocContext3(enc)
	if encCtx == nil {
		return nil, fmt.Errorf("avcodec_alloc_context3(encoder) failed")
	}
	defer a.FreeContext(&encCtx)

	encTB := AVRational{Num: fps.Den, Den: fps.Num}
	setCodecWidth(encCtx, outW)
	setCodecHeight(encCtx, outH)
	setCodecPixFmt(encCtx, AVPixFmtYUV420P)
	setCodecTimeBase(encCtx, encTB)
	setCodecFramerate(encCtx, fps)
	bitrate := chooseTargetBitrate(opt.Bitrate, input, inFmt, outW, outH)
	setCodecBitRate(encCtx, bitrate)

	gop := fps.Num / fps.Den
	if gop < 1 {
		gop = 1
	}
	setCodecGopSize(encCtx, gop)
	setCodecMaxBFrames(encCtx, 0)
	// MP4 需要 SPS/PPS 放在 extradata 中。
	// MP4 needs SPS/PPS in extradata.
	setCodecFlags(encCtx, codecFlags(encCtx)|AVCodecFlagGlobalHeader)

	// libopenh264 私有选项：允许跳帧后比特率控制才会真正生效。
	// libopenh264 private options: frame skipping is required for rate control.
	if priv := codecPrivData(encCtx); priv != nil {
		_ = a.OptSetInt(priv, "allow_skip_frames", 1, 0)
		_ = a.OptSetInt(priv, "rc_mode", 1, 0) // RC_BITRATE_MODE
	}

	if ret := a.Open2(encCtx, enc, 0); ret < 0 {
		return nil, fmt.Errorf("avcodec_open2(encoder): %w", a.FFError(ret))
	}

	// ---- 输出 / output ---------------------------------------------------
	var outFmt unsafe.Pointer
	if ret := a.FormatAllocOutputCtx2(&outFmt, nil, "mp4", output); ret < 0 {
		return nil, fmt.Errorf("avformat_alloc_output_context2: %w", a.FFError(ret))
	}
	defer func() {
		if outFmt != nil {
			a.FormatFreeContext(outFmt)
		}
	}()

	outStream := a.FormatNewStream(outFmt, nil)
	if outStream == nil {
		return nil, fmt.Errorf("avformat_new_stream failed")
	}
	setStreamTimeBase(outStream, codecTimeBase(encCtx))
	if ret := a.ParametersFromContext(streamCodecPar(outStream), encCtx); ret < 0 {
		return nil, fmt.Errorf("avcodec_parameters_from_context: %w", a.FFError(ret))
	}

	var inAudio, outAudio unsafe.Pointer
	if audioIdx >= 0 {
		inAudio = formatStream(inFmt, int(audioIdx))
		if inAudio != nil {
			outAudio = a.FormatNewStream(outFmt, nil)
			if outAudio == nil {
				return nil, fmt.Errorf("avformat_new_stream(audio) failed")
			}
			setStreamTimeBase(outAudio, streamTimeBase(inAudio))
			if ret := a.ParametersCopy(streamCodecPar(outAudio), streamCodecPar(inAudio)); ret < 0 {
				return nil, fmt.Errorf("avcodec_parameters_copy(audio): %w", a.FFError(ret))
			}
		}
	}

	var pb unsafe.Pointer
	if ret := a.IOOpen(&pb, output, AVIOFlagWrite); ret < 0 {
		return nil, fmt.Errorf("avio_open(%q): %w", output, a.FFError(ret))
	}
	defer func() {
		if pb != nil {
			a.IOClose(pb)
			pb = nil
		}
		if outFmt != nil {
			setFormatPB(outFmt, nil)
		}
	}()
	setFormatPB(outFmt, pb)

	if ret := a.WriteHeader(outFmt, 0); ret < 0 {
		return nil, fmt.Errorf("avformat_write_header: %w", a.FFError(ret))
	}
	stTB := streamTimeBase(outStream)
	if stTB.Num == 0 || stTB.Den == 0 {
		stTB = encTB
	}

	var audioInTB, audioOutTB AVRational
	var audioOutIndex int32 = -1
	if outAudio != nil {
		audioInTB = streamTimeBase(inAudio)
		audioOutTB = streamTimeBase(outAudio)
		if audioOutTB.Num == 0 || audioOutTB.Den == 0 {
			audioOutTB = audioInTB
		}
		audioOutIndex = streamIndex(outAudio)
	}

	// ---- 读 / 解码 / 缩放 / 编码 ----------------------------------------
	readPkt := a.PacketAlloc()
	encPkt := a.PacketAlloc()
	decFrame := a.FrameAlloc()
	if readPkt == nil || encPkt == nil || decFrame == nil {
		return nil, fmt.Errorf("av_packet_alloc/av_frame_alloc failed")
	}
	defer a.PacketFree(&readPkt)
	defer a.PacketFree(&encPkt)
	defer a.FrameFree(&decFrame)

	var sws unsafe.Pointer
	defer func() {
		if sws != nil {
			a.SwsFreeContext(sws)
		}
	}()

	var frameIdx int64

	drainEnc := func() error {
		for {
			r := a.ReceivePacket(encCtx, encPkt)
			if r == AVErrorEAGAIN || r == AVErrorEOF {
				return nil
			}
			if r < 0 {
				return a.FFError(r)
			}
			setPacketStreamIndex(encPkt, 0)
			rescalePacketTS(encPkt, encTB, stTB)
			if ret := a.InterleavedWriteFrame(outFmt, encPkt); ret < 0 {
				return a.FFError(ret)
			}
			a.PacketUnref(encPkt)
		}
	}

	processFrame := func() error {
		if sws == nil {
			sws = a.SwsGetContext(
				decW, decH, decFmt,
				outW, outH, AVPixFmtYUV420P,
				SwsBilinear, 0, 0, 0,
			)
			if sws == nil {
				return fmt.Errorf("sws_getContext failed")
			}
		}

		// 每帧新分配，避免编码器仍持有上一帧的像素缓冲。
		// Allocate a fresh encoder frame so the encoder never aliases pixels.
		ef := a.FrameAlloc()
		if ef == nil {
			return fmt.Errorf("av_frame_alloc(encoder) failed")
		}
		defer a.FrameFree(&ef)

		setFrameWidth(ef, outW)
		setFrameHeight(ef, outH)
		setFrameFormat(ef, AVPixFmtYUV420P)
		if ret := a.FrameGetBuffer(ef, 32); ret < 0 {
			return fmt.Errorf("av_frame_get_buffer: %w", a.FFError(ret))
		}

		if ret := a.SwsScale(
			sws,
			frameDataArray(decFrame), frameLinesizeArray(decFrame),
			0, decH,
			frameDataArray(ef), frameLinesizeArray(ef),
		); ret <= 0 {
			return fmt.Errorf("sws_scale returned %d", ret)
		}

		setFramePts(ef, frameIdx)
		frameIdx++

		for {
			ret := a.SendFrame(encCtx, ef)
			if ret == AVErrorEAGAIN {
				if err := drainEnc(); err != nil {
					return err
				}
				continue
			}
			if ret < 0 {
				return fmt.Errorf("avcodec_send_frame: %w", a.FFError(ret))
			}
			break
		}
		return drainEnc()
	}

	drainDec := func() error {
		for {
			r := a.ReceiveFrame(decCtx, decFrame)
			if r == AVErrorEAGAIN || r == AVErrorEOF {
				return nil
			}
			if r < 0 {
				return a.FFError(r)
			}
			if err := processFrame(); err != nil {
				return err
			}
			a.FrameUnref(decFrame)
		}
	}

	for {
		ret := a.ReadFrame(inFmt, readPkt)
		if ret == AVErrorEOF {
			break
		}
		if ret < 0 {
			return nil, fmt.Errorf("av_read_frame: %w", a.FFError(ret))
		}

		if int(packetStreamIndex(readPkt)) == int(streamIdx) {
			for {
				sret := a.SendPacket(decCtx, readPkt)
				if sret == AVErrorEAGAIN {
					if err := drainDec(); err != nil {
						a.PacketUnref(readPkt)
						return nil, err
					}
					continue
				}
				if sret < 0 {
					a.PacketUnref(readPkt)
					return nil, fmt.Errorf("avcodec_send_packet: %w", a.FFError(sret))
				}
				break
			}
			if err := drainDec(); err != nil {
				a.PacketUnref(readPkt)
				return nil, err
			}
		} else if outAudio != nil && int(packetStreamIndex(readPkt)) == int(audioIdx) {
			rescalePacketTS(readPkt, audioInTB, audioOutTB)
			setPacketStreamIndex(readPkt, audioOutIndex)
			if ret := a.InterleavedWriteFrame(outFmt, readPkt); ret < 0 {
				a.PacketUnref(readPkt)
				return nil, fmt.Errorf("write audio packet: %w", a.FFError(ret))
			}
		}
		a.PacketUnref(readPkt)
	}

	// 冲刷解码器 / flush decoder
	if ret := a.SendPacket(decCtx, nil); ret < 0 && ret != AVErrorEOF {
		return nil, fmt.Errorf("flush decoder: %w", a.FFError(ret))
	}
	if err := drainDec(); err != nil {
		return nil, err
	}

	// 冲刷编码器 / flush encoder
	if ret := a.SendFrame(encCtx, nil); ret < 0 && ret != AVErrorEOF {
		return nil, fmt.Errorf("flush encoder: %w", a.FFError(ret))
	}
	if err := drainEnc(); err != nil {
		return nil, err
	}

	if ret := a.WriteTrailer(outFmt); ret < 0 {
		return nil, fmt.Errorf("av_write_trailer: %w", a.FFError(ret))
	}

	return &Result{
		Input:      input,
		Output:     output,
		InputSize:  fileSize(input),
		OutputSize: fileSize(output),
		Width:      outW,
		Height:     outH,
		FPS:        fps,
		Frames:     frameIdx,
		Bitrate:    bitrate,
		Audio:      outAudio != nil,
		Encoder:    opt.Encoder,
		Elapsed:    time.Since(start),
	}, nil
}

// chooseTargetBitrate 优先使用用户指定值；否则按输入文件大小/时长的 65% 估算，
// 保证输出通常小于输入，并限制在 200kbps..4Mbps。
//
// chooseTargetBitrate uses the user value, otherwise 65% of the input's
// average bitrate (clamped to 200kbps..4Mbps) so the output is usually smaller.
func chooseTargetBitrate(requested int64, inputPath string, inFmt unsafe.Pointer, w, h int32) int64 {
	if requested > 0 {
		return requested
	}
	if dur := formatDuration(inFmt); dur > 0 {
		seconds := float64(dur) / 1_000_000.0
		if seconds > 0 {
			bits := float64(fileSize(inputPath)) * 8.0
			target := int64(bits / seconds * 0.75)
			if target < 200_000 {
				target = 200_000
			}
			if target > 4_000_000 {
				target = 4_000_000
			}
			return target
		}
	}
	return chooseBitrate(0, w, h)
}

func fitEven(w, h, maxW int32) (int32, int32) {
	outW, outH := w, h
	if maxW > 0 && outW > maxW {
		outH = int32(int64(h) * int64(maxW) / int64(w))
		outW = maxW
	}
	outW &^= 1
	outH &^= 1
	if outW < 2 {
		outW = 2
	}
	if outH < 2 {
		outH = 2
	}
	return outW, outH
}

func chooseBitrate(requested int64, w, h int32) int64 {
	if requested > 0 {
		return requested
	}
	pixels := int64(w) * int64(h)
	switch {
	case pixels >= 1920*1080:
		return 3_000_000
	case pixels >= 1280*720:
		return 1_500_000
	default:
		return 800_000
	}
}

func fileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}
