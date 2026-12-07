package deps

import (
	"bufio"
	"fmt"
	"hash/crc32"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// GenSpec 描述一个需要自动生成 Zig 包的 C/C++ 源码目录。
//
// GenSpec describes a C/C++ source tree that zigdeps should turn into a Zig
// package by generating build.zig and build.zig.zon.
type GenSpec struct {
	// Name 是 Zig 包名，同时作为静态库 artifact 名。
	// Name is the Zig package and artifact name.
	Name string `json:"name"`

	// Version 是写入 build.zig.zon 的版本号。
	// Version is written to build.zig.zon.
	Version string `json:"version,omitempty"`

	// Dir 是源码目录，相对项目根或绝对路径；为空时表示在名为 Name 的
	// 依赖本地化目录中生成。
	// Dir is the source directory; empty means the localized directory of the
	// dependency named Name.
	Dir string `json:"dir"`
}

// genDirForState 把生成目录统一记录为相对项目根的路径。
// genDirForState stores the source directory relative to the project root.
func genDirForState(root, dir string) string {
	if dir == "" {
		return dir
	}
	if filepath.IsAbs(dir) {
		if rel, err := filepath.Rel(root, dir); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(filepath.Clean(dir))
}

// GenResult 描述一次生成结果。
// GenResult describes one generation run.
type GenResult struct {
	Name    string
	Dir     string
	Sources int
	Headers int
	Groups  int
}

type sourceGroup struct {
	name         string
	files        []string
	includePaths []string
}

var genSkipDirs = map[string]bool{
	".git": true, ".github": true, ".zig-cache": true, "zig-out": true,
	"test": true, "tests": true, "testing": true, "unittest": true,
	"example": true, "examples": true, "sample": true, "samples": true,
	"app": true, "apps": true, "bench": true, "benches": true,
	"benchmark": true, "benchmarks": true, "fuzz": true, "docs": true, "doc": true,
	"autotest": true, "testbin": true, "subprojects": true, "module": true,
	// 构建脚本/平台 demo 与架构专用汇编目录不属于可移植源码。
	// Build scripts, platform demos and arch-specific assembly are not portable.
	"build": true, "res": true, "ut": true, "console": true, "tools": true, "tool": true,
	"x86": true, "x86_64": true, "arm": true, "arm64": true, "aarch64": true,
	"mips": true, "mips64": true, "loongarch": true, "riscv": true, "riscv64": true,
	"ppc": true, "ppc64": true, "neon": true,
	"sse": true, "sse2": true, "sse3": true, "ssse3": true, "sse41": true, "sse42": true,
	"avx": true, "avx2": true, "avx512": true, "lsx": true, "lasx": true,
	"msa": true, "mmi": true,
}

// genSkipFiles 是跨平台包不应编译的入口文件（如 Windows DLL 导出）。
// genSkipFiles lists platform-specific entry points unsuitable for portable libs.
var genSkipFiles = map[string]bool{
	"dllentry.cpp": true, "dllentry.c": true,
	"dllmain.cpp": true, "dllmain.c": true,
}

// GeneratePackage 扫描 dir 下的 C/C++ 源文件并生成 Zig 包清单与构建脚本。
//
// GeneratePackage scans C/C++ sources under dir and writes build.zig and
// build.zig.zon. Sources are grouped by their first directory component so that
// libraries with same-named headers in different modules (e.g. openh264's
// encoder/decoder mv_pred.h) still compile with per-group include paths.
func GeneratePackage(spec GenSpec, root string, logger *log.Logger, dryRun bool) (*GenResult, error) {
	if spec.Name == "" {
		return nil, fmt.Errorf("gen: missing package name")
	}
	if spec.Dir == "" {
		return nil, fmt.Errorf("gen: missing source directory for %s", spec.Name)
	}
	// x264 需要固定位深、config.h 与公开头文件安装，使用定制模板。
	// x264 needs a fixed bit depth, generated config.h and installed headers.
	if spec.Name == "x264" {
		return generateX264(spec, root, logger, dryRun)
	}
	if spec.Version == "" {
		spec.Version = "0.0.0"
	}

	dir := spec.Dir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, filepath.FromSlash(spec.Dir))
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("gen %s: %w", spec.Name, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("gen %s: not a directory: %s", spec.Name, abs)
	}

	sources, headers, err := scanCTree(abs)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("gen %s: no C/C++ sources found in %s", spec.Name, abs)
	}

	common := commonDirPrefix(sources)
	groups, err := buildSourceGroups(abs, common, sources, headers)
	if err != nil {
		return nil, err
	}
	publicDirs := publicHeaderDirs(headers)
	hasC := false
	hasCpp := false
	for _, s := range sources {
		switch strings.ToLower(path.Ext(s)) {
		case ".c":
			hasC = true
		case ".cc", ".cpp", ".cxx", ".c++":
			hasCpp = true
		}
	}
	if !hasC && !hasCpp {
		hasC = true
	}

	displayDir := filepath.ToSlash(abs)
	if rel, err := filepath.Rel(root, abs); err == nil {
		displayDir = filepath.ToSlash(rel)
	}
	logger.Printf("[gen] %s: %d sources, %d headers, %d groups -> %s",
		spec.Name, len(sources), len(headers), len(groups), displayDir)

	buildZig := renderBuildZig(spec, groups, publicDirs, hasC, hasCpp)
	buildZon := renderBuildZon(spec, abs)

	if dryRun {
		logger.Printf("[gen] dry-run: would write %s/build.zig and build.zig.zon", displayDir)
		return &GenResult{Name: spec.Name, Dir: displayDir, Sources: len(sources), Headers: len(headers), Groups: len(groups)}, nil
	}

	if err := writeIfChanged(filepath.Join(abs, "build.zig"), buildZig); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(abs, "build.zig.zon"), buildZon); err != nil {
		return nil, err
	}
	return &GenResult{Name: spec.Name, Dir: displayDir, Sources: len(sources), Headers: len(headers), Groups: len(groups)}, nil
}

