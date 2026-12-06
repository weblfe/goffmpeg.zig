# FFmpeg Packaged for Zig

This is a fork of [ffmpeg](https://ffmpeg.org/), packaged for Zig. Unnecessary
files have been deleted, and the build system has been replaced with
`build.zig`.

There are no system dependencies; the only thing required to build this package
is [Zig](https://ziglang.org/download/).

Zig API bindings are also provided via the "av" module. See `doc/examples` for
API usage examples.

## Usage

```
zig fetch --save=ffmpeg https://github.com/allyourcodebase/ffmpeg/archive/refs/tags/7.0.1-5.tar.gz
```

```zig
// build.zig
const ffmpeg_dep = b.dependency("ffmpeg", .{.target = target, .optimize = optimize});
```

Choose one:

- Just link ffmpeg:

  ```zig
  exe.root_module.linkLibrary(ffmpeg_dep.artifact("ffmpeg"));
  ```
- Add zig bindings with `@import("ffmpeg")`
  
  ```zig
  exe.root_module.addImport("ffmpeg", ffmpeg_dep.module("av"));
  ```

## Differences from Upstream

* Both a dynamic library (`ffmpeg` / `ffmpeg.dll`, `libffmpeg.so`,
  `libffmpeg.dylib`) and a static library (`ffmpeg_static`) are produced.
* The ffmpeg command line tool is not provided. Perhaps this could be added if
  desired.
* Documentation, tests, and tools are not provided.
* This package enables everything supported by the target; it does not expose
  configuration options to choose the set of supported codecs and formats.
* The set of external library integrations is fixed.

## External Libraries Included

* [x] libmp3lame
* [x] libvorbis
* [x] libogg
* [x] openh264 (H.264 encoder/decoder)
* [x] zlib

More can be added as desired.

## zigdeps (tools/zigdeps)

`tools/zigdeps` is a small Go project that builds `zigdeps.exe`. It downloads
network dependencies declared in `build.zig.zon`, rewrites them to local `deps/`
paths, records the original values in `build.zig.zon.json`, generates Zig
packages for plain C/C++ source trees, loads `.env` and runs build scripts.

`tools/zigdeps` is its own Go module, so build the helper from that directory:

```powershell
cd tools\zigdeps
go build -o ..\..\zigdeps.exe .
```

> Running `go build ./tools/zigdeps` from the repository root does not work: the
> root has no `go.mod`.

### Quick start

```powershell
cd tools\zigdeps
go build -o ..\..\zigdeps.exe .
cd ..\..

# Optional: route dependency downloads through an HTTP proxy
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy

# Download the dependencies and generate the openh264 Zig package
.\zigdeps.exe fetch -root . -gen "openh264@2.7.0"

# Write and run the cross-platform build scripts
.\zigdeps.exe init-script -root .
.\zigdeps.exe build -root .
```

### Commands

```text
zigdeps fetch   [-root .] [-deps deps] [-proxy URL] [-timeout 10m]
                [-force] [-keep-git] [-dry-run]
                [-gen name[@version][=dir] ...]
zigdeps clean   [-root .]
zigdeps clean-build [-root .] [-global-cache dir] [-zig zig] [-dry-run]
zigdeps build   [-root .] [-state build.zig.zon.json] [name]
zigdeps add-script  [-root .] [-state build.zig.zon.json] name command
zigdeps init-script [-root .] [-state build.zig.zon.json]
zigdeps reset   [-root .]      # alias of restore
zigdeps restore [-root .]
zigdeps list    [-root .]
zigdeps env     [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]
```

`build.zig.zon.json` stores the original dependency entries, the `-gen`
parameters, and the `scripts` used by `build`.

### Localize dependencies

```powershell
# Use the system HTTP proxy if the default route is blocked
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy

.\zigdeps.exe fetch -root .
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
```

> On a fresh checkout of this repository, run the `-gen "openh264@2.7.0"`
> step from Quick start before the first build.

- `git+https://...` dependencies are cloned into `deps/<name>`.
- HTTP(S) archives are downloaded and extracted into `deps/<name>`.
- Both are rewritten to `.path` dependencies.
- Original URLs, hashes and struct text are stored in `build.zig.zon.json`.
- If a localized `.path` target is missing (for example after deleting `deps/`),
  `fetch` restores it automatically from the original URL recorded in
  `build.zig.zon.json` before generating packages.

Useful flags:

- `-dry-run` prints the plan without downloading or rewriting anything.
- `-force` re-downloads dependencies that already exist.
- `-keep-git` keeps `.git` directories inside cloned dependencies.
- `-timeout` changes the per-operation timeout (default `10m`).

### Clean and restore

```powershell
.\zigdeps.exe clean   -root .   # remove deps/, keep the state file
.\zigdeps.exe reset   -root .   # restore build.zig.zon to its original URLs
.\zigdeps.exe restore -root .   # same as reset
.\zigdeps.exe list    -root .   # show the current mapping and -gen entries
```

`clean` only removes generated dependency content. `build.zig.zon` stays in its
remote form, so a later `fetch` re-downloads the dependencies and regenerates
derived Zig packages.

`clean-build` removes everything a fresh build regenerates:

```powershell
.\zigdeps.exe clean-build -root . -dry-run   # preview
.\zigdeps.exe clean-build -root .
```

- Zig global cache: `-global-cache`, then `ZIG_GLOBAL_CACHE_DIR`, then
  `zig env`'s `global_cache_dir`.
- `<root>\.zig-cache`
- `<root>\zig-out`

It refuses to delete the project root or any directory containing it.

### Build scripts

`build.zig.zon.json` can contain a `scripts` object. Keys are arbitrary names;
each value is one of:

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

- **string**: one command.
- **array**: commands executed in order; stops at the first failure.
- **object**: named commands executed concurrently.

Commands run through the platform shell in the project root. `$env:NAME` and
`${NAME}` are replaced from the environment before execution; missing values
produce a warning and expand to an empty string. `$zigdeps$` is replaced by the
absolute path of the running `zigdeps` binary (quoted automatically when it
contains spaces), so a script can invoke zigdeps itself. Write `$zigdeps$`
without surrounding quotes. Use single quotes in PowerShell so the variable is
expanded by zigdeps instead of by PowerShell.

```powershell
.\zigdeps.exe init-script -root .              # add scripts.default
.\zigdeps.exe add-script -root . package 'zig build -Doptimize=ReleaseFast'
.\zigdeps.exe build -root .                    # run scripts.default
.\zigdeps.exe build -root . package            # run scripts.package
```

`init-script` writes four cross-platform build commands into `scripts.default`.
`add-script` appends to an existing string or list; object scripts must be
edited manually.

Sequential output:

```text
[default] (1/4) zig build -Dtarget=x86_64-windows-gnu ...
[default][zig build -Dtarget=x86_64-windows-gnu ...]
...
[default] completed 4 command(s) in 12.3s
```

The final line reports the total execution time; failures also include the
elapsed time.

Concurrent object commands print `[key][subcommand]` headers and their captured
output after all subcommands finish.

### Environment variables (.env)

zigdeps loads `.env` from the current directory on startup and injects it into
the process environment, so dependency downloads (git/HTTP), script commands and
any other child process inherit the variables. `build` also loads the `.env` of
its `-root` directory.

```powershell
# Create .env, or update keys in place; every other line is preserved
.\zigdeps.exe env -a ZIG_GLOBAL_CACHE_DIR=.zig-global
.\zigdeps.exe env -a https_proxy=http://127.0.0.1:63378

# List the process environment merged with .env and `zig env`
.\zigdeps.exe env -l
.\zigdeps.exe env -l --format json
.\zigdeps.exe env -l --format yaml
.\zigdeps.exe env -l --format toml
```

- `-a KEY=VALUE` is repeatable. A missing `.env` is created; an existing key is
  updated in place, keeping comments, ordering and other values untouched.
- `-l` / `--list` merges the process environment, `zig env` and `.env`, in that
  order of precedence (`.env` wins), and prints `key=value` lines by default.
- `--format` accepts `txt` (default), `json`, `yaml` (or `yml`) and `toml`.

### Generate a Zig package from C/C++ sources

```powershell
# Generate inside the localized dependency directory (deps/openh264)
.\zigdeps.exe fetch -root . -gen "openh264@2.7.0"

# Or generate from an external source tree
.\zigdeps.exe fetch -root . -gen "mylib@1.0.0=third_party/mylib"
```

`-gen name[@version]` marks a dependency for generation: after the dependency
is downloaded and extracted, `zigdeps` writes `build.zig` and `build.zig.zon`
inside its localized directory (`deps/<name>`). Use the optional `=dir` form
when the sources already exist outside the dependency directory.

- sources are grouped by their first directory component;
- `#include` directives are resolved recursively to build per-group include
  paths (needed when two modules ship same-named headers);
- `test/`, `example/`, `build/`, `console/` and architecture-specific
  directories are skipped;
- public headers under `api/` or `include/` are installed for dependents;
- a valid Zig package fingerprint is generated.

The parameters are recorded in `build.zig.zon.json` under `generate`, so later
runs rebuild the package without repeating `-gen`:

```powershell
.\zigdeps.exe fetch -root .   # reuses the recorded generation parameters
```

## Building dynamic libraries (Linux / macOS / Windows)

### Tool requirements

| Requirement | Notes |
| --- | --- |
| Zig | 0.18.0-dev (tested with `0.18.0-dev.1452+1261d08ff`). No system C/C++ compiler is needed. |
| Git + network | The first build fetches the Zig package dependencies. You can pre-download them with `zigdeps fetch` for offline builds. |
| NASM | Provided as a Zig package dependency and built by Zig; a system NASM installation is not required. |
| Proxy | Set `https_proxy` / `http_proxy` when direct access to GitHub/Codeberg is blocked. |
| Shell | Examples use PowerShell; the same commands work in any shell. |

### Commands

```powershell
# Windows x86_64 (GNU ABI, produces ffmpeg.dll)
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast

# Linux x86_64 (glibc)
zig build -Dtarget=x86_64-linux-gnu -Doptimize=ReleaseFast --prefix zig-out/linux-x86_64

# macOS Apple Silicon
zig build -Dtarget=aarch64-macos -Doptimize=ReleaseFast --prefix zig-out/macos-aarch64

# macOS Intel
zig build -Dtarget=x86_64-macos -Doptimize=ReleaseFast --prefix zig-out/macos-x86_64
```

Optional dependency localization (avoids network access during `zig build`):

```powershell
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy
.\zigdeps.exe fetch -root .
```

### Outputs

| Platform | Dynamic library | Static library | Executables |
| --- | --- | --- | --- |
| Windows | `zig-out/bin/ffmpeg.dll` + `zig-out/lib/ffmpeg.lib` | `ffmpeg_static.lib` | `show_metadata_{c,static,zig}.exe` |
| Linux | `zig-out/linux-x86_64/lib/libffmpeg.so` | `libffmpeg_static.a` | `show_metadata_{c,static,zig}` |
| macOS | `libffmpeg.dylib` | `libffmpeg_static.a` | `show_metadata_{c,static,zig}` |

Public headers are installed under `include/`. Debug builds use
`-Doptimize=Debug` and a separate `--prefix`, for example
`--prefix zig-out/debug`.

### Notes

- All `libav*` libraries are combined into one shared library.
- On ELF targets the build uses `ffmpeg.map` to localize internal symbols
  (equivalent to `-Wl,-Bsymbolic`) and defines `PIC` for x86 assembly.
- `neontest.c` files are disabled because they require the test-only
  `--wrap` linker option.
- Cross-compiled binaries cannot run on the build host. Linux binaries can be
  tested with WSL; macOS binaries require a macOS machine.

Quick verification:

```powershell
# Windows
.\zig-out\bin\show_metadata_c.exe .\sample.mp4

# Linux (WSL)
LD_LIBRARY_PATH=zig-out/linux-x86_64/lib \
  ./zig-out/linux-x86_64/bin/show_metadata_c /mnt/c/path/sample.mp4
```

## Calling the library from Go (`tests/goffmpeg`)

`tests/goffmpeg` is a standalone Go test program that calls the built library
through the C ABI using [purego](https://github.com/ebitengine/purego). It does
not use cgo, so it can load a prebuilt `ffmpeg.dll`, `libffmpeg.so` or
`libffmpeg.dylib` directly.

### Build and run

```powershell
cd tests\goffmpeg
go build -o ffmpegtest.exe .\cmd\ffmpegtest

# Video + JPEG + PNG end-to-end test
.\ffmpegtest.exe -dll ..\..\..\zig-out\bin\ffmpeg.dll -mode all

# Video only, custom bitrate and width
.\ffmpegtest.exe -mode video -video <input.mp4> -bitrate 800000 -max-width 1280

# Images only
.\ffmpegtest.exe -mode image -image <input.jpg> -quality 8 -png-level 9
```

When `-dll` is omitted, the program auto-detects the platform library
(`ffmpeg.dll` on Windows, `libffmpeg.so` on Linux, `libffmpeg.dylib` on macOS)
under `zig-out/`, including the per-platform `--prefix` directories. The
`FFMPEG_LIB` (or legacy `FFMPEG_DLL`) environment variable also works.

Before doing anything else, `ffmpegtest` loads `.env` from the repository root,
the executable directory and the current directory (later files override earlier
ones), so `FFMPEG_LIB` and `GOFFMPEG_MEDIA_DIR` can be set there.

Linux/macOS:

```powershell
$Env:GOOS = "linux"; $Env:GOARCH = "amd64"
go build -o ffmpegtest_linux .\cmd\ffmpegtest
Remove-Item Env:GOOS, Env:GOARCH
# For macOS use GOOS=darwin GOARCH=arm64 (or amd64 on Intel).

# In WSL
LD_LIBRARY_PATH=/path/to/zig-out/linux-x86_64/lib \
  ./ffmpegtest_linux -dll /path/to/zig-out/linux-x86_64/lib/libffmpeg.so -mode all
```

Useful flags: `-media-dir` (input directory), `-out` (output directory),
`-max-width`, `-bitrate`, `-quality` (JPEG 1..31), `-png-level` (0..9),
`-log-level`.

### Calling the package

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
    Quality:             8, // MJPEG quantizer
    PNGCompressionLevel: 9, // used for PNG output
})
```

### How it works

- **Symbol binding**: `purego.RegisterFunc` maps C function pointers to Go
  function variables. Windows uses `LoadLibrary`/`GetProcAddress`; Linux and
  macOS use `purego.Dlopen`/`Dlsym`.
- **Struct access**: FFmpeg struct layouts are stable for a given ABI. The
  offsets used by the test program were measured with `layout/probe.c`
  (`AVFrame`, `AVPacket`, `AVCodecContext`, `AVFormatContext`, `AVStream`) and
  are applied with `unsafe.Pointer`.
- **Video path**: `avformat_open_input` → `avformat_find_stream_info` →
  `avcodec_send_packet`/`avcodec_receive_frame` decode → `sws_scale` →
  `libopenh264` encode → `av_interleaved_write_frame` into MP4. Audio is
  remuxed without re-encoding.
- **Image path**: format is detected from the file magic; JPEG uses `mjpeg`
  with `YUVJ420P`, PNG uses `png` with `RGB24`/`RGBA` and
  `compression_level`. The encoded packet is written directly as a `.jpg` or
  `.png` file.
- **Timestamps**: `av_rescale_q` is reimplemented in Go (using `math/big`) to
  avoid passing structures by value through purego.
- **Limitations**: output video is H.264 via `libopenh264`; audio is remuxed
  only; image output is JPEG or PNG; there is no official `ffmpeg` command-line
  frontend in this repository.

## Update Process

These are the instructions to update this package when a new FFmpeg version is
released upstream.

1. Merge the new tag into main and resolve all conflicts by replacing the
   conflicting files with the files from upstream. Three things survive that
   rule:
   * Files this package deleted stay deleted, and new files upstream added
     under `doc/`, `tests/`, `tools/` or any `Makefile` are deleted too.
   * `README.md` and `.gitignore` are this package's, not ffmpeg's.
   * The sources under `libavcodec/bsf`, `libavcodec/hevc` and
     `libavcodec/opus` include their siblings through `libavcodec/`, because
     the build adds only `-I.`. Taking upstream's copy drops that, so redo it.

   Finally grep the tree for conflict markers. A rename that git merges
   without reporting a conflict can still leave them in the file.
2. `find libavcodec/ libavdevice/ libavfilter/ libavformat libavutil/ libswscale/ libswresample/ -type f -name "*.asm" -o -name "*.c" -o -name "*.S"`
   * Edit to omit files ending in `_template.c` or `_tablegen.c`
   * Sort the list
   * Update the `all_sources` list in `build.zig`.
3. Inspect the git diff to keep some of the source files commented out like
   they were before. Some handy filtering rules apply:
   * `/L` prefix means Linux-only
   * `/W` prefix means Windows-only
   * `/U` prefix means every target except Windows
4. Run `./configure --prefix=$HOME/local/ffmpeg --disable-doc --disable-htmlpages --disable-manpages --disable-podpages --disable-txtpages --disable-programs --enable-libmp3lame --enable-libvorbis --disable-shared --enable-static`
   against upstream and diff the generated `config.h` file to the one generated
   by this build script. Apply appropriate changes to `build.zig`.
   * `config.h`
   * `config_components.h`
   * `avconfig.h`

   Run `configure` a second time for Windows, adding `--enable-cross-compile
   --arch=x86_64 --target-os=mingw32 --cc="zig cc -target x86_64-windows-gnu"`,
   and diff the two generated `config.h` files against each other: every entry
   that differs is one `build.zig` has to decide from the target rather than
   hardcode.
5. Update these files which are generated by the upstream configure script:
   * `libavfilter/filter_list.c`
   * `libavcodec/codec_list.c`
   * `libavcodec/parser_list.c`
   * `libavcodec/bsf_list.c`
   * `libavformat/demuxer_list.c`
   * `libavformat/muxer_list.c`
   * `libavdevice/indev_list.c`
   * `libavdevice/outdev_list.c`
   * `libavformat/protocol_list.c`, whose `ff_unix_protocol` entry is wrapped
     in `#if CONFIG_UNIX_PROTOCOL` so the list also builds for Windows
6. Update the `headers` list in `build.zig` based on what files are present in
   `$HOME/local/ffmpeg/include`.

## License

This package copies code from upstream ffmpeg project and therefore also copies
the original license files, unedited. All the Zig code added on top of this
(i.e. build.zig and av.zig) is MIT licensed:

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
