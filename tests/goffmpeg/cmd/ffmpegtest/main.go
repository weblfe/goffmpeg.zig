// Command ffmpegtest 通过 purego 调用本仓库构建的 ffmpeg.dll，
// 对 MP4 视频和图片做压缩测试。
//
// Command ffmpegtest calls the ffmpeg.dll built by this repository through
// purego and exercises MP4 video compression and JPEG image compression.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"goffmpeg/internal/ffmpeg"
)

// defaultMediaDir 是本机授权的测试素材目录，可用 -media-dir 或环境变量覆盖。
// defaultMediaDir is the authorized local test media directory. Override it
// with -media-dir or GOFFMPEG_MEDIA_DIR.
const defaultMediaDir = `E:\xwechat_files\wxid_l5g4zn4alra612_df59\msg\video\2026-12`

func main() {
	var (
		dllPath  = flag.String("dll", "", "ffmpeg.dll 路径 / path to ffmpeg.dll")
		mode     = flag.String("mode", "all", "运行模式：video | image | all")
		videoIn  = flag.String("video", "", "指定 MP4 输入文件 / explicit MP4 input")
		imageIn  = flag.String("image", "", "指定图片输入文件 / explicit image input")
		mediaDir = flag.String("media-dir", "", "测试素材目录 / test media directory")
		outDir   = flag.String("out", "", "输出目录 / output directory")
		bitrate  = flag.Int64("bitrate", 0, "视频码率 bit/s；0=自动 / video bitrate")
		maxWidth = flag.Int("max-width", 1280, "视频最大输出宽度 / max output width")
		quality  = flag.Int("quality", 8, "JPEG 质量 1..31，越小越清晰 / MJPEG quality")
		logLevel = flag.Int("log-level", 24, "FFmpeg 日志级别（24=warning, 32=info）")
	)
	flag.Parse()

	root := findRepoRoot()
	dll, err := resolveDLL(*dllPath, root)
	if err != nil {
		fatalf("%v", err)
	}

	api, err := ffmpeg.Open(dll)
	if err != nil {
		fatalf("open ffmpeg.dll: %v", err)
	}
	defer api.Close()
	api.LogSetLevel(int32(*logLevel))

	fmt.Printf("ffmpeg.dll : %s\n", dll)
	fmt.Printf("version    : %s\n", api.Version())

	out := *outDir
	if out == "" {
		if root != "" {
			out = filepath.Join(root, "tests", "output")
		} else {
			out = "output"
		}
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		fatalf("create output dir: %v", err)
	}

	media := *mediaDir
	if media == "" {
		media = os.Getenv("GOFFMPEG_MEDIA_DIR")
	}
	if media == "" {
		media = defaultMediaDir
	}

	var failed bool
	switch strings.ToLower(*mode) {
	case "video":
		failed = !runVideo(api, media, out, *videoIn, *bitrate, *maxWidth)
	case "image":
		failed = !runImage(api, media, out, *imageIn, *quality)
	case "all":
		videoOK := runVideo(api, media, out, *videoIn, *bitrate, *maxWidth)
		imageOK := runImage(api, media, out, *imageIn, *quality)
		failed = !videoOK || !imageOK
	default:
		fatalf("unknown -mode %q (want video, image or all)", *mode)
	}

	if failed {
		os.Exit(1)
	}
}

func runVideo(api *ffmpeg.API, mediaDir, outDir, input string, bitrate int64, maxWidth int) bool {
	fmt.Println("\n=== MP4 video compression ===")
	if input == "" {
		p, err := pickSmallest(mediaDir, []string{".mp4"}, "")
		if err != nil {
			fmt.Printf("FAIL: %v\n", err)
			return false
		}
		input = p
	}
	base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	output := filepath.Join(outDir, base+"_compressed.mp4")

	res, err := api.CompressVideo(input, output, ffmpeg.VideoOptions{
		Bitrate:  bitrate,
		MaxWidth: maxWidth,
	})
	if err != nil {
		fmt.Printf("FAIL: %v\n", err)
		return false
	}
	printVideoResult(res)
	return true
}

