// Command ffmpegtest 通过 purego 调用本仓库构建的动态库
// （Windows ffmpeg.dll / Linux libffmpeg.so / macOS libffmpeg.dylib），
// 对 MP4 视频和图片做压缩测试。
//
// Command ffmpegtest calls the dynamic library built by this repository
// (ffmpeg.dll on Windows, libffmpeg.so on Linux, libffmpeg.dylib on macOS)
// through purego and exercises MP4 video compression plus JPEG/PNG image
// compression.
package main

import (
	"flag"
	"fmt"
	stdjpeg "image/jpeg"
	stdpng "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"goffmpeg/internal/ffmpeg"
)

// defaultMediaDir 是本机授权的测试素材目录，可用 -media-dir 或环境变量覆盖。
// defaultMediaDir is the authorized local test media directory. Override it
// with -media-dir or GOFFMPEG_MEDIA_DIR.
var defaultMediaDir = GetenvOr(`GOFFMPEG_MEDIA_DIR`, `.`)

func main() {
	// 先加载 .env，使 FFMPEG_LIB、GOFFMPEG_MEDIA_DIR 等变量在解析参数前生效。
	// Load .env first so variables such as FFMPEG_LIB and GOFFMPEG_MEDIA_DIR are
	// available before anything else runs.
	loadDotEnv()

	var (
		dllPath  = flag.String("dll", "", "动态库路径 / path to the shared library")
		mode     = flag.String("mode", "all", "运行模式：video | image | all")
		allFiles = flag.Bool("all", false, "压缩素材目录下所有图片/视频 / compress every media file in the directory")
		videoIn  = flag.String("video", "", "指定 MP4 输入文件 / explicit MP4 input")
		imageIn  = flag.String("image", "", "指定图片输入文件 / explicit image input")
		mediaDir = flag.String("media-dir", "", "测试素材目录 / test media directory")
		outDir   = flag.String("out", "", "输出目录 / output directory")
		bitrate  = flag.Int64("bitrate", 0, "视频码率 bit/s；0=自动 / video bitrate")
		maxWidth = flag.Int("max-width", 1280, "视频最大输出宽度 / max output width")
		quality  = flag.Int("quality", 8, "JPEG 质量 1..31，越小越清晰 / MJPEG quality")
		pngLevel = flag.Int("png-level", 9, "PNG 压缩级别 0..9，越大压缩越强 / PNG zlib level")
		logLevel = flag.Int("log-level", 24, "FFmpeg 日志级别（24=warning, 32=info）")
		showVer  = flag.Bool("version", false, "打印动态库版本后退出 / print library version and exit")
	)
	flag.Parse()

	root := findRepoRoot()
	dll, err := resolveDLL(*dllPath, root)
	if err != nil {
		fatalf("%v", err)
	}

	api, err := ffmpeg.Open(dll)
	if err != nil {
		fatalf("open %s: %v", filepath.Base(dll), err)
	}
	defer api.Close()
	api.LogSetLevel(int32(*logLevel))

	if *showVer {
		fmt.Printf("library    : %s\n", dll)
		fmt.Printf("ffmpeg     : %s\n", api.Version())
		fmt.Printf("build      : %s\n", api.BuildVersion())
		return
	}

	fmt.Printf("library    : %s\n", dll)
	fmt.Printf("version    : %s\n", api.Version())
	fmt.Printf("build      : %s\n", api.BuildVersion())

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

	modeName := strings.ToLower(*mode)
	if modeName != "video" && modeName != "image" && modeName != "all" {
		fatalf("unknown -mode %q (want video, image or all)", *mode)
	}

	var failed bool
	if *allFiles {
		failed = !runAll(api, media, out, modeName, *bitrate, *maxWidth, *quality, *pngLevel)
	} else {
		switch modeName {
		case "video":
			failed = !runVideo(api, media, out, *videoIn, *bitrate, *maxWidth)
		case "image":
			failed = !runImage(api, media, out, *imageIn, *quality, *pngLevel)
		case "all":
			videoOK := runVideo(api, media, out, *videoIn, *bitrate, *maxWidth)
			imageOK := runImage(api, media, out, *imageIn, *quality, *pngLevel)
			failed = !videoOK || !imageOK
		}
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

// runImage 分别验证 JPEG->JPEG 与 PNG->PNG；两者输出格式都跟随输入。
// runImage verifies JPEG->JPEG and PNG->PNG; output format follows the input.
func runImage(api *ffmpeg.API, mediaDir, outDir, input string, quality, pngLevel int) bool {
	fmt.Println("\n=== Image compression ===")
	if input != "" {
		return runOneImage(api, outDir, input, quality, pngLevel)
	}

	ok := true

	// JPEG -> JPEG
	jpg, err := pickSmallest(mediaDir, []string{".jpg", ".jpeg"}, "_thumb")
	if err != nil {
		fmt.Printf("FAIL: %v\n", err)
		ok = false
	} else if !runOneImage(api, outDir, jpg, quality, pngLevel) {
		ok = false
	}

	// PNG -> PNG；素材目录没有 PNG 时，用 Go 标准库从 JPEG 生成一张 PNG 输入。
	// PNG -> PNG; when the media dir has no PNG, synthesize one from the JPEG.
	pngPath, err := pickSmallest(mediaDir, []string{".png"}, "_thumb")
	if err != nil {
		if jpg == "" {
			fmt.Printf("FAIL: %v\n", err)
			return false
		}
		pngPath = filepath.Join(outDir, "generated_input.png")
		if cerr := jpegToPNG(jpg, pngPath); cerr != nil {
			fmt.Printf("FAIL: create PNG input: %v\n", cerr)
			return false
		}
		fmt.Printf("\nnote       : media dir has no PNG, generated %s from %s\n",
			filepath.Base(pngPath), filepath.Base(jpg))
	}
	if !runOneImage(api, outDir, pngPath, quality, pngLevel) {
		ok = false
	}
	return ok
}

// runAll 遍历素材目录，压缩其中所有图片/视频；-mode 决定处理哪一类。
// 输出保留相对目录结构，避免不同子目录的同名文件互相覆盖。
//
// runAll walks the media directory and compresses every image/video. -mode
// selects which kind to handle, and outputs keep the relative directory layout
// so same-named files in different subdirectories do not overwrite each other.
func runAll(api *ffmpeg.API, mediaDir, outDir, mode string, bitrate int64, maxWidth, quality, pngLevel int) bool {
	fmt.Printf("\n=== Directory compression ===\n")
	fmt.Printf("source     : %s\n", mediaDir)
	fmt.Printf("mode       : %s\n", mode)

	files, err := collectMediaFiles(mediaDir, mode, outDir)
	if err != nil {
		fmt.Printf("FAIL: %v\n", err)
		return false
	}
	if len(files) == 0 {
		fmt.Printf("FAIL: no %s files found in %s\n", mode, mediaDir)
		return false
	}
	fmt.Printf("files      : %d\n", len(files))

	okCount, failCount := 0, 0
	for i, input := range files {
		rel, relErr := filepath.Rel(mediaDir, input)
		if relErr != nil {
			rel = filepath.Base(input)
		}
		destDir := filepath.Join(outDir, filepath.Dir(rel))
		if mkErr := os.MkdirAll(destDir, 0o755); mkErr != nil {
			fmt.Printf("\n[%d/%d] FAIL %s: create output dir: %v\n", i+1, len(files), filepath.ToSlash(rel), mkErr)
			failCount++
			continue
		}

		fmt.Printf("\n[%d/%d] %s\n", i+1, len(files), filepath.ToSlash(rel))
		base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
		if isVideoFile(input) {
			output := filepath.Join(destDir, base+"_compressed.mp4")
			res, vErr := api.CompressVideo(input, output, ffmpeg.VideoOptions{
				Bitrate:  bitrate,
				MaxWidth: maxWidth,
			})
			if vErr != nil {
				fmt.Printf("FAIL: %v\n", vErr)
				failCount++
				continue
			}
			printVideoResult(res)
		} else {
			outExt := ".jpg"
			if strings.EqualFold(filepath.Ext(input), ".png") {
				outExt = ".png"
			}
			output := filepath.Join(destDir, base+"_compressed"+outExt)
			res, iErr := api.CompressImage(input, output, ffmpeg.ImageOptions{
				Quality:             quality,
				PNGCompressionLevel: pngLevel,
			})
			if iErr != nil {
				fmt.Printf("FAIL: %v\n", iErr)
				failCount++
				continue
			}
			printImageResult(res)
		}
		okCount++
	}

	fmt.Printf("\nsummary    : %d ok, %d failed, %d total\n", okCount, failCount, len(files))
	return failCount == 0
}

// collectMediaFiles 递归收集素材目录下符合 mode 的视频/图片，跳过输出目录和
// 已压缩产物。
//
// collectMediaFiles recursively collects videos/images matching mode, skipping
// the output directory and already compressed results.
func collectMediaFiles(dir, mode, outDir string) ([]string, error) {
	absOut, _ := filepath.Abs(outDir)
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if abs, aErr := filepath.Abs(p); aErr == nil && abs == absOut {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if strings.Contains(name, "_compressed") || name == "generated_input.png" {
			return nil
		}
		switch {
		case mode != "image" && isVideoFile(name):
			files = append(files, p)
		case mode != "video" && isImageFile(name):
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %q: %w", dir, err)
	}
	sort.Strings(files)
	return files, nil
}

// isVideoFile 返回路径是否为支持的视频输入格式。
// isVideoFile reports whether path is a supported video input.
func isVideoFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov", ".mkv", ".avi", ".webm":
		return true
	}
	return false
}

// isImageFile 返回路径是否为支持的图片输入格式。
// isImageFile reports whether path is a supported image input.
func isImageFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png":
		return true
	}
	return false
}

