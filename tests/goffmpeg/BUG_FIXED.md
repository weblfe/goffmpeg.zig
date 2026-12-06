# BUG_FIXED.md — purego 调用 ffmpeg.dll 的测试记录与修复

测试项目：`tests/goffmpeg`
测试目标：通过 `github.com/ebitengine/purego` 调用本仓库构建的 `ffmpeg.dll`，
完成 MP4 视频压缩与图片压缩，结果输出到 `tests/output`。

环境：

- Zig `0.18.0-dev.1452+1261d08ff`
- Go 1.27（`purego v0.11.3`）
- 目标：`x86_64-windows-gnu`
- DLL：`zig-out/bin/ffmpeg.dll`（FFmpeg 9.0.1，版本串 `n8.1.1`）
- 素材：`E:\xwechat_files\wxid_l5g4zn4alra612_df59\msg\video\2026-12`

---

## 1. 测试结果

### 1.1 图片压缩（JPEG）

```powershell
cd tests/goffmpeg
go build -o ffmpegtest.exe ./cmd/ffmpegtest
.\ffmpegtest.exe -mode image -log-level 24
```

```
input      : ...\c46079b0620dfecdb63882e9f2f4a1af.jpg
output     : tests\output\c46079b0620dfecdb63882e9f2f4a1af_compressed.jpg
size       : 19.1 KiB -> 13.6 KiB (71.4%)
resolution : 720x1280
codec      : mjpeg -> mjpeg (q=8)
```

### 1.2 MP4 压缩（HEVC 输入，修复后）

```powershell
.\ffmpegtest.exe -mode video -log-level 24
```

```
input      : ...\c19582fd094f5cb83c56c9c1e33c79a1.mp4
output     : tests\output\c19582fd094f5cb83c56c9c1e33c79a1_compressed.mp4
size       : 426.4 KiB -> 357.9 KiB (83.9%)
resolution : 720x1280
frames     : 156
bitrate    : 497504 bps
audio      : true (remux)
decoder    : hevc
encoder    : libopenh264
```

### 1.3 MP4 压缩（H.264 输入，10.6 MiB）

```powershell
.\ffmpegtest.exe -mode video -video "...\214f176e02f6867e825f380c1dbac937.mp4"
```

```
size       : 10.6 MiB -> 8.3 MiB (78.8%)
resolution : 720x1280
frames     : 1597
bitrate    : 1248068 bps
audio      : true (remux)
decoder    : h264
encoder    : libopenh264
```

说明：

- 目标码率默认取输入文件平均码率的 **75%**（限制在 200 kbps..4 Mbps），
  可用 `-bitrate` 覆盖；`-max-width` 控制最大输出宽度（默认 1280）。
- 音轨不重新编码，直接 remux 到输出 MP4。
- libopenh264 在低码率下会跳帧（日志中的 `frames skipped`）。这是速率控制的
  正常行为；想减少跳帧可提高 `-bitrate`，想更小体积可降低 `-bitrate`。

---

## 2. 问题：原生 H.264 / HEVC 解码崩溃

### 2.1 现象

修复前，选择素材目录中最小的 MP4（HEVC Main）执行视频测试，进程在
`avcodec_send_packet` 处收到访问冲突：

```
Exception 0xc0000005 0x0 0x1972867 ...
```

H.264 文件同样崩溃；设置 `FFTEST_NO_SIMD` 调用 `av_force_cpu_flags(0)`
关闭运行时 SIMD 后仍然崩溃。

### 2.2 排除 purego 因素

用纯 C 程序直接链接 `zig-out/lib/ffmpeg.lib`：

- `layout/openprobe.c`：只做 demux，不调用 `avformat_find_stream_info`。
  结果 `avformat_open_input = 0`，正确读到 H.264 720x1280 + AAC，说明
  libavformat / MP4 demux 正常。
- `layout/decodeone.c`：手动打开 `h264` 解码器并发送第一个 packet。
  结果在 `avcodec_send_packet` 崩溃；改用 `libopenh264` 解码器则成功。

结论：崩溃与 Go / purego 无关，是 `ffmpeg.dll` 内**原生视频解码器**的问题；
`libopenh264` 解码器正常。

### 2.3 定位到 x86 CABAC 内联汇编

`layout/crashprobe.c` 安装 Vectored Exception Handler，打印崩溃时
`ffmpeg.dll` 内的 RVA（Debug DLL）：

```
CRASH base=00007FFDC5BD0000 pc=00007FFDC7536912 rva=0x1966912
```

使用 LLVM symbolizer 解析：

