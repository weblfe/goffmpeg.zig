# zigdeps

`zigdeps` is a standalone Go helper for Zig projects. It localizes network
dependencies declared in `build.zig.zon`, generates Zig packages for plain C/C++
source trees, loads `.env` for every executed command, and runs cross-platform
build scripts.

## Layout

- `main.go` — CLI entry point (`fetch`, `clean`, `build`, `env`, ...).
- `internal/deps` — dependency localization, code generation, scripts, `.env`.
- `internal/zon` — minimal ZON parser/editor used for manifest rewrites.

## Build

```powershell
cd tools\zigdeps
go build -o ..\..\zigdeps.exe .
```

## Test

```powershell
cd tools\zigdeps
go test ./...
```

Cross-compilation works for the three main platforms:

```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; go build -o "$env:TEMP\zigdeps-linux" .
Remove-Item Env:GOOS,Env:GOARCH

$env:GOOS="darwin"; $env:GOARCH="arm64"; go build -o "$env:TEMP\zigdeps-darwin" .
Remove-Item Env:GOOS,Env:GOARCH
```

## Commands

```text
zigdeps fetch   [-root .] [-deps deps] [-proxy URL] [-timeout 10m]
                [-force] [-keep-git] [-dry-run]
                [-gen name[@version][=dir] ...]
zigdeps clean   [-root .]
zigdeps clean-build [-root .] [-global-cache dir] [-zig zig] [-dry-run]
zigdeps build   [-root .] [-state build.zig.zon.json] [name]
zigdeps add-script  [-root .] name command
zigdeps init-script [-root .]
zigdeps reset   [-root .]      # alias of restore
zigdeps restore [-root .]
zigdeps list    [-root .]
zigdeps env     [-a KEY=VALUE ...] [-l|--list] [--format txt|json|yaml|toml]
```

## Environment variables (.env)

The `.env` in the current directory is loaded at startup and injected into the
process environment, so dependency downloads, scripts and other child processes
inherit it. `build` also loads the `-root` directory's `.env`.

```powershell
# Create .env, or update keys in place
.\zigdeps.exe env -a ZIG_GLOBAL_CACHE_DIR=.zig-global
.\zigdeps.exe env -a https_proxy=http://127.0.0.1:63378

# List the process environment merged with zig env and .env
.\zigdeps.exe env -l --format json
```

`--format` accepts `txt` (default), `json`, `yaml` and `toml`.

## Scripts

`build.zig.zon.json` may contain a `scripts` object; each value can be a string,
a list (executed in order) or an object of named commands (executed
concurrently). `$env:NAME`, `${NAME}` and `$zigdeps$` are expanded before
execution, and the completion line prints the total elapsed time.

```powershell
.\zigdeps.exe init-script
.\zigdeps.exe build
.\zigdeps.exe build package
```

## More

See the repository's [README](../../README.md) for the full command reference and
for how zigdeps is used in the FFmpeg build.
