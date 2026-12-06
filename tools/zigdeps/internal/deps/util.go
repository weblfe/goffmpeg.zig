package deps

import (
	"bytes"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// isGitURL 判断是否为 Zig 的 git 依赖（git+https://、git+ssh://、git+file:// 等）。
// isGitURL reports whether the URL uses Zig's git+ location syntax.
func isGitURL(raw string) bool {
	return strings.HasPrefix(raw, "git+")
}

// isHTTPURL 判断是否为普通 HTTP(S) 归档地址。
// isHTTPURL reports whether raw is a plain HTTP(S) archive URL.
func isHTTPURL(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

// parseGitURL 把 `git+<url>#<ref>` 拆成 git 可用的仓库地址和可选的 ref。
// Zig 的地址可能写成 `git+https://host/repo.git?ref=v1#<commit>`，
// 其中 query 里的 ref 只是提示，不能直接交给 git，需要剥离。
//
// parseGitURL splits `git+<url>#<ref>` into a git-friendly repository URL and
// an optional ref. Zig URLs may look like
// `git+https://host/repo.git?ref=v1#<commit>`; the `ref` query parameter is a
// hint and must be removed before handing the URL to git.
func parseGitURL(raw string) (repo, ref string, err error) {
	s := strings.TrimPrefix(raw, "git+")

	// 优先使用 #fragment 作为 ref / prefer the fragment as the ref
	if i := strings.LastIndex(s, "#"); i >= 0 {
		ref = s[i+1:]
		s = s[:i]
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", "", fmt.Errorf("parse git url %q: %w", raw, err)
	}

	q := u.Query()
	if ref == "" {
		ref = q.Get("ref")
	}
	q.Del("ref")
	u.RawQuery = q.Encode()
	u.Fragment = ""

	return u.String(), ref, nil
}

// archiveExt 根据 URL 推断归档扩展名。
// archiveExt infers the archive extension from a URL.
func archiveExt(raw string) string {
	s := raw
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	lower := strings.ToLower(s)
	for _, ext := range []string{
		".tar.gz", ".tgz", ".tar.xz", ".txz", ".tar.bz2", ".tbz2",
		".tar.zst", ".zip", ".tar",
	} {
		if strings.HasSuffix(lower, ext) {
			return ext
		}
	}
	// 未知格式默认按 tar.gz 处理，交给 Zig 校验。
	// Unknown formats default to .tar.gz; Zig will validate the contents.
	return ".tar.gz"
}

// relSlash 返回 p 相对 root 的路径，并统一使用正斜杠。
// relSlash returns p relative to root using forward slashes.
func relSlash(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		r = p
	}
	return filepath.ToSlash(r)
}

// relToCwd 返回 abs 相对当前工作目录的路径（正斜杠）。
//
// 状态文件里的 project_root 只记录相对目录，避免把某个人的绝对路径写死；
// 无法计算时退化为 "."。
//
// relToCwd returns abs relative to the current working directory. project_root
// is stored as a relative path so the state file stays portable.
func relToCwd(abs string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	rel, err := filepath.Rel(cwd, abs)
	if err != nil {
		return "."
	}
	return filepath.ToSlash(rel)
}

// writeFileAtomic 先写临时文件再重命名，避免中途失败留下半个文件。
// writeFileAtomic writes to a temporary file and renames it into place.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// Windows 不允许 rename 覆盖已存在文件。
		// Windows refuses to rename over an existing file.
		_ = os.Remove(path)
		return os.Rename(tmpName, path)
	}
	return nil
}

// patchLegacyZigApis 修正依赖包对旧版 Zig Build API 的引用。
//
// 当前工具链把 ConfigHeader 的 `.autoconf_undef` 重命名为
// `.autoconf_header`；不少第三方 Zig 包仍使用旧名字。这里在本地化后做
// 最小替换，否则 clean/fetch 后的构建会直接失败。
//
// patchLegacyZigApis rewrites the legacy `.autoconf_undef` style name to the
// current `.autoconf_header` so freshly localized dependencies keep building.
func patchLegacyZigApis(dir string, logger *log.Logger) {
	p := filepath.Join(dir, "build.zig")
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if !bytes.Contains(data, []byte("autoconf_undef")) {
		return
	}
	out := bytes.ReplaceAll(data, []byte("autoconf_undef"), []byte("autoconf_header"))
	if err := os.WriteFile(p, out, 0o644); err != nil {
		logger.Printf("warn: patch %s: %v", p, err)
		return
	}
	logger.Printf("compat: patched %s (autoconf_undef -> autoconf_header)", filepath.ToSlash(p))
}

// dirHasManifest 判断目录下是否存在 build.zig.zon。
// dirHasManifest reports whether dir contains build.zig.zon.
func dirHasManifest(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "build.zig.zon"))
	return err == nil && !st.IsDir()
}

// withinRoot 判断 p 是否位于 root 内部，避免递归改写项目外的清单。
// withinRoot reports whether p stays inside root, so the tool never rewrites
// manifests outside the project by accident.
func withinRoot(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
