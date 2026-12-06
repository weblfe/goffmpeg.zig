package deps

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Clean 删除项目本地的依赖目录（默认 deps/）。
//
// 只清理依赖内容，不修改 build.zig.zon，也不删除 build.zig.zon.json；
// 因此清理后可以随时用 `ffdeps reset` 把清单还原成远程地址。
//
// Clean removes the project-local dependency directory (deps/ by default).
// It leaves build.zig.zon and build.zig.zon.json untouched so that
// `ffdeps reset` can still restore the original remote URLs.
func Clean(opt Options) error {
	if err := opt.Normalize(); err != nil {
		return err
	}

	dir := filepath.Join(opt.Root, filepath.FromSlash(opt.DepsDir))
	if !withinRoot(opt.Root, dir) {
		return fmt.Errorf("refuse to clean outside project root: %s", dir)
	}
	if filepath.Clean(dir) == filepath.Clean(opt.Root) {
		return fmt.Errorf("refuse to clean the project root itself")
	}

	st, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			opt.Logger.Printf("nothing to clean: %s does not exist", relSlash(opt.Root, dir))
			return nil
		}
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("not a directory: %s", dir)
	}

	files, bytes, err := dirUsage(dir)
	if err != nil {
		return err
	}
	opt.Logger.Printf("cleaning %s (%d files, %s)", relSlash(opt.Root, dir), files, humanSize(bytes))
	if err := forceRemoveAll(dir); err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}
	opt.Logger.Printf("cleaned %s", relSlash(opt.Root, dir))
	opt.Logger.Printf("hint: run `ffdeps reset` if build.zig.zon still points at local deps")
	return nil
}

// forceRemoveAll 先去除只读属性再删除目录。
//
// Windows 上 git 对象等文件常带只读属性，直接 os.RemoveAll 会返回
// Access is denied；os.Chmod 在 Windows 上正好用于清除只读位。
//
// forceRemoveAll clears read-only bits before removal; git objects on Windows
// are often read-only and make os.RemoveAll fail with access denied.
func forceRemoveAll(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o777)
		} else {
			_ = os.Chmod(p, 0o666)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// dirUsage 统计目录下的文件数与总字节数。
// dirUsage counts files and total bytes under dir.
func dirUsage(dir string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		bytes += info.Size()
		return nil
	})
	return files, bytes, err
}

// humanSize 把字节数格式化为易读字符串。
// humanSize formats a byte count for humans.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
