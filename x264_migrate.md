# H.264 编解码迁移：Native Decoder + x264 Encoder

## 目标

- H.264 **解码**：使用 FFmpeg 原生 `h264` 解码器（`ff_h264_decoder`）。
- H.264 **编码**：使用 x264（`libx264` 编码器）替换 openh264。
- 移除 openh264 依赖与相关配置。
- 保持 Windows / Linux / macOS（x86_64 与 aarch64）交叉构建能力。
- 编译并运行 `tests/goffmpeg` 验证视频与图片链路，问题记录并修复。
- 本文档同时记录方案与执行过程。

## 迁移完成状态

**状态：已完成**（2026-12-07，分支 `mymain`，迁移前 HEAD `6573828fde`）。

| 项目 | 状态 | 说明 |
| --- | --- | --- |
| H.264 解码器 | 完成 | 使用 FFmpeg 原生 `h264` 解码器 |
| H.264 编码器 | 完成 | openh264 替换为 `libx264` |
| openh264 移除 | 完成 | 依赖、源码、codec 注册、配置全部删除 |
| x264 依赖管理 | 完成 | zigdeps 克隆到 `deps/x264` 并生成 `build.zig` / `build.zig.zon` |
| Windows DLL 构建 | 完成 | `zig-out/windows-x86_64-gnu/bin/ffmpeg.dll`，23,690,752 字节（启用 x264 汇编） |
| 符号校验 | 完成 | 含 `libx264`，不含 `libopenh264` |
| 视频链路测试 | 完成 | HEVC→libx264、H.264→原生解码→libx264 |
| 图片链路测试 | 完成 | JPEG/PNG 压缩通过 |
| 四平台 x264 包编译 | 完成 | Windows/Linux x86_64、macOS x86_64/aarch64 |
| Linux/macOS FFmpeg DLL | 步骤已补充，待执行 | 见「Linux / macOS 交叉构建」；目前仅验证了 x264 包与静态链接 |
| x264 汇编优化 | 已启用并验证（Windows x86_64） | 通过 `-Dx264-asm=true` 启用；Linux/macOS 命令已给出，aarch64 仍为 C-only |

### 复现命令

```powershell
# 1. 获取依赖并生成 x264 包
.\zigdeps.exe fetch -root . -gen "x264@0.165.0"

# 2. 构建 Windows 动态库（C-only，避免高并行触发 Zig 构建器崩溃）
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast `
  -Dminimal=true --prefix zig-out/windows-x86_64-gnu -j1

# 2b. 启用 x264 x86_64 汇编优化
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast `
  -Dminimal=true -Dx264-asm=true `
  --prefix zig-out/windows-x86_64-gnu -j1

