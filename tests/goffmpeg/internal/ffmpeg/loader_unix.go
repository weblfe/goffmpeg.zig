//go:build linux || darwin

package ffmpeg

import "github.com/ebitengine/purego"

// Linux/macOS 下使用 purego 的 dlopen/dlsym 封装。
// Linux/macOS use purego's dlopen/dlsym wrappers.
type libHandle = uintptr

func openLibrary(path string) (libHandle, error) {
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
}

func lookupSymbol(h libHandle, name string) (uintptr, error) {
	return purego.Dlsym(h, name)
}

func closeLibrary(h libHandle) {
	_ = purego.Dlclose(h)
}
