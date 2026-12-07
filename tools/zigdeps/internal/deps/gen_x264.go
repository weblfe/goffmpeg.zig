package deps

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// x264BuildZig 是 zigdeps 为 x264 生成的 Zig 构建脚本。
//
// 上游 x264 只有 configure/Makefile，没有 build.zig；这里按目标生成 config.h，
// 只编译 8-bit 编码核心与线程代码，汇编优化暂未启用。
//
// x264BuildZig is the build script generated for x264. Upstream ships only
// configure/Makefile; this script generates config.h per target and builds the
// 8-bit encoder core plus threading support. Assembly is not enabled yet.
const x264BuildZig = `const std = @import("std");

const core_sources = [_][]const u8{
    "common/osdep.c",
    "common/base.c",
    "common/cpu.c",
    "common/tables.c",
    "encoder/api.c",
    "common/mc.c",
    "common/predict.c",
    "common/pixel.c",
    "common/macroblock.c",
    "common/frame.c",
    "common/dct.c",
    "common/cabac.c",
    "common/common.c",
    "common/rectangle.c",
    "common/set.c",
    "common/quant.c",
    "common/deblock.c",
    "common/vlc.c",
    "common/mvpred.c",
    "common/bitstream.c",
    "encoder/analyse.c",
    "encoder/me.c",
    "encoder/ratecontrol.c",
    "encoder/set.c",
    "encoder/macroblock.c",
    "encoder/cabac.c",
    "encoder/cavlc.c",
    "encoder/encoder.c",
    "encoder/lookahead.c",
    "common/threadpool.c",
};

// 8-bit x86_64 nasm 汇编文件；cpu-a.asm 不带位深与符号前缀参数。
// 8-bit x86_64 assembly sources; cpu-a.asm has no bit-depth/prefix flags.
const asm_sources = [_][]const u8{
    "common/x86/cpu-a.asm",
    "common/x86/dct-64.asm",
    "common/x86/trellis-64.asm",
    "common/x86/bitstream-a.asm",
    "common/x86/const-a.asm",
    "common/x86/cabac-a.asm",
    "common/x86/dct-a.asm",
    "common/x86/deblock-a.asm",
    "common/x86/mc-a.asm",
    "common/x86/mc-a2.asm",
    "common/x86/pixel-a.asm",
    "common/x86/predict-a.asm",
    "common/x86/quant-a.asm",
    "common/x86/sad-a.asm",
};

pub fn build(b: *std.Build) void {
    const target = b.standardTargetOptions(.{});
    const optimize = b.standardOptimizeOption(.{});
    const t = target.result;
    const is_windows = t.os.tag == .windows;
    const is_linux = t.os.tag == .linux;
    const is_macos = t.os.tag.isDarwin();
    const is_x86_64 = t.cpu.arch == .x86_64;
    const is_aarch64 = t.cpu.arch == .aarch64;
    // 默认 C-only；传 -Dasm-enabled=true 启用 x86_64 nasm 汇编。
    // C-only by default; pass -Dasm-enabled=true to enable x86_64 nasm assembly.
    const use_asm = (b.option(bool, "asm-enabled", "Enable x86_64 assembly optimizations") orelse false) and is_x86_64;

    // 仅构建 8-bit、GPL、interlaced 版本。
    // 8-bit GPL build with interlaced support.
    const config = b.fmt(
        \\#define ARCH_X86 {d}
        \\#define ARCH_X86_64 {d}
        \\#define ARCH_AARCH64 {d}
        \\#define ARCH_ARM 0
        \\#define ARCH_LOONGARCH 0
        \\#define ARCH_PPC 0
        \\#define SYS_WINDOWS {d}
        \\#define SYS_LINUX {d}
        \\#define SYS_MACOSX {d}
        \\#define SYS_BEOS 0
        \\#define SYS_OPENBSD 0
        \\#define SYS_SunOS 0
        \\#define HAVE_THREAD 1
        \\#define HAVE_WIN32THREAD {d}
        \\#define HAVE_POSIXTHREAD {d}
        \\#define HAVE_BEOSTHREAD 0
        \\#define HAVE_BITDEPTH8 1
        \\#define HAVE_BITDEPTH10 0
        \\#define HIGH_BIT_DEPTH 0
        \\#define BIT_DEPTH 8
        \\#define HAVE_LOG2F 1
        \\#define HAVE_MALLOC_H {d}
        \\#define HAVE_THP 0
        \\#define HAVE_MMX {d}
        \\#define HAVE_X86_INLINE_ASM {d}
        \\#define HAVE_AARCH64 0
        \\#define HAVE_NEON 0
        \\#define HAVE_ARMV6 0
        \\#define HAVE_ALTIVEC 0
        \\#define HAVE_ALTIVEC_H 0
        \\#define HAVE_MSA 0
        \\#define HAVE_LSX 0
        \\#define HAVE_DOTPROD 0
        \\#define HAVE_I8MM 0
        \\#define HAVE_SVE 0
        \\#define HAVE_SVE2 0
        \\#define HAVE_VSX 0
        \\#define HAVE_VECTOREXT 1
        \\#define HAVE_SYNC_FETCH_AND_ADD 1
        \\#define HAVE_STRTOK_R {d}
        \\#define HAVE_CLOCK_GETTIME {d}
        \\#define HAVE_SYSCONF {d}
        \\#define HAVE_CPU_COUNT {d}
        \\#define HAVE_GETAUXVAL 0
        \\#define HAVE_ELF_AUX_INFO 0
        \\#define HAVE_WINRT 0
        \\#define HAVE_INTERLACED 1
        \\#define HAVE_OPENCL 0
        \\#define HAVE_GPL 1
        \\#define STACK_ALIGNMENT 16
        \\#define WORDS_BIGENDIAN 0
    , .{
        @intFromBool(t.cpu.arch == .x86),
        @intFromBool(is_x86_64),
        @intFromBool(is_aarch64),
        @intFromBool(is_windows),
        @intFromBool(is_linux),
        @intFromBool(is_macos),
        @intFromBool(is_windows),
        @intFromBool(!is_windows),
        @intFromBool(is_linux),
        @intFromBool(use_asm),
        @intFromBool(use_asm),
        @intFromBool(!is_windows),
        @intFromBool(!is_windows),
        @intFromBool(!is_windows),
        @intFromBool(is_linux),
    });

    const wf = b.addWriteFiles();
    _ = wf.add("config.h", config);

    const lib = b.addLibrary(.{
        .name = "x264",
        .linkage = .static,
        .root_module = b.createModule(.{
            .target = target,
            .optimize = optimize,
            .link_libc = true,
        }),
    });
    lib.root_module.addIncludePath(wf.getDirectory());
    lib.root_module.addIncludePath(b.path("include"));
    lib.root_module.addIncludePath(b.path("."));
    lib.root_module.addCSourceFiles(.{
        .root = b.path("."),
        .files = &core_sources,
        .flags = &.{
            "-std=gnu99",
            "-D_GNU_SOURCE",
            "-DBIT_DEPTH=8",
            "-DHIGH_BIT_DEPTH=0",
        },
    });
    if (is_windows) {
        lib.root_module.addCSourceFiles(.{
            .root = b.path("."),
            .files = &.{"common/win32thread.c"},
            .flags = &.{ "-std=gnu99", "-DBIT_DEPTH=8", "-DHIGH_BIT_DEPTH=0" },
        });
    }
    if (use_asm) {
        lib.root_module.addCSourceFiles(.{
            .root = b.path("."),
            .files = &.{ "common/x86/mc-c.c", "common/x86/predict-c.c" },
            .flags = &.{ "-std=gnu99", "-DBIT_DEPTH=8", "-DHIGH_BIT_DEPTH=0" },
        });
        if (!is_windows) lib.root_module.pic = true;

        // nasm 是主机工具，不按目标平台交叉编译。
        // nasm is a host tool; do not cross-compile it for the target.
        const nasm = b.dependency("nasm", .{ .optimize = .ReleaseFast }).artifact("nasm");
        const asm_format: []const u8 = switch (t.ofmt) {
            .macho => "macho64",
            .coff => "win64",
            else => "elf64",
        };
        for (asm_sources) |src| {
            const is_cpu = std.mem.eql(u8, src, "common/x86/cpu-a.asm");
            const run = b.addRunArtifact(nasm);
            run.setCwd(b.path("."));
            run.addArgs(&.{ "-f", asm_format });
            if (t.ofmt == .macho) run.addArg("-DPREFIX");
            run.addArgs(&.{ "-DARCH_X86_64=1", "-DSTACK_ALIGNMENT=16" });
            run.addArgs(&.{ "-I.", "-Icommon/x86" });
            if (!is_cpu) {
                run.addArgs(&.{ "-DBIT_DEPTH=8", "-Dprivate_prefix=x264_8" });
            }
            run.addArg("-o");
            const stem = std.fs.path.stem(src);
            const obj_name = if (is_cpu) b.fmt("{s}.o", .{stem}) else b.fmt("{s}-8.o", .{stem});
            const obj = run.addOutputFileArg(obj_name);
            lib.root_module.addObjectFile(obj);
            run.addFileArg(b.path(src));
        }
    }
    if (!is_windows) {
        lib.root_module.linkSystemLibrary("m", .{});
    }
    b.installArtifact(lib);
}
`

