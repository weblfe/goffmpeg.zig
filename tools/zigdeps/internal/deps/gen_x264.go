package deps

import (
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// x264Model 是扫描 x264 源码树后得到的构建模型。
// x264Model is the build model derived from scanning the x264 source tree.
type x264Model struct {
	Build          string
	PackageVersion string
	VersionString  string
	PointVersion   string

	Core      []string
	X86C      []string
	AsmCommon []string
	Asm32     []string
	Asm64     []string
	HasAsm    bool
	HasWin32  bool
	HasThread bool
	Macros    []x264Macro
}

type x264Macro struct {
	Name    string
	Expr    string
	Unknown bool
}

// generateX264 扫描 x264 源码树并生成 Zig 包。
// 源文件、宏、汇编与平台适配全部由扫描结果决定，升级 x264 后重新运行即可。
//
// generateX264 scans the x264 tree and generates a Zig package. Sources,
// macros, assembly and platform adaptation all come from the scan, so a
// version bump only requires re-running the generator.
func generateX264(spec GenSpec, root string, logger *log.Logger, dryRun bool) (*GenResult, error) {
	dir := spec.Dir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, filepath.FromSlash(dir))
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

	model, err := scanX264(abs)
	if err != nil {
		return nil, fmt.Errorf("gen %s: %w", spec.Name, err)
	}

	displayDir := filepath.ToSlash(abs)
	if rel, err := filepath.Rel(root, abs); err == nil {
		displayDir = filepath.ToSlash(rel)
	}
	logger.Printf("[gen] %s: x264 build=%s core=%d asm(common/32/64)=%d/%d/%d x86-c=%d win32=%v -> %s",
		spec.Name, model.Build, len(model.Core), len(model.AsmCommon), len(model.Asm32),
		len(model.Asm64), len(model.X86C), model.HasWin32, displayDir)
	if dryRun {
		logger.Printf("[gen] dry-run: would write build.zig, build.zig.zon, x264_sources.zig and include/")
		return &GenResult{Name: spec.Name, Dir: displayDir, Sources: len(model.Core) + len(model.AsmCommon) + len(model.Asm32) + len(model.Asm64) + len(model.X86C), Headers: 2, Groups: 2}, nil
	}

	includeDir := filepath.Join(abs, "include")
	if err := os.MkdirAll(includeDir, 0o755); err != nil {
		return nil, err
	}
	x264h, err := os.ReadFile(filepath.Join(abs, "x264.h"))
	if err != nil {
		return nil, fmt.Errorf("x264.h: %w", err)
	}
	if err := writeIfChanged(filepath.Join(includeDir, "x264.h"), string(x264h)); err != nil {
		return nil, err
	}
	configH := fmt.Sprintf(`#define X264_GPL 1
#define X264_INTERLACED 1
#define X264_BIT_DEPTH 8
#define X264_CHROMA_FORMAT 0
#define X264_VERSION "%s"
#define X264_POINTVER "%s"
`, model.VersionString, model.PointVersion)
	if err := writeIfChanged(filepath.Join(includeDir, "x264_config.h"), configH); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(abs, "x264_sources.zig"), renderX264Sources(model)); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(abs, "build.zig"), renderX264BuildZig(model)); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(abs, "build.zig.zon"), renderX264Zon(model)); err != nil {
		return nil, err
	}
	return &GenResult{Name: spec.Name, Dir: displayDir, Sources: len(model.Core) + len(model.AsmCommon) + len(model.Asm32) + len(model.Asm64) + len(model.X86C), Headers: 2, Groups: 2}, nil
}

