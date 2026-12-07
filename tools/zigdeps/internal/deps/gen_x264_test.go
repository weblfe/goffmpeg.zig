package deps

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeX264TestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeX264Fixture 构造一个最小但结构完整的 x264 源码树。
func writeX264Fixture(t *testing.T, root string) {
	t.Helper()
	writeX264TestFile(t, root, "x264.h", "#ifndef X264_H\n#define X264_H\n#define X264_BUILD 165\n#endif\n")
	writeX264TestFile(t, root, "Makefile", "SRCS = common/osdep.c common/base.c \\\n       encoder/api.c\n\nSRCS_X = common/mc.c encoder/analyse.c encoder/encoder.c \\\n         common/threadpool.c encoder/cavlc.c\n\nSRCS += common/win32thread.c\n")

	for _, rel := range []string{
		"common/osdep.c",
		"common/mc.c",
		"encoder/api.c",
		"encoder/analyse.c",
		"encoder/encoder.c",
		"encoder/cavlc.c",
	} {
		writeX264TestFile(t, root, rel, "int x;\n")
	}
	writeX264TestFile(t, root, "common/base.c", `#include "config.h"
#if HAVE_THREAD
#endif
#if ARCH_X86_64
#endif
#if SYS_WINDOWS
#endif
#if HAVE_NEW_FEATURE
#endif
`)
	writeX264TestFile(t, root, "common/threadpool.c", "int t;\n")
	writeX264TestFile(t, root, "common/win32thread.c", "int w;\n")
	writeX264TestFile(t, root, "common/x86/mc-c.c", "int mc;\n")
	writeX264TestFile(t, root, "common/x86/predict-c.c", "int p;\n")

	for _, rel := range []string{
		"common/x86/cpu-a.asm",
		"common/x86/bitstream-a.asm",
		"common/x86/dct-64.asm",
		"common/x86/dct-32.asm",
		"common/x86/sad16-a.asm",
		"common/x86/x86inc.asm",
	} {
		writeX264TestFile(t, root, rel, "; test\n")
	}
}

func containsAll(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing %q\n%s", what, want, got)
		}
	}
}

func containsNone(t *testing.T, what, got string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(got, bad) {
			t.Errorf("%s should not contain %q\n%s", what, bad, got)
		}
	}
}

func findMacro(m *x264Model, name string) (x264Macro, bool) {
	for _, mac := range m.Macros {
		if mac.Name == name {
			return mac, true
		}
	}
	return x264Macro{}, false
}

// TestScanX264Model 验证源码扫描得到的源文件、汇编与宏规则。
func TestScanX264Model(t *testing.T) {
	dir := t.TempDir()
	writeX264Fixture(t, dir)

	m, err := scanX264(dir)
	if err != nil {
		t.Fatalf("scanX264: %v", err)
	}

	if m.Build != "165" || m.PackageVersion != "0.165.0" {
		t.Errorf("unexpected version: build=%q package=%q", m.Build, m.PackageVersion)
	}
	if m.PointVersion != "0.165.x" {
		t.Errorf("unexpected point version in non-git tree: %q", m.PointVersion)
	}
	if !m.HasWin32 || !m.HasThread || !m.HasAsm {
		t.Errorf("feature flags: win32=%v thread=%v asm=%v", m.HasWin32, m.HasThread, m.HasAsm)
	}

	core := strings.Join(m.Core, ",")
	for _, want := range []string{
		"common/osdep.c",
		"common/base.c",
		"encoder/api.c",
		"common/mc.c",
		"encoder/analyse.c",
		"encoder/encoder.c",
		"common/threadpool.c",
		"encoder/cavlc.c",
	} {
		if !strings.Contains(core, want) {
			t.Errorf("core sources missing %q: %v", want, m.Core)
		}
	}
	if strings.Contains(core, "win32thread.c") {
		t.Errorf("win32thread.c must be compiled conditionally, core=%v", m.Core)
	}

	commonAsm := strings.Join(m.AsmCommon, ",")
	containsAll(t, "asm_common", commonAsm, "common/x86/cpu-a.asm", "common/x86/bitstream-a.asm")
	if strings.Join(m.Asm64, ",") != "common/x86/dct-64.asm" {
		t.Errorf("unexpected asm64: %v", m.Asm64)
	}
	if strings.Join(m.Asm32, ",") != "common/x86/dct-32.asm" {
		t.Errorf("unexpected asm32: %v", m.Asm32)
	}
	for _, bad := range []string{"sad16-a.asm", "x86inc.asm"} {
		if strings.Contains(strings.Join(m.AsmCommon, ","), bad) {
			t.Errorf("asm_common should exclude %s: %v", bad, m.AsmCommon)
		}
	}
	if len(m.X86C) != 2 {
		t.Errorf("expected two x86 C sources, got %v", m.X86C)
	}

	if mac, ok := findMacro(m, "HAVE_THREAD"); !ok || mac.Expr != "1" {
		t.Errorf("HAVE_THREAD rule missing or wrong: %+v", mac)
	}
	if mac, ok := findMacro(m, "ARCH_X86_64"); !ok || mac.Expr != "@intFromBool(is_x86_64)" {
		t.Errorf("ARCH_X86_64 rule missing or wrong: %+v", mac)
	}
	if mac, ok := findMacro(m, "HAVE_NEW_FEATURE"); !ok || !mac.Unknown || mac.Expr != "0" {
		t.Errorf("unknown macro should default to 0: %+v", mac)
	}
}