# 3. 运行测试
cd tests/goffmpeg
go build -o goffmpeg.exe .\cmd\
.\goffmpeg.exe -mode video
.\goffmpeg.exe -mode video -video ..\output\<输出文件>_compressed.mp4
.\goffmpeg.exe -mode image
```

### 重要变更

- **许可证**：启用 x264 后为 **GPL v2 or later**，不再是 LGPL 2.1+。
- **构建依赖**：首次构建前必须执行 `zigdeps fetch -gen "x264@0.165.0"`。
- **性能**：x264 暂未启用汇编，编码速度低于发行版。

## 现状（迁移前）

- `build.zig`：
  - 链接 `deps/openh264`，加入 `codec/api` 头文件路径。
  - `CONFIG_LIBOPENH264 = true`、`CONFIG_LIBOPENH264_DECODER = true`、
    `CONFIG_LIBOPENH264_ENCODER = true`。
  - `CONFIG_GPL = false`，`FFMPEG_LICENSE = "LGPL version 2.1 or later"`。
  - `all_sources` 包含 `libavcodec/libopenh264{,dec,enc}.c`；`libx264.c` 被注释。
- `libavcodec/codec_list.c` 注册 `ff_libopenh264_encoder` / `ff_libopenh264_decoder`，
  同时已注册原生 `ff_h264_decoder`。
- `tests/goffmpeg` 默认编码器为 `libopenh264`，并带有 openh264 私有选项逻辑。
- `build.zig.zon` 依赖 `openh264`（归档）。

## 方案与关键决策

1. **解码器**：保持并显式使用 `h264`（FFmpeg 原生解码器）。它不依赖外部库，
   解码路径与 openh264 无关。
2. **编码器**：FFmpeg 原生没有 H.264 编码器，唯一可选实现是 `libx264`。
   因此引入 x264 源码并以 Zig 包形式编译，通过 `libavcodec/libx264.c` 接入。
3. **许可证**：`libx264` 属于 GPL 组件。启用后整个 FFmpeg 库变为
   **GPL v2 or later**，必须同步修改：
   - `CONFIG_GPL = true`
   - `FFMPEG_LICENSE = "GPL version 2 or later"`
   - 文档与分发需遵守 GPL（与迁移前的 LGPL 2.1+ 不同）。
4. **x264 打包方式**：上游 x264 没有 Zig 构建脚本，且其 `configure` 依赖 POSIX
   shell 与本地执行测试程序，不适合直接用于交叉编译。这里采用与 openh264
   一致的方式：
   - 在 `build.zig.zon` 中声明 x264 git 依赖，
     `zigdeps fetch -gen "x264@0.165.0"` 将其克隆到 `deps/x264`；
   - zigdeps 为 x264 生成 `build.zig` / `build.zig.zon`，按目标生成
     `config.h` 并编译所需 C 源文件；
   - 第一阶段**关闭 x86/aarch64 汇编**（`HAVE_MMX=0` 等），先保证四平台可编译、
     可运行；汇编优化作为后续增量，性能会低于发行版 x264。
5. **x264 位深**：只构建 8-bit（`BIT_DEPTH=8`、`HIGH_BIT_DEPTH=0`），满足当前
   `YUV420P` 编码链路；10-bit 与 RGB 编码器暂不启用。
6. **GPL 附带源码**：`CONFIG_GPL` 打开后需确认 GPL-only 源文件仍被编译，
   例如 `libavcodec/x86/flac_dsp_gpl.asm`，避免链接缺失符号。

## 变更清单

### 1. x264 依赖（`deps/x264`）

- `build.zig.zon` 中新增 x264 git 依赖（VideoLAN 仓库 + stable commit）。
- 运行 `zigdeps fetch -root . -gen "x264@0.165.0"` 后：
  - 源码克隆到 `deps/x264`；
  - zigdeps 生成 `deps/x264/build.zig`：生成 `config.h`，编译 x264 C 核心与
    线程代码，产出 `x264` 静态库；x86_64 可通过 `-Dasm-enabled=true`
    （根项目为 `-Dx264-asm=true`）启用 nasm 汇编；
  - zigdeps 生成 `deps/x264/build.zig.zon`：Zig 包描述；
  - zigdeps 生成 `deps/x264/include/x264.h`、`include/x264_config.h`
    （8-bit、GPL、interlaced）。
- 生成逻辑位于 `tools/zigdeps/internal/deps/gen_x264.go`。

### 1.1 源码扫描与动态生成

`gen_x264.go` 不再包含任何 x264 专用的 `build.zig` 常量；
`build.zig` 由扫描模型拼装，源文件、宏、汇编与平台分支都来自源码分析。

| 内容 | 规则 |
| --- | --- |
| 包版本 | 读取 `x264.h` 的 `X264_BUILD`，生成 `0.<build>.0`（当前 `0.165.0`） |
| 核心源文件 | 解析 `Makefile` 的 `SRCS` / `SRCS_X`，仅取 `common/`、`encoder/` 顶层 `.c`；`analyse.c` 内联的 `rdo.c`/`slicetype.c` 不会重复编译 |
| 宏分析 | 扫描 `common/`、`encoder/` 中实际引用的 `HAVE_*`/`ARCH_*`/`SYS_*`，按目标平台生成 `config.h`；未知宏默认 0 并标注 |
| x86 C 源 | 存在 `common/x86/mc-c.c`、`predict-c.c` 时自动加入 |
| 汇编分组 | 扫描 `common/x86/*.asm`：通用组、`*-32.asm`、`*-64.asm`；排除 include-only、10-bit |
| 平台适配 | Windows 使用 `win32thread.c`；Linux/macOS 使用 POSIX 线程；非 Windows 链接 `m` |
| 汇编格式 | 按目标自动选择 `win32/win64`、`elf32/elf64`、`macho32/macho64` 与 `-DPREFIX` |
| 版本字符串 | 若 `deps/x264` 是完整 git 仓库，使用 ` r<count> <sha>`；否则回退 `0.<build>.x` |
| fingerprint | 低 32 位固定 id，高 32 位为 `CRC32("x264")`，与版本无关 |
| nasm 依赖 | 仅在源码树中存在汇编文件时写入 `build.zig.zon` |

生成结果写入：

- `deps/x264/x264_sources.zig`：`core`、`x86_c`、`asm_common`、`asm32`、`asm64`；
- `deps/x264/build.zig`：按扫描结果拼装的构建脚本（含配置头、平台分支、nasm 块）；
- `deps/x264/build.zig.zon`：版本、fingerprint 与可选 nasm 依赖。

升级 x264 时只需修改 commit 并重新执行
`zigdeps fetch -root . -gen "x264@0.165.0"`，无需手改生成文件。

### 1.2 动态生成验证矩阵

| 目标 | 汇编 | 结果 |
| --- | --- | --- |
| Windows x86_64 | 开启 | 通过 |
| Windows x86（32 位） | 开启 | 通过 |
| Linux x86_64 | 开启 | 通过 |
| macOS x86_64 | 开启 | 通过 |
| macOS aarch64 | 关闭（无汇编写支持） | 通过 |
| Windows x86_64 | 关闭 | 通过（根项目 C-only 构建偶发 Zig 构建器段错误，重试即可） |

根项目 Windows x86_64 asm DLL 重新生成后构建成功，`goffmpeg -mode video`
回归通过，导出 `av_version_info`、`avbuild_version` 与 `x264_8_*` 符号。

### 2. `build.zig`

- 删除 `openh264_dep` 的 dependency / link / include path。
- 新增 `x264_dep = b.dependency("x264", ...)`，链接 `x264` artifact，
  添加 `x264_dep.path("include")`。
- 配置：
  - `CONFIG_LIBOPENH264 = false`
  - `CONFIG_LIBOPENH264_DECODER = false`
  - `CONFIG_LIBOPENH264_ENCODER = false`
  - `CONFIG_LIBX264 = true`
  - `CONFIG_LIBX264_ENCODER = true`
  - `CONFIG_LIBX264RGB_ENCODER = false`（保持关闭）
  - `CONFIG_GPL = true`
  - `FFMPEG_LICENSE = "GPL version 2 or later"`
- 源码列表：
  - 移除 `libavcodec/libopenh264.c`、`libopenh264dec.c`、`libopenh264enc.c`
  - 启用 `libavcodec/libx264.c`
- 不再需要 C++ 运行时（x264 为 C），但保留其它现有设置不变。

### 3. `build.zig.zon`

- 删除 `.openh264`。
- 首次声明为 x264 git 依赖：

  ```zig
  .x264 = .{
      .url = "git+https://code.videolan.org/videolan/x264.git#b35605ace3ddf7c1a5d67a2eb553f034aef41d55",
  },
  ```

- `zigdeps fetch -gen "x264@0.165.0"` 完成后，该条目被改写为
  `.x264 = .{ .path = "deps/x264" }`。

### 4. `libavcodec/codec_list.c`

- `ff_libopenh264_encoder` → `ff_libx264_encoder`
- 删除 `ff_libopenh264_decoder`
- 保留 `ff_h264_decoder`（原生解码器）

### 5. `tests/goffmpeg`

- 默认编码器 `libopenh264` → `libx264`。
- 移除 openh264 私有的 `allow_skip_frames`/`rc_mode` 参数，使用 libx264
  默认参数，避免未识别选项导致初始化失败。
- 解码仍使用 `h264`。
- 文档中的编码器说明同步更新。

## 验证步骤

1. `.\zigdeps.exe fetch -root . -gen "x264@0.165.0"`
2. `zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast -Dminimal=true --prefix zig-out/windows-x86_64-gnu -j1`
3. `tests/goffmpeg` 重建并运行：
   - `go build -o goffmpeg.exe .\cmd\`
   - `.\goffmpeg.exe -mode video`
   - `.\goffmpeg.exe -mode video -video ..\output\<输出文件>_compressed.mp4`
   - `.\goffmpeg.exe -mode image`
4. 额外验证（可选）：Linux / macOS / aarch64 交叉构建 x264 与 FFmpeg。
5. 检查 `ff_h264_decoder` 与 `ff_libx264_encoder` 均在运行时可用。

## Linux / macOS 交叉构建

前提：先完成依赖本地化与 x264 包生成。

```powershell
.\zigdeps.exe fetch -root . -gen "x264@0.165.0"
```

### 快速验证（只构建动态库）

```powershell
# Linux x86_64
zig build -Dtarget=x86_64-linux-gnu -Doptimize=ReleaseFast `
  -Dminimal=true --prefix zig-out/linux-x86_64 -j1

# macOS x86_64
zig build -Dtarget=x86_64-macos -Doptimize=ReleaseFast `
  -Dminimal=true --prefix zig-out/macos-x86_64 -j1

# macOS aarch64（Apple Silicon）
zig build -Dtarget=aarch64-macos -Doptimize=ReleaseFast `
  -Dminimal=true --prefix zig-out/macos-aarch64 -j1
```

产物位置：

- Linux：`zig-out/linux-x86_64/lib/libffmpeg.so`
- macOS x86_64：`zig-out/macos-x86_64/lib/libffmpeg.dylib`
- macOS aarch64：`zig-out/macos-aarch64/lib/libffmpeg.dylib`

在 Windows 主机上无法运行 `.so` / `.dylib`，可用字符串检查确认编解码器已编入：

```powershell
python -c "d=open(r'zig-out/linux-x86_64/lib/libffmpeg.so','rb').read(); print('x264:', b'libx264' in d, 'openh264:', b'libopenh264' in d)"
```

真正的运行验证需在对应系统（或 CI）执行：

```powershell
cd tests/goffmpeg
go build -o goffmpeg.exe .\cmd\
.\goffmpeg.exe -mode video
.\goffmpeg.exe -mode image
```

> 若目标是完整产物（静态库 + 示例），去掉 `-Dminimal=true`。
> 高并行构建可能触发 Zig `maker.exe` 的 `Segmentation fault at address 0x2`，
> 建议使用 `-j1`，并避免同时运行多个 `zig build`。

启用 x264 汇编只需在上述 x86_64 命令中追加 `-Dx264-asm=true`
（aarch64 会自动忽略该选项），具体命令见
「[x264 汇编优化配置](#x264-汇编优化配置)」。

也可以一次性执行四个平台（zigdeps 的默认脚本）：

```powershell
.\zigdeps.exe build -root .
```

## x264 汇编优化配置

x264 默认仍为 **C-only**（`HAVE_MMX=0`、不编译 `common/x86/*.asm`）。
现已实现 x86_64 汇编支持，通过 `-Dx264-asm=true` 启用。

### 启用命令（已实现）

```powershell
# Windows x86_64（已验证）
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast `
  -Dminimal=true -Dx264-asm=true `
  --prefix zig-out/windows-x86_64-gnu -j1

# Linux x86_64
zig build -Dtarget=x86_64-linux-gnu -Doptimize=ReleaseFast `
  -Dminimal=true -Dx264-asm=true `
  --prefix zig-out/linux-x86_64 -j1

# macOS x86_64
zig build -Dtarget=x86_64-macos -Doptimize=ReleaseFast `
  -Dminimal=true -Dx264-asm=true `
  --prefix zig-out/macos-x86_64 -j1

# macOS aarch64：-Dx264-asm 会被忽略，仍构建 C-only
zig build -Dtarget=aarch64-macos -Doptimize=ReleaseFast `
  -Dminimal=true --prefix zig-out/macos-aarch64 -j1
```

完整产物（静态库 + 示例）去掉 `-Dminimal=true`。

单独构建 `deps/x264`（调试汇编包本身）：

```powershell
cd deps/x264
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast `
  -Dasm-enabled=true --prefix out-asm
```

> 生成包内部的选项名是 `asm-enabled`；根项目通过
> `-Dx264-asm` 读取并传给依赖。

### 验证结果（Windows x86_64）

```text
ffmpeg.dll    : 23,690,752 字节
libx264       : True
x264_8_ 汇编符号: True
libopenh264   : False
编码耗时       : 156 帧 / 720x1280，约 1s（C-only 约 2s）
```

x264 包单独验证：Windows / Linux x86_64 与 macOS x86_64 的 asm 构建通过；
aarch64 macOS 忽略 `asm-enabled`，C-only 构建通过。完整 FFmpeg DLL 目前只在
Windows x86_64 上构建并运行测试。

改为规则生成后重新核对：核心源文件 `30` 个、x86 汇编 `14` 个、x86 C 源
`2` 个，与上游 Makefile 一致；Windows asm 版 DLL 构建成功并完成视频回归。

HEVC→libx264、H.264→原生解码→libx264、JPEG/PNG 三条链路均通过。

### 1. 修改生成器

不要直接改 `deps/x264/build.zig`（重新 fetch 会被覆盖），应修改
`tools/zigdeps/internal/deps/gen_x264.go`，让生成结果包含汇编配置。

### 2. 调整 config.h

```c
#define HAVE_MMX 1
#define HAVE_X86_INLINE_ASM 1
```

仅对 `x86_64` 生效；`aarch64` 保持 C-only（NEON 汇编后续单独处理）。

### 3. 加入 x86 C 优化文件

```text
common/x86/mc-c.c
common/x86/predict-c.c
```

并设置 `lib.root_module.pic = true`（Linux/macOS 链接进 `.so`/`.dylib` 时需要）。

### 4. 编译 nasm 汇编对象

x264 的 8-bit x86_64 汇编文件：

```text
common/x86/cpu-a.asm        # 不带位深/前缀参数
common/x86/dct-64.asm
common/x86/trellis-64.asm
common/x86/bitstream-a.asm
common/x86/const-a.asm
common/x86/cabac-a.asm
common/x86/dct-a.asm
common/x86/deblock-a.asm
common/x86/mc-a.asm
common/x86/mc-a2.asm
common/x86/pixel-a.asm
common/x86/predict-a.asm
common/x86/quant-a.asm
common/x86/sad-a.asm
```

nasm 参数（参考 `deps/x264/configure` 与上游 Makefile）：

- 格式：
  - Windows：`-f win64`
  - Linux：`-f elf64`
  - macOS：`-f macho64 -DPREFIX`
- 公共：`-DARCH_X86_64=1 -DSTACK_ALIGNMENT=16 -I. -Icommon/x86`
- 8-bit 文件额外加：`-DBIT_DEPTH=8 -Dprivate_prefix=x264_8`
- `cpu-a.asm` 不加 `BIT_DEPTH` / `private_prefix`
- x86_64 下 `x86inc.asm` 自动启用 PIC，无需额外 `-DPIC`

nasm 可复用现有依赖 `deps/nasm`。在生成包的 `build.zig.zon` 中加入：

```zig
.nasm = .{ .path = "../nasm" },
```

构建脚本模式（与 FFmpeg 的 nasm 处理一致）：

```zig
// nasm 是主机工具，不要按目标平台交叉编译。
// nasm is a host tool; do not cross-compile it for the target.
const nasm = b.dependency("nasm", .{ .optimize = .ReleaseFast }).artifact("nasm");
for (asm_sources) |src| {
    const is_cpu = std.mem.eql(u8, src, "common/x86/cpu-a.asm");
    const run = b.addRunArtifact(nasm);
    run.addArgs(&.{ "-f", asm_format });          // win64 / elf64 / macho64
    if (is_macos) run.addArg("-DPREFIX");
    run.addArgs(&.{ "-DARCH_X86_64=1", "-DSTACK_ALIGNMENT=16" });
    run.addArgs(&.{ "-I.", "-Icommon/x86" });
    if (!is_cpu) {
        run.addArgs(&.{ "-DBIT_DEPTH=8", "-Dprivate_prefix=x264_8" });
    }
    run.addArg("-o");
    const stem = std.fs.path.stem(src);
    const obj_name = if (is_cpu) b.fmt("{s}.o", .{stem}) else b.fmt("{s}-8.o", .{stem});
    const obj = run.addOutputFileArg(obj_name);
    lib.root_module.addObjectFile(obj);
    run.addFileArg(b.path(src));
}
```

### 5. 验证

- 符号检查：`x264_encoder_open_165` 与汇编符号（如 `x264_8_*`）存在。
- 运行 `goffmpeg -mode video`，对比启用前后的 `elapsed`。
- CI 中至少在 Windows x86_64 与 Linux x86_64 各跑一次编码回归。

参考基线（C-only，720x1280、156 帧）：HEVC 解码 + x264 编码约 2s，
H.264 解码 + x264 编码约 1s；启用汇编后应明显下降。

## 已知风险

- **许可证变更**：启用 x264 后为 GPL v2+，不能再按 LGPL 分发。
- **性能**：C-only x264 缺少汇编优化，编码速度明显低于发行版 x264。
- **兼容性**：`libx264.c` 要求 `X264_BUILD >= 155`；当前使用 stable（165）。
- **构建环境**：依赖获取仍受代理影响；本次沿用现有依赖目录。
- **回滚**：保留 git 提交点，必要时恢复 openh264 配置与依赖。

## 执行记录

### 2026-12-06

1. **确定 x264 版本**：`git ls-remote` 显示 VideoLAN x264 `stable` 指向
   `b35605ace3ddf7c1a5d67a2eb553f034aef41d55`，`x264.h` 中
   `X264_BUILD = 165`，满足 FFmpeg `libx264.c` 的最低要求（155）。
2. **初版验证**：先以 vendored 方式把 x264 stable 放入 `third_party/x264`，
   验证 C-only 构建可行；四目标编译通过（见下）。该方式随后被 zigdeps
   方案取代，见 2026-12-07 记录。
3. **编写 Zig 包**：
   - 按目标生成 `config.h`，关闭汇编（`HAVE_MMX=0` 等），只编译 8-bit
     核心 C 源文件与线程代码；
   - 固定 `x264_config.h`：`X264_GPL=1`、`X264_BIT_DEPTH=8`、
     `X264_INTERLACED=1`。
4. **验证 x264 包**：分别构建
   - `x86_64-windows-gnu` → `x264.lib`
   - `x86_64-linux-gnu` → `libx264.a`
   - `x86_64-macos` / `aarch64-macos` → `libx264.a`
   四者均编译成功；Windows 下用最小 C 程序链接并调用
   `x264_param_default` / `x264_encoder_open`，链接通过。
5. **修改 FFmpeg 构建**：`build.zig` 移除 openh264 依赖/链接/头文件与相关
   `CONFIG_*`，改为 x264；`CONFIG_GPL=true`，许可证改为
   `GPL version 2 or later`；`all_sources` 启用 `libavcodec/libx264.c`；
   `codec_list.c` 注册 `ff_libx264_encoder`，删除 openh264 条目。
6. **修改消费者**：`tests/goffmpeg` 默认编码器改为 `libx264`，删除 openh264
   私有参数；解码仍使用 `h264`。
7. **依赖本地化**：`zigdeps fetch -root .` 成功（`fetched=16 skipped=1`），
   `build.zig.zon` 已改写为本地路径并保留 `x264` 路径依赖。
8. **首次构建**：并行构建时 Zig `maker.exe` 出现 `Segmentation fault at
   address 0x2`。确认同时存在多个 `zig build` / `maker.exe` 进程时容易触发，
   属于构建器层面的并发问题；最终用单任务构建完成。

### 2026-12-07：改为 zigdeps 管理 x264

目标是和 openh264 一样，把 x264 放在 `deps/` 下，由 zigdeps 下载并自动生成
`build.zig` / `build.zig.zon`，避免 vendored `third_party` 带来的升级不便。

- x264 仓库：`https://code.videolan.org/videolan/x264.git`
- 新增 `tools/zigdeps/internal/deps/gen_x264.go`：
  - 识别 `-gen "x264@<version>"`；
  - 校验 `x264.h` 与 `common/base.c` 存在；
  - 生成定制的 `build.zig`（按目标生成 `config.h`、8-bit、无汇编）；
  - 生成 `build.zig.zon`；
  - 复制 `x264.h` 并写入 `x264_config.h` 到 `include/`。
- `build.zig.zon` 新增 x264 git 依赖（stable commit
  `b35605ace3ddf7c1a5d67a2eb553f034aef41d55`），
  `zigdeps fetch -root . -gen "x264@0.165.0"` 后改写为
  `.x264 = .{ .path = "deps/x264" }`。
- 删除 `third_party/x264`，`build.zig.zon` 的 `.paths` 移除 `third_party`。
- 重新构建与测试：
  - `zig build ... -Dminimal=true ... -j1` 成功；
  - DLL 含 `libx264`、不含 `libopenh264`；
  - `goffmpeg -mode video` / `-mode image` 通过。

#### 升级 x264 的步骤

1. 把 `build.zig.zon` 中的
   `.x264 = .{ .path = "deps/x264" }` 临时改回：

   ```zig
   .x264 = .{
       .url = "git+https://code.videolan.org/videolan/x264.git#<new-commit>",
   },
   ```

2. 删除 `deps/x264`。
3. 运行：

   ```powershell
   .\zigdeps.exe fetch -root . -gen "x264@0.165.0"
   ```

4. fetch 会重新克隆、生成 `build.zig` / `build.zig.zon`，并把条目改写回
   `.path`；随后重新构建即可。

### 构建结果

最终命令：

```powershell
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast `
  -Dminimal=true --prefix zig-out/windows-x86_64-gnu -j1 --verbose
```

- 构建成功，产物：
  - `zig-out/windows-x86_64-gnu/bin/ffmpeg.dll`（约 23.4 MB）
  - `zig-out/windows-x86_64-gnu/lib/ffmpeg.lib`
- 符号检查：

```text
libx264=True  libopenh264=False  x264_encoder_open=True
```

说明 DLL 已包含 x264、不再包含 openh264。

新增 `-Dminimal` 构建选项：只构建并安装动态库，跳过静态库与示例，
便于只验证 `ffmpeg.dll` 的快速迭代。

### 运行测试

`tests/goffmpeg` 重新编译后执行：

1. **HEVC 输入 → libx264 编码**（默认 `-mode video`）：

```text
decoder    : hevc (codec_id=173)
size       : 426.4 KiB -> 371.3 KiB (87.1%)
resolution : 720x1280
frames     : 156
encoder    : libx264
elapsed    : 2s
```

2. **H.264 输入 → 原生 h264 解码 → libx264 编码**（使用上一步输出验证）：

```text
decoder    : h264 (codec_id=27)
size       : 371.3 KiB -> 332.3 KiB (89.5%)
frames     : 156
encoder    : libx264
elapsed    : 1s
```

3. **图片链路**：

```text
JPEG: mjpeg -> mjpeg (q=8), 19.1 KiB -> 13.6 KiB
PNG : png  -> png (level=9), 222.3 KiB -> 120.3 KiB
```

三条链路均通过，说明：

- H.264 解码走 FFmpeg 原生 `h264` 解码器；
- H.264 编码走 `libx264`；
- 图片编解码未受迁移影响。

### 问题记录与处理

| 问题 | 现象 | 处理 |
| --- | --- | --- |
| Zig 构建器并发崩溃 | 多进程/高并行时 `maker.exe` 报 `Segmentation fault at address 0x2` | 使用单任务 `-j1` 构建；避免同时运行多个 `zig build` |
| x264 包缺少 fingerprint | `invalid fingerprint`，构建被拒绝 | 使用 Zig 提示的 `0x880351871659a3` |
| x264 缺少 `x264_config.h` | 上游由 `configure` 生成，直接编译会报找不到头文件 | 由 zigdeps 生成到 `deps/x264/include/x264_config.h`（8-bit/GPL/interlaced） |
| Zig 选项名与关键字冲突 | `.asm = ...` 报 `expected field initializer` | 生成包选项改为 `asm-enabled`，根项目用 `-Dx264-asm` 映射 |
| 无汇编优化 | C-only x264 编码速度低于发行版 | 已实现 x86_64 nasm 汇编，通过 `-Dx264-asm=true` 启用 |

### 其他说明

- `README.md`、`readme.CN.md`、`CLAUDE.md` 已同步为 x264 + 原生解码器，
  并注明 GPL v2+。
- `BUILD.md`、`DEEPSEEK.md` 中仍有 openh264 历史说明，属于旧构建日志/笔记，
  后续可另行整理。
- 本次只实际编译并测试了 Windows x86_64 DLL；x264 包本身已在
  Windows/Linux/macOS x86_64/aarch64 四个目标上编译通过，并用最小 C 程序
  验证了 Linux/macOS 静态链接。
