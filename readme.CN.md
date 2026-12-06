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
* [x] openh264（H.264 编解码器）
* [x] zlib

可以按需继续添加。

## zigdeps（tools/cli）

`tools/cli` 会编译出一个名为 `zigdeps.exe` 的小工具，用于：

- 下载 `build.zig.zon` 中声明的网络依赖；
- 把依赖改写为本地 `deps/` 路径；
- 将原始值记录到 `build.zig.zon.json`；
- 为普通 C/C++ 源码目录自动生成 Zig 包。

`tools/` 是独立的 Go 模块，因此需要在 `tools` 目录内编译：

```powershell
cd tools
go build -o ..\zigdeps.exe ./cli
```

> 在仓库根目录执行 `go build tools/cli -o zigdeps.exe` 不可用：根目录没有
> `go.mod`，而 `tools/` 是独立模块。

### 命令

```text
zigdeps fetch   [-root .] [-deps deps] [-proxy URL] [-force] [-keep-git] [-dry-run]
                [-gen name[@version]=dir ...]
zigdeps clean   [-root .]
zigdeps reset   [-root .]      # 等价于 restore
zigdeps restore [-root .]
zigdeps list    [-root .]
```

### 依赖本地化

```powershell
# 如默认网络不可达，可使用系统 HTTP 代理
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy

.\zigdeps.exe fetch -root .
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
```

- `git+https://...` 依赖会克隆到 `deps/<name>`。
- HTTP(S) 归档会下载并解包到 `deps/<name>`。
- 两类依赖都会改写为 `.path` 依赖。
- 原始 URL、hash 和依赖结构体原文记录在 `build.zig.zon.json`。

### 清理与还原

```powershell
.\zigdeps.exe clean   -root .   # 删除 deps/，保留状态文件
.\zigdeps.exe reset   -root .   # 把 build.zig.zon 还原为原始 URL
.\zigdeps.exe restore -root .   # 与 reset 相同
.\zigdeps.exe list    -root .   # 查看当前映射
```

`clean` 只删除生成的依赖内容；`vendor/openh264-src` 等项目自有源码会保留，
因此 `reset` 后重新 `fetch` 即可继续构建。

### 从 C/C++ 源码生成 Zig 包

```powershell
.\zigdeps.exe fetch -root . -gen "openh264@2.7.0=vendor/openh264-src"
```

`-gen name[@version]=dir` 会扫描源码目录并生成 `build.zig` 与
`build.zig.zon`：

- 按源码目录的第一级分量自动分组；
- 递归解析 `#include`，为每组生成独立的 include 路径（用于同名头文件冲突）；
- 跳过 `test/`、`example/`、`build/`、`console/` 以及各架构专用目录；
- 把 `api/` 或 `include/` 下的公开头文件安装给依赖方；
- 自动生成合法的 Zig 包 fingerprint。

生成参数会写入 `build.zig.zon.json` 的 `generate` 字段，之后无需重复传
`-gen`：

```powershell
.\zigdeps.exe fetch -root .   # 复用已记录的生成参数
```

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

## 许可证

本包复制了上游 ffmpeg 项目的代码，因此也原样复制了原始许可证文件。在此之上
新增的 Zig 代码（即 `build.zig` 和 `av.zig`）采用 MIT 许可证：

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
