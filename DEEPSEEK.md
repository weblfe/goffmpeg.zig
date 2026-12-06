# DEEPSEEK.md — 开发、编译与维护指引

本仓库是 FFmpeg 的 Zig 打包版本（`allyourcodebase/ffmpeg` 分叉）。构建系统由
`build.zig` 取代 FFmpeg 官方的 `configure`/`make`，最终只产出一个名为
`ffmpeg` 的库（Windows 下为 `ffmpeg.dll` + `ffmpeg.lib`）。

已启用的外部编解码器：**OpenH264**（`libopenh264` 编码器 + 解码器）、
libmp3lame、libvorbis、libogg；另外固定链接 zlib，TLS 可选。

---

## 1. 工具链

| 工具 | 本机版本 |
| --- | --- |
| Zig | `0.18.0-dev.1452+1261d08ff` |
| Go | 1.22+（仅 `tools/ffdeps` 使用） |
| git | 任意较新版本 |
| 目标 | `x86_64-windows-gnu` |

检查版本：

```powershell
zig version
```

如果外网需要代理，请在**同一个 PowerShell 会话**里先判断http_proxy/https_proxy 是否设置,没有设置提醒用户配置：

```powershell
$Env:http_proxy  = "http://127.0.0.1:xxx"
$Env:https_proxy = "http://127.0.0.1:xxx"
```

`zig`、`git`、`curl.exe` 都会读取小写的 `http_proxy` / `https_proxy`。

---

## 2. 编译命令

生产构建（ReleaseFast）：

```powershell
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
```

调试构建（使用独立输出目录，避免覆盖生产产物）：

```powershell
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug
```

产物：

```
zig-out/bin/ffmpeg.dll          # 生产 DLL
zig-out/lib/ffmpeg.lib          # 导入库
zig-out/include/                # FFmpeg 公共头文件
zig-out/debug/bin/ffmpeg.dll    # 调试 DLL
```

不要把 Debug 与 ReleaseFast 输出到同一个 prefix，否则后一次构建会覆盖前一次。

---

## 3. 依赖抓取失败时的处理

Zig 会根据 `build.zig.zon` 抓取依赖。若 `git+https://` 依赖抓取失败，使用
`tools/` 下的 Go 工具：

```powershell
cd tools
go build -o ffdeps.exe ./cli

# 查看当前依赖（只读）
.\ffdeps.exe list -root ..

# 只打印计划，不下载、不写文件
.\ffdeps.exe fetch -root .. -proxy $Env:https_proxy -dry-run

# 真正下载并改写清单
.\ffdeps.exe fetch -root .. -proxy $Env:https_proxy

# 按 build.zig.zon.json 恢复原始清单
.\ffdeps.exe restore -root ..
```

`fetch` 的行为：

1. 解析 `build.zig.zon` 的 `.dependencies`；
2. `git+...` 依赖：克隆到 `<清单目录>/deps/<name>`，并把条目从
   `.url = "git+..."` 改成 `.path = "deps/<name>"`；
3. `http(s)://...` 归档：下载到 `<清单目录>/deps/<name><ext>`，把 `.url`
   改成该本地文件；
4. 对每个克隆下来的 git 依赖，继续递归处理它自己的 `build.zig.zon`，
   因此嵌套的 `git+https` 也会被本地化；
5. 把所有原始值记录到项目根的 `build.zig.zon.json`。

`build.zig.zon.json` 里的 `manifests` 以清单相对路径为键，每个依赖记录
`original_url`、`original_hash`、`original_entry`（依赖结构体的完整原文）和
本地路径。`restore` 用 `original_entry` 替换当前值，因此注释和格式不会丢失。

限制：

- 归档包按原样下载，**不**解包/重打包；归档包内部的依赖仍由 Zig 解析。
- 本工具是“抓取失败后的恢复/镜像工具”，不替代 `zig build`。

---

## 4. 关键文件