// scanX264 分析源码树，得到源文件、汇编、宏与版本信息。
// scanX264 analyzes the tree for sources, assembly, macros and version info.
func scanX264(dir string) (*x264Model, error) {
	x264h, err := os.ReadFile(filepath.Join(dir, "x264.h"))
	if err != nil {
		return nil, fmt.Errorf("x264.h: %w", err)
	}
	build, err := x264BuildNumber(string(x264h))
	if err != nil {
		return nil, err
	}
	core, err := x264CoreSources(dir)
	if err != nil {
		return nil, err
	}
	asmCommon, asm32, asm64, err := x264AsmSets(dir)
	if err != nil {
		return nil, err
	}
	x86c := x264X86CSources(dir, len(asmCommon)+len(asm32)+len(asm64) > 0)
	hasWin32 := fileExists(filepath.Join(dir, "common", "win32thread.c"))
	hasThread := fileExists(filepath.Join(dir, "common", "threadpool.c"))
	version, point := x264VersionStrings(dir, build)

	scanned, err := scanX264Macros(dir)
	if err != nil {
		return nil, err
	}
	m := &x264Model{
		Build:          build,
		PackageVersion: fmt.Sprintf("0.%s.0", build),
		VersionString:  version,
		PointVersion:   point,
		Core:           core,
		X86C:           x86c,
		AsmCommon:      asmCommon,
		Asm32:          asm32,
		Asm64:          asm64,
		HasAsm:         len(asmCommon)+len(asm32)+len(asm64) > 0,
		HasWin32:       hasWin32,
		HasThread:      hasThread,
	}
	m.Macros = buildX264Macros(scanned, m)
	return m, nil
}

// x264BuildNumber 从 x264.h 读取 X264_BUILD。
func x264BuildNumber(x264h string) (string, error) {
	re := regexp.MustCompile(`(?m)^\s*#define\s+X264_BUILD\s+([0-9]+)\s*$`)
	m := re.FindStringSubmatch(x264h)
	if m == nil {
		return "", fmt.Errorf("X264_BUILD not found in x264.h")
	}
	return m[1], nil
}

// x264CoreSources 从 Makefile 的 SRCS / SRCS_X 读取顶层库源文件。
func x264CoreSources(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "Makefile"))
	if err != nil {
		return nil, fmt.Errorf("read Makefile: %w", err)
	}
	text := strings.ReplaceAll(string(data), "\\\r\n", " ")
	text = strings.ReplaceAll(text, "\\\n", " ")
	re := regexp.MustCompile(`(?m)^\s*(SRCS|SRCS_X)\s*\+?=\s*(.*)$`)
	topLevel := regexp.MustCompile(`^(?:common|encoder)/[^/]+\.c$`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		for _, f := range strings.Fields(m[2]) {
			if !topLevel.MatchString(f) {
				continue
			}
			if f == "common/win32thread.c" || seen[f] {
				continue
			}
			seen[f] = true
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("SRCS/SRCS_X not found in x264 Makefile")
	}
	if !seen["common/threadpool.c"] && fileExists(filepath.Join(dir, "common", "threadpool.c")) {
		out = append(out, "common/threadpool.c")
	}
	return out, nil
}

// x264AsmSets 按文件名规则把 x86 汇编分为通用、32 位、64 位三组。
func x264AsmSets(dir string) (common, a32, a64 []string, err error) {
	asmDir := filepath.Join(dir, "common", "x86")
	entries, err := os.ReadDir(asmDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".asm") {
			continue
		}
		name := e.Name()
		rel := "common/x86/" + name
		switch name {
		case "x86inc.asm", "x86util.asm", "sad16-a.asm":
			continue
		}
		switch {
		case strings.HasSuffix(name, "-64.asm"):
			a64 = append(a64, rel)
		case strings.HasSuffix(name, "-32.asm"):
			a32 = append(a32, rel)
		case strings.HasSuffix(name, "-10.asm"):
			// 10-bit 专用，当前只构建 8-bit。
		default:
			common = append(common, rel)
		}
	}
	sort.Strings(common)
	sort.Strings(a32)
	sort.Strings(a64)
	return common, a32, a64, nil
}

func x264X86CSources(dir string, hasAsm bool) []string {
	if !hasAsm {
		return nil
	}
	var out []string
	for _, rel := range []string{"common/x86/mc-c.c", "common/x86/predict-c.c"} {
		if fileExists(filepath.Join(dir, filepath.FromSlash(rel))) {
			out = append(out, rel)
		}
	}
	return out
}