// scanCTree 收集 C/C++ 源文件与头文件（相对路径，正斜杠）。
// scanCTree collects C/C++ sources and headers as slash-separated relative paths.
func scanCTree(root string) (sources, headers []string, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != root && genSkipDirs[strings.ToLower(d.Name())] {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if genSkipFiles[strings.ToLower(path.Base(rel))] {
			return nil
		}
		switch strings.ToLower(path.Ext(rel)) {
		case ".c", ".cc", ".cpp", ".cxx", ".c++":
			sources = append(sources, rel)
		case ".h", ".hh", ".hpp", ".hxx":
			headers = append(headers, rel)
		}
		return nil
	})
	sort.Strings(sources)
	sort.Strings(headers)
	return sources, headers, err
}

// commonDirPrefix 返回所有源文件目录的公共前缀。
// commonDirPrefix returns the common directory prefix of all sources.
func commonDirPrefix(files []string) string {
	parts := strings.Split(path.Dir(files[0]), "/")
	for _, f := range files[1:] {
		dirParts := strings.Split(path.Dir(f), "/")
		n := 0
		for n < len(parts) && n < len(dirParts) && parts[n] == dirParts[n] {
			n++
		}
		parts = parts[:n]
		if len(parts) == 0 {
			break
		}
	}
	if len(parts) == 1 && parts[0] == "." {
		return ""
	}
	if len(parts) == 1 && parts[0] == "" {
		return ""
	}
	return strings.Join(parts, "/")
}

// groupKey 返回源文件所属的组名（公共前缀后的第一级目录）。
// groupKey returns the group name: the first component after common.
func groupKey(file, common string) string {
	rel := file
	if common != "" {
		rel = strings.TrimPrefix(file, common+"/")
	}
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return "root"
}

