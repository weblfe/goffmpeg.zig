// Package deps 负责把 build.zig.zon 中的网络依赖本地化。
//
// Package deps localizes network dependencies declared in build.zig.zon. Git
// dependencies (git+https://...) are cloned into the project's deps directory
// and rewritten to path dependencies; plain HTTP(S) archives are downloaded and
// rewritten to local tarball URLs. Every original value is recorded in
// build.zig.zon.json so the rewrite can be audited or reverted.
package deps

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Options 控制一次本地化操作的行为。
// Options controls one localization run.
type Options struct {
	// Root 是 Zig 项目根目录（包含 build.zig.zon）。
	// Root is the Zig project root containing build.zig.zon.
	Root string

	// DepsDir 是相对项目根的依赖目录，默认 "deps"。
	// DepsDir is the dependency directory relative to a manifest, default "deps".
	DepsDir string

	// Proxy 是 HTTP(S) 代理，例如 http://127.0.0.1:63378。
	// Proxy is the HTTP(S) proxy used by git and archive downloads.
	Proxy string

	// Force 为 true 时会删除并重新下载已存在的依赖。
	// Force re-downloads dependencies that already exist.
	Force bool

	// KeepGit 为 true 时保留克隆目录中的 .git。
	// KeepGit keeps the .git directory of cloned repositories.
	KeepGit bool

	// DryRun 只打印计划，不下载、不写文件。
	// DryRun only prints the plan; nothing is downloaded or written.
	DryRun bool

	// Timeout 是单次 HTTP/git 操作超时，默认 10 分钟。
	// Timeout is the per-operation timeout, default 10 minutes.
	Timeout time.Duration

	// ZonName 是清单文件名，默认 build.zig.zon。
	// ZonName is the manifest file name, default build.zig.zon.
	ZonName string

	// StateName 是记录原始依赖信息的 JSON 文件名，默认 build.zig.zon.json。
	// StateName is the JSON file recording original dependency values.
	StateName string

	// Generate 列出需要通过扫描 C/C++ 源码自动生成 build.zig/build.zig.zon
	// 的目录；由 `fetch -gen name[@version]=dir` 填充。
	// Generate lists C/C++ trees for which fetch should generate a Zig package.
	Generate []GenSpec

	// Logger 用于输出进度；为空时输出到 stderr。
	// Logger receives progress output; defaults to stderr.
	Logger *log.Logger
}

// Normalize 补全默认值并校验路径。
// Normalize fills in defaults and validates paths.
func (o *Options) Normalize() error {
	if o.Root == "" {
		o.Root = "."
	}
	abs, err := filepath.Abs(o.Root)
	if err != nil {
		return fmt.Errorf("resolve root: %w", err)
	}
	o.Root = abs

	if o.DepsDir == "" {
		o.DepsDir = "deps"
	}
	o.DepsDir = filepath.ToSlash(filepath.Clean(o.DepsDir))
	if filepath.IsAbs(o.DepsDir) || o.DepsDir == ".." || strings.HasPrefix(o.DepsDir, "../") {
		return fmt.Errorf("deps dir must stay inside the project: %q", o.DepsDir)
	}

	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Minute
	}
	if o.ZonName == "" {
		o.ZonName = "build.zig.zon"
	}
	if o.StateName == "" {
		o.StateName = "build.zig.zon.json"
	}
	if o.Logger == nil {
		o.Logger = log.New(os.Stderr, "[deps] ", 0)
	}
	return nil
}

// ZonPath 返回项目根目录下的 build.zig.zon 绝对路径。
// ZonPath returns the absolute path of the root manifest.
func (o *Options) ZonPath() string {
	return filepath.Join(o.Root, filepath.FromSlash(o.ZonName))
}

// StatePath 返回项目根目录下的 build.zig.zon.json 绝对路径。
// StatePath returns the absolute path of the state file.
func (o *Options) StatePath() string {
	return filepath.Join(o.Root, o.StateName)
}

// DefaultProxy 从常见环境变量中读取代理配置。
// DefaultProxy reads the proxy from the usual environment variables.
func DefaultProxy() string {
	for _, key := range []string{
		"https_proxy", "HTTPS_PROXY",
		"http_proxy", "HTTP_PROXY",
		"all_proxy", "ALL_PROXY",
	} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	return ""
}