// scanX264Macros 扫描 common/ 与 encoder/ 中引用的 HAVE_/ARCH_/SYS_ 宏。
func scanX264Macros(dir string) (map[string]bool, error) {
	re := regexp.MustCompile(`\b(HAVE_[A-Z0-9_]+|ARCH_[A-Z0-9_]+|SYS_[A-Z0-9_]+)\b`)
	out := map[string]bool{}
	for _, sub := range []string{"common", "encoder"} {
		root := filepath.Join(dir, sub)
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".c") && !strings.HasSuffix(path, ".h") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range re.FindAllStringSubmatch(string(data), -1) {
				out[m[1]] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// buildX264Macros 将扫描到的宏与目标规则合并，未知宏默认 0。
func buildX264Macros(scanned map[string]bool, m *x264Model) []x264Macro {
	asmExpr := "0"
	if m.HasAsm {
		asmExpr = "@intFromBool(use_asm)"
	}
	threadExpr := "0"
	posixExpr := "0"
	if m.HasThread {
		threadExpr = "1"
		posixExpr = "@intFromBool(!is_windows)"
	}
	win32Expr := "0"
	if m.HasWin32 {
		win32Expr = "@intFromBool(is_windows)"
	}
	rules := map[string]string{
		"ARCH_X86":                "@intFromBool(is_x86)",
		"ARCH_X86_64":             "@intFromBool(is_x86_64)",
		"ARCH_AARCH64":            "@intFromBool(is_aarch64)",
		"ARCH_ARM":                "@intFromBool(t.cpu.arch == .arm)",
		"ARCH_LOONGARCH":          "@intFromBool(t.cpu.arch == .loongarch64)",
		"ARCH_PPC":                "@intFromBool(t.cpu.arch == .powerpc or t.cpu.arch == .powerpc64)",
		"SYS_WINDOWS":             "@intFromBool(is_windows)",
		"SYS_LINUX":               "@intFromBool(is_linux)",
		"SYS_MACOSX":              "@intFromBool(is_macos)",
		"SYS_BEOS":                "0",
		"SYS_OPENBSD":             "0",
		"SYS_SunOS":               "0",
		"HAVE_THREAD":             threadExpr,
		"HAVE_WIN32THREAD":        win32Expr,
		"HAVE_POSIXTHREAD":        posixExpr,
		"HAVE_BEOSTHREAD":         "0",
		"HAVE_BITDEPTH8":          "1",
		"HAVE_BITDEPTH10":         "0",
		"HAVE_LOG2F":              "1",
		"HAVE_MALLOC_H":           "@intFromBool(is_linux)",
		"HAVE_THP":                "0",
		"HAVE_MMX":                asmExpr,
		"HAVE_X86_INLINE_ASM":     asmExpr,
		"HAVE_AARCH64":            "0",
		"HAVE_NEON":               "0",
		"HAVE_ARMV6":              "0",
		"HAVE_ALTIVEC":            "0",
		"HAVE_ALTIVEC_H":          "0",
		"HAVE_MSA":                "0",
		"HAVE_LSX":                "0",
		"HAVE_DOTPROD":            "0",
		"HAVE_I8MM":               "0",
		"HAVE_SVE":                "0",
		"HAVE_SVE2":               "0",
		"HAVE_VSX":                "0",
		"HAVE_VECTOREXT":          "1",
		"HAVE_SYNC_FETCH_AND_ADD": "1",
		"HAVE_STRTOK_R":           "@intFromBool(!is_windows)",
		"HAVE_CLOCK_GETTIME":      "@intFromBool(!is_windows)",
		"HAVE_SYSCONF":            "@intFromBool(!is_windows)",
		"HAVE_CPU_COUNT":          "@intFromBool(is_linux)",
		"HAVE_GETAUXVAL":          "0",
		"HAVE_ELF_AUX_INFO":       "0",
		"HAVE_WINRT":              "0",
		"HAVE_INTERLACED":         "1",
		"HAVE_OPENCL":             "0",
		"HAVE_GPL":                "1",
		"HIGH_BIT_DEPTH":          "0",
		"BIT_DEPTH":               "8",
		"STACK_ALIGNMENT":         "if (is_x86_64) @as(i32, 16) else @as(i32, 4)",
		"WORDS_BIGENDIAN":         "@intFromBool(t.cpu.arch.endian() == .big)",
	}
	essential := []string{
		"ARCH_X86", "ARCH_X86_64", "ARCH_AARCH64", "ARCH_ARM", "ARCH_LOONGARCH", "ARCH_PPC",
		"SYS_WINDOWS", "SYS_LINUX", "SYS_MACOSX", "SYS_BEOS", "SYS_OPENBSD", "SYS_SunOS",
		"HAVE_THREAD", "HAVE_WIN32THREAD", "HAVE_POSIXTHREAD", "HAVE_BEOSTHREAD",
		"HAVE_MMX", "HAVE_X86_INLINE_ASM",
		"HAVE_BITDEPTH8", "HAVE_BITDEPTH10", "HIGH_BIT_DEPTH", "BIT_DEPTH",
		"HAVE_GPL", "HAVE_INTERLACED", "HAVE_OPENCL", "STACK_ALIGNMENT", "WORDS_BIGENDIAN",
	}
	names := map[string]bool{}
	for _, n := range essential {
		names[n] = true
	}
	for n := range scanned {
		names[n] = true
	}
	var ordered []string
	for n := range names {
		ordered = append(ordered, n)
	}
	sort.Strings(ordered)
	out := make([]x264Macro, 0, len(ordered))
	for _, n := range ordered {
		if expr, ok := rules[n]; ok {
			out = append(out, x264Macro{Name: n, Expr: expr})
		} else {
			out = append(out, x264Macro{Name: n, Expr: "0", Unknown: true})
		}
	}
	return out
}

// renderX264BuildZig 根据模型拼装 build.zig；配置宏、平台分支与汇编块都来自扫描结果。
// renderX264BuildZig assembles build.zig from the model; config macros, platform
// branches and assembly blocks all come from the scan.
func renderX264BuildZig(m *x264Model) string {
	var b strings.Builder
	b.WriteString("// 由 zigdeps 扫描 x264 源码树生成，请勿手工编辑。\n")
	b.WriteString("// Generated by zigdeps from the x264 source tree; do not edit.\n\n")
	b.WriteString("const std = @import(\"std\");\n")
	b.WriteString("const sources = @import(\"x264_sources.zig\");\n\n")

	if m.HasAsm {
		b.WriteString(asmHelperZig)
		b.WriteString("\n")
	}

	b.WriteString("pub fn build(b: *std.Build) void {\n")
	b.WriteString("    const target = b.standardTargetOptions(.{});\n")
	b.WriteString("    const optimize = b.standardOptimizeOption(.{});\n")
	b.WriteString("    const t = target.result;\n")
	b.WriteString("    const is_windows = t.os.tag == .windows;\n")
	b.WriteString("    const is_linux = t.os.tag == .linux;\n")
	b.WriteString("    const is_macos = t.os.tag.isDarwin();\n")
	b.WriteString("    const is_x86 = t.cpu.arch == .x86;\n")
	b.WriteString("    const is_x86_64 = t.cpu.arch == .x86_64;\n")
	b.WriteString("    const is_aarch64 = t.cpu.arch == .aarch64;\n")
	if m.HasAsm {
		b.WriteString("    // 默认 C-only；-Dasm-enabled=true 启用 x86/x86_64 nasm 汇编。\n")
		b.WriteString("    const use_asm = (b.option(bool, \"asm-enabled\", \"Enable x86/x86_64 assembly optimizations\") orelse false) and (is_x86_64 or is_x86);\n")
	}

	// 配置头由宏规则生成。
	fmtQ, args := x264ConfigFormat(m)
	b.WriteString("    const config = std.fmt.allocPrint(b.allocator, ")
	b.WriteString(fmtQ)
	b.WriteString(", .{")
	b.WriteString(strings.Join(args, ", "))
	b.WriteString("}) catch @panic(\"out of memory\");\n")
	b.WriteString("    const wf = b.addWriteFiles();\n")
	b.WriteString("    _ = wf.add(\"config.h\", config);\n\n")

	b.WriteString("    const c_flags: []const []const u8 = &.{\n")
	b.WriteString("        \"-std=gnu99\",\n        \"-D_GNU_SOURCE\",\n        \"-DBIT_DEPTH=8\",\n        \"-DHIGH_BIT_DEPTH=0\",\n    };\n")
	b.WriteString("    const lib = b.addLibrary(.{\n")
	b.WriteString("        .name = \"x264\",\n        .linkage = .static,\n")
	b.WriteString("        .root_module = b.createModule(.{\n            .target = target,\n            .optimize = optimize,\n            .link_libc = true,\n        }),\n    });\n")
	b.WriteString("    lib.root_module.addIncludePath(wf.getDirectory());\n")
	b.WriteString("    lib.root_module.addIncludePath(b.path(\"include\"));\n")
	b.WriteString("    lib.root_module.addIncludePath(b.path(\".\"));\n")
	b.WriteString("    lib.root_module.addCSourceFiles(.{ .root = b.path(\".\"), .files = &sources.core, .flags = c_flags });\n")

	if m.HasWin32 {
		b.WriteString("    if (is_windows) {\n")
		b.WriteString("        lib.root_module.addCSourceFiles(.{ .root = b.path(\".\"), .files = &.{\"common/win32thread.c\"}, .flags = c_flags });\n")
		b.WriteString("    }\n")
	}
	if m.HasAsm {
		b.WriteString("    if (use_asm) {\n")
		if len(m.X86C) != 0 {
			b.WriteString("        if (sources.x86_c.len != 0) {\n")
			b.WriteString("            lib.root_module.addCSourceFiles(.{ .root = b.path(\".\"), .files = &sources.x86_c, .flags = c_flags });\n")
			b.WriteString("        }\n")
		}
		b.WriteString("        if (!is_windows) lib.root_module.pic = true;\n")
		b.WriteString("        const nasm = b.dependency(\"nasm\", .{ .optimize = .ReleaseFast }).artifact(\"nasm\");\n")
		b.WriteString("        const asm_format: []const u8 = switch (t.ofmt) {\n")
		b.WriteString("            .macho => if (is_x86_64) \"macho64\" else \"macho32\",\n")
		b.WriteString("            .coff => if (is_x86_64) \"win64\" else \"win32\",\n")
		b.WriteString("            else => if (is_x86_64) \"elf64\" else \"elf32\",\n        };\n")
		b.WriteString("        for (sources.asm_common) |src| addAsm(b, lib, nasm, src, asm_format, is_x86_64, is_windows, is_macos);\n")
		b.WriteString("        if (is_x86_64) {\n")
		b.WriteString("            for (sources.asm64) |src| addAsm(b, lib, nasm, src, asm_format, true, is_windows, is_macos);\n")
		b.WriteString("        } else {\n")
		b.WriteString("            for (sources.asm32) |src| addAsm(b, lib, nasm, src, asm_format, false, is_windows, is_macos);\n")
		b.WriteString("        }\n")
		b.WriteString("    }\n")
	}
	b.WriteString("    if (!is_windows) lib.root_module.linkSystemLibrary(\"m\", .{});\n")
	b.WriteString("    b.installArtifact(lib);\n")
	b.WriteString("}\n")
	return b.String()
}

// x264ConfigFormat 生成配置头的格式串与参数表达式。
func x264ConfigFormat(m *x264Model) (string, []string) {
	var lines []string
	var args []string
	for _, mac := range m.Macros {
		line := "#define " + mac.Name + " {d}\n"
		if mac.Unknown {
			line = "#define " + mac.Name + " {d} // discovered, default 0\n"
		}
		lines = append(lines, line)
		args = append(args, mac.Expr)
	}
	return strconv.Quote(strings.Join(lines, "")), args
}

// asmHelperZig 是通用的 nasm 汇编辅助函数。
const asmHelperZig = `fn addAsm(
    b: *std.Build,
    lib: *std.Build.Step.Compile,
    nasm: *std.Build.Step.Compile,
    src: []const u8,
    asm_format: []const u8,
    is64: bool,
    is_windows: bool,
    is_macos: bool,
) void {
    const is_cpu = std.mem.eql(u8, src, "common/x86/cpu-a.asm");
    const run = b.addRunArtifact(nasm);
    run.setCwd(b.path("."));
    run.addArgs(&.{ "-f", asm_format });
    // 32 位 Windows/macOS 以及所有 macOS 需要符号前缀。
    if (is_macos or (!is64 and is_windows)) run.addArg("-DPREFIX");
    run.addArg(if (is64) "-DARCH_X86_64=1" else "-DARCH_X86_64=0");
    run.addArg(if (is64) "-DSTACK_ALIGNMENT=16" else "-DSTACK_ALIGNMENT=4");
    run.addArgs(&.{ "-I.", "-Icommon/x86" });
    if (!is_cpu) run.addArgs(&.{ "-DBIT_DEPTH=8", "-Dprivate_prefix=x264_8" });
    run.addArg("-o");
    const stem = std.fs.path.stem(src);
    const obj_name = if (is_cpu) b.fmt("{s}.o", .{stem}) else b.fmt("{s}-8.o", .{stem});
    const obj = run.addOutputFileArg(obj_name);
    lib.root_module.addObjectFile(obj);
    run.addFileArg(b.path(src));
}`

// renderX264Sources 生成源文件数组。
func renderX264Sources(m *x264Model) string {
	var b strings.Builder
	b.WriteString("// 由 zigdeps 扫描 x264 源码树生成，请勿手工编辑。\n")
	b.WriteString("// Generated by zigdeps from the x264 source tree; do not edit.\n\n")
	writeList := func(name string, list []string) {
		b.WriteString("pub const " + name + " = [_][]const u8{\n")
		for _, item := range list {
			b.WriteString("\t\"" + item + "\",\n")
		}
		b.WriteString("};\n\n")
	}
	writeList("core", m.Core)
	writeList("x86_c", m.X86C)
	writeList("asm_common", m.AsmCommon)
	writeList("asm32", m.Asm32)
	writeList("asm64", m.Asm64)
	return b.String()
}

// renderX264Zon 生成 build.zig.zon；只有存在汇编时才依赖 nasm。
func renderX264Zon(m *x264Model) string {
	deps := ".dependencies = .{},"
	if m.HasAsm {
		deps = `.dependencies = .{
        .nasm = .{ .path = "../nasm" },
    },`
	}
	return fmt.Sprintf(`.{
    .name = .x264,
    .version = %q,
    .fingerprint = 0x%x,
    .minimum_zig_version = "0.18.0-dev.748+cb6f0c25f",
    %s
    .paths = .{
        "build.zig",
        "build.zig.zon",
        "x264_sources.zig",
        "include",
        "common",
        "encoder",
        "COPYING",
        "AUTHORS",
        "version.sh",
    },
}
`, m.PackageVersion, x264Fingerprint("x264"), deps)
}

// x264VersionStrings 生成 x264_config.h 的版本字符串。
func x264VersionStrings(dir, build string) (version, pointver string) {
	top := gitOutput(dir, "rev-parse", "--show-toplevel")
	if top == "" || !strings.EqualFold(filepath.Clean(top), filepath.Clean(dir)) {
		return "", "0." + build + ".x"
	}
	count := gitOutput(dir, "rev-list", "--count", "HEAD")
	sha := gitOutput(dir, "rev-parse", "--short=7", "HEAD")
	if n, err := strconv.Atoi(count); err == nil && n > 1 && sha != "" {
		return " r" + count + " " + sha, "0." + build + "." + count
	}
	return "", "0." + build + ".x"
}

func gitOutput(dir string, args ...string) string {
	cmdArgs := append([]string{"-C", dir}, args...)
	out, err := exec.Command("git", cmdArgs...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// x264Fingerprint 复现 Zig 的包 fingerprint：低 32 位固定 id，高 32 位为
// CRC32(name)，与版本无关。
func x264Fingerprint(name string) uint64 {
	const id uint32 = 0x871659a3
	return uint64(id) | uint64(crc32.ChecksumIEEE([]byte(name)))<<32
}