// TestRenderX264BuildZig 验证动态拼装的 build.zig 包含平台与汇编规则。
func TestRenderX264BuildZig(t *testing.T) {
	dir := t.TempDir()
	writeX264Fixture(t, dir)
	m, err := scanX264(dir)
	if err != nil {
		t.Fatalf("scanX264: %v", err)
	}

	out := renderX264BuildZig(m)
	containsAll(t, "build.zig", out,
		"const sources = @import(\"x264_sources.zig\");",
		`b.option(bool, "asm-enabled"`,
		"const asm_format: []const u8 = switch (t.ofmt)",
		"\"win64\"",
		"\"macho64\"",
		"\"elf64\"",
		"sources.asm_common",
		"sources.asm64",
		"sources.asm32",
		"#define HAVE_MMX {d}",
		"link_libc = true",
	)
	containsNone(t, "build.zig", out, "x264BuildZig", "TODO")

	zon := renderX264Zon(m)
	containsAll(t, "build.zig.zon", zon,
		`.version = "0.165.0"`,
		".fingerprint = 0x880351871659a3",
		`.nasm = .{ .path = "../nasm" }`,
	)
}

// TestRenderX264WithoutAsm 验证无汇编时不生成 nasm 依赖与汇编块。
func TestRenderX264WithoutAsm(t *testing.T) {
	m := &x264Model{
		PackageVersion: "0.165.0",
		HasAsm:         false,
		HasThread:      true,
		Macros:         buildX264Macros(map[string]bool{"HAVE_MMX": true}, &x264Model{HasThread: true}),
	}

	build := renderX264BuildZig(m)
	containsNone(t, "build.zig", build, "asm-enabled", "addAsm", "sources.asm_common")
	containsAll(t, "build.zig", build, "#define HAVE_MMX {d}")

	zon := renderX264Zon(m)
	containsNone(t, "build.zig.zon", zon, ".nasm")
	containsAll(t, "build.zig.zon", zon, ".dependencies = .{},")
}

// TestGenerateX264WritesPackage 验证生成器写出的包文件。
func TestGenerateX264WritesPackage(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "x264src")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeX264Fixture(t, dir)

	logger := log.New(io.Discard, "", 0)
	res, err := generateX264(GenSpec{Name: "x264", Dir: dir}, root, logger, false)
	if err != nil {
		t.Fatalf("generateX264: %v", err)
	}
	if res.Dir != "x264src" {
		t.Errorf("unexpected display dir: %q", res.Dir)
	}

	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(data)
	}

	build := read("build.zig")
	containsAll(t, "build.zig", build,
		"const sources = @import(\"x264_sources.zig\");",
		`b.option(bool, "asm-enabled"`,
	)
	sources := read("x264_sources.zig")
	containsAll(t, "x264_sources.zig", sources,
		"pub const core",
		"pub const x86_c",
		"pub const asm_common",
		"pub const asm32",
		"pub const asm64",
	)
	zon := read("build.zig.zon")
	containsAll(t, "build.zig.zon", zon,
		`.version = "0.165.0"`,
		`.nasm = .{ .path = "../nasm" }`,
	)
	config := read("include/x264_config.h")
	containsAll(t, "x264_config.h", config,
		"#define X264_GPL 1",
		"#define X264_BIT_DEPTH 8",
		`#define X264_POINTVER "0.165.x"`,
	)
	header := read("include/x264.h")
	if !strings.Contains(header, "X264_BUILD 165") {
		t.Errorf("copied x264.h missing build number:\n%s", header)
	}
}
