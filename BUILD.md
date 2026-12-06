# FFmpeg（Zig 构建版）Windows x86_64 动态库构建记录

本文记录在 `allyourcodebase/ffmpeg` 基础上完成以下两件事的完整过程、遇到的问题、原因与解决方案：

1. 使用 `zig build` 生成 **Windows x86_64（mingw/gnu ABI）动态链接库**；
2. 集成 [cisco/openh264](https://github.com/cisco/openh264) 作为 H.264 编解码器（重点是 `libopenh264` 编码器）。

---

## 1. 最终产物

| 配置 | 命令 | 产物 |
| --- | --- | --- |
| 生产（ReleaseFast） | `zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast` | `zig-out/bin/ffmpeg.dll`、`zig-out/lib/ffmpeg.lib`、`zig-out/bin/show_metadata_c.exe`、`zig-out/bin/show_metadata_zig.exe` |
| 调试（Debug） | `zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug` | `zig-out/debug/bin/ffmpeg.dll`、`zig-out/debug/lib/ffmpeg.lib` 等 |

本机验证得到的产物大小：

- ReleaseFast：`ffmpeg.dll` ≈ 23.7 MB，`ffmpeg.lib`（导入库）≈ 2.9 MB
- Debug：`ffmpeg.dll` ≈ 240.7 MB（含完整调试信息，另有 `ffmpeg.pdb`）

> 说明：本项目把 libavutil/libavcodec/libavformat/libavfilter/libswscale/libswresample 全部合并进 **一个** `ffmpeg.dll`，并同时生成对应的导入库 `ffmpeg.lib`。这与上游 FFmpeg 分成多个 DLL 的方式不同，但与当前仓库“单一库”的设计一致。

---

## 2. 环境与版本

| 项目 | 值 |
| --- | --- |
| 操作系统 | Windows |
| Zig | `0.18.0-dev.1452+1261d08ff` |
| 目标三元组 | `x86_64-windows-gnu` |
| 源码基线 | `allyourcodebase/ffmpeg`，版本号 `9.0.1-unreleased+8.1.3` |
| openh264 | `v2.7.0`（官方源码 tag） |

检查 Zig 版本：

```powershell
zig version
```

### 2.1 网络代理（当前系统提供）

本机通过系统 HTTP 代理访问外网。依赖会被下载到 Zig 缓存（`zig fetch` / `zig build` 首次解析依赖、下载 nasm/openh264 源码时），需要在**同一个 PowerShell 会话**里先设置：

```powershell
$Env:http_proxy  = "http://127.0.0.1:63378"
$Env:https_proxy = "http://127.0.0.1:63378"
```

验证代理是否生效：

```powershell
curl.exe -s -o NUL -w "github=%{http_code}\n" https://github.com
curl.exe -s -o NUL -w "openh264=%{http_code}\n" -L https://github.com/cisco/openh264/archive/refs/tags/v2.7.0.tar.gz
```

预期输出 `github=200`、`openh264=200`（`-L` 用于跟随 302 跳转）。

> 说明：
> - 端口 `63378` 是本次会话的系统代理端口，可能会变化，以实际系统设置为准。
> - Zig 的包抓取与 `curl.exe` 都会读取小写的 `http_proxy` / `https_proxy`；`Invoke-WebRequest` 默认使用系统代理设置。
> - 依赖已缓存后（`zig-pkg/` 中有对应包），后续 `zig build` 不再需要联网。

---

## 3. 改动清单

| 文件 | 改动 |
| --- | --- |
| `build.zig.zon` | 新增 `.openh264` 依赖（本地 `deps/openh264.tar.gz`）；`.paths` 增加 `deps` |
| `build.zig` | 改为动态库（已有 `.linkage = .dynamic`）；新增 openh264 依赖/链接；Windows 下开启 DLL 符号导出；启用 openh264 相关 `CONFIG_*`；放开 3 个 openh264 包装源文件；启用 C++ 运行时 |
| `libavcodec/codec_list.c` | 注册 `ff_libopenh264_encoder` 与 `ff_libopenh264_decoder` |
| `deps/openh264.tar.gz` | 新增：openh264 2.7.0 的 Zig 打包（含自写的 `build.zig`） |
| `BUILD.md` | 本文件 |

> `build.zig`/`av.zig` 中还有一批 Zig 0.18 的兼容性修正（如 `isAARCH64`→`isAarch64`、`packed`→`bitpack` 等），它们属于本仓库基线已有的改动，不是本次 openh264 集成引入的。

---

## 4. 具体修改

### 4.1 `build.zig.zon`：新增 openh264 依赖

```zig
.openh264 = .{
    .url = "deps/openh264.tar.gz",
    .hash = "openh264-2.7.0-ACxDfO8AZQCFYOzfU37sDqxKndf6UbvsoQeJWxh3PzLt",
},
```

同时把 `deps` 加入 `.paths`，保证本包被再次 `zig fetch` 时依赖文件不会丢失：

```zig
.paths = .{
    "COPYING.GPLv2",
    // ...
    "compat",
    "deps",
    "libavcodec",
    // ...
},
```

### 4.2 `build.zig`：动态库、openh264 与符号导出

关键改动如下（省略上下文）：

```zig
const openh264_dep = b.dependency("openh264", .{
    .target = target,
    .optimize = optimize,
});

const lib = b.addLibrary(.{
    .name = "ffmpeg",
    .linkage = .dynamic,
    .root_module = b.createModule(.{
        .target = target,
        .optimize = optimize,
        .link_libc = true,
        // openh264 是 C++，最终 DLL 链接需要 C++ 运行时
        .link_libcpp = true,
        .omit_frame_pointer = omit_frame_pointer,
        .pic = pic,
    }),
});

if (is_windows) {
    // 本仓库没有上游 configure 生成的 .def 文件；
    // 不开这个选项时 PE DLL 的导入库是空的，消费者无法解析 av_* 符号。
    lib.dll_export_fns = true;
}

lib.root_module.linkLibrary(libogg_dep.artifact("ogg"));
lib.root_module.linkLibrary(openh264_dep.artifact("openh264"));
```

启用 openh264 配置（注意它们分布在两个不同的配置集合中）：

```zig
// common_config（最终进入 config.h / config.asm）
.CONFIG_LIBOPENH264 = true,

// config_components_values（最终进入 config_components.h）
.CONFIG_LIBOPENH264_DECODER = true,
.CONFIG_LIBOPENH264_ENCODER = true,
```

放开被注释掉的包装源文件（`all_sources` 列表内）：

```zig
"libavcodec/libopenh264.c",
"libavcodec/libopenh264dec.c",
"libavcodec/libopenh264enc.c",
```

### 4.3 `libavcodec/codec_list.c`：注册编解码器

FFmpeg 的 `avcodec_find_encoder_by_name()` 只会在 `codec_list.c` 中查找。仅编译源文件而不注册，运行时仍然找不到 `libopenh264`。

```c
&ff_libmp3lame_encoder,
&ff_libopenh264_encoder,   // 新增
&ff_libvorbis_encoder,
```

```c
&ff_libopenh264_decoder,   // 新增
&ff_libvorbis_decoder,
&ff_bintext_decoder,
```

---

## 5. openh264 的 Zig 打包（`deps/openh264.tar.gz`）

> 更新：openh264 现在是普通的远程归档依赖
> `https://github.com/cisco/openh264/archive/refs/tags/v2.7.0.tar.gz`。
> `ffdeps fetch -gen "openh264@2.7.0"` 会把它下载并解包到 `deps/openh264`，
> 再在该目录中自动生成 `build.zig` + `build.zig.zon`（见 §11）。
> 下文手工 tarball 流程保留作为历史记录与原理说明。

### 5.1 为什么必须自己打包

`zig build` 需要目标库本身也能用 Zig 构建系统交叉编译。社区没有可直接引用的 openh264 Zig 包，因此本仓库新增了一个本地 tarball 依赖，做法与已有的 `libmp3lame.tar.gz`、`libogg.tar.gz` 一致：

```
deps/openh264.tar.gz
└── openh264/
    ├── build.zig
    ├── build.zig.zon
    ├── LICENSE
    ├── README.md
    └── upstream/          # cisco/openh264 v2.7.0 的 codec/ 源码
        ├── api/wels/*.h
        ├── common/
        ├── decoder/
        ├── encoder/
        └── processing/
```

压缩包必须只有一个顶层目录（这里是 `openh264/`），Zig 会自动剥离它作为包根。

### 5.2 头文件同名冲突与“编译顺序”

openh264 上游把代码拆成 4 个静态库（`common`、`processing`、`encoder`、`decoder`），原因是编码器和解码器各自带有**同名但内容不同**的头文件，最典型的是：

```
codec/encoder/core/inc/mv_pred.h
codec/decoder/core/inc/mv_pred.h
```

如果用一个统一的 `-I` 列表编译所有 `.cpp`，先加入的 `encoder/core/inc` 会遮蔽解码器的 `mv_pred.h`，于是出现：

```
error: unknown type name 'SMbCache'
error: unknown type name 'SMVUnitXY'
```

因此打包脚本按上游分组，为每组单独设置 include 搜索路径，再分别编译。这样“编译顺序”由分组保证，而不是靠一个全局 include 列表碰运气。

### 5.3 COFF 不支持多文件合并为一个 object

最初把一组 `.cpp` 交给一个 `b.addObject()`，在 Windows/COFF 目标上报错：

```
error: coff does not support linking multiple objects into one
```

解决：**每个 `.cpp` 生成一个 object**，再把这些 object 通过 `addObjectFile()` 合并进单个静态库：

```zig
for (groups) |group| {
    for (group.files) |file| {
        const obj = b.addObject(.{ .name = ..., .root_module = ... });
        for (group.include_paths) |p| obj.root_module.addIncludePath(b.path(p));
        obj.root_module.addCSourceFiles(.{ .root = b.path("upstream"), .files = &.{file}, .flags = flags });
        lib.root_module.addObjectFile(obj.getEmittedBin());
    }
}
```

这与 openh264 上游 `link_whole` 四个静态库的效果等价。

### 5.4 关闭汇编

openh264 的 x86 加速依赖 nasm 汇编（`x86/*.asm`）。本打包**不定义** `X86_ASM`，只编译可移植的 C/C++ 回退实现，因此：

- 不需要为 openh264 额外引入汇编步骤；
- FFmpeg 自身的 x86 汇编仍按原逻辑由 nasm 处理，不受影响。

### 5.5 头文件导出

打包脚本把 `upstream/codec/api` 安装到 `include/`，从而向 FFmpeg 暴露：

```c
#include <wels/codec_api.h>
```

`lib.root_module.linkLibrary(openh264_dep.artifact("openh264"))` 会把这个 include 路径传递给 FFmpeg。

### 5.6 重新生成该 tarball（维护用）

```powershell
# 1. 下载官方源码
Invoke-WebRequest -Uri https://github.com/cisco/openh264/archive/refs/tags/v2.7.0.tar.gz -OutFile openh264-2.7.0.tar.gz
tar -xzf openh264-2.7.0.tar.gz

# 2. 组装精简源码（不要带 res/、test/ 等测试向量，压缩包会从 60MB 级别降到 1MB 级别）
New-Item -ItemType Directory -Force deps\openh264\upstream | Out-Null
Copy-Item openh264-2.7.0\codec          deps\openh264\upstream -Recurse
Copy-Item openh264-2.7.0\LICENSE        deps\openh264\upstream
Copy-Item openh264-2.7.0\README.md      deps\openh264\upstream
Copy-Item openh264-2.7.0\openh264.def   deps\openh264\upstream

# 3. 从现有包中取出 build.zig/build.zig.zon（若目录仍存在则跳过）
tar -xzf deps\openh264.tar.gz -C deps openh264/build.zig openh264/build.zig.zon

# 4. 重新打包（必须只有一个顶层目录 openh264/）
tar -czf deps\openh264.tar.gz --exclude=openh264/.zig-cache --exclude=openh264/zig-out -C deps openh264

# 5. 生成新的 hash 并写回 build.zig.zon
zig fetch --save=openh264 deps\openh264.tar.gz
```

---

## 6. 构建过程中的错误、原因与解决方案

### 6.1 `invalid fingerprint`

```
build.zig.zon:1:2: error: invalid fingerprint: 0x6b9a7c1e2d4f8a30;
if this is a new or forked package, use this value: 0x8f6f61427c432c00
```

- **原因**：Zig 0.18 要求新建/分叉的包在 `build.zig.zon` 中提供 Zig 认可的指纹，任意值会被拒绝。
- **解决**：使用错误信息中给出的值。属于包元数据问题，与代码无关。
- **来源**：Zig 包管理器在 0.13 之后加入的 fingerprint 校验机制；编译器提示本身给出了正确值。

### 6.2 `LazyPath.path` 参数数量不匹配

```
build.zig:120:44: error: member function expected 2 argument(s), found 1
    lib.root_module.addIncludePath(upstream.path("codec/api"));
```

- **原因**：`b.path("upstream")` 返回 `std.Build.LazyPath`；在 Zig 0.18 中，`LazyPath` 的 `path` 方法是 `path(lazy_path, b, sub_path)`，用于拼接路径，不接受一个参数。这里与 `std.Build.path(sub_path)` 同名造成了误用。
- **解决**：直接使用 `b.path("upstream/codec/api")`，不要对 `LazyPath` 调 `.path()`。
- **来源**：Zig 0.18 `lib/std/Build.zig` 中 `LazyPath.path` / `Build.path` 的定义。

### 6.3 `coff does not support linking multiple objects into one`

- **原因**：Zig 的 `build-obj` 把多个翻译单元合并为一个 object 的能力受目标文件格式限制；COFF 不支持。
- **解决**：改为“每个源文件一个 object”，再合并进静态库（见 5.3）。
- **来源**：Zig 编译器在该目标下的直接报错；openh264 上游 `link_whole` 的组织方式。

### 6.4 同名头文件导致 `unknown type name 'SMbCache'`

- **原因**：`encoder/core/inc/mv_pred.h` 与 `decoder/core/inc/mv_pred.h` 同名；统一 include 路径时发生遮蔽。
- **解决**：按 common / processing / encoder / decoder 四组分别编译，每组使用自己的 include 顺序（见 5.2）。
- **来源**：openh264 `codec/*/meson.build` 的四库结构；上游 `link_whole` 用法。

### 6.5 依赖 hash 不匹配 / `unable to find artifact "openh264"`

```
error: hash mismatch: manifest declares openh264-2.7.0-ACxD... but the fetched package has N-V-...
panic: unable to find artifact "openh264"
```

- **原因**：Zig 的全局包缓存目录（本机为 `C:\Users\wei\AppData\Local\zig\p`）在受限沙箱中不可写。依赖抓取回退后，本地 `zig-pkg` 中出现的是**未剥离顶层目录**的包（目录里仍然是 `openh264/build.zig`），包管理器读不到根目录的 `build.zig.zon`，于是按“无名包”计算为 `N-V-...` 哈希；而清单里写的是带名字/版本的 `openh264-2.7.0-...`，两者不一致；随后自然也找不到名为 `openh264` 的 artifact。
- **解决**：
  1. 用 `zig fetch --save=openh264 deps/openh264.tar.gz` 生成标准的 named hash（`openh264-2.7.0-ACxD...`）；
  2. 删除被错误物化的 `zig-pkg/N-V-...` 目录；
  3. 在允许写全局缓存的环境（普通终端即可；本机因沙箱限制需脱离沙箱执行）重新运行 `zig build`。
- **备注**：在普通开发机上直接执行 `zig build` 即可，Zig 会自行完成抓取与缓存，不会出现该问题。
- **来源**：Zig 包管理器缓存/哈希机制；`zig fetch --help` 的 `--save` 行为。

### 6.6 Windows DLL 没有任何导出符号

- **现象**：`.linkage = .dynamic` 可以生成 `ffmpeg.dll`，但导入库为空，链接 `show_metadata_c` 时找不到 `avcodec_*` 等符号。
- **原因**：PE/COFF 的 DLL 默认只导出显式标记的符号。上游 FFmpeg 在 MinGW 下依靠 configure 生成的 `.def` 文件导出；本仓库没有这些 `.def`。
- **解决**：Windows 下设置

  ```zig
  lib.dll_export_fns = true;
  ```

  对应 Zig 命令行选项 `-fdll-export-fns`，会把具有外部链接的函数标记为 DLL 导出。验证后 `ffmpeg.lib` 中包含 `avcodec_find_encoder_by_name`、`avcodec_send_frame` 等符号。
- **来源**：`zig build-lib --help` 中的 `-fdll-export-fns`；`std.Build.Step.Compile.dll_export_fns`。

### 6.7 C++ 运行时未链接（openh264 是 C++）

- **原因**：FFmpeg 本体是 C，openh264 是 C++。最终把静态 openh264 链进 DLL 时，需要 C++ 运行库提供 `operator new/delete`、`__cxa_*` 等符号。
- **解决**：FFmpeg 根模块设置 `.link_libcpp = true`；openh264 包内编译 object/静态库时同样开启 `link_libcpp`。
- **结果**：最终 `ffmpeg.dll` 自带 C++ 运行时，不需要额外分发 openh264 DLL。
- **来源**：Zig `std.Build.Module.link_libcpp`。

### 6.8 编译通过但运行时找不到 `libopenh264`

- **原因**：FFmpeg 通过 `codec_list.c` 静态注册编解码器；仅编译 `libopenh264enc.c` 不会自动出现在列表中。
- **解决**：在 `codec_list.c` 增加 `&ff_libopenh264_encoder`、`&ff_libopenh264_decoder`，并确保 `CONFIG_LIBOPENH264` / `_ENCODER` / `_DECODER` 均为 true。
- **来源**：本仓库 `README.md` 的 “Update Process” 第 5 步（`libavcodec/codec_list.c` 为 configure 生成文件，需要手工维护）；FFmpeg `configure --enable-libopenh264` 的行为。

### 6.9 `CONFIG_*` 宏放错配置文件

- **原因**：本仓库的配置值分成 `common_config`（进入 `config.h`/`config.asm`）与 `config_components_values`（进入 `config_components.h`）。`CONFIG_LIBOPENH264` 属于前者，`CONFIG_LIBOPENH264_ENCODER/DECODER` 属于后者。
- **解决**：分别在对应位置修改（见 4.2）。

---

## 7. 验证

### 7.1 检查 DLL 中确实包含 openh264

```powershell
python -c "d=open(r'zig-out/bin/ffmpeg.dll','rb').read(); print(b'libopenh264' in d, b'WelsCreateSVCEncoder' in d)"
```

输出：

```
True True
```

### 7.2 检查导入库导出符号

```powershell
python -c "import re;d=open(r'zig-out/lib/ffmpeg.lib','rb').read();n=set(s.decode() for s in re.findall(rb'[A-Za-z_][A-Za-z0-9_@]{4,}',d));print('avcodec_find_encoder_by_name' in n, 'avcodec_send_frame' in n)"
```

输出：

```
True True
```

### 7.3 运行时确认编解码器已注册

编译并运行一个最小 C 程序：

```c
#include <stdio.h>
#include <libavcodec/avcodec.h>
int main(void) {
    const AVCodec *e = avcodec_find_encoder_by_name("libopenh264");
    const AVCodec *d = avcodec_find_decoder_by_name("libopenh264");
    printf("encoder=%s decoder=%s\n", e ? e->name : "(null)", d ? d->name : "(null)");
    return (e && d) ? 0 : 1;
}
```

```powershell
zig cc -target x86_64-windows-gnu -I zig-out/include check.c zig-out/lib/ffmpeg.lib -o check.exe
$env:PATH = "E:\agent_projects\ffmpeg\zig-out\bin;$env:PATH"
.\check.exe
```

实际输出：

```
encoder=libopenh264 decoder=libopenh264
```

---

## 8. 使用方式（消费者）

- 头文件：`zig-out/include`（`libav*/`、`libsw*/`）
- 导入库：`zig-out/lib/ffmpeg.lib`
- 运行时 DLL：`zig-out/bin/ffmpeg.dll`（需要与可执行文件同目录或在 `PATH` 中）

示例（zig cc / MinGW）：

```powershell
zig cc -target x86_64-windows-gnu -I zig-out/include app.c zig-out/lib/ffmpeg.lib -o app.exe
Copy-Item zig-out/bin/ffmpeg.dll .
.\app.exe
```

编码器名称：`libopenh264`（例如 `avcodec_find_encoder_by_name("libopenh264")`）。

---

## 9. 参考来源

1. Zig 构建系统中文文档：<https://jiacai2050.github.io/x/zig-build/>
2. Zig 官方 Build System 文档：<https://ziglang.org/learn/build-system/>
3. FFmpeg 编译指南：<https://trac.ffmpeg.org/wiki/CompilationGuide>
4. ffmpeg-kit（FFmpeg 移植/裁剪参考）：<https://github.com/arthenica/ffmpeg-kit>
5. cisco/openh264 官方源码与构建说明：<https://github.com/cisco/openh264>
6. openh264 `codec/*/meson.build`：四库拆分与 `link_whole`
7. 本仓库 `README.md` 的 “Update Process”：`codec_list.c` 等生成文件的维护规则
8. Zig 0.18 源码：`lib/std/Build/Step/Compile.zig`（`dll_export_fns`）、`lib/std/Build/Module.zig`（`link_libcpp`）、`lib/std/Build.zig`（`LazyPath.path`）

---

## 10. 复现步骤（TL;DR）

```powershell
# 生产构建
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast

# 调试构建（单独输出目录，避免覆盖生产产物）
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug
```

产物：

```
zig-out/bin/ffmpeg.dll          # 生产 DLL
zig-out/lib/ffmpeg.lib          # 导入库
zig-out/include/                # FFmpeg 公共头文件
zig-out/debug/bin/ffmpeg.dll    # 调试 DLL
```

---

## 11. 依赖抓取失败恢复工具（tools/ffdeps）

当 `zig build` 因 `git+https://` 依赖抓取失败时，可用 `tools/` 下的 Go 工具先把
依赖镜像到本地：

```powershell
cd tools
go build -o ffdeps.exe ./cli

.\ffdeps.exe list    -root ..                 # 只读查看
.\ffdeps.exe fetch   -root .. -dry-run        # 只打印计划
.\ffdeps.exe fetch   -root .. -proxy $Env:https_proxy
.\ffdeps.exe clean   -root ..                 # 删除 deps/，保留状态文件
.\ffdeps.exe clean-build -root ..             # 清理 Zig 全局缓存、.zig-cache、zig-out
.\ffdeps.exe clean-build -root .. -dry-run    # 预览将被清理的目录
.\ffdeps.exe init-script -root ..             # 写入 default 跨平台构建命令
.\ffdeps.exe add-script -root .. test 'echo ${HOME}'
.\ffdeps.exe build -root ..                   # 执行 scripts.default
.\ffdeps.exe build -root .. test              # 执行 scripts.test
.\ffdeps.exe reset   -root ..                 # 按原始值恢复清单（同 restore）
.\ffdeps.exe restore -root ..                 # 按原始值恢复清单
.\ffdeps.exe fetch   -root .. -gen "openh264@2.7.0"
                                              # 下载后在 deps/openh264 生成 Zig 包
.\ffdeps.exe fetch   -root .. -gen "mylib@1.0.0=third_party/mylib"
                                              # 从项目内已有源码目录生成
```

- `git+...` 依赖 → 克隆到项目根 `deps/<name>`，清单改写为 `.path`。
- `http(s)://...` 归档 → 下载并解包到 `deps/<name>`，同样改写为 `.path`。
  下级清单里的相对 `.url` 在 Zig 中非法（`invalid URI`），因此归档也必须解包。
- 同一来源始终映射到同一目录；同名不同来源加哈希后缀，避免 Zig 报
  `contradictory hash`。
- 递归处理依赖自身的 `build.zig.zon`，并对旧版 Zig API
  （`autoconf_undef` → `autoconf_header`）做兼容修正。
- 原始 URL / hash / 依赖结构体原文记录在项目根 `build.zig.zon.json`。
- `clean` 只删除 `deps/`，不修改状态文件，因此可安全反复执行。清单保持远程
  地址时，下一次 `fetch` 会重新下载依赖；openh264 也会重新下载并在
  `deps/openh264` 中重新生成 Zig 包。
- `fetch -gen name[@version][=dir]` 会扫描 C/C++ 源码并生成
  `build.zig` + `build.zig.zon`：
  - 省略 `=dir` 时，在名为 `name` 的依赖本地化目录（如 `deps/openh264`）
    中生成；提供 `=dir` 时从已有源码目录生成。
  - 按源码目录第一级分组，每组使用自己的 include 顺序；
  - 递归解析 `#include`，自动补上跨组头文件目录；
  - 自动排除 `test/`、`example/`、`build/` 以及 x86/arm/mips 等架构专用目录；
  - 只把 `api/`、`include/` 下的公开头文件安装到依赖的 include 目录；
  - 自动计算 Zig 要求的 fingerprint，生成文件可删除后随时重建。
  - `-gen` 参数会写入 `build.zig.zon.json` 的 `generate` 字段（`dir` 记录为
    例如 `deps/openh264` 的相对路径）；之后不带 `-gen` 执行 `fetch` 时会复用
    该记录，自动重建对应包。
- 工具代码位于 `tools/cli` 与 `tools/internal/{zon,deps}`，含中英文注释与单元测试。

更多使用说明见 `AGENT.md` / `CLAUDE.md` / `DEEPSEEK.md`。

---

## 12. Win64 原生视频解码器修复（CABAC 内联汇编）

`tests/goffmpeg` 通过 purego 调用 DLL 时发现：原生 H.264/HEVC 解码会在
`avcodec_send_packet` 崩溃。纯 C 程序复现后，用 PDB + llvm-symbolizer 定位到：

```
get_cabac_inline_x86
  libavcodec/x86/cabac.h:199
```

根因是 x86 CABAC 内联汇编在 Zig/Clang 的 `x86_64-windows-gnu`（COFF）目标下
不可靠。修复方式为跳过 x86 CABAC 内联汇编，使用 `cabac_functions.h` 的 C 回退：

- `libavcodec/cabac_functions.h`：不包含 `x86/cabac.h`
- `libavcodec/h264_cabac.c`：不包含 `x86/h264_cabac.c`
- `libavcodec/x86/h264_cabac.c`：编译单元置空

更干净的等价方案是在 `build.zig` 的 `common_config` 设置
`.HAVE_INLINE_ASM = false`；本环境因 Windows Defender 拦截新生成的
`configurer.exe`，改用源码级修复。

完整的测试、定位过程与验证数据见 `tests/goffmpeg/BUG_FIXED.md`。

---

## 13. 跨平台构建（Windows / Linux / macOS）

一次性产出动态库、静态库与可执行文件：

```powershell
zig build -Dtarget=x86_64-windows-gnu  -Doptimize=ReleaseFast
zig build -Dtarget=x86_64-linux-gnu    -Doptimize=ReleaseFast --prefix zig-out/linux-x86_64
zig build -Dtarget=aarch64-macos       -Doptimize=ReleaseFast --prefix zig-out/macos-aarch64
zig build -Dtarget=x86_64-macos        -Doptimize=ReleaseFast --prefix zig-out/macos-x86_64
```

产物（每个平台）：

| 类型 | Windows | Linux | macOS |
| --- | --- | --- | --- |
| 动态库 | `ffmpeg.dll` + `ffmpeg.lib` | `libffmpeg.so` | `libffmpeg.dylib` |
| 静态库 | `ffmpeg_static.lib` | `libffmpeg_static.a` | `libffmpeg_static.a` |
| 可执行文件 | `show_metadata_c.exe` / `show_metadata_static.exe` / `show_metadata_zig.exe` | 同名（无 `.exe`） | 同名 |

跨平台修复：

1. **ELF 共享库 asm 重定位失败**
   - 现象：`relocation R_X86_64_PC32 cannot be used against symbol ...;
     recompile with -fPIC`。
   - 原因：x86 汇编直接引用内部数据符号，ELF 共享库要求符号不可抢占。
   - 修复：新增 `ffmpeg.map` 版本脚本，只导出 `av*` / `sws_*` / `swr_*` / `pp_*`，
     其余设为 local；等价于上游使用的 `-Wl,-Bsymbolic`。
2. **内联汇编 32S 重定位失败**
   - 现象：`relocation R_X86_64_32S cannot be used against local symbol`。
   - 原因：`libavutil/x86/asm.h` 用 `defined(PIC)` 选择 rip-relative 直接寻址，
     但 build.zig 只生成了 `CONFIG_PIC`。
   - 修复：非 Windows 下给 C 编译加 `-DPIC=1`。
3. **aarch64/arm 链接失败：`___real_avcodec_*` 未定义**
   - 原因：`neontest.c` 属于 `--enable-neon-clobber-test` 专用测试，
     需要链接器 `--wrap` 参数，但之前被无条件编入。
   - 修复：从 `all_sources` 中禁用 4 个 `neontest.c`。
4. **静态库与静态可执行文件**
   - 用同一模块额外生成 `ffmpeg_static`，并新增 `show_metadata_static`
     验证静态库可独立链接。

运行验证：

- Windows：`tests/goffmpeg/ffmpegtest.exe -mode all`，以及
  `show_metadata_*.exe`。
- Linux：通过 WSL(Ubuntu) 运行交叉编译产物，视频与图片压缩结果与 Windows 一致。
- macOS：本次仅做交叉编译验证（无法在 Windows 上执行 Mach-O 程序）。
