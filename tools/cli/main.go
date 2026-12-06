// ffdeps 是修复 Zig 构建时网络依赖抓取失败的小工具。
//
// ffdeps localizes build.zig.zon network dependencies:
//   - git+https://...   -> 克隆到本地 deps/<name>，改写为 .path = "deps/<name>"
//   - https://...tar.gz -> 下载并解包到 deps/<name>，改写为 .path = "deps/<name>"
//   - 原始信息全部记录到项目根的 build.zig.zon.json
//
// 归档也必须解包成目录：Zig 只在根清单允许相对 url，下级清单里的相对
// .url 会报 invalid URI，因此统一使用 .path 依赖。
//
// 用法 / usage:
//
//	ffdeps fetch   [-root .] [-deps deps] [-proxy URL] [-force] [-keep-git] [-dry-run]
//	               [-gen name[@version]=dir ...]
//	               -gen 扫描 C/C++ 源码并生成 build.zig + build.zig.zon
//	ffdeps clean   [-root .] [-deps deps]
//	ffdeps clean-build [-root .] [-global-cache dir] [-zig zig] [-dry-run]
//	               清理 Zig 全局缓存、.zig-cache 与 zig-out
//	ffdeps reset   [-root .]      （等价于 restore）
//	ffdeps restore [-root .]
//	ffdeps list    [-root .]
//	ffdeps build   [-root .] [-state build.zig.zon.json] [name]
//	ffdeps add-script  [-root .] name command
//	ffdeps init-script [-root .]
//	ffdeps env     [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/allyourcodebase/ffmpeg/tools/internal/deps"
)

