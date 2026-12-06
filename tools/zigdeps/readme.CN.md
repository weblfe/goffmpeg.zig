# zigdeps

`zigdeps` 是一个独立的 Go 小工具，用于 Zig 项目：本地化 `build.zig.zon` 中的
网络依赖、为普通 C/C++ 源码树生成 Zig 包、自动加载 `.env`，并执行跨平台构建脚本。

## 目录结构

- `main.go` — 命令行入口（`fetch`、`clean`、`build`、`env` 等）。
- `internal/deps` — 依赖本地化、代码生成、脚本与 `.env`。
- `internal/zon` — 用于改写清单的轻量 ZON 解析/编辑。

## 编译

```powershell
cd tools\zigdeps
go build -o ..\..\zigdeps.exe .
```

## 测试

```powershell
cd tools\zigdeps
go test ./...
```

可交叉编译到三个主要平台：

```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; go build -o "$env:TEMP\zigdeps-linux" .
Remove-Item Env:GOOS,Env:GOARCH

$env:GOOS="darwin"; $env:GOARCH="arm64"; go build -o "$env:TEMP\zigdeps-darwin" .
Remove-Item Env:GOOS,Env:GOARCH
```

## 命令

```text
zigdeps fetch   [-root .] [-deps deps] [-proxy URL] [-timeout 10m]
                [-force] [-keep-git] [-dry-run]
                [-gen name[@version][=dir] ...]
zigdeps clean   [-root .]
zigdeps clean-build [-root .] [-global-cache dir] [-zig zig] [-dry-run]
zigdeps build   [-root .] [-state build.zig.zon.json] [name]
zigdeps add-script  [-root .] name command
zigdeps init-script [-root .]
zigdeps reset   [-root .]      # 等价于 restore
zigdeps restore [-root .]
zigdeps list    [-root .]
zigdeps env     [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]
```

## 环境变量（.env）

启动时读取当前目录的 `.env` 并注入进程环境，依赖下载、脚本及其他子进程都会
继承；`build` 还会读取 `-root` 目录的 `.env`。

```powershell
# 创建 .env，或就地更新已有键
.\zigdeps.exe env -a ZIG_GLOBAL_CACHE_DIR=.zig-global
.\zigdeps.exe env -a https_proxy=http://127.0.0.1:63378

# 列出进程环境、zig env 与 .env 合并后的变量
.\zigdeps.exe env -l --format json
```

`--format` 支持 `txt`（默认）、`json`、`yaml` 和 `toml`。

## 构建脚本

`build.zig.zon.json` 可以包含 `scripts` 对象；值可以是字符串、数组（顺序执行）
或命名子命令对象（并发执行）。执行前会展开 `$env:NAME`、`${NAME}` 和
`$zigdeps$`，结束时会打印总执行耗时。

```powershell
.\zigdeps.exe init-script
.\zigdeps.exe build
.\zigdeps.exe build package
```

## 更多

完整命令参考以及 zigdeps 在 FFmpeg 构建中的用法，见仓库的
[readme.CN.md](../../readme.CN.md)。
