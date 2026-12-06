//go:build windows

package ffmpeg

import "syscall"

// Windows 下用标准库 syscall 加载 DLL；purego 在 Windows 上不提供
// Dlopen/Dlsym。Windows uses syscall for DLL loading because purego does not
// expose Dlopen/Dlsym there.
type libHandle = syscall.Handle

func openLibrary(path string) (libHandle, error) {
	return syscall.LoadLibrary(path)
}

func lookupSymbol(h libHandle, name string) (uintptr, error) {
	return syscall.GetProcAddress(h, name)
}

func closeLibrary(h libHandle) {
	_ = syscall.FreeLibrary(h)
}