func main() {
	// 当前目录的 .env 会注入进程环境，所有子命令及子进程自动继承。
	// The .env in the current directory is applied to the process environment,
	// so every subcommand and child process inherits it.
	loadDotEnv(os.Stderr)

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "fetch":
		err = cmdFetch(os.Args[2:])
	case "clean":
		err = cmdClean(os.Args[2:])
	case "clean-build", "cleanbuild":
		err = cmdCleanBuild(os.Args[2:])
	case "reset", "restore":
		err = cmdRestore(os.Args[2:])
	case "list", "ls":
		err = cmdList(os.Args[2:])
	case "build":
		err = cmdBuildScript(os.Args[2:])
	case "add-script":
		err = cmdAddScript(os.Args[2:])
	case "init-script":
		err = cmdInitScript(os.Args[2:])
	case "env":
		err = cmdEnv(os.Args[2:])
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// loadDotEnv 读取目录下的 .env 并注入当前进程环境。
// loadDotEnv loads <dir>/.env and applies it to the process environment.
func loadDotEnv(w *os.File) {
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	vars, err := deps.LoadDotEnv(cwd)
	if err != nil {
		fmt.Fprintf(w, "warn: load %s: %v\n", deps.DotEnvPath(cwd), err)
		return
	}
	deps.ApplyEnv(vars)
}

// commonFlags 是三个子命令共享的参数。
// commonFlags are the flags shared by all subcommands.
type commonFlags struct {
	root    string
	depsDir string
	proxy   string
	zon     string
	state   string
	timeout time.Duration
}

func addCommon(fs *flag.FlagSet, cf *commonFlags) {
	cf.proxy = deps.DefaultProxy()
	fs.StringVar(&cf.root, "root", ".", "项目根目录 / project root")
	fs.StringVar(&cf.depsDir, "deps", "deps", "依赖目录，相对每个清单 / deps dir per manifest")
	fs.StringVar(&cf.proxy, "proxy", cf.proxy, "HTTP(S) 代理 / proxy URL (默认读取 http_proxy/https_proxy)")
	fs.StringVar(&cf.zon, "zon", "build.zig.zon", "清单文件名 / manifest file name")
	fs.StringVar(&cf.state, "state", "build.zig.zon.json", "状态文件名 / state file name")
	fs.DurationVar(&cf.timeout, "timeout", 10*time.Minute, "单次 git/HTTP 操作超时 / per-operation timeout")
}

func (cf *commonFlags) options(dryRun, force, keepGit bool) deps.Options {
	return deps.Options{
		Root:      cf.root,
		DepsDir:   cf.depsDir,
		Proxy:     cf.proxy,
		Force:     force,
		KeepGit:   keepGit,
		DryRun:    dryRun,
		Timeout:   cf.timeout,
		ZonName:   cf.zon,
		StateName: cf.state,
	}
}

func cmdFetch(args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ContinueOnError)
	cf := &commonFlags{}
	addCommon(fs, cf)
	force := fs.Bool("force", false, "重新下载已存在的依赖 / re-download existing deps")
	keepGit := fs.Bool("keep-git", false, "保留克隆目录的 .git / keep .git directories")
	dryRun := fs.Bool("dry-run", false, "只打印计划，不下载不写文件 / plan only")
	var gens genFlags
	fs.Var(&gens, "gen", "扫描 C/C++ 生成 Zig 包并记录到 state：name[@version][=dir]（可重复；省略 dir 时在依赖本地化目录生成；省略 -gen 时使用已记录参数）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// Ctrl+C 可取消整个递归过程；单次操作超时由 HTTP Client 与 cloneGit 控制。
	// Ctrl+C cancels the whole run; per-operation timeouts are enforced below.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opt := cf.options(*dryRun, *force, *keepGit)
	opt.Generate = gens
	return deps.Fetch(ctx, opt)
}

// genFlags 收集可重复的 -gen 参数。
// genFlags collects repeated -gen flags.
type genFlags []deps.GenSpec

func (g *genFlags) String() string {
	parts := make([]string, 0, len(*g))
	for _, s := range *g {
		v := s.Name
		if s.Version != "" {
			v += "@" + s.Version
		}
		if s.Dir != "" {
			v += "=" + s.Dir
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, ",")
}

func (g *genFlags) Set(v string) error {
	left, dir := v, ""
	if eq := strings.LastIndexByte(v, '='); eq >= 0 {
		if eq == 0 || eq == len(v)-1 {
			return fmt.Errorf("invalid -gen %q, want name[@version][=dir]", v)
		}
		left, dir = v[:eq], v[eq+1:]
	}
	name, version := left, ""
	if at := strings.LastIndexByte(left, '@'); at > 0 {
		name, version = left[:at], left[at+1:]
	}
	if name == "" {
		return fmt.Errorf("invalid -gen %q: empty package name", v)
	}
	*g = append(*g, deps.GenSpec{Name: name, Version: version, Dir: dir})
	return nil
}

// cmdClean 删除本地 deps 目录，保留状态文件。
// cmdClean removes the local deps directory but keeps the state file.
func cmdClean(args []string) error {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	cf := &commonFlags{}
	addCommon(fs, cf)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return deps.Clean(cf.options(false, false, false))
}

// cmdCleanBuild 清理 Zig 全局缓存、项目 .zig-cache 与 zig-out。
// cmdCleanBuild removes the Zig global cache, .zig-cache and zig-out.
func cmdCleanBuild(args []string) error {
	fs := flag.NewFlagSet("clean-build", flag.ContinueOnError)
	root := fs.String("root", ".", "项目根目录 / project root")
	globalCache := fs.String("global-cache", "", "Zig 全局缓存目录；默认读取 ZIG_GLOBAL_CACHE_DIR 或 `zig env` / explicit global cache directory")
	zigExe := fs.String("zig", "zig", "zig 可执行文件 / zig executable")
	dryRun := fs.Bool("dry-run", false, "只打印计划，不删除文件 / plan only")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return deps.CleanBuild(deps.CleanBuildOptions{
		Root:        *root,
		GlobalCache: *globalCache,
		ZigExe:      *zigExe,
		DryRun:      *dryRun,
	})
}

func cmdRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	cf := &commonFlags{}
	addCommon(fs, cf)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return deps.Restore(cf.options(false, false, false))
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	cf := &commonFlags{}
	addCommon(fs, cf)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return deps.List(cf.options(false, false, false))
}

// cmdBuildScript 执行 build.zig.zon.json 中的 scripts[name]。
// cmdBuildScript runs scripts[name] from build.zig.zon.json.
func cmdBuildScript(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	root := fs.String("root", ".", "项目根目录 / project root")
	state := fs.String("state", "build.zig.zon.json", "状态文件名 / state file name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: zigdeps build [-root .] [-state build.zig.zon.json] [name]")
	}
	name := "default"
	if fs.NArg() == 1 {
		name = fs.Arg(0)
	}
	return deps.RunScript(deps.Options{Root: *root, StateName: *state}, name)
}

// cmdAddScript 向 scripts 追加一条命令。
// cmdAddScript appends one command to a scripts entry.
func cmdAddScript(args []string) error {
	fs := flag.NewFlagSet("add-script", flag.ContinueOnError)
	root := fs.String("root", ".", "项目根目录 / project root")
	state := fs.String("state", "build.zig.zon.json", "状态文件名 / state file name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: zigdeps add-script [-root .] name command")
	}
	return deps.AddScript(deps.Options{Root: *root, StateName: *state}, fs.Arg(0), fs.Arg(1))
}

// cmdInitScript 写入默认的跨平台构建命令。
// cmdInitScript writes the default cross-platform build commands.
func cmdInitScript(args []string) error {
	fs := flag.NewFlagSet("init-script", flag.ContinueOnError)
	root := fs.String("root", ".", "项目根目录 / project root")
	state := fs.String("state", "build.zig.zon.json", "状态文件名 / state file name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: zigdeps init-script [-root .]")
	}
	return deps.InitScripts(deps.Options{Root: *root, StateName: *state})
}

// kvFlags 收集可重复的 -a KEY=VALUE 参数。
// kvFlags collects repeated -a KEY=VALUE flags.
type kvFlags []deps.EnvKV