func runImage(api *ffmpeg.API, mediaDir, outDir, input string, quality int) bool {
	fmt.Println("\n=== Image compression ===")
	if input == "" {
		p, err := pickSmallest(mediaDir, []string{".jpg", ".jpeg", ".png"}, "_thumb")
		if err != nil {
			fmt.Printf("FAIL: %v\n", err)
			return false
		}
		input = p
	}
	base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	output := filepath.Join(outDir, base+"_compressed.jpg")

	res, err := api.CompressImage(input, output, ffmpeg.ImageOptions{Quality: quality})
	if err != nil {
		fmt.Printf("FAIL: %v\n", err)
		return false
	}
	printImageResult(res)
	return true
}

func printVideoResult(r *ffmpeg.Result) {
	fmt.Printf("input      : %s\n", r.Input)
	fmt.Printf("output     : %s\n", r.Output)
	fmt.Printf("size       : %s -> %s (%.1f%%)\n",
		humanBytes(r.InputSize), humanBytes(r.OutputSize), percent(r.OutputSize, r.InputSize))
	fmt.Printf("resolution : %dx%d\n", r.Width, r.Height)
	fmt.Printf("fps        : %d/%d\n", r.FPS.Num, r.FPS.Den)
	fmt.Printf("frames     : %d\n", r.Frames)
	fmt.Printf("bitrate    : %d bps\n", r.Bitrate)
	fmt.Printf("audio      : %v (remux)\n", r.Audio)
	fmt.Printf("encoder    : %s\n", r.Encoder)
	fmt.Printf("elapsed    : %s\n", r.Elapsed.Round(1000*1000*1000))
}

func printImageResult(r *ffmpeg.ImageResult) {
	fmt.Printf("input      : %s\n", r.Input)
	fmt.Printf("output     : %s\n", r.Output)
	fmt.Printf("size       : %s -> %s (%.1f%%)\n",
		humanBytes(r.InputSize), humanBytes(r.OutputSize), percent(r.OutputSize, r.InputSize))
	fmt.Printf("resolution : %dx%d\n", r.Width, r.Height)
	fmt.Printf("codec      : %s -> %s (q=%d)\n", r.Decoder, r.Encoder, r.Quality)
	fmt.Printf("elapsed    : %s\n", r.Elapsed.Round(1000*1000*1000))
}

func percent(out, in int64) float64 {
	if in <= 0 {
		return 0
	}
	return float64(out) / float64(in) * 100
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func pickSmallest(dir string, exts []string, excludeSubstr string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read media dir %q: %w", dir, err)
	}
	type cand struct {
		path string
		size int64
	}
	var cands []cand
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		ok := false
		for _, ext := range exts {
			if strings.HasSuffix(lower, ext) {
				ok = true
				break
			}
		}
		if !ok || (excludeSubstr != "" && strings.Contains(name, excludeSubstr)) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		cands = append(cands, cand{path: filepath.Join(dir, name), size: info.Size()})
	}
	if len(cands) == 0 {
		return "", fmt.Errorf("no matching file in %q", dir)
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].size < cands[j].size })
	return cands[0].path, nil
}

func findRepoRoot() string {
	var starts []string
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, start := range starts {
		dir := start
		for i := 0; i < 8; i++ {
			if _, err := os.Stat(filepath.Join(dir, "build.zig")); err == nil {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func resolveDLL(explicit, root string) (string, error) {
	var cands []string
	if explicit != "" {
		cands = append(cands, explicit)
	}
	if env := os.Getenv("FFMPEG_DLL"); env != "" {
		cands = append(cands, env)
	}
	if root != "" {
		cands = append(cands, filepath.Join(root, "zig-out", "bin", "ffmpeg.dll"))
	}
	cands = append(cands, filepath.Join("zig-out", "bin", "ffmpeg.dll"), "ffmpeg.dll")

	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			abs, err := filepath.Abs(c)
			if err == nil {
				return abs, nil
			}
			return c, nil
		}
	}
	return "", fmt.Errorf("ffmpeg.dll not found; build it with `zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast` or pass -dll")
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(2)
}
