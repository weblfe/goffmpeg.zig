package deps

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// gitEnv 构造 git 子进程环境变量：注入代理并禁用交互式凭据提示。
// gitEnv builds the git child environment: proxies are injected and interactive
// credential prompts are disabled so the tool never blocks in CI.
func gitEnv(proxy string) []string {
	env := os.Environ()
	add := func(k, v string) { env = append(env, k+"="+v) }
	if proxy != "" {
		for _, k := range []string{
			"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY",
			"http_proxy", "https_proxy", "all_proxy",
		} {
			add(k, proxy)
		}
	}
	add("GIT_TERMINAL_PROMPT", "0")
	add("GCM_INTERACTIVE", "never")
	return env
}

// runGit 执行一条 git 命令，失败时把 stderr 一并返回。
// runGit runs one git command and includes stderr in the error message.
func runGit(ctx context.Context, proxy string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = gitEnv(proxy)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = "<no output>"
		}
		return fmt.Errorf("git %s failed: %w\n%s", strings.Join(args, " "), err, msg)
	}
	return nil
}

// cloneGit 把 repo 的 ref 克隆到 dest。
//
// 实现要点 / implementation notes:
//   - 先 git init + remote add，再按需 shallow fetch，避免完整历史。
//   - 如果按 ref shallow fetch 失败，退化为完整 fetch，然后 checkout。
//   - 默认删除 .git，让 deps 目录成为纯源码快照（--keep-git 可保留）。
//
// cloneGit clones repo at ref into dest. It prefers a shallow fetch and falls
// back to a full fetch when the server cannot resolve the ref directly.
func cloneGit(ctx context.Context, repo, ref, dest string, opt Options) error {
	if st, err := os.Stat(dest); err == nil {
		if !opt.Force {
			if st.IsDir() {
				opt.Logger.Printf("skip git clone (exists): %s", relSlash(opt.Root, dest))
				return nil
			}
			return fmt.Errorf("destination exists and is not a directory: %s", dest)
		}
		if err := os.RemoveAll(dest); err != nil {
			return fmt.Errorf("remove %s: %w", dest, err)
		}
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}

	// 单次克隆的总超时 / overall timeout for this clone
	opCtx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()

	opt.Logger.Printf("git clone %s (%s) -> %s", repo, shortRef(ref), relSlash(opt.Root, dest))

	if err := runGit(opCtx, opt.Proxy, "init", dest); err != nil {
		return err
	}
	if err := runGit(opCtx, opt.Proxy, "-C", dest, "remote", "add", "origin", repo); err != nil {
		return err
	}

	fetched := false
	if ref != "" {
		if err := runGit(opCtx, opt.Proxy, "-C", dest, "fetch", "--depth", "1", "--no-tags", "origin", ref); err == nil {
			fetched = true
		}
	} else {
		if err := runGit(opCtx, opt.Proxy, "-C", dest, "fetch", "--depth", "1", "--no-tags", "origin"); err == nil {
			fetched = true
		}
	}
	if !fetched {
		// 有些服务器不允许按 commit SHA 做 shallow fetch，退化为完整 fetch。
		// Some servers reject shallow fetch by commit SHA; fall back to a full fetch.
		opt.Logger.Printf("shallow fetch failed, retrying full fetch: %s", repo)
		if err := runGit(opCtx, opt.Proxy, "-C", dest, "fetch", "--no-tags", "origin"); err != nil {
			return err
		}
	}

	checkout := "FETCH_HEAD"
	if ref != "" {
		checkout = ref
	}
	if err := runGit(opCtx, opt.Proxy, "-C", dest, "checkout", "--detach", checkout); err != nil {
		// 最后再尝试 FETCH_HEAD，兼容 ref 只是提示的情况。
		// Last resort: FETCH_HEAD, for hints that are not a real ref.
		if err2 := runGit(opCtx, opt.Proxy, "-C", dest, "checkout", "--detach", "FETCH_HEAD"); err2 != nil {
			return err
		}
	}

	if !opt.KeepGit {
		_ = os.RemoveAll(filepath.Join(dest, ".git"))
	}
	return nil
}

func shortRef(ref string) string {
	if ref == "" {
		return "default branch"
	}
	if len(ref) > 12 {
		return ref[:12] + "…"
	}
	return ref
}
