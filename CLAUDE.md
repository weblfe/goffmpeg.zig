# CLAUDE.md — FFmpeg (Zig build) Agent Notes

Read this before modifying the build. It is the short, operational version of
`AGENT.md`; use `AGENT.md` for the full guide and `BUILD.md` for the detailed
build log and troubleshooting history.

## What this repository is

A Zig-packaged fork of FFmpeg (`allyourcodebase/ffmpeg`). `build.zig` replaces
FFmpeg's `configure`/`make`. The build produces one library named `ffmpeg`
(`ffmpeg.dll` + `ffmpeg.lib` on Windows), not separate `avcodec.dll` etc.

Enabled external codecs: OpenH264 (`libopenh264` encoder + decoder),
libmp3lame, libvorbis, libogg. zlib is always linked; TLS is optional.

## Toolchain and target

- Zig `0.18.0-dev.1452+1261d08ff`
- Go 1.22+ only for `tools/ffdeps`
- Target: `x86_64-windows-gnu`

```powershell
zig version

# If external network access requires a proxy, first check whether `http_proxy`/`https_proxy` are set within the **same PowerShell session**; if they are not set, remind the user to configure them.

```powershell
$Env:http_proxy  = "http://127.0.0.1:xxx"
$Env:https_proxy = "http://127.0.0.1:xxx"
```

## Build commands

```powershell
# Production
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast

# Debug (separate prefix, do not overwrite production)
zig build -Dtarget=x86_64-windows-gnu -Doptimize=Debug --prefix zig-out/debug
```

Expected artifacts:

```
zig-out/bin/ffmpeg.dll
zig-out/lib/ffmpeg.lib
zig-out/include/
zig-out/debug/bin/ffmpeg.dll
```

## When `zig build` cannot fetch dependencies

Use the Go tool in `tools/`:

```powershell
cd tools
go build -o ffdeps.exe ./cli

.\ffdeps.exe list    -root ..
.\ffdeps.exe fetch   -root .. -proxy $Env:https_proxy -dry-run
.\ffdeps.exe fetch   -root .. -proxy $Env:https_proxy
.\ffdeps.exe restore -root ..
```

Behavior:

- `git+https://...` → cloned to `deps/<name>` and rewritten to
  `.path = "deps/<name>"`.
- `https://...tar.gz` → downloaded to `deps/<name><ext>` and rewritten to a local
  `.url`.
- Processes cloned dependencies' manifests recursively.
- Saves original URLs/hashes/entries to `build.zig.zon.json` at the project root.
- `restore` reverts manifests byte-for-byte from `original_entry`.

## Non-negotiable OpenH264 invariants

1. Config flags, in the correct sets:
   - `common_config`: `CONFIG_LIBOPENH264 = true`
   - `config_components_values`: `CONFIG_LIBOPENH264_ENCODER = true`,
     `CONFIG_LIBOPENH264_DECODER = true`
2. Sources in `all_sources`:
   `libavcodec/libopenh264.c`, `libopenh264dec.c`, `libopenh264enc.c`.
3. Registry in `libavcodec/codec_list.c`:
   `&ff_libopenh264_encoder`, `&ff_libopenh264_decoder`.
4. `libavcodec/libopenh264enc.c` includes `<wels/codec_api.h>`; the openh264
   package installs `codec/api` as `wels/`.
5. OpenH264 is C++ → `.link_libcpp = true` on the FFmpeg module.
6. Windows DLL exports → `lib.dll_export_fns = true`.
7. The openh264 Zig package must keep:
   - four compile groups (common/processing/encoder/decoder) to avoid same-name
     header collisions (`mv_pred.h`);
   - one object per `.cpp` (COFF cannot merge multiple TUs);
   - assembly disabled (portable C/C++ path).
8. x86 CABAC inline asm is disabled in source for Win64; native H.264/HEVC
   decoding crashes in `get_cabac_inline_x86` otherwise. Details and validation:
   `tests/goffmpeg/BUG_FIXED.md`.

## Validation after changes

```powershell
python -c "d=open(r'zig-out/bin/ffmpeg.dll','rb').read(); print(b'libopenh264' in d, b'WelsCreateSVCEncoder' in d)"
python -c "import re;d=open(r'zig-out/lib/ffmpeg.lib','rb').read();n=set(s.decode() for s in re.findall(rb'[A-Za-z_][A-Za-z0-9_@]{4,}',d));print('avcodec_find_encoder_by_name' in n)"
```

Additionally compile and run a small C check that calls
`avcodec_find_encoder_by_name("libopenh264")` and
`avcodec_find_decoder_by_name("libopenh264")`. See `AGENT.md` §6 and
`BUILD.md` §7.

## Change discipline

- Prefer `build.zig` / config changes over editing upstream C sources.
- When enabling a new external codec, update **all three**: config flags,
  `all_sources`, and `codec_list.c`.
- Rebuild both ReleaseFast and Debug after build-system changes.
- Do not commit `zig-out/`, `zig-pkg/`, `.zig-cache/`, `tools/ffdeps.exe`, or
  large downloaded dependency trees unless explicitly asked.
- Keep `BUILD.md` up to date when build behavior or error handling changes.

## Consumer test (purego)

```powershell
cd tests/goffmpeg
go build -o ffmpegtest.exe ./cmd/ffmpegtest
.\ffmpegtest.exe -mode all -log-level 24
```

Compresses an MP4 (H.264/HEVC decode + libopenh264 encode, AAC remux) and a JPEG.
Output: `tests/output`. Bug history: `tests/goffmpeg/BUG_FIXED.md`.

## Pointers

- Full guide: `AGENT.md`
- Build history / error causes / sources: `BUILD.md`
- Chinese guide: `DEEPSEEK.md`
- Upstream update process: `README.md` → "Update Process"