| 文件 | 职责 |
| --- | --- |
| `build.zig` | 目标/优化选项、配置头（`config.h`、`config_components.h`）、源码列表 `all_sources`、库创建与链接 |
| `build.zig.zon` | 包元数据与依赖声明 |
| `libavcodec/codec_list.c` | 编解码器静态注册表；`avcodec_find_*_by_name` 依赖它 |
| `deps/openh264.tar.gz` | Cisco OpenH264 2.7.0 的本地 Zig 包 |
| `tools/` | `ffdeps` Go 工具 |
| `BUILD.md` | 完整构建过程、错误原因与解决方案 |
| `AGENT.md` / `CLAUDE.md` | 英文指引 |
| `DEEPSEEK.md` | 本文件 |

最终只生成一个合并库，所有 FFmpeg 组件都在同一个 `ffmpeg.dll` 中，没有独立的
`avcodec.dll`、`avformat.dll` 等。

---

## 5. OpenH264 集成的硬约束

修改构建时不要破坏以下几点：

1. 配置开关（位于 `build.zig` 的两个不同配置集合）：
   - `common_config`：`.CONFIG_LIBOPENH264 = true`
   - `config_components_values`：`.CONFIG_LIBOPENH264_ENCODER = true`、
     `.CONFIG_LIBOPENH264_DECODER = true`
2. `all_sources` 中的三个包装源文件：
   - `libavcodec/libopenh264.c`
   - `libavcodec/libopenh264dec.c`
   - `libavcodec/libopenh264enc.c`
3. `libavcodec/codec_list.c` 中注册：
   - `&ff_libopenh264_encoder`
   - `&ff_libopenh264_decoder`
4. `libavcodec/libopenh264enc.c` 包含 `<wels/codec_api.h>`；openh264 包把
   `codec/api` 安装为 `wels/`，由 `linkLibrary(openh264_dep.artifact("openh264"))`
   传递 include 路径。
5. OpenH264 是 C++，FFmpeg 模块必须保持 `.link_libcpp = true`。
6. Windows DLL 导出：保持 `lib.dll_export_fns = true`。
7. openh264 的 Zig 包结构是刻意设计的：
   - 按 `common` / `processing` / `encoder` / `decoder` 四组编译，避免
     编码器与解码器同名头文件（如 `mv_pred.h`）互相遮蔽；
   - 每个 `.cpp` 单独生成 object，因为 COFF 不支持把多个翻译单元合并进
     一个 object；
   - 关闭汇编（不定义 `X86_ASM`），使用可移植的 C/C++ 回退实现。
8. Win64 构建下已禁用 x86 CABAC 内联汇编，否则原生 H.264/HEVC 解码会在
   `get_cabac_inline_x86` 崩溃。详见 `tests/goffmpeg/BUG_FIXED.md`；不要在没有
   运行 purego/C 解码测试的情况下重新启用。

---

## 6. 验证

每次改完构建配置，至少做以下验证：

```powershell
# 1) 两种配置都要能构建
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug

# 2) DLL 中确实包含 openh264
python -c "d=open(r'zig-out/bin/ffmpeg.dll','rb').read(); print(b'libopenh264' in d, b'WelsCreateSVCEncoder' in d)"

# 3) 导入库确实导出公共 API
python -c "import re;d=open(r'zig-out/lib/ffmpeg.lib','rb').read();n=set(s.decode() for s in re.findall(rb'[A-Za-z_][A-Za-z0-9_@]{4,}',d));print('avcodec_find_encoder_by_name' in n)"
```

再写一个最小 C 程序做运行时验证：

```c
#include <libavcodec/avcodec.h>
#include <stdio.h>
int main(void) {
    const AVCodec *e = avcodec_find_encoder_by_name("libopenh264");
    const AVCodec *d = avcodec_find_decoder_by_name("libopenh264");
    printf("encoder=%s decoder=%s\n", e ? e->name : "(null)", d ? d->name : "(null)");
    return (e && d) ? 0 : 1;
}
```

完整编译/运行命令见 `BUILD.md` 第 7 节。

### purego 调用测试

`tests/goffmpeg` 通过 purego 从 Go 调用 DLL，压缩 MP4 与 JPEG：