```
llvm-symbolizer --obj=zig-out\debug\bin\ffmpeg.dll --relative-address 0x1966912

get_cabac_inline_x86
  libavcodec/x86/cabac.h:199
get_cabac_noinline
  libavcodec/cabac_functions.h:141
```

根因：FFmpeg 的 x86 CABAC 内联汇编（`libavcodec/x86/cabac.h`）在
Zig/Clang 的 `x86_64-windows-gnu`（COFF/Win64）目标下不可靠，会破坏解码器
状态并导致原生 H.264/HEVC 解码崩溃。该路径由 `HAVE_INLINE_ASM` 控制，与
运行时 SIMD 开关无关，所以 `av_force_cpu_flags(0)` 无法规避。

> 备注：尝试过强制 `HAVE_INLINE_ASM_DIRECT_SYMBOL_REFS=0`（改用命名 asm
> 约束），但 `BRANCHLESS_GET_CABAC` 宏在该路径下无法通过 Clang 编译；
> 最终采用“禁用 x86 CABAC 内联汇编、改用 C 回退”的方案。

---

## 3. 修复

在 ffmpeg 主项目源码中跳过 x86 CABAC 内联汇编，使用 `cabac_functions.h`
自带的纯 C 实现：

| 文件 | 修改 |
| --- | --- |
| `libavcodec/cabac_functions.h` | 不再 `#include "x86/cabac.h"`，使用 C 版 `get_cabac_inline` |
| `libavcodec/h264_cabac.c` | 不再 `#include "x86/h264_cabac.c"` |
| `libavcodec/x86/h264_cabac.c` | 该编译单元置空（`#if 0 && HAVE_INLINE_ASM`） |

影响：

- 原生 H.264 / HEVC 解码恢复正常。
- 其它外部 nasm DSP 不受影响。
- 代价是 H.264 CABAC 解码略慢。

> 更“干净”的等价方案是在 `build.zig` 的 `common_config` 中设置
> `.HAVE_INLINE_ASM = false`。本环境在改动 `build.zig` 后，新生成的
> `configurer.exe` 被 Windows Defender 拦截（AccessDenied / FileNotFound），
> 因此改用源码级修复，避免重新生成 configurer。

---

## 4. 工作流与合并

1. 从 `main` 创建功能分支：`fix/windows-native-video-decoder`；
2. 在分支上完成修复、重建 DLL、运行 Go/C 验证；
3. 验证通过后再合并回 `main`。

验证命令：

```powershell
# ReleaseFast / Debug
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug

# Go 测试
cd tests/goffmpeg
go build -o ffmpegtest.exe ./cmd/ffmpegtest
.\ffmpegtest.exe -mode all -log-level 24
```

---

## 5. 其它记录

- 图片解码素材为 JPEG/PNG；输出统一为 JPEG（`mjpeg` 编码器）。
- 视频测试素材同时包含 HEVC 与 H.264，修复后两者都能解码。
- `AVFrame` / `AVPacket` / `AVCodecContext` 等结构体偏移来自
  `layout/probe.c`，对应本仓库 FFmpeg 9.0.1 构建；升级 FFmpeg 后需重新运行
  probe 并更新 `internal/ffmpeg/abi.go`。
- 若 Windows Defender 拦截新生成的 `configurer.exe` / `go-build` 临时 exe，
  可在项目目录内 `go build -o ffmpegtest.exe` 后运行，或为工作目录添加
  Defender 排除项。

---

## 6. 当前 ffmpeg.dll 的功能边界（非 Bug）与改造方案

以下是本 DLL **已支持 / 未启用** 的能力，属于编译配置问题而非缺陷：

| 能力 | 现状 | 说明 |
| --- | --- | --- |
| H.264 编码 | ✅ `libopenh264` | 本仓库已集成，测试即用它 |
| H.264 / HEVC 解码 | ✅ 原生解码器 | 修复 CABAC 后正常 |
| JPEG / PNG 解码 | ✅ | MJPEG / PNG 解码器已启用 |
| 图片编码 | ✅ `mjpeg` | 直接写 JPEG 字节；未启用 `png` 编码器 |
| HEVC(H.265) 编码 | ❌ 未启用 | 需要 libx265；当前链接仅 openh264 |
| AAC 编码 | ❌ 未启用 | 测试采用音频 remux，不重新编码 |
| 封装格式 | ✅ MP4 (mov/mp4 muxer) | 其它 muxer 可按需在 `build.zig` 中启用 |

若确实需要 HEVC 编码，改造方案（沿用本次流程）：

