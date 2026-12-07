# 为 Zig 打包的 FFmpeg

这是 [ffmpeg](https://ffmpeg.org/) 的 fork，使用 Zig 打包。无关文件已删除，
构建系统已替换为 `build.zig`。

没有系统依赖，构建本包唯一需要的是 [Zig](https://ziglang.org/download/)。

同时通过 `av` 模块提供 Zig API 绑定，用法示例见 `doc/examples`。

## 使用

```
zig fetch --save=ffmpeg https://github.com/allyourcodebase/ffmpeg/archive/refs/tags/7.0.1-5.tar.gz
```

```zig
// build.zig
const ffmpeg_dep = b.dependency("ffmpeg", .{.target = target, .optimize = optimize});
```

任选一种：

- 只链接 ffmpeg：

  ```zig
  exe.root_module.linkLibrary(ffmpeg_dep.artifact("ffmpeg"));
  ```
- 通过 `@import("ffmpeg")` 使用 Zig 绑定：

  ```zig
  exe.root_module.addImport("ffmpeg", ffmpeg_dep.module("av"));
  ```

## 与上游的差异

* 同时产出动态库（`ffmpeg` / `ffmpeg.dll`、`libffmpeg.so`、
  `libffmpeg.dylib`）和静态库（`ffmpeg_static`）。
* 不提供 ffmpeg 命令行工具。如有需要可以再添加。
* 不提供文档、测试和工具。
* 本包会启用目标平台支持的全部功能，不暴露选择编解码器/封装格式的配置项。
* 外部库集成集合是固定的。

## 包含的外部库

* [x] libmp3lame
* [x] libvorbis
* [x] libogg
* [x] x264（H.264 编码器；解码使用 FFmpeg 原生 H.264 解码器）
* [x] zlib

可以按需继续添加。

## zigdeps（tools/zigdeps）

`tools/zigdeps` 是一个独立的 Go 小项目，会编译出 `zigdeps.exe`，用于：

- 下载 `build.zig.zon` 中声明的网络依赖；
- 把依赖改写为本地 `deps/` 路径；
- 将原始值记录到 `build.zig.zon.json`；
- 为普通 C/C++ 源码目录自动生成 Zig 包；
- 加载 `.env` 并执行构建脚本。

`tools/zigdeps` 是独立的 Go 模块，因此需要在该目录内编译：

```powershell
cd tools\zigdeps
go build -o ..\..\zigdeps.exe .
```

> 在仓库根目录执行 `go build ./tools/zigdeps` 不可用：根目录没有 `go.mod`。

### 为什么单独做一个 Go 工具

在代理环境下，Zig 自带的 `zig fetch` 并不稳定：TLS 握手经常超时、连接时断时续。
因此 zigdeps 改用 Go 标准库的 TLS/HTTP 客户端下载依赖，在该环境下更稳定。为了
通用性，没有为各平台分别构建辅助程序或脚本；选用 Go 是因为它天然跨平台，并且
本项目已经使用 Go（`tests/goffmpeg`）。

### 快速开始

```powershell
cd tools\zigdeps
go build -o ..\..\zigdeps.exe .
cd ..\..

# 可选：通过 HTTP 代理下载依赖
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy

# 下载并本地化依赖，同时生成 x264 的 Zig 包
.\zigdeps.exe fetch -root . -gen "x264@0.165.0"

# 写入默认构建脚本并执行
.\zigdeps.exe init-script -root .
.\zigdeps.exe build -root .
```

`zigdeps` 启动时会自动加载当前目录的 `.env`，因此代理等变量可以直接写在
`.env` 里，不必在每个 shell 中设置。

`init-script` 会把四条构建命令写入 `scripts.default`；`build` 不带脚本名时默认
执行该脚本，所以上面的单条 `build` 命令会依次产出 Windows、Linux、macOS 库到
`zig-out/<平台>/` 下。

### 命令

```text
zigdeps fetch   [-root .] [-deps deps] [-proxy URL] [-timeout 10m]
                [-force] [-keep-git] [-dry-run]
                [-gen name[@version][=dir] ...]
zigdeps clean   [-root .]
zigdeps clean-build [-root .] [-global-cache dir] [-zig zig] [-dry-run]
zigdeps build   [-root .] [-state build.zig.zon.json] [name]
zigdeps add-script  [-root .] [-state build.zig.zon.json] name command
zigdeps init-script [-root .] [-state build.zig.zon.json]
zigdeps reset   [-root .]      # 等价于 restore
zigdeps restore [-root .]
zigdeps list    [-root .]
zigdeps env     [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]
```

`build.zig.zon.json` 保存原始依赖条目、`-gen` 参数，以及 `build` 使用的
`scripts`。

### 依赖本地化

```powershell
# 如默认网络不可达，可使用系统 HTTP 代理
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy

.\zigdeps.exe fetch -root .
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
```

> 首次检出本仓库时，请先执行快速开始中的
> `zigdeps fetch -root . -gen "x264@0.165.0"` 步骤再构建。x264 上游没有 Zig
> 包清单，zigdeps 会把它下载到 `deps/x264` 并生成 `build.zig` / `build.zig.zon`。

- `git+https://...` 依赖会克隆到 `deps/<name>`。
- HTTP(S) 归档会下载并解包到 `deps/<name>`。
- 两类依赖都会改写为 `.path` 依赖。
- 原始 URL、hash 和依赖结构体原文记录在 `build.zig.zon.json`。
- 如果本地化的 `.path` 目标丢失（例如删除了 `deps/`），`fetch` 会依据
  `build.zig.zon.json` 中记录的原始 URL 自动恢复，然后再生成 Zig 包。

常用参数：

- `-dry-run` 只打印计划，不下载、不改写文件。
- `-force` 重新下载已存在的依赖。
- `-keep-git` 保留克隆依赖中的 `.git` 目录。
- `-timeout` 修改单次操作超时时间（默认 `10m`）。

### 清理与还原

```powershell
.\zigdeps.exe clean   -root .   # 删除 deps/，保留状态文件
.\zigdeps.exe reset   -root .   # 把 build.zig.zon 还原为原始 URL
.\zigdeps.exe restore -root .   # 与 reset 相同
.\zigdeps.exe list    -root .   # 查看当前映射与 -gen 记录
```

`clean` 只删除生成的依赖内容；`build.zig.zon` 保持远程形式，之后的 `fetch`
会重新下载依赖并重建派生的 Zig 包。

`clean-build` 会清理所有可由全新构建重新生成的内容：

```powershell
.\zigdeps.exe clean-build -root . -dry-run   # 预览
.\zigdeps.exe clean-build -root .
```

- Zig 全局缓存：优先 `-global-cache`，其次 `ZIG_GLOBAL_CACHE_DIR`，最后从
  `zig env` 的 `global_cache_dir` 读取。
- `<root>\.zig-cache`
- `<root>\zig-out`

它会拒绝删除项目根目录或任何包含项目根目录的上级目录。

### 构建脚本

`build.zig.zon.json` 可以包含 `scripts` 对象。key 是任意非空名称，值支持三种形式：

```json
{
  "scripts": {
    "single": "zig build -Doptimize=ReleaseFast",
    "ordered": [
      "zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast",
      "echo done"
    ],
    "parallel": {
      "windows": "zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast",
      "linux": "zig build -Dtarget=x86_64-linux-gnu -Doptimize=ReleaseFast"
    }
  }
}
```

- **字符串**：单条命令。
- **数组**：按顺序执行，遇到失败立即停止。
- **对象**：命名子命令并发执行。

命令在项目根目录通过平台 shell 执行。执行前会把 `$env:NAME` 和 `${NAME}`
替换为环境变量；变量缺失时打印警告并替换为空字符串。`$zigdeps$` 会替换为
当前 `zigdeps` 可执行文件的绝对路径（路径含空格时自动加引号），因此脚本可以
再次调用 zigdeps。`$zigdeps$` 两侧不要再加引号。在 PowerShell 中建议使用
单引号，避免变量被 PowerShell 提前展开。

```powershell
.\zigdeps.exe init-script -root .              # 写入 scripts.default
.\zigdeps.exe add-script -root . package 'zig build -Doptimize=ReleaseFast'
.\zigdeps.exe build -root .                    # 执行 scripts.default
.\zigdeps.exe build -root . package            # 执行 scripts.package
```

`init-script` 会在 `scripts.default` 中写入四条跨平台构建命令：

```text
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast --prefix zig-out/windows-x86_64-gnu
zig build -Dtarget=x86_64-linux-gnu  -Doptimize=ReleaseFast --prefix zig-out/linux-x86_64
zig build -Dtarget=x86_64-macos      -Doptimize=ReleaseFast --prefix zig-out/macos-x86_64
zig build -Dtarget=aarch64-macos     -Doptimize=ReleaseFast --prefix zig-out/macos-aarch64
```

`.\zigdeps.exe build -root .` 会执行 `scripts.default`（脚本名为 `default` 时可
省略），一次顺序构建出全部四个库。`add-script` 会追加到已有的字符串或数组；
对象形式需要手动编辑。

顺序执行的输出：

```text
[default] (1/4) zig build -Dtarget=x86_64-windows-gnu ...
[default][zig build -Dtarget=x86_64-windows-gnu ...]
...
[default] completed 4 command(s) in 12.3s
```

最后一行会打印总执行耗时；失败时也会带上耗时。

并发对象会先打印 `[key][子命令]`，全部结束后统一输出各自捕获的结果。

### 环境变量（.env）

zigdeps 启动时读取当前目录的 `.env` 并注入进程环境，依赖下载（git/HTTP）、
脚本命令等所有子进程都会继承。`build` 还会额外读取 `-root` 目录的 `.env`。

```powershell
# 创建 .env；已存在的键就地更新，其余行保持不变
.\zigdeps.exe env -a ZIG_GLOBAL_CACHE_DIR=.zig-global
.\zigdeps.exe env -a https_proxy=http://127.0.0.1:63378

# 列出进程环境、.env 与 `zig env` 合并后的变量
.\zigdeps.exe env -l
.\zigdeps.exe env -l --format json
.\zigdeps.exe env -l --format yaml
.\zigdeps.exe env -l --format toml
```

- `-a KEY=VALUE` 可重复。`.env` 不存在时创建；已存在的键就地更新，注释、顺序和
  其他键值保持不变。
- `-l` / `--list` 按“进程环境 → `zig env` → `.env`”合并（`.env` 优先级最高），
  默认逐行输出 `key=value`。
- `--format` 支持 `txt`（默认）、`json`、`yaml`（或 `yml`）和 `toml`。

### 从 C/C++ 源码生成 Zig 包

```powershell
# 从项目外的源码目录生成
.\zigdeps.exe fetch -root . -gen "mylib@1.0.0=third_party/mylib"
```

`-gen name[@version]` 会把依赖标记为需要生成：依赖下载并解包后，`zigdeps`
在其本地化目录（`deps/<name>`）中写入 `build.zig` 与 `build.zig.zon`。
如果源码已经存在于外部目录，可使用可选的 `=dir` 形式。

- 按源码目录的第一级分量自动分组；
- 递归解析 `#include`，为每组生成独立的 include 路径（用于同名头文件冲突）；
- 跳过 `test/`、`example/`、`build/`、`console/` 以及各架构专用目录；
- 把 `api/` 或 `include/` 下的公开头文件安装给依赖方；
- 自动生成合法的 Zig 包 fingerprint；
- 生成规则参考 [zigc](https://github.com/nathanjmorton/zigc)：
  - `.c` 使用 `-std=gnu11`，C++（`.cc/.cpp/.cxx/.c++`）使用
    `-std=gnu++17`，两套编译参数独立；
  - 按文件扩展名选择参数，混合 C/C++ 项目也能正确构建；
  - `freestanding` 目标自动关闭 libc 与 libc++；
  - 每个翻译单元单独生成 object，兼容 COFF 链接器。

生成参数会写入 `build.zig.zon.json` 的 `generate` 字段，之后无需重复传
`-gen`：

```powershell
.\zigdeps.exe fetch -root .   # 复用已记录的生成参数
```

## 为 Linux / macOS / Windows 编译动态库

### 工具依赖

| 依赖 | 说明 |
| --- | --- |
| Zig | 0.18.0-dev（实测 `0.18.0-dev.1452+1261d08ff`），不需要系统 C/C++ 编译器。 |
| Git + 网络 | 首次构建会抓取 Zig 包依赖；可先用 `zigdeps fetch` 本地化，便于离线构建。 |
| NASM | 作为 Zig 包依赖由 Zig 自动构建，无需系统安装 NASM。 |
| 代理 | 直连 GitHub / Codeberg 受限时设置 `https_proxy` / `http_proxy`。 |
| Shell | 示例使用 PowerShell，其它 shell 同理。 |

### 命令

```powershell
# Windows x86_64（GNU ABI，产出 ffmpeg.dll）
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast

# Linux x86_64（glibc）
zig build -Dtarget=x86_64-linux-gnu -Doptimize=ReleaseFast --prefix zig-out/linux-x86_64

# macOS Apple Silicon
zig build -Dtarget=aarch64-macos -Doptimize=ReleaseFast --prefix zig-out/macos-aarch64

# macOS Intel
zig build -Dtarget=x86_64-macos -Doptimize=ReleaseFast --prefix zig-out/macos-x86_64
```

可选的依赖本地化（避免 `zig build` 期间访问网络）：

```powershell
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy
.\zigdeps.exe fetch -root .
```

### 产物

| 平台 | 动态库 | 静态库 | 可执行文件 |
| --- | --- | --- | --- |
| Windows | `zig-out/bin/ffmpeg.dll` + `zig-out/lib/ffmpeg.lib` | `ffmpeg_static.lib` | `show_metadata_{c,static,zig}.exe` |
| Linux | `zig-out/linux-x86_64/lib/libffmpeg.so` | `libffmpeg_static.a` | `show_metadata_{c,static,zig}` |
| macOS | `libffmpeg.dylib` | `libffmpeg_static.a` | `show_metadata_{c,static,zig}` |

公开头文件安装到 `include/`。调试构建使用 `-Doptimize=Debug` 并指定独立的
`--prefix`，例如 `--prefix zig-out/debug`。

### 说明

- 所有 `libav*` 库会合并为一个动态库。
- ELF 目标使用 `ffmpeg.map` 把内部符号本地化（等价 `-Wl,-Bsymbolic`），并为
  x86 汇编定义 `PIC`。
- `neontest.c` 已禁用，因为它依赖仅测试使用的 `--wrap` 链接参数。
- 交叉编译产物不能在构建主机上直接运行：Linux 可用 WSL 测试，macOS 需要真机。

快速验证：

```powershell
# Windows
.\zig-out\bin\show_metadata_c.exe .\sample.mp4

# Linux（WSL）
LD_LIBRARY_PATH=zig-out/linux-x86_64/lib \
  ./zig-out/linux-x86_64/bin/show_metadata_c /mnt/c/path/sample.mp4
```

## 从 Go 调用库（tests/goffmpeg）

`tests/goffmpeg` 是一个独立的 Go 测试程序，通过 C ABI 使用
[purego](https://github.com/ebitengine/purego) 调用构建出的库。它不使用 cgo，
因此可以直接加载预编译的 `ffmpeg.dll` / `libffmpeg.so`。

### 编译与运行

```powershell
cd tests\goffmpeg
go build -o goffmpeg.exe .\cmd\

# 视频 + JPEG + PNG 全量测试
.\goffmpeg.exe -dll ..\..\..\zig-out\bin\ffmpeg.dll -mode all

# 仅视频，自定义码率与宽度
.\goffmpeg.exe -mode video -video <input.mp4> -bitrate 800000 -max-width 1280

# 仅图片
.\goffmpeg.exe -mode image -image <input.jpg> -quality 8 -png-level 9

# 压缩素材目录下所有图片/视频（递归）
.\goffmpeg.exe --all -mode all
.\goffmpeg.exe --all -mode video -media-dir <dir> -out <outdir>
.\goffmpeg.exe --all -mode image -media-dir <dir> -out <outdir>

# 打印动态库版本后退出
.\goffmpeg.exe -version
```

`--all` 会递归遍历 `-media-dir`，压缩目录下所有受支持的文件，而不是只挑
最小的一个；`-mode` 用于筛选类型（`video`、`image` 或 `all`）。输出在
`-out` 下保留相对目录结构，并自动跳过文件名以 `_compressed` 结尾的文件和
输出目录本身，因此可以安全地重复运行。

`-version` 会输出动态库路径、`av_version_info()` 返回的上游 FFmpeg 版本
（例如 `n8.1.1`），以及 `avbuild_version_info()` 返回的整体构建版本；
后者与 `build.zig.zon` 中的 `version` 保持同步。

Linux / macOS：

```powershell
$Env:GOOS = "linux"; $Env:GOARCH = "amd64"
go build -o ffmpegtest_linux .\cmd\ffmpegtest
Remove-Item Env:GOOS, Env:GOARCH
# macOS 使用 GOOS=darwin GOARCH=arm64（Intel 用 amd64）。

# 在 WSL 中
LD_LIBRARY_PATH=/path/to/zig-out/linux-x86_64/lib \
  ./ffmpegtest_linux -dll /path/to/zig-out/linux-x86_64/lib/libffmpeg.so -mode all
```

常用参数：`-media-dir`（素材目录）、`-out`（输出目录）、`-max-width`、
`-bitrate`、`-quality`（JPEG 1..31）、`-png-level`（0..9）、`-log-level`。

动态库查找优先级为：`-dll` 参数最高；省略时依次检查 `FFMPEG_LIB`、旧名
`FFMPEG_DLL`，最后自动在 `zig-out/`（含各平台 `--prefix` 子目录，如
`zig-out/windows-x86_64-gnu/bin/`、`zig-out/linux-x86_64/lib/`）下查找当前平台的
动态库：Windows 为 `ffmpeg.dll`，Linux 为 `libffmpeg.so`，macOS 为
`libffmpeg.dylib`。

素材目录的优先级为：`-media-dir`、`GOFFMPEG_MEDIA_DIR`，都未设置时默认为当前
目录（`.`）。

| 环境变量 | 用途 |
| --- | --- |
| `FFMPEG_LIB` | 动态库路径（推荐名称） |
| `FFMPEG_DLL` | `FFMPEG_LIB` 的旧名，仍然兼容 |
| `GOFFMPEG_MEDIA_DIR` | 默认测试素材目录（扫描 MP4/JPEG/PNG 输入） |

### 自动加载 `.env`

程序启动时会先加载 `.env`，读取顺序为：仓库根（向上查找 `build.zig`）、可执行
文件所在目录、当前工作目录。后加载的文件覆盖先前的同名变量，因此当前目录优先级
最高。

加载到的变量会注入进程环境，所以 `FFMPEG_LIB`、`FFMPEG_DLL`、
`GOFFMPEG_MEDIA_DIR` 都可以直接写在 `.env` 里，无需在每个 shell 中设置。支持空行、
`#` 注释、可选的 `export` 前缀以及单/双引号包裹的值。示例
`tests/goffmpeg/.env`：

```dotenv
GOFFMPEG_MEDIA_DIR=C:\media\videos
FFMPEG_DLL=C:\path\to\zig-out\windows-x86_64-gnu\bin\ffmpeg.dll
```

### 调用示例

```go
api, err := ffmpeg.Open(`..\..\..\zig-out\bin\ffmpeg.dll`)
if err != nil {
    log.Fatal(err)
}
defer api.Close()

video, err := api.CompressVideo(inputMP4, outputMP4, ffmpeg.VideoOptions{
    MaxWidth: 1280,
    Bitrate:  800000,
})
if err != nil {
    log.Fatal(err)
}

image, err := api.CompressImage(inputJPEG, outputJPEG, ffmpeg.ImageOptions{
    Quality:             8, // MJPEG 量化参数
    PNGCompressionLevel: 9, // PNG 输出时使用
})
```

### 原理

- **符号绑定**：`purego.RegisterFunc` 把 C 函数指针绑定到 Go 函数变量。
  Windows 使用 `LoadLibrary` / `GetProcAddress`；Linux/macOS 使用
  `purego.Dlopen` / `Dlsym`。
- **结构体访问**：同一 ABI 下 FFmpeg 的结构体布局是稳定的。测试程序使用的
  偏移来自 `layout/probe.c`（`AVFrame`、`AVPacket`、`AVCodecContext`、
  `AVFormatContext`、`AVStream`），通过 `unsafe.Pointer` 读写。
- **视频链路**：`avformat_open_input` → `avformat_find_stream_info` →
  `avcodec_send_packet` / `avcodec_receive_frame` 解码 → `sws_scale` →
  `libx264` 编码 → `av_interleaved_write_frame` 写入 MP4；音频只做
  remux，不重新编码。
- **图片链路**：按文件魔数识别格式；JPEG 使用 `mjpeg` + `YUVJ420P`，PNG 使用
  `png` + `RGB24`/`RGBA` 和 `compression_level`；编码后的 packet 直接写成
  `.jpg` / `.png` 文件。
- **时间戳**：在 Go 中用 `math/big` 重新实现 `av_rescale_q`，避免通过 purego
  按值传递结构体。
- **限制**：视频输出固定为 `libx264` 的 H.264；音频仅 remux；图片输出为
  JPEG 或 PNG；本仓库不包含官方 `ffmpeg` 命令行前端。

## 更新流程

上游发布新 FFmpeg 版本时，按以下步骤更新本包。

1. 把新 tag 合并进 main，冲突文件用上游文件替换。以下三类例外需要保留：
   * 本包已删除的文件继续保持删除；上游在 `doc/`、`tests/`、`tools/` 或任何
     `Makefile` 下新增的文件也删除。
   * `README.md` 和 `.gitignore` 使用本包的版本，不用 ffmpeg 的。
   * `libavcodec/bsf`、`libavcodec/hevc`、`libavcodec/opus` 下的源码通过
     `libavcodec/` 引用兄弟文件（因为构建只添加 `-I.`）；直接采用上游副本会
     丢掉这一点，需要重做。

   最后在整棵树中 grep 冲突标记。有些重命名 git 合并不报冲突，但仍可能留下
   冲突标记。
2. `find libavcodec/ libavdevice/ libavfilter/ libavformat libavutil/ libswscale/ libswresample/ -type f -name "*.asm" -o -name "*.c" -o -name "*.S"`
   * 去掉以 `_template.c` 或 `_tablegen.c` 结尾的文件；
   * 排序；
   * 更新 `build.zig` 中的 `all_sources` 列表。
3. 检查 git diff，保持部分源文件像之前一样被注释。可参考前缀规则：
   * `/L` 表示仅 Linux；
   * `/W` 表示仅 Windows；
   * `/U` 表示除 Windows 外的所有目标。
4. 对上游运行
   `./configure --prefix=$HOME/local/ffmpeg --disable-doc --disable-htmlpages --disable-manpages --disable-podpages --disable-txtpages --disable-programs --enable-libmp3lame --enable-libvorbis --disable-shared --enable-static`
   并把生成的 `config.h` 与本构建脚本生成的结果对比，按需修改 `build.zig`：
   * `config.h`
   * `config_components.h`
   * `avconfig.h`

   再为 Windows 运行一次 configure，追加
   `--enable-cross-compile --arch=x86_64 --target-os=mingw32 --cc="zig cc -target x86_64-windows-gnu"`，
   对比两份 `config.h`：所有不同的条目都应由 `build.zig` 根据目标决定，而不是
   硬编码。
5. 更新上游 configure 脚本生成的以下文件：
   * `libavfilter/filter_list.c`
   * `libavcodec/codec_list.c`
   * `libavcodec/parser_list.c`
   * `libavcodec/bsf_list.c`
   * `libavformat/demuxer_list.c`
   * `libavformat/muxer_list.c`
   * `libavdevice/indev_list.c`
   * `libavdevice/outdev_list.c`
   * `libavformat/protocol_list.c`，其中 `ff_unix_protocol` 条目需要包在
     `#if CONFIG_UNIX_PROTOCOL` 中，以便 Windows 也能构建
6. 根据 `$HOME/local/ffmpeg/include` 中实际存在的文件，更新 `build.zig` 的
   `headers` 列表。

### 计划中：`zigdeps update`

以下为计划中的 Go 子命令，尚未实现。`zigdeps update` 用于把上面的人工步骤自动化：

- 拉取上游新的 FFmpeg tag，并本地化随包附带的 C/C++ 依赖目录；
- 合并上游改动，按本包的规则处理文件冲突（已删除的文件保持删除、保留本包的
  `README.md` 和 `.gitignore`、保留兄弟文件之间的 `#include` 路径、复查冲突
  标记）；
- 重新生成 `build.zig` 中的 `all_sources` 列表、configure 生成的 `*_list.c`
  文件以及 `headers` 列表；
- 用 `configure` 编译上游，并对比各目标下的 `config.h`、`config_components.h`
  和 `avconfig.h`，标出必须由 `build.zig` 按目标决定而不是硬编码的条目。

目标是让 LLM agent 通过同一条命令驱动 zigdeps，定时完成 `build.zig` 与仓库内
上游代码的维护，并以本节规则作为执行契约。

## 许可证

本包复制了上游 ffmpeg 项目的代码，因此也原样复制了原始许可证文件。由于链接了
x264，合并后的二进制以 **GPL version 2 or later** 分发。在此之上新增的 Zig 代码
（即 `build.zig` 和 `av.zig`）采用 MIT 许可证：

Copyright (c) contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
