package deps

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// 为什么归档依赖也要解包成目录？
//
// Why must archive dependencies be extracted into directories as well?
//
// Zig 允许根项目清单里的 .url 写成相对文件路径（如 "deps/libz.tar.gz"），但
// 被下载下来的依赖清单里只能使用合法 URI。把 url 改写成 "deps/x.tar.gz" 后，
// 递归构建会在下级清单报 `invalid URI: InvalidFormat`。
//
// 因此这里把归档统一下载、解包到 deps/<name>，并把清单改写成 .path 依赖。
// Zig 解包包归档时会剥掉唯一的顶层目录，这里保持一致。

// archiveKind 根据文件名判断归档类型。
// archiveKind classifies an archive by file name.
func archiveKind(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".tar"):
		return "tar"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	default:
		return ""
	}
}

// extractArchive 把归档解包到 dest。
//
// 采用“先解包到临时目录、再整体替换 dest”的方式，避免中途失败留下半成品。
// 若归档只有唯一的顶层目录（Zig 包的约定），会被自动剥离。
//
// extractArchive extracts an archive into dest via a temporary directory and an
// atomic-ish swap. A single top-level directory, as required by Zig packages,
// is stripped.
func extractArchive(archivePath, dest string, force bool, logger *log.Logger, display string) error {
	kind := archiveKind(archivePath)
	if kind == "" {
		return fmt.Errorf("unsupported archive format: %s", archivePath)
	}
	if !force && dirNonEmpty(dest) {
		logger.Printf("skip extract (exists): %s", display)
		return nil
	}

	logger.Printf("extract %s -> %s", filepath.ToSlash(archivePath), display)

	tmp := dest + ".tmp-extract"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(tmp)
		}
	}()

	var err error
	switch kind {
	case "tar.gz", "tar":
		err = extractTar(archivePath, tmp, kind == "tar.gz")
	case "zip":
		err = extractZip(archivePath, tmp)
	}
	if err != nil {
		return err
	}

	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmp, dest, err)
	}
	ok = true
	return nil
}

// dirNonEmpty 判断目录存在且至少有一个条目。
// dirNonEmpty reports whether dir exists and contains at least one entry.
func dirNonEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

// archiveRelName 规范化归档条目名，并做路径穿越检查。
// archiveRelName normalizes an entry name and rejects path traversal.
func archiveRelName(name string) (string, bool) {
	n := strings.ReplaceAll(name, "\\", "/")
	n = strings.TrimPrefix(n, "./")
	n = strings.TrimPrefix(n, "/")
	n = path.Clean(n)
	if n == "." || n == "" {
		return "", false
	}
	// PAX 全局头是归档元数据，不算真实的顶层目录。
	// PAX global headers are metadata, not a real top-level directory.
	if n == "pax_global_header" || strings.HasPrefix(n, "pax_global_header/") {
		return "", false
	}
	if n == ".." || strings.HasPrefix(n, "../") {
		return "", false
	}
	return n, true
}

// stripTop 根据唯一的顶层目录剥离前缀。
// stripTop strips the common single top-level directory from rel.
func stripTop(rel, top string) string {
	if top == "" {
		return rel
	}
	if rel == top {
		return ""
	}
	if strings.HasPrefix(rel, top+"/") {
		return rel[len(top)+1:]
	}
	return ""
}

// topLevelComponent 返回所有条目共同的唯一顶层目录，否则返回空串。
// topLevelComponent returns the unique first component shared by every entry.
func topLevelComponent(names []string) string {
	top := ""
	for _, name := range names {
		rel, ok := archiveRelName(name)
		if !ok {
			continue
		}
		first := rel
		if i := strings.IndexByte(rel, '/'); i >= 0 {
			first = rel[:i]
		}
		if top == "" {
			top = first
			continue
		}
		if first != top {
			return ""
		}
	}
	return top
}

// extractTar 解包 tar 或 tar.gz。
// extractTar extracts a plain tar or a gzip-compressed tar.
func extractTar(archivePath, dest string, gzipped bool) error {
	names, err := listTarNames(archivePath, gzipped)
	if err != nil {
		return err
	}
	top := topLevelComponent(names)

	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	var r io.Reader = f
	if gzipped {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}

	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		rel, ok := archiveRelName(hdr.Name)
		if !ok {
			continue
		}
		rel = stripTop(rel, top)
		if rel == "" {
			continue
		}
		target, err := safeJoin(dest, rel)
		if err != nil {
			return err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := writeReader(target, tr, hdr.FileInfo().Mode()); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			// Windows 上创建符号/硬链接通常需要额外权限；包归档一般不会在
			// Windows 构建路径上依赖它们，这里跳过。
			// Skip links: creating them on Windows usually needs extra privileges.
			continue
		default:
			continue
		}
	}
	return nil
}

// listTarNames 读取归档中的所有条目名，用于探测顶层目录。
// listTarNames collects entry names so the top-level directory can be detected.
func listTarNames(archivePath string, gzipped bool) ([]string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var r io.Reader = f
	if gzipped {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}

	var names []string
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		names = append(names, hdr.Name)
	}
	return names, nil
}

// extractZip 解包 zip。
// extractZip extracts a zip archive.
func extractZip(archivePath, dest string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()

	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	top := topLevelComponent(names)

	for _, f := range zr.File {
		rel, ok := archiveRelName(f.Name)
		if !ok {
			continue
		}
		rel = stripTop(rel, top)
		if rel == "" {
			continue
		}
		target, err := safeJoin(dest, rel)
		if err != nil {
			return err
		}

		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeReader(target, rc, f.Mode())
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// safeJoin 把归档内相对路径安全地拼接到 dest 下。
// safeJoin joins an archive-relative path under dest, rejecting escapes.
func safeJoin(dest, rel string) (string, error) {
	target := filepath.Join(dest, filepath.FromSlash(rel))
	if !withinRoot(dest, target) {
		return "", fmt.Errorf("archive entry escapes destination: %q", rel)
	}
	return target, nil
}

// writeReader 把内容写到 target，并尽力恢复可执行权限。
// writeReader writes r into target, preserving the executable bit when possible.
func writeReader(target string, r io.Reader, mode os.FileMode) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm()|0o200)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