// buildSourceGroups 为每个组计算源文件与 include 路径。
//
// buildSourceGroups computes per-group sources and include directories. Include
// paths are discovered by resolving #include directives transitively, with the
// group's own header directories first so same-named headers resolve locally.
func buildSourceGroups(root, common string, sources, headers []string) ([]sourceGroup, error) {
	fileGroups := map[string][]string{}
	groupPrefixes := map[string]string{}
	for _, s := range sources {
		key := groupKey(s, common)
		fileGroups[key] = append(fileGroups[key], s)
		prefix := key
		if common != "" {
			prefix = common + "/" + key
		}
		groupPrefixes[key] = prefix
	}

	headerDirs := map[string]bool{}
	headerIndex := map[string][]string{} // basename -> dirs
	for _, h := range headers {
		d := path.Dir(h)
		headerDirs[d] = true
		headerIndex[path.Base(h)] = append(headerIndex[path.Base(h)], d)
	}
	for base := range headerIndex {
		dirs := headerIndex[base]
		sort.Slice(dirs, func(i, j int) bool {
			pi, pj := dirPreference(dirs[i], groupPrefixes), dirPreference(dirs[j], groupPrefixes)
			if pi != pj {
				return pi < pj
			}
			return dirs[i] < dirs[j]
		})
		headerIndex[base] = dirs
	}

	keys := make([]string, 0, len(fileGroups))
	for k := range fileGroups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	groups := make([]sourceGroup, 0, len(keys))
	for _, key := range keys {
		own := groupPrefixes[key]
		var order []string
		seen := map[string]bool{}
		add := func(d string) bool {
			if d == "." || d == "" || seen[d] {
				return false
			}
			seen[d] = true
			order = append(order, d)
			return true
		}

		var ownDirs, publicDirsList, otherDirs []string
		for d := range headerDirs {
			switch {
			case underPrefix(d, own):
				ownDirs = append(ownDirs, d)
			case isPublicHeaderDir(d):
				publicDirsList = append(publicDirsList, d)
			default:
				otherDirs = append(otherDirs, d)
			}
		}
		sort.Strings(ownDirs)
		sort.Strings(publicDirsList)
		sort.Strings(otherDirs)
		for _, d := range ownDirs {
			add(d)
		}
		for _, d := range publicDirsList {
			add(d)
		}

		// 递归解析 #include，补充跨组头文件目录。
		// Resolve includes transitively to add cross-group header directories.
		queue := append([]string(nil), fileGroups[key]...)
		processed := map[string]bool{}
		for len(queue) > 0 {
			rel := queue[0]
			queue = queue[1:]
			if processed[rel] {
				continue
			}
			processed[rel] = true

			for _, inc := range scanIncludes(filepath.Join(root, filepath.FromSlash(rel))) {
				// 已在搜索路径内的头文件也要继续递归解析，才能发现它间接
				// 引用的跨组头文件（例如 wels_preprocess.h -> IWelsVP.h）。
				//
				// Headers already on the search path must still be scanned so that
				// their transitive includes are discovered.
				if found, ok := resolveInclude(root, order, inc); ok {
					queue = append(queue, found)
					continue
				}
				for _, candidate := range headerIndex[path.Base(inc)] {
					relInc := path.Join(candidate, inc)
					if fileExists(filepath.Join(root, filepath.FromSlash(relInc))) {
						add(candidate)
						queue = append(queue, relInc)
						break
					}
				}
			}
		}

		groups = append(groups, sourceGroup{
			name:         sanitizeIdent(key),
			files:        fileGroups[key],
			includePaths: order,
		})
	}
	return groups, nil
}

func underPrefix(dir, prefix string) bool {
	return prefix != "" && (dir == prefix || strings.HasPrefix(dir, prefix+"/"))
}

// dirPreference 给 include 候选目录排序：common 组优先，其次公共 api/include。
// dirPreference ranks header directories, preferring the common group and then
// public api/include directories.
func dirPreference(dir string, groupPrefixes map[string]string) int {
	if common, ok := groupPrefixes["common"]; ok && underPrefix(dir, common) {
		return 0
	}
	if isPublicHeaderDir(dir) {
		return 1
	}
	return 2
}

// scanIncludes 返回文件中的 #include 目标。
// scanIncludes returns the targets of #include directives in a file.
func scanIncludes(file string) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
		if !strings.HasPrefix(line, "include") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "include"))
		if line == "" {
			continue
		}
		if line[0] != '"' && line[0] != '<' {
			continue
		}
		end := strings.IndexAny(line[1:], `">`)
		if end < 0 {
			continue
		}
		out = append(out, line[1:1+end])
	}
	return out
}

