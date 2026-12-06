# AGENT.md — Development, Build and Maintenance Guide

This repository is a Zig-packaged fork of FFmpeg (`allyourcodebase/ffmpeg`).
It produces a **single** library artifact named `ffmpeg` (a DLL on Windows) and
uses `build.zig` instead of FFmpeg's `configure`/`make`.

Current external codecs: **OpenH264** (`libopenh264` encoder + decoder),
libmp3lame, libvorbis, libogg, plus zlib and optional TLS backends.

---

## 1. Toolchain

| Tool | Version used |
| --- | --- |
| Zig | `0.18.0-dev.1452+1261d08ff` |
| Go | 1.22+ (only for `tools/ffdeps`) |
| git | any recent version |
| Target | `x86_64-windows-gnu` |

Check Zig:

```powershell
zig version
```

# If external network access requires a proxy, first check whether `http_proxy`/`https_proxy` are set within the **same PowerShell session**; if they are not set, remind the user to configure them.

```powershell
$Env:http_proxy  = "http://127.0.0.1:xxx"
$Env:https_proxy = "http://127.0.0.1:xxx"
```

`zig`, `git` and `curl.exe` all honour the lowercase `http_proxy`/`https_proxy`.

---

## 2. Build commands

Production (ReleaseFast):

```powershell
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
```

Debug build, in a separate prefix so it does not overwrite production artifacts:

```powershell
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug
```

Outputs:

```
zig-out/bin/ffmpeg.dll          # production DLL
zig-out/lib/ffmpeg.lib          # import library
zig-out/include/                # public FFmpeg headers
zig-out/debug/bin/ffmpeg.dll    # debug DLL (when --prefix is used)
```

Do not mix Debug and ReleaseFast in the same prefix; Zig will overwrite the
artifact and the resulting DLL may be misleading.

---

## 3. Dependency fetching failures

Zig resolves dependencies declared in `build.zig.zon`. If `zig build` fails while
fetching a `git+https://` dependency, use the recovery tool in `tools/`:

```powershell
cd tools
go build -o ffdeps.exe ./cli

# Inspect current dependencies (read-only)
.\ffdeps.exe list -root ..

# Plan only, no downloads and no writes
.\ffdeps.exe fetch -root .. -proxy $Env:https_proxy -dry-run

# Download and rewrite manifests
.\ffdeps.exe fetch -root .. -proxy $Env:https_proxy

# Revert build.zig.zon to the recorded original values
.\ffdeps.exe restore -root ..
```

What `fetch` does:

1. Parses `build.zig.zon` and finds `.dependencies`.
2. For `git+...` entries: clones the repository into `<manifest-dir>/deps/<name>`
   and rewrites the entry from `.url = "git+..."` to `.path = "deps/<name>"`.
3. For plain `http(s)://...` archives: downloads to
   `<manifest-dir>/deps/<name><ext>` and rewrites `.url` to that local file.
4. Recursively processes the `build.zig.zon` of every cloned git dependency, so
   nested `git+https` dependencies are localized as well.
5. Records every original value in `build.zig.zon.json` at the project root.

`build.zig.zon.json` contains a `manifests` map keyed by manifest path. Each entry
stores `original_url`, `original_hash`, `original_entry` (exact source text) and
the localized path. `restore` replaces the current dependency struct with
`original_entry`, so comments and formatting are preserved.

Limitations:

- Archive packages are downloaded as-is and are **not** repacked. Dependencies
  declared inside an archive package still need to be resolvable by Zig.
- The tool does not replace `zig build`; it is a recovery/mirroring helper.

---

## 4. Key files and build graph

| File | Responsibility |
| --- | --- |
| `build.zig` | Target/optimize options, config headers (`config.h`, `config_components.h`), source groups (`all_sources`), library creation, linking |
| `build.zig.zon` | Package metadata and dependencies |
| `libavcodec/codec_list.c` | Static registry used by `avcodec_find_encoder/decoder_by_name`; external codecs must be added here |
| `deps/openh264.tar.gz` | Local Zig package for Cisco OpenH264 2.7.0 |
| `tools/` | `ffdeps` Go tool for localizing network dependencies |
| `BUILD.md` | Detailed build log, error causes and solutions |
| `CLAUDE.md` / `DEEPSEEK.md` | Agent guides (English / Chinese) |

The build produces one combined library. All FFmpeg components are linked into
the same `ffmpeg.dll`; there are no separate `avcodec.dll`, etc.

---

## 5. OpenH264 integration invariants

Do not break these when touching the build:

1. Config flags (two different config sets in `build.zig`):
   - `common_config`: `.CONFIG_LIBOPENH264 = true`
   - `config_components_values`: `.CONFIG_LIBOPENH264_ENCODER = true`,
     `.CONFIG_LIBOPENH264_DECODER = true`
2. Sources in `all_sources`:
   - `libavcodec/libopenh264.c`
   - `libavcodec/libopenh264dec.c`
   - `libavcodec/libopenh264enc.c`
3. Registry in `libavcodec/codec_list.c`:
   - `&ff_libopenh264_encoder`
   - `&ff_libopenh264_decoder`
4. Include path: `libavcodec/libopenh264enc.c` includes `<wels/codec_api.h>`.
   The openh264 package installs `codec/api` as `wels/`, and
   `linkLibrary(openh264_dep.artifact("openh264"))` propagates it.
