package ffmpeg

import (
	"bytes"
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
)

// API 保存从 ffmpeg.dll 解析出来的函数指针。
//
// purego 负责把 Go 函数变量绑定到 C 函数地址；Windows 下的 DLL 加载与符号
// 查找使用标准库 syscall（purego 在 Windows 上不提供 Dlopen/Dlsym）。
//
// API holds the function pointers resolved from ffmpeg.dll. purego performs the
// actual calls; the standard library syscall package is used for LoadLibrary /
// GetProcAddress because purego does not expose Dlopen/Dlsym on Windows.
type API struct {
	handle libHandle

	// 诊断 / diagnostics
	VersionInfo      func() string
	BuildVersionInfo func() string
	LogSetLevel      func(int32)
	StrErrorFn   func(int32, unsafe.Pointer, uintptr) int32
	GetCodecName func(int32) string

	// libavformat
	FormatOpenInput       func(*unsafe.Pointer, string, unsafe.Pointer, uintptr) int32
	FormatFindStreamInfo  func(unsafe.Pointer, uintptr) int32
	FindBestStream        func(unsafe.Pointer, int32, int32, int32, *unsafe.Pointer, int32) int32
	FormatAllocOutputCtx2 func(*unsafe.Pointer, unsafe.Pointer, string, string) int32
	FormatNewStream       func(unsafe.Pointer, unsafe.Pointer) unsafe.Pointer
	IOOpen                func(*unsafe.Pointer, string, int32) int32
	IOClose               func(unsafe.Pointer) int32
	WriteHeader           func(unsafe.Pointer, uintptr) int32
	InterleavedWriteFrame func(unsafe.Pointer, unsafe.Pointer) int32
	WriteTrailer          func(unsafe.Pointer) int32
	FormatCloseInput      func(*unsafe.Pointer)
	FormatFreeContext     func(unsafe.Pointer)

	// libavcodec
	FindEncoderByName     func(string) unsafe.Pointer
	FindDecoderByName     func(string) unsafe.Pointer
	AllocContext3         func(unsafe.Pointer) unsafe.Pointer
	FreeContext           func(*unsafe.Pointer)
	ParametersToContext   func(unsafe.Pointer, unsafe.Pointer) int32
	ParametersFromContext func(unsafe.Pointer, unsafe.Pointer) int32
	ParametersCopy        func(unsafe.Pointer, unsafe.Pointer) int32
	Open2                 func(unsafe.Pointer, unsafe.Pointer, uintptr) int32
	SendPacket            func(unsafe.Pointer, unsafe.Pointer) int32
	ReceiveFrame          func(unsafe.Pointer, unsafe.Pointer) int32
	SendFrame             func(unsafe.Pointer, unsafe.Pointer) int32
	ReceivePacket         func(unsafe.Pointer, unsafe.Pointer) int32

	// libavutil frame/packet
	FrameAlloc     func() unsafe.Pointer
	FrameFree      func(*unsafe.Pointer)
	FrameGetBuffer func(unsafe.Pointer, int32) int32
	FrameUnref     func(unsafe.Pointer)
	PacketAlloc    func() unsafe.Pointer
	PacketFree     func(*unsafe.Pointer)
	PacketUnref    func(unsafe.Pointer)
	NewPacket      func(unsafe.Pointer, int32) int32
	ReadFrame      func(unsafe.Pointer, unsafe.Pointer) int32

	// libavutil options
	OptSetInt func(unsafe.Pointer, string, int64, int32) int32

	// libswscale
	SwsGetContext  func(int32, int32, int32, int32, int32, int32, int32, uintptr, uintptr, uintptr) unsafe.Pointer
	SwsScale       func(unsafe.Pointer, unsafe.Pointer, unsafe.Pointer, int32, int32, unsafe.Pointer, unsafe.Pointer) int32
	SwsFreeContext func(unsafe.Pointer)
}

