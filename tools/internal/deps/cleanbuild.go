package deps

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// CleanBuildOptions 控制 clean-build 行为。
//
// CleanBuildOptions controls the clean-build command.
type CleanBuildOptions struct {
	// Root 是项目根目录。
	// Root is the project root.
	Root string

	// GlobalCache 显式指定 Zig 全局缓存目录；为空时读取
	// ZIG_GLOBAL_CACHE_DIR，再回退到 `zig env`。
	// GlobalCache is an explicit Zig global cache directory. When empty,
	// ZIG_GLOBAL_CACHE_DIR is used, then `zig env`.
	GlobalCache string

	// ZigExe 是 zig 可执行文件，默认 "zig"。
	// ZigExe is the zig executable, "zig" by default.
	ZigExe string

	// DryRun 只打印计划，不删除文件。
	// DryRun prints the plan without deleting anything.
	DryRun bool

	// Logger 用于输出进度；为空时输出到 stderr。
	// Logger receives progress output; defaults to stderr.
	Logger *log.Logger
}

// CleanBuild 清理 Zig 全局缓存、项目 .zig-cache 与 zig-out。
//
// CleanBuild removes the Zig global cache, the project .zig-cache directory
// and the zig-out directory.
func CleanBuild(opt CleanBuildOptions) error {
	if opt.Logger == nil {
		opt.Logger = log.New(os.Stderr, "[deps] ", 0)
	}
	if opt.ZigExe == "" {
		opt.ZigExe = "zig"
	}
	root, err := filepath.Abs(opt.Root)
	if err != nil {
		return err
	}

	cache, source, err := resolveGlobalCache(opt)
	if err != nil {
		opt.Logger.Printf("warn: %v", err)
		cache = ""
	}

	type target struct {
		label string
		path  string
	}
	var targets []target
	if cache != "" {
		targets = append(targets, target{label: "global cache (" + source + ")", path: cache})
	}
	targets = append(targets,
		target{label: ".zig-cache", path: filepath.Join(root, ".zig-cache")},
		target{label: "zig-out", path: filepath.Join(root, "zig-out")},
	)

	var failures []string
	for _, t := range targets {
		if err := cleanBuildTarget(t.path, root, opt.DryRun, opt.Logger); err != nil {
			opt.Logger.Printf("warn: %s: %v", t.label, err)
			failures = append(failures, fmt.Sprintf("%s: %v", t.label, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("clean-build incomplete: %s", strings.Join(failures, "; "))
	}
	return nil
}

// resolveGlobalCache 按优先级解析 Zig 全局缓存目录。
//
// resolveGlobalCache resolves the Zig global cache directory from the
// explicit option, the environment, or `zig env`.
func resolveGlobalCache(opt CleanBuildOptions) (string, string, error) {
	if opt.GlobalCache != "" {
		abs, err := filepath.Abs(opt.GlobalCache)
		if err != nil {
			return "", "", err
		}
		return abs, "-global-cache", nil
	}
	if v := os.Getenv("ZIG_GLOBAL_CACHE_DIR"); v != "" {
		abs, err := filepath.Abs(v)
		if err != nil {
			return "", "", err
		}
		return abs, "ZIG_GLOBAL_CACHE_DIR", nil
	}

	out, err := exec.Command(opt.ZigExe, "env").Output()
	if err != nil {
		return "", "", fmt.Errorf("run `%s env`: %w (use -global-cache to override)", opt.ZigExe, err)
	}
	re := regexp.MustCompile(`global_cache_dir"?\s*[:=]\s*"([^"]*)"`)
	m := re.FindSubmatch(out)
	if m == nil {
		return "", "", fmt.Errorf("global_cache_dir not found in `%s env` (use -global-cache to override)", opt.ZigExe)
	}
	// Zig 的 ZON 输出会把 Windows 反斜杠转义成 \\。
	// Zig's ZON output escapes Windows backslashes as \\.
	dir := strings.ReplaceAll(string(m[1]), `\\`, `\`)
	if strings.TrimSpace(dir) == "" {
		return "", "", fmt.Errorf("global_cache_dir is empty")
	}
	return filepath.Clean(dir), "zig env", nil
}

// cleanBuildTarget 校验并删除单个目标目录。
//
// cleanBuildTarget validates and removes one target directory.
func cleanBuildTarget(path, root string, dryRun bool, lg *log.Logger) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// 目录不存在或者不是目录，直接返回 nil
	if stat, err := os.Stat(abs); err != nil || !stat.IsDir() {
		return nil
	}
	abs = filepath.Clean(abs)

	// 拒绝删除文件系统根目录、项目根目录，或包含项目根目录的父目录。
	// Refuse filesystem roots, the project root, and ancestors of the project.
	vol := filepath.VolumeName(abs)
	if abs == vol+string(os.PathSeparator) || abs == "/" || abs == filepath.Clean(root) {
		return fmt.Errorf("refuse to remove %s", abs)
	}
	if withinRoot(abs, root) {
		return fmt.Errorf("refuse to remove %s: it contains the project root", abs)
	}

	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			lg.Printf("skip %s: does not exist", abs)
			return nil
		}
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("not a directory: %s", abs)
	}

	files, bytes, err := dirUsage(abs)
	if err != nil {
		return err
	}
	if dryRun {
		lg.Printf("would remove %s (%d files, %s)", abs, files, humanSize(bytes))
		return nil
	}
	lg.Printf("removing %s (%d files, %s)", abs, files, humanSize(bytes))
	if err := forceRemoveAll(abs); err != nil {
		return err
	}
	lg.Printf("removed %s", abs)
	return nil
}
