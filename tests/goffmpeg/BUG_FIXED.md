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