// Open 加载 ffmpeg.dll 并解析所需符号。
// Open loads ffmpeg.dll and resolves every symbol used by this package.
func Open(path string) (*API, error) {
	h, err := openLibrary(path)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}

	a := &API{handle: h}
	binds := []struct {
		name string
		fn   any
	}{
		{"av_version_info", &a.VersionInfo},
		{"av_log_set_level", &a.LogSetLevel},
		{"av_strerror", &a.StrErrorFn},
		{"avcodec_get_name", &a.GetCodecName},

		{"avformat_open_input", &a.FormatOpenInput},
		{"avformat_find_stream_info", &a.FormatFindStreamInfo},
		{"av_find_best_stream", &a.FindBestStream},
		{"avformat_alloc_output_context2", &a.FormatAllocOutputCtx2},
		{"avformat_new_stream", &a.FormatNewStream},
		{"avio_open", &a.IOOpen},
		{"avio_close", &a.IOClose},
		{"avformat_write_header", &a.WriteHeader},
		{"av_interleaved_write_frame", &a.InterleavedWriteFrame},
		{"av_write_trailer", &a.WriteTrailer},
		{"avformat_close_input", &a.FormatCloseInput},
		{"avformat_free_context", &a.FormatFreeContext},

		{"avcodec_find_encoder_by_name", &a.FindEncoderByName},
		{"avcodec_find_decoder_by_name", &a.FindDecoderByName},
		{"avcodec_alloc_context3", &a.AllocContext3},
		{"avcodec_free_context", &a.FreeContext},
		{"avcodec_parameters_to_context", &a.ParametersToContext},
		{"avcodec_parameters_from_context", &a.ParametersFromContext},
		{"avcodec_parameters_copy", &a.ParametersCopy},
		{"avcodec_open2", &a.Open2},
		{"avcodec_send_packet", &a.SendPacket},
		{"avcodec_receive_frame", &a.ReceiveFrame},
		{"avcodec_send_frame", &a.SendFrame},
		{"avcodec_receive_packet", &a.ReceivePacket},

		{"av_frame_alloc", &a.FrameAlloc},
		{"av_frame_free", &a.FrameFree},
		{"av_frame_get_buffer", &a.FrameGetBuffer},
		{"av_frame_unref", &a.FrameUnref},
		{"av_packet_alloc", &a.PacketAlloc},
		{"av_packet_free", &a.PacketFree},
		{"av_packet_unref", &a.PacketUnref},
		{"av_new_packet", &a.NewPacket},
		{"av_read_frame", &a.ReadFrame},

		{"av_opt_set_int", &a.OptSetInt},

		{"sws_getContext", &a.SwsGetContext},
		{"sws_scale", &a.SwsScale},
		{"sws_freeContext", &a.SwsFreeContext},
	}

	for _, b := range binds {
		addr, err := lookupSymbol(h, b.name)
		if err != nil {
			closeLibrary(h)
			return nil, fmt.Errorf("symbol %s: %w", b.name, err)
		}
		purego.RegisterFunc(b.fn, addr)
	}

	// avbuild_version_info 是本仓库新增的可选符号，旧 DLL 可能没有。
	// avbuild_version_info is a repository-specific optional symbol that older
	// DLLs may not export.
	if addr, err := lookupSymbol(h, "avbuild_version_info"); err == nil {
		purego.RegisterFunc(&a.BuildVersionInfo, addr)
	}
	return a, nil
}

// Close 释放 DLL 句柄。
// Close releases the DLL handle.
func (a *API) Close() {
	if a != nil && a.handle != 0 {
		closeLibrary(a.handle)
		a.handle = 0
	}
}

// FFError 把 FFmpeg 的负返回码转换成可读错误。
// FFError converts a negative FFmpeg return code into a readable error.
func (a *API) FFError(code int32) error {
	if code >= 0 {
		return nil
	}
	var buf [512]byte
	a.StrErrorFn(code, unsafe.Pointer(&buf[0]), uintptr(len(buf)))
	n := bytes.IndexByte(buf[:], 0)
	if n <= 0 {
		return fmt.Errorf("ffmpeg error %d", code)
	}
	return fmt.Errorf("%s (%d)", string(buf[:n]), code)
}

// Version 返回 DLL 的 FFmpeg 版本字符串。
// Version returns the FFmpeg version string reported by the DLL.
func (a *API) Version() string {
	if a.VersionInfo == nil {
		return "unknown"
	}
	return a.VersionInfo()
}

// BuildVersion 返回构建包的整体版本（与 build.zig.zon 同步）。
// BuildVersion returns the package build version synced with build.zig.zon.
func (a *API) BuildVersion() string {
	if a.BuildVersionInfo == nil {
		return "unknown"
	}
	return a.BuildVersionInfo()
}