1. 从 `main` 新建功能分支，例如 `feat/libx265-encoder`；
2. 参考 `deps/openh264.tar.gz` 的做法，为 x265 源码制作 Zig 包
   （`deps/x265.tar.gz` + `build.zig`），在 `build.zig.zon` 注册依赖；
3. 在 `build.zig` 中启用 `.CONFIG_LIBX265 = true`、放开
   `libavcodec/libx265.c`，并在 `codec_list.c` 注册 `ff_libx265_encoder`；
4. 重新生成配置并构建，注意 x265 依赖 C++ 运行时与汇编，可能需要
   关闭其 asm 或调整为 C 回退（与 openh264 打包思路一致）；
5. 通过 `tests/goffmpeg` 增加 `-encoder libx265` 用例验证压缩效果；
6. 验证通过并更新本文档后，再把分支合并回 `main`。

> 同理，若要 AAC 编码，可启用 FFmpeg 原生 `aac` 编码器并去掉 remux 分支。

---

## 7. 图片压缩：PNG → PNG、JPEG → JPEG

### 7.1 测试结果

```powershell
cd tests/goffmpeg
go build -o ffmpegtest.exe ./cmd/ffmpegtest
.\ffmpegtest.exe -mode image
```

| 用例 | 输入 | 输出 | 压缩率 | 编码器 |
| --- | --- | --- | --- | --- |
| JPEG → JPEG | 19.1 KiB | 13.6 KiB | 71.4% | `mjpeg` (q=8) |
| PNG → PNG | 222.3 KiB | 120.3 KiB | 54.1% | `png` (level=9) |

说明：

- 素材目录 `E:\xwechat_files\wxid_l5g4zn4alra612_df59\msg\video\2026-12`
  只有 `.jpg` 与 `.mp4`，没有 PNG。测试程序在缺少 PNG 时用 **Go 标准库**
  （`image/jpeg` + `image/png`）从最小的 JPEG 生成
  `tests/output/generated_input.png`，作为独立的 PNG 输入。
- 输出 PNG 魔数为 `89 50 4E 47 0D 0A 1A 0A`，可被再次完整解码；
  二次压缩仍为 120.3 KiB（100.0%），符合 PNG 无损幂等预期。
- 控制台出现的 `deprecated pixel format used` 是 swscale 对
  `YUVJ420P` 的提示，JPEG 路径原本就有，不影响结果。

### 7.2 问题与修复

**问题**：原 `CompressImage` 固定使用 `mjpeg` 编码器，并且固定输出
`YUVJ420P` 像素格式。PNG 输入会被转成 JPEG 输出；即使改用 `png` 编码器，
`YUVJ420P` 也不是 PNG 支持的格式，会打开失败。

**修复**（`tests/goffmpeg`）：

| 文件 | 修改 |
| --- | --- |
| `internal/ffmpeg/image.go` | 按输入魔数选择编码器：JPEG→`mjpeg`，PNG→`png`；PNG 输出 `RGB24`，源图带 alpha 时用 `RGBA`；通过 `av_opt_set_int(encCtx, "compression_level", 0..9)` 设置 zlib 级别 |
| `internal/ffmpeg/abi.go` | 补充 `AVPixFmtRGB24`、`AVPixFmtRGBA`、`PAL8`、`ARGB/ABGR/BGRA` 常量 |
| `cmd/ffmpegtest/main.go` | `-mode image` 同时跑 JPEG 与 PNG；输出扩展名跟随输入；新增 `-png-level`（默认 9）；无 PNG 素材时用 Go 标准库生成输入 |

PNG 编码参数：

```text
width/height/pix_fmt(RGB24|RGBA)/time_base/framerate
compression_level = 0..9（默认 9）
```

### 7.3 ffmpeg.dll 能力核查：PNG 无需改造主项目

当前 `build.zig` 已启用以下能力，PNG/GIF 压缩可以直接使用：

| 配置 / 源文件 | 状态 |
| --- | --- |
| `CONFIG_ZLIB` | ✅ true |
| `CONFIG_PNG_DECODER` / `CONFIG_PNG_ENCODER` | ✅ true |
| `libavcodec/pngdec.c` / `pngenc.c` | ✅ 已编译 |
| `CONFIG_GIF_DECODER` / `CONFIG_GIF_ENCODER` | ✅ true |
| `CONFIG_WEBP_DECODER` | ✅ true（仅解码） |
| `codec_list.c` 注册 | ✅ `ff_png_encoder`、`ff_gif_encoder`、`ff_webp_decoder` 等 |

