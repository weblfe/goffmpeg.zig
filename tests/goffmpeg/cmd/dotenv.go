package main

import (
	"os"
	"path/filepath"
	"strings"
)

// loadDotEnv 加载仓库根、可执行文件目录和当前目录的 .env。
//
// 后加载的文件覆盖先前的同名变量，因此当前目录的 .env 优先级最高。
//
// loadDotEnv loads .env from the repository root, the executable directory and
// the current directory, in that order. Later files override earlier keys, so
// the current directory has the highest priority.
func loadDotEnv() {
	seen := map[string]bool{}
	for _, dir := range dotEnvDirs() {
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		data, err := os.ReadFile(filepath.Join(clean, ".env"))
		if err != nil {
			continue
		}
		applyDotEnv(parseDotEnv(data))
	}
}

// dotEnvDirs 返回 .env 搜索目录，优先级从低到高。
// dotEnvDirs returns the .env search directories, lowest priority first.
func dotEnvDirs() []string {
	var dirs []string
	if root := findRepoRoot(); root != "" {
		dirs = append(dirs, root)
	}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		dirs = append(dirs, cwd)
	}
	return dirs
}

// parseDotEnv 解析 .env 内容。
//
// 支持空行、# 注释、可选的 export 前缀，以及单/双引号包裹的值。
//
// parseDotEnv parses .env content. Blank lines, # comments, an optional
// "export" prefix and single/double quoted values are supported.
func parseDotEnv(data []byte) map[string]string {
	vars := map[string]string{}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" || strings.ContainsAny(key, " \t") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			first, last := value[0], value[len(value)-1]
			if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		vars[key] = value
	}
	return vars
}

// applyDotEnv 把变量写入当前进程环境。
// applyDotEnv writes the variables into the process environment.
func applyDotEnv(vars map[string]string) {
	for key, value := range vars {
		_ = os.Setenv(key, value)
	}
}

func GetenvOr(key string, orDefault ...string) string {
	v, ok := os.LookupEnv(key)
	if ok {
		return v
	}
	if len(orDefault) > 0 {
		return orDefault[0]
	}
	return ""
}