// runOneImage 压缩单张图片，输出扩展名与输入格式保持一致。
// runOneImage compresses one image and keeps the input format for the output.
func runOneImage(api *ffmpeg.API, outDir, input string, quality, pngLevel int) bool {
	ext := strings.ToLower(filepath.Ext(input))
	outExt := ".jpg"
	if ext == ".png" {
		outExt = ".png"
	}
	base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	output := filepath.Join(outDir, base+"_compressed"+outExt)

	res, err := api.CompressImage(input, output, ffmpeg.ImageOptions{
		Quality:             quality,
		PNGCompressionLevel: pngLevel,
	})
	if err != nil {
		fmt.Printf("FAIL: %v\n", err)
		return false
	}
	printImageResult(res)
	return true
}

// jpegToPNG 用 Go 标准库生成独立于动态库的 PNG 测试输入。
// jpegToPNG produces an independent PNG test input with the Go stdlib.
func jpegToPNG(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	img, err := stdjpeg.Decode(f)
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if err := stdpng.Encode(out, img); err != nil {
		out.Close()
		return err
	}
	return out.Close()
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
	if r.Encoder == "png" {
		fmt.Printf("codec      : %s -> %s (level=%d)\n", r.Decoder, r.Encoder, r.CompressionLevel)
	} else {
		fmt.Printf("codec      : %s -> %s (q=%d)\n", r.Decoder, r.Encoder, r.Quality)
	}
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
	libName := libraryName()
	var cands []string
	if explicit != "" {
		cands = append(cands, explicit)
	}
	for _, key := range []string{"FFMPEG_LIB", "FFMPEG_DLL"} {
		if env := os.Getenv(key); env != "" {
			cands = append(cands, env)
		}
	}

	searchRoots := []string{}
	if root != "" {
		searchRoots = append(searchRoots, root)
	}
	searchRoots = append(searchRoots, ".")
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), libName))
	}

	// 默认 zig-out 与文档中的分平台 --prefix 目录。
	dirs := []string{
		filepath.Join("zig-out", "bin"),
		filepath.Join("zig-out", "lib"),
		filepath.Join("zig-out", "windows-x86_64-gnu", "bin"),
		filepath.Join("zig-out", "linux-x86_64", "lib"),
		filepath.Join("zig-out", "macos-x86_64", "lib"),
		filepath.Join("zig-out", "macos-aarch64", "lib"),
		filepath.Join("zig-out", "debug", "bin"),
		filepath.Join("zig-out", "debug", "lib"),
	}
	for _, base := range searchRoots {
		for _, dir := range dirs {
			cands = append(cands, filepath.Join(base, dir, libName))
		}
	}
	cands = append(cands, libName)

	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			abs, err := filepath.Abs(c)
			if err == nil {
				return abs, nil
			}
			return c, nil
		}
	}

	// 兜底：在 zig-out 下递归查找目标库。
	for _, base := range searchRoots {
		if found := findLibrary(filepath.Join(base, "zig-out"), libName); found != "" {
			if abs, err := filepath.Abs(found); err == nil {
				return abs, nil
			}
			return found, nil
		}
	}
	return "", fmt.Errorf("%s not found; build it with `%s` or pass -dll", libName, buildHint())
}

// libraryName 返回当前平台的动态库文件名。
// libraryName returns the dynamic library file name for the current platform.
func libraryName() string {
	switch runtime.GOOS {
	case "windows":
		return "ffmpeg.dll"
	case "darwin":
		return "libffmpeg.dylib"
	default:
		return "libffmpeg.so"
	}
}

// buildHint 返回当前平台对应的构建命令。
// buildHint returns the build command for the current platform.
func buildHint() string {
	if runtime.GOOS == "windows" {
		return "zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast"
	}
	return "zig build -Doptimize=ReleaseFast"
}

// findLibrary 在 dir 下递归查找名为 name 的文件。
// findLibrary searches dir recursively for a file named name.
func findLibrary(dir, name string) string {
	found := ""
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && d.Name() == name {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(2)
}