5. C++ runtime: OpenH264 is C++; the FFmpeg module sets `.link_libcpp = true`.
6. Windows exports: `lib.dll_export_fns = true` because this fork has no
   upstream-generated `.def` files.
7. The openh264 Zig package has deliberate structure:
   - four compile groups (`common`, `processing`, `encoder`, `decoder`) because
     encoder and decoder ship headers with the same names (e.g. `mv_pred.h`);
   - one `addObject` per `.cpp` because COFF cannot merge several translation
     units into one object;
   - assembly is disabled (no `X86_ASM`), using portable C/C++ fallbacks.
8. x86 CABAC inline asm is disabled for this Win64 build. Native H.264/HEVC
   decoding crashes inside `get_cabac_inline_x86` otherwise. See
   `tests/goffmpeg/BUG_FIXED.md`; do not re-enable it without running the
   purego/C decoder tests.

---

## 6. Validation

Minimum checks after a build:

```powershell
# 1) Build both configurations
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug

# 2) DLL contains openh264
python -c "d=open(r'zig-out/bin/ffmpeg.dll','rb').read(); print(b'libopenh264' in d, b'WelsCreateSVCEncoder' in d)"

# 3) Import library exports the public API
python -c "import re;d=open(r'zig-out/lib/ffmpeg.lib','rb').read();n=set(s.decode() for s in re.findall(rb'[A-Za-z_][A-Za-z0-9_@]{4,}',d));print('avcodec_find_encoder_by_name' in n)"
```

Runtime registration check (compile a tiny C program):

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

See `BUILD.md` §7 for the exact compile/run commands.

### purego consumer test

`tests/goffmpeg` calls the DLL from Go via `github.com/ebitengine/purego`:

```powershell
cd tests/goffmpeg
go build -o ffmpegtest.exe ./cmd/ffmpegtest
.\ffmpegtest.exe -mode all -log-level 24
```

It compresses an MP4 (video H.264/HEVC decode + libopenh264 encode, audio remux)
and a JPEG (mjpeg decode/encode), writing to `tests/output`. See
`tests/goffmpeg/BUG_FIXED.md` for the decoder bug, root cause and fix.

---

## 7. Maintenance workflows

### Update OpenH264

1. Download the desired upstream tag.
2. Replace `deps/openh264/upstream` (codec sources only; do not ship `res/` or
   `test/` test vectors).
3. Repack with a single top-level directory `openh264/`.
4. Regenerate the hash: `zig fetch --save=openh264 deps/openh264.tar.gz`.
5. Update the hash printed by `zig fetch` in `build.zig.zon`.
6. Rebuild and re-run the runtime registration check.

Detailed commands are in `BUILD.md` §5.6.

### Add another external codec

1. Add a dependency in `build.zig.zon` and link its artifact in `build.zig`.
2. Enable the right `CONFIG_*` flags in the correct config set (`config.h` vs
   `config_components.h`).
3. Add the wrapper `.c` files to `all_sources`.
4. Add the codec symbols to `libavcodec/codec_list.c`.
5. If the library is C++, set `link_libcpp` on the FFmpeg module.
6. Build, then verify with `avcodec_find_*_by_name`.

### Bump FFmpeg

Follow `README.md` → "Update Process". In particular:

- regenerate `codec_list.c`, `parser_list.c`, `bsf_list.c`, demuxer/muxer lists;
- diff the upstream `config.h` / `config_components.h` / `avconfig.h` and mirror
  changes in `build.zig`;
- keep the local modifications listed in `README.md` (e.g. include paths for
  `libavcodec/bsf`, `hevc`, `opus`).

---

## 8. Common pitfalls

| Symptom | Cause | Fix |
| --- | --- | --- |
| `avcodec_find_encoder_by_name("libopenh264")` returns NULL | codec compiled but not registered | add it to `libavcodec/codec_list.c` |
| `hash mismatch ... N-V-...` / `unable to find artifact` | Zig global package cache not writable or package root not found | run in a normal terminal, regenerate hash with `zig fetch --save` |
| Empty `ffmpeg.lib` / unresolved `av_*` when linking | PE DLL exports nothing by default | keep `lib.dll_export_fns = true` |
| Unresolved C++ symbols | OpenH264 is C++ and libc++ was not linked | keep `.link_libcpp = true` |
| `unknown type name 'SMbCache'` | encoder/decoder same-name headers shadow each other | keep the four separate compile groups in the openh264 package |
| `coff does not support linking multiple objects into one` | multiple translation units in one `addObject` | compile one `.cpp` per object |
| Config macro seems ignored | placed in the wrong config set | `CONFIG_LIBOPENH264` → `config.h`, `CONFIG_LIBOPENH264_*` → `config_components.h` |
| Network fetch times out | proxy not set | set `http_proxy` / `https_proxy` before `zig build` |

---

## 9. Rules for agents

- Prefer changing `build.zig` / config values over editing upstream C sources.
- Keep changes minimal and explain them in `BUILD.md` when build behavior changes.
- Do not commit `zig-out/`, `zig-pkg/`, `.zig-cache/`, `tools/ffdeps.exe`, or
  large downloaded dependency trees unless explicitly requested.
- Preserve upstream license files (`COPYING.*`, `LICENSE.md`).
- After any build-system change, rebuild **both** ReleaseFast and Debug and run
  the validation in §6.
