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

## zigdeps (tools/cli)

`tools/cli` builds a small helper called `zigdeps.exe`. It downloads network
dependencies declared in `build.zig.zon`, rewrites them to local `deps/` paths,
records the original values in `build.zig.zon.json`, and can generate Zig
packages for plain C/C++ source trees.

`tools/` is a separate Go module, so build the helper from that directory:

```powershell
cd tools
go build -o ..\zigdeps.exe ./cli
```

> Running `go build tools/cli -o zigdeps.exe` from the repository root does not
> work: the root has no `go.mod` and `tools/` is its own module.

### Commands

```text
zigdeps fetch   [-root .] [-deps deps] [-proxy URL] [-force] [-keep-git] [-dry-run]
                [-gen name[@version]=dir ...]
zigdeps clean   [-root .]
zigdeps reset   [-root .]      # alias of restore
zigdeps restore [-root .]
zigdeps list    [-root .]
```

### Localize dependencies

```powershell
# Use the system HTTP proxy if the default route is blocked
$Env:https_proxy = "http://127.0.0.1:63378"
$Env:http_proxy  = $Env:https_proxy

.\zigdeps.exe fetch -root .
zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast
```

- `git+https://...` dependencies are cloned into `deps/<name>`.
- HTTP(S) archives are downloaded and extracted into `deps/<name>`.
- Both are rewritten to `.path` dependencies.
- Original URLs, hashes and struct text are stored in `build.zig.zon.json`.

### Clean and restore

```powershell
.\zigdeps.exe clean   -root .   # remove deps/, keep the state file
.\zigdeps.exe reset   -root .   # restore build.zig.zon to its original URLs
.\zigdeps.exe restore -root .   # same as reset
.\zigdeps.exe list    -root .   # show the current mapping
```

`clean` only removes generated dependency content. Project-owned sources such
as `vendor/openh264-src` are kept, so the tree stays buildable after a `reset`
and a new `fetch`.

### Generate a Zig package from C/C++ sources

```powershell
.\zigdeps.exe fetch -root . -gen "openh264@2.7.0=vendor/openh264-src"
```

`-gen name[@version]=dir` scans the source tree and writes `build.zig` and
`build.zig.zon`:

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
