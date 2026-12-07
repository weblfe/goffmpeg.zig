/*
 * 整体构建版本号（来自 build.zig.zon 的 .version）。
 *
 * Overall build version, taken from .version in build.zig.zon.
 */

#ifndef AVUTIL_AVBUILD_VERSION_H
#define AVUTIL_AVBUILD_VERSION_H

// Windows 下由构建系统统一导出全部符号；这里不要再加 dllexport，
// 否则 LLD 会只保留显式导出而丢掉 av_* API。
// Symbols are exported by the build (--export-all-symbols); explicit
// dllexport would make LLD drop the av_* auto-exports.
#define AVBUILD_EXPORT

/**
 * 以 NUL 结尾的构建版本字符串，例如 "9.0.1-unreleased+8.1.3"。
 * NUL-terminated build version string.
 */
extern AVBUILD_EXPORT const char avbuild_version[];

/**
 * 返回构建版本字符串，便于通过函数符号加载。
 * Return the build version string for function-symbol loaders.
 */
AVBUILD_EXPORT const char *avbuild_version_info(void);

#endif /* AVUTIL_AVBUILD_VERSION_H */