// resolveInclude 在 include 搜索路径中查找相对文件。
// resolveInclude finds a relative include in the current search path.
func resolveInclude(root string, includePaths []string, inc string) (string, bool) {
	for _, d := range includePaths {
		rel := path.Join(d, inc)
		if fileExists(filepath.Join(root, filepath.FromSlash(rel))) {
			return rel, true
		}
	}
	return "", false
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// isPublicHeaderDir 判断目录是否像公开头文件目录（包含 api 或 include 段）。
// isPublicHeaderDir reports whether a directory looks like a public header dir.
func isPublicHeaderDir(dir string) bool {
	for _, part := range strings.Split(dir, "/") {
		if part == "api" || part == "include" {
			return true
		}
	}
	return false
}

// publicHeaderDirs 返回最外层的公开头文件目录，避免父子目录重复安装。
// publicHeaderDirs returns outermost public header directories.
func publicHeaderDirs(headers []string) []string {
	set := map[string]bool{}
	for _, h := range headers {
		if root := publicRootFor(path.Dir(h)); root != "" {
			set[root] = true
		}
	}
	var dirs []string
	for d := range set {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	var out []string
	for _, d := range dirs {
		nested := false
		for _, parent := range out {
			if d == parent || strings.HasPrefix(d, parent+"/") {
				nested = true
				break
			}
		}
		if !nested {
			out = append(out, d)
		}
	}
	return out
}

// publicRootFor 返回最高的公开头文件祖先目录。
//
// 例如 codec/api/wels -> codec/api，安装后保持 <wels/codec_api.h> 的布局。
// publicRootFor returns the highest public ancestor, so the installed layout
// keeps paths like <wels/codec_api.h>.
func publicRootFor(dir string) string {
	parts := strings.Split(dir, "/")
	root := ""
	for i, p := range parts {
		if p == "api" || p == "include" {
			root = strings.Join(parts[:i+1], "/")
		}
	}
	return root
}

// renderBuildZig 生成 build.zig。
// renderBuildZig renders build.zig.
//
// 规则参考 zigc：
//   - C 与 C++ 使用独立的编译参数（gnu11 / gnu++17）；
//   - C++ 源文件按扩展名选择 cppflags，C 源文件选择 cflags；
//   - freestanding 目标关闭 libc / libc++；
//   - 每个源文件编译为独立 object，兼容 COFF 链接器。
//
// Rules borrowed from zigc: separate C/C++ flag sets, per-extension flag
// selection, freestanding handling, and one object per translation unit.
func renderBuildZig(spec GenSpec, groups []sourceGroup, publicDirs []string, hasC, hasCpp bool) string {
	var b strings.Builder
	b.WriteString("// Generated by `zigdeps fetch -gen`. Do not edit manually.\n")
	b.WriteString("const std = @import(\"std\");\n\n")
	b.WriteString("fn isCppSource(file: []const u8) bool {\n")
	b.WriteString("    const ext = std.fs.path.extension(file);\n")
	b.WriteString("    return std.mem.eql(u8, ext, \".cc\") or std.mem.eql(u8, ext, \".cpp\") or\n")
	b.WriteString("        std.mem.eql(u8, ext, \".cxx\") or std.mem.eql(u8, ext, \".c++\");\n}\n\n")
	b.WriteString("const Group = struct {\n    name: []const u8,\n    include_paths: []const []const u8,\n    files: []const []const u8,\n};\n\n")
	b.WriteString("const groups = [_]Group{\n")
	for _, g := range groups {
		fmt.Fprintf(&b, "    .{\n        .name = %q,\n        .include_paths = &.{", g.name)
		for _, inc := range g.includePaths {
			fmt.Fprintf(&b, "\n            %q,", inc)
		}
		if len(g.includePaths) > 0 {
			b.WriteString("\n        ")
		}
		b.WriteString("},\n        .files = &.{")
		for _, f := range g.files {
			fmt.Fprintf(&b, "\n            %q,", f)
		}
		b.WriteString("\n        },\n    },\n")
	}
	b.WriteString("};\n\n")

	b.WriteString("pub fn build(b: *std.Build) void {\n")
	b.WriteString("    const target = b.standardTargetOptions(.{});\n")
	b.WriteString("    const optimize = b.standardOptimizeOption(.{});\n")
	b.WriteString("    const is_freestanding = target.result.os.tag == .freestanding;\n\n")

	b.WriteString("    const cflags: []const []const u8 = &.{\n")
	b.WriteString("        \"-std=gnu11\",\n        \"-Wall\",\n        \"-Wextra\",\n")
	b.WriteString("        \"-Wno-unused-but-set-variable\",\n        \"-Wno-strict-aliasing\",\n    };\n\n")
	if hasCpp {
		b.WriteString("    const cppflags: []const []const u8 = &.{\n")
		b.WriteString("        \"-std=gnu++17\",\n        \"-Wall\",\n        \"-Wextra\",\n")
		b.WriteString("        \"-fno-exceptions\",\n        \"-fno-rtti\",\n")
		b.WriteString("        \"-Wno-non-virtual-dtor\",\n        \"-Wno-unused-but-set-variable\",\n")
		b.WriteString("        \"-Wno-strict-aliasing\",\n    };\n\n")
	}

	fmt.Fprintf(&b, "    const lib = b.addLibrary(.{\n        .name = %q,\n        .linkage = .static,\n        .root_module = b.createModule(.{\n            .target = target,\n            .optimize = optimize,\n            .link_libc = !is_freestanding,\n", spec.Name)
	if hasCpp {
		b.WriteString("            .link_libcpp = !is_freestanding,\n")
	}
	b.WriteString("        }),\n    });\n\n")

	b.WriteString("    // 每个源文件单独编译成 object，再合并进静态库：COFF 不支持多文件 object。\n")
	b.WriteString("    // Compile one object per source (COFF cannot merge several TUs).\n")
	b.WriteString("    var obj_index: u32 = 0;\n")
	b.WriteString("    for (groups) |group| {\n        for (group.files) |file| {\n")
	fmt.Fprintf(&b, "            const obj = b.addObject(.{\n                .name = b.fmt(\"%s_{s}_{d}\", .{ group.name, obj_index }),\n", sanitizeIdent(spec.Name))
	b.WriteString("                .root_module = b.createModule(.{\n                    .target = target,\n                    .optimize = optimize,\n                    .link_libc = !is_freestanding,\n")
	if hasCpp {
		b.WriteString("                    .link_libcpp = !is_freestanding,\n")
	}
	b.WriteString("                }),\n            });\n            obj_index += 1;\n")
	b.WriteString("            for (group.include_paths) |p| obj.root_module.addIncludePath(b.path(p));\n")
	if hasCpp {
		b.WriteString("            const flags = if (isCppSource(file)) cppflags else cflags;\n")
		b.WriteString("            obj.root_module.addCSourceFiles(.{\n                .root = b.path(\".\"),\n                .files = &.{file},\n                .flags = flags,\n            });\n")
	} else {
		b.WriteString("            obj.root_module.addCSourceFiles(.{\n                .root = b.path(\".\"),\n                .files = &.{file},\n                .flags = cflags,\n            });\n")
	}
	b.WriteString("            lib.root_module.addObjectFile(obj.getEmittedBin());\n        }\n    }\n\n")

	for _, d := range publicDirs {
		fmt.Fprintf(&b, "    lib.installHeadersDirectory(b.path(%q), \"\", .{ .include_extensions = &.{ \".h\", \".hpp\", \".hh\" } });\n", d)
	}
	b.WriteString("    b.installArtifact(lib);\n}\n")
	return b.String()
}

// renderBuildZon 生成 build.zig.zon。
// renderBuildZon renders build.zig.zon.
func renderBuildZon(spec GenSpec, dir string) string {
	name := sanitizeIdent(spec.Name)
	// Zig 的 fingerprint = id(u32) | crc32(name)(u32) << 32。
	// Zig fingerprint: id in low 32 bits and CRC32(name) in high 32 bits.
	fp := uint64(0x6a09e667) | uint64(crc32.ChecksumIEEE([]byte(name)))<<32

	entries, _ := os.ReadDir(dir)
	var paths []string
	paths = append(paths, "build.zig", "build.zig.zon")
	for _, e := range entries {
		n := e.Name()
		if n == "build.zig" || n == "build.zig.zon" || strings.HasPrefix(n, ".") {
			continue
		}
		paths = append(paths, n)
	}
	sort.Strings(paths)

	var b strings.Builder
	b.WriteString("// Generated by `zigdeps fetch -gen`. Do not edit manually.\n")
	b.WriteString(".{\n")
	fmt.Fprintf(&b, "    .name = .%s,\n", name)
	fmt.Fprintf(&b, "    .version = %q,\n", spec.Version)
	fmt.Fprintf(&b, "    .fingerprint = 0x%x,\n", fp)
	b.WriteString("    .minimum_zig_version = \"0.15.0\",\n")
	b.WriteString("    .dependencies = .{},\n")
	b.WriteString("    .paths = .{\n")
	for _, p := range paths {
		fmt.Fprintf(&b, "        %q,\n", p)
	}
	b.WriteString("    },\n}\n")
	return b.String()
}

// sanitizeIdent 把名字转换为 Zig 标识符。
// sanitizeIdent turns a name into a Zig identifier.
func sanitizeIdent(name string) string {
	var b strings.Builder
	for i, r := range name {
		ok := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if i == 0 && r >= '0' && r <= '9' {
			b.Reset()
			b.WriteByte('_')
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "pkg"
	}
	return b.String()
}

// writeIfChanged 仅在内容变化时写文件。
// writeIfChanged writes only when the content differs.
func writeIfChanged(p, content string) error {
	if old, err := os.ReadFile(p); err == nil && string(old) == content {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(content), 0o644)
}