// x264ConfigH 是上游 configure 生成的 x264_config.h 的固定版本。
// x264ConfigH is a fixed x264_config.h normally generated by configure.
const x264ConfigH = `#define X264_GPL 1
#define X264_INTERLACED 1
#define X264_BIT_DEPTH 8
#define X264_CHROMA_FORMAT 0
#define X264_VERSION " b35605a"
#define X264_POINTVER "0.165.x b35605a"
`

// x264Zon 生成 x264 的 build.zig.zon。
// x264Zon renders build.zig.zon for the generated x264 package.
func x264Zon() string {
	return `.{
    .name = .x264,
    .version = "0.165.0",
    .fingerprint = 0x880351871659a3,
    .minimum_zig_version = "0.18.0-dev.748+cb6f0c25f",
    .dependencies = .{
        .nasm = .{ .path = "../nasm" },
    },
    .paths = .{
        "build.zig",
        "build.zig.zon",
        "include",
        "common",
        "encoder",
        "COPYING",
        "AUTHORS",
        "version.sh",
    },
}
`
}

// generateX264 为 x264 源码目录生成定制的 Zig 包。
//
// 与通用 GeneratePackage 不同，x264 需要固定的 BIT_DEPTH、config.h 以及对
// x264_config.h/x264.h 的安装，因此使用独立模板。
//
// generateX264 writes a tailored Zig package for an x264 source tree. Unlike the
// generic generator it needs a fixed bit depth, a generated config.h and the
// public x264 headers.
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
	srcHeader := filepath.Join(abs, "x264.h")
	if _, err := os.Stat(srcHeader); err != nil {
		return nil, fmt.Errorf("gen %s: x264.h not found in %s", spec.Name, abs)
	}
	if _, err := os.Stat(filepath.Join(abs, "common", "base.c")); err != nil {
		return nil, fmt.Errorf("gen %s: common/base.c not found in %s", spec.Name, abs)
	}

	displayDir := filepath.ToSlash(abs)
	if rel, err := filepath.Rel(root, abs); err == nil {
		displayDir = filepath.ToSlash(rel)
	}
	logger.Printf("[gen] %s: writing tailored x264 package -> %s", spec.Name, displayDir)
	if dryRun {
		logger.Printf("[gen] dry-run: would write build.zig, build.zig.zon and include/")
		return &GenResult{Name: spec.Name, Dir: displayDir, Sources: 30, Headers: 2, Groups: 2}, nil
	}

	includeDir := filepath.Join(abs, "include")
	if err := os.MkdirAll(includeDir, 0o755); err != nil {
		return nil, err
	}
	header, err := os.ReadFile(srcHeader)
	if err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(includeDir, "x264.h"), string(header)); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(includeDir, "x264_config.h"), x264ConfigH); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(abs, "build.zig"), x264BuildZig); err != nil {
		return nil, err
	}
	if err := writeIfChanged(filepath.Join(abs, "build.zig.zon"), x264Zon()); err != nil {
		return nil, err
	}
	return &GenResult{Name: spec.Name, Dir: displayDir, Sources: 30, Headers: 2, Groups: 2}, nil
}