```powershell
cd tests/goffmpeg
go build -o ffmpegtest.exe ./cmd/ffmpegtest
.\ffmpegtest.exe -mode all -log-level 24
```

视频：H.264/HEVC 解码 + libopenh264 编码，AAC 音轨 remux；图片：mjpeg。
输出到 `tests/output`。解码器崩溃的定位与修复见 `tests/goffmpeg/BUG_FIXED.md`。

---

## 7. 维护流程

### 升级 OpenH264

1. 下载目标版本的官方源码；
2. 替换 `deps/openh264/upstream`（只保留 `codec/` 源码，不要带 `res/`、
   `test/` 等测试向量）；
3. 重新打包，压缩包必须只有一个顶层目录 `openh264/`；
4. 运行 `zig fetch --save=openh264 deps/openh264.tar.gz` 生成新 hash；
5. 把 `zig fetch` 输出的 hash 写回 `build.zig.zon`；
6. 重新构建并做第 6 节的验证。

具体命令见 `BUILD.md` 第 5.6 节。

### 新增其它外部编解码器

1. 在 `build.zig.zon` 增加依赖，并在 `build.zig` 中 `linkLibrary`；
2. 在正确的配置集合中打开 `CONFIG_*`（`config.h` 与 `config_components.h`
   是两个不同的集合）；
3. 把包装 `.c` 文件加入 `all_sources`；
4. 把编解码器符号加入 `libavcodec/codec_list.c`；
5. 如果库是 C++，给 FFmpeg 模块加 `link_libcpp`；
6. 构建后用 `avcodec_find_*_by_name` 验证。

### 跟进 FFmpeg 上游

按 `README.md` 的 “Update Process” 执行，重点：

- 重新生成 `codec_list.c`、`parser_list.c`、`bsf_list.c`、
  demuxer/muxer 列表；
- 对比上游生成的 `config.h` / `config_components.h` / `avconfig.h`，同步修改
  `build.zig`；
- 保留 `README.md` 中注明的本地改动（例如 `libavcodec/bsf`、`hevc`、`opus`
  的 include 路径）。

---

## 8. 常见问题

| 现象 | 原因 | 解决 |
| --- | --- | --- |
| 运行时找不到 `libopenh264` | 源文件编译了但没注册 | 在 `libavcodec/codec_list.c` 增加对应符号 |
| `hash mismatch ... N-V-...` / `unable to find artifact` | Zig 全局包缓存不可写，或包根目录未被正确识别 | 在普通终端运行；用 `zig fetch --save` 重新生成 hash |
| `ffmpeg.lib` 为空 / 链接找不到 `av_*` | PE DLL 默认不导出符号 | 保持 `lib.dll_export_fns = true` |
| 链接时 C++ 符号未定义 | OpenH264 是 C++，未链接 libc++ | 保持 `.link_libcpp = true` |
| `unknown type name 'SMbCache'` | 编码器/解码器同名头文件互相遮蔽 | 保持 openh264 包的四组编译结构 |
| `coff does not support linking multiple objects into one` | 一个 `addObject` 放了多个翻译单元 | 每个 `.cpp` 单独一个 object |
| 配置宏似乎没生效 | 放错配置集合 | `CONFIG_LIBOPENH264` ∈ `config.h`，`CONFIG_LIBOPENH264_*` ∈ `config_components.h` |
| 依赖抓取超时 | 未设置代理 | 构建前设置 `http_proxy` / `https_proxy` |

---

## 9. 维护约定

- 优先改 `build.zig` / 配置，而不是直接改上游 C 源码；
- 构建行为变化时同步更新 `BUILD.md`；
- 每次构建系统改动后，ReleaseFast 与 Debug 都要重新构建并验证；
- 不要提交 `zig-out/`、`zig-pkg/`、`.zig-cache/`、`tools/ffdeps.exe` 以及
  体积较大的依赖目录（除非明确要求）；
- 保留上游许可证文件（`COPYING.*`、`LICENSE.md`）。