func (f *kvFlags) String() string {
	parts := make([]string, 0, len(*f))
	for _, kv := range *f {
		parts = append(parts, kv.Key+"="+kv.Value)
	}
	return strings.Join(parts, ",")
}

func (f *kvFlags) Set(v string) error {
	key, value, ok := strings.Cut(v, "=")
	key = strings.TrimSpace(key)
	if !ok || key == "" || strings.ContainsAny(key, " \t") {
		return fmt.Errorf("invalid -a %q, want KEY=VALUE", v)
	}
	*f = append(*f, deps.EnvKV{Key: key, Value: value})
	return nil
}

// cmdEnv 管理并列出 .env 与系统环境变量。
// cmdEnv updates .env and lists the merged environment.
func cmdEnv(args []string) error {
	fs := flag.NewFlagSet("env", flag.ContinueOnError)
	var add kvFlags
	fs.Var(&add, "a", "新增或更新 .env 变量 KEY=VALUE（可重复）/ add or update KEY=VALUE")
	listShort := fs.Bool("l", false, "列出环境变量（含 .env 与 zig env）/ list variables")
	listLong := fs.Bool("list", false, "同 -l / same as -l")
	format := fs.String("format", "txt", "输出格式：txt|json|yaml|toml / output format")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: zigdeps env [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]")
	}
	list := *listShort || *listLong
	if len(add) == 0 && !list {
		return fmt.Errorf("usage: zigdeps env -a KEY=VALUE ... | zigdeps env -l [--format txt|json|yaml|toml]")
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if len(add) > 0 {
		path, err := deps.UpsertDotEnv(cwd, add)
		if err != nil {
			return err
		}
		fmt.Printf("updated %d variable(s) in %s\n", len(add), path)
	}
	if list {
		vars, err := deps.EnvSnapshot(cwd, "zig")
		if err != nil {
			fmt.Fprintf(os.Stderr, "warn: %v\n", err)
		}
		out, err := deps.FormatEnv(vars, *format)
		if err != nil {
			return err
		}
		fmt.Print(out)
	}
	return nil
}

func usage() {
	fmt.Fprint(os.Stderr, `ffdeps - 本地化 Zig 项目的网络依赖 / localize Zig network dependencies

用法 / usage:
  ffdeps fetch   [flags]   下载并改写 build.zig.zon（默认）
  ffdeps clean   [flags]   删除本地 deps 目录（保留状态文件）
  ffdeps clean-build [flags] 清理 Zig 全局缓存、.zig-cache 与 zig-out
  ffdeps reset   [flags]   根据 build.zig.zon.json 恢复原始清单（同 restore）
  ffdeps restore [flags]   根据 build.zig.zon.json 恢复原始清单
  ffdeps list    [flags]   查看当前依赖状态
  ffdeps build   [flags] [name]       执行 scripts[name]（默认 default）
  ffdeps add-script [flags] name command  向 scripts 追加命令
  ffdeps init-script [flags]          写入默认跨平台构建命令
  ffdeps env     [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]
                           更新 .env / 列出系统环境变量与 zig env
  ffdeps help              显示本帮助

通用参数 / common flags:
  -root string      项目根目录，默认 "." / project root
  -deps string      每个清单下的依赖目录，默认 "deps"
  -proxy string     HTTP(S) 代理；默认读取 http_proxy / https_proxy
  -zon string       清单文件名，默认 "build.zig.zon"
  -state string     状态文件名，默认 "build.zig.zon.json"
  -timeout duration 单次操作超时，默认 10m

fetch 专用参数 / fetch-only flags:
  -force       删除并重新下载已存在的依赖
  -keep-git    保留克隆目录的 .git
  -dry-run     只打印计划，不写文件

clean-build 专用参数 / clean-build-only flags:
  -global-cache string  显式指定 Zig 全局缓存目录
  -zig string           zig 可执行文件，默认 "zig"
  -dry-run              只打印计划，不删除文件

build / add-script / init-script 参数:
  -root string   项目根目录，默认 "."
  -state string  状态文件名，默认 "build.zig.zon.json"

scripts 支持三种形式 / scripts accept three forms:
  "key": "command"                      单条命令
  "key": ["cmd 1", "cmd 2"]             顺序执行
  "key": {"子命令": "cmd", "另一个": "cmd"}  并发执行
命令中的 $env:NAME 与 ${NAME} 会在执行前替换为环境变量。

.env:
  当前目录的 .env 会自动注入进程环境（子进程继承）；build 还会读取
  -root 目录的 .env。env -a 会创建或更新当前目录的 .env。
  The .env in the current directory is injected automatically; build also
  loads the -root directory's .env.

示例 / examples:
  $env:https_proxy = "http://127.0.0.1:63378"
  ffdeps fetch -root . -proxy $env:https_proxy
  ffdeps fetch -root . -dry-run
  ffdeps restore -root .
  ffdeps init-script -root .
  ffdeps add-script -root . test 'echo ${HOME}'
  ffdeps build -root . default
`)
}