因此 **PNG → PNG 不需要修改主项目编译方案**。

当前唯一缺失的是 WebP **编码**：`libavcodec/libwebpenc*.c` 处于注释状态，
也没有引入 `libwebp` 依赖。若后续需要 WebP 压缩，方案如下（沿用功能分支
流程，完成并验证后才合并回 `main`）：

1. 新建分支 `feat/libwebp-encoder`；
2. 参考 `deps/openh264.tar.gz` 制作 `deps/libwebp.tar.gz` Zig 包，并在
   `build.zig.zon` 注册依赖；
3. `build.zig` 启用 `CONFIG_LIBWEBP` / `CONFIG_LIBWEBP_ANIM`，放开
   `libavcodec/libwebpenc.c`、`libwebpenc_common.c`、`libwebpenc_animencoder.c`；
4. 在 `libavcodec/codec_list.c` 注册 `ff_libwebp_encoder` /
   `ff_libwebp_anim_encoder`；
5. 在 `tests/goffmpeg` 增加 `-format webp` 用例，验证有损/无损与动画；
6. 构建 ReleaseFast + Debug 均通过后，再合并回 `main`。

GIF 编码器已经存在，若需要 GIF 压缩测试，只需在测试程序增加 `.gif`
分支和对应的 muxer 封装，无需改主项目。

---

## 8. 跨平台编译与实际调用

### 8.1 产物

| 平台 | 动态库 | 静态库 | 可执行文件 |
| --- | --- | --- | --- |
| Windows x86_64 | `ffmpeg.dll` + `ffmpeg.lib` | `ffmpeg_static.lib` | `show_metadata_{c,static,zig}.exe` |
| Linux x86_64 | `libffmpeg.so` | `libffmpeg_static.a` | `show_metadata_{c,static,zig}` |
| macOS aarch64 / x86_64 | `libffmpeg.dylib` | `libffmpeg_static.a` | `show_metadata_{c,static,zig}` |

### 8.2 修复的跨平台问题

1. **ELF 共享库 asm 重定位**
   `R_X86_64_PC32 cannot be used against symbol ...`。
   新增 `ffmpeg.map` 版本脚本，把内部符号设为 local，只导出
   `av*` / `sws_*` / `swr_*` / `pp_*`（等价 `-Wl,-Bsymbolic`）。
2. **内联汇编 32S 重定位**
   `R_X86_64_32S cannot be used against local symbol`。
   `libavutil/x86/asm.h` 依赖 `defined(PIC)`；build.zig 非 Windows 下补充
   `-DPIC=1`。
3. **aarch64/arm `___real_avcodec_*` 未定义**
   `neontest.c` 只在 `--enable-neon-clobber-test` 时使用，且需要 `--wrap`
   链接参数，已从源列表禁用。
4. **测试程序的动态加载**
   `internal/ffmpeg/api.go` 拆出平台实现：
   - Windows：`syscall.LoadLibrary/GetProcAddress`
   - Linux/macOS：`purego.Dlopen/Dlsym/Dlclose`

   这样 `tests/goffmpeg` 可以在 Windows 与 Linux/macOS 上编译运行。

### 8.3 实际调用结果

Windows（原生）：

```
视频: 426.4 KiB -> 357.9 KiB (83.9%)，HEVC 解码 + libopenh264 编码，音频 remux
JPEG: 19.1 KiB -> 13.6 KiB (71.4%)
PNG : 222.3 KiB -> 120.3 KiB (54.1%)
```

Linux x86_64（WSL Ubuntu，直接运行交叉编译产物）：

```
视频: 426.4 KiB -> 357.9 KiB (83.9%)
JPEG: 19.1 KiB -> 13.6 KiB (71.4%)
PNG : 222.3 KiB -> 120.3 KiB (54.1%)
```

Linux 的 `show_metadata_c`（动态链接）与 `show_metadata_static`（静态链接）
均能正常读取 MP4 元数据。macOS 产物因当前环境无法执行 Mach-O，仅做交叉
编译验证。

### 8.4 说明：ffmpeg CLI

本仓库（`allyourcodebase/ffmpeg`）只包含 `libav*` 库与 `doc/examples`，
**不包含上游 `fftools/`（ffmpeg/ffprobe 命令行）**。因此当前产出的可执行
文件是 `show_metadata_*`，实际压缩调用由 `tests/goffmpeg` 完成。若需要
官方 `ffmpeg` 命令行，需要额外引入上游 `fftools/` 源码并接入 build.zig，
属于独立功能，不在本次 C 代码兼容修复范围内。
