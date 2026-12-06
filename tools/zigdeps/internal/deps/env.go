package deps

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// EnvKV 是一个环境变量键值对。
// EnvKV is one environment key/value pair.
type EnvKV struct {
	Key   string
	Value string
}

// DotEnvPath 返回目录下的 .env 路径。
// DotEnvPath returns the .env path inside dir.
func DotEnvPath(dir string) string {
	return filepath.Join(dir, ".env")
}

// LoadDotEnv 读取目录下的 .env；文件不存在时返回空 map。
//
// LoadDotEnv reads <dir>/.env. A missing file yields an empty map and no error.
func LoadDotEnv(dir string) (map[string]string, error) {
	data, err := os.ReadFile(DotEnvPath(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	return ParseDotEnv(data), nil
}

// ParseDotEnv 解析 .env 内容。
//
// 支持空行、# 注释、可选的 export 前缀，以及单/双引号包裹的值。
//
// ParseDotEnv parses .env content. Blank lines, # comments, an optional
// "export" prefix and single/double quoted values are supported.
func ParseDotEnv(data []byte) map[string]string {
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

// ApplyEnv 把键值对写入当前进程环境，子进程会继承。
// ApplyEnv sets the pairs in the current process environment; child processes
// inherit them.
func ApplyEnv(vars map[string]string) {
	for _, key := range sortedKeys(vars) {
		_ = os.Setenv(key, vars[key])
	}
}

// ApplyDotEnv 读取 dir/.env 并写入当前进程环境。
//
// ApplyDotEnv loads <dir>/.env and applies it to the current process.
func ApplyDotEnv(dir string) error {
	vars, err := LoadDotEnv(dir)
	if err != nil {
		return err
	}
	ApplyEnv(vars)
	return nil
}

// UpsertDotEnv 在目录下的 .env 中新增或更新变量。
//
// 文件不存在时创建；已存在的键只替换该行，其他行（含注释和顺序）保持不变。
//
// UpsertDotEnv creates <dir>/.env when needed. Existing keys are updated in
// place; every other line, including comments, keeps its content and order.
func UpsertDotEnv(dir string, updates []EnvKV) (string, error) {
	path := DotEnvPath(dir)
	var lines []string
	if data, err := os.ReadFile(path); err == nil {
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		if text != "" {
			lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}

	for _, kv := range updates {
		if kv.Key == "" || strings.ContainsAny(kv.Key, "= \t") {
			return "", fmt.Errorf("invalid environment key %q", kv.Key)
		}
		replacement := kv.Key + "=" + kv.Value
		replaced := false
		for i, line := range lines {
			if key, ok := dotEnvKey(line); ok && key == kv.Key {
				lines[i] = replacement
				replaced = true
				break
			}
		}
		if !replaced {
			lines = append(lines, replacement)
		}
	}

	out := ""
	if len(lines) > 0 {
		out = strings.Join(lines, "\n") + "\n"
	}
	if err := writeFileAtomic(path, []byte(out)); err != nil {
		return "", err
	}
	return path, nil
}

// dotEnvKey 提取一行 .env 的键名。
// dotEnvKey extracts the key of one .env line.
func dotEnvKey(line string) (string, bool) {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "#") {
		return "", false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "export "))
	key, _, ok := strings.Cut(s, "=")
	if !ok {
		return "", false
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, " \t") {
		return "", false
	}
	return key, true
}

// SystemEnv 返回当前进程环境变量。
// SystemEnv returns the current process environment as a map.
func SystemEnv() map[string]string {
	vars := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			vars[key] = value
		}
	}
	return vars
}

// EnvSnapshot 汇总系统环境变量、目录下的 .env 和 `zig env`。
//
// 优先级从低到高为系统环境、`zig env`、.env，因此 .env 中的同名键会覆盖前两者。
// 若 `zig env` 执行失败，仍返回已收集的变量和该错误，调用方可将其作为警告处理。
//
// EnvSnapshot merges the process environment, `zig env` and <dir>/.env, in that
// order of precedence: .env overrides both. When `zig env` fails, the collected
// variables are still returned together with the error.
func EnvSnapshot(dir, zigExe string) (map[string]string, error) {
	vars := SystemEnv()
	zigVars, zigErr := ZigEnv(zigExe)
	for k, v := range zigVars {
		vars[k] = v
	}
	dotenv, err := LoadDotEnv(dir)
	if err != nil {
		return vars, err
	}
	for k, v := range dotenv {
		vars[k] = v
	}
	return vars, zigErr
}

// ZigEnv 执行 `zig env` 并返回其中的键值。
//
// ZigEnv runs `zig env` and returns its key/value pairs.
func ZigEnv(zigExe string) (map[string]string, error) {
	if zigExe == "" {
		zigExe = "zig"
	}
	out, err := exec.Command(zigExe, "env").Output()
	if err != nil {
		return nil, fmt.Errorf("run `%s env`: %w", zigExe, err)
	}
	return flattenZigEnv(out), nil
}

// zonEnvKV 匹配 ZON 形式的 `.<key> = "value"`。
// zonEnvKV matches ZON entries of the form `.<key> = "value"`.
var zonEnvKV = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_]*)\s*=\s*("(?:[^"\\]|\\.)*"|null|true|false|-?[0-9]+)`)

// flattenZigEnv 解析 `zig env` 输出。旧版输出 ZON，新版输出 JSON，两种都支持。
//
// flattenZigEnv parses `zig env` output. Older Zig prints ZON, newer prints
// JSON; both are supported.
func flattenZigEnv(data []byte) map[string]string {
	vars := map[string]string{}

	var raw map[string]any
	if json.Unmarshal(data, &raw) == nil {
		var collect func(map[string]any)
		collect = func(m map[string]any) {
			for k, v := range m {
				switch x := v.(type) {
				case string:
					vars[k] = x
				case map[string]any:
					collect(x)
				case nil:
					// 忽略 null（未设置的可选变量）。
				default:
					b, _ := json.Marshal(x)
					vars[k] = string(b)
				}
			}
		}
		collect(raw)
		return vars
	}

	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, line := range strings.Split(text, "\n") {
		m := zonEnvKV.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, value := m[1], strings.TrimSpace(m[2])
		if value == "null" {
			continue
		}
		if strings.HasPrefix(value, `"`) {
			if unquoted, err := strconv.Unquote(value); err == nil {
				value = unquoted
			} else {
				value = strings.Trim(value, `"`)
			}
		}
		vars[key] = value
	}
	return vars
}

// FormatEnv 按键名排序输出环境变量。
//
// format 支持 txt（默认，key=value 逐行）、json、yaml（yml）和 toml。
//
// FormatEnv renders variables sorted by key. format accepts txt (default,
// one key=value per line), json, yaml/yml and toml.
func FormatEnv(vars map[string]string, format string) (string, error) {
	keys := sortedKeys(vars)
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "txt", "text":
		var b strings.Builder
		for _, key := range keys {
			value := strings.ReplaceAll(vars[key], "\n", `\n`)
			fmt.Fprintf(&b, "%s=%s\n", key, value)
		}
		return b.String(), nil
	case "json":
		out, err := json.MarshalIndent(vars, "", "  ")
		if err != nil {
			return "", err
		}
		return string(out) + "\n", nil
	case "yaml", "yml":
		var b strings.Builder
		for _, key := range keys {
			fmt.Fprintf(&b, "%s: %s\n", strconv.Quote(key), strconv.Quote(vars[key]))
		}
		return b.String(), nil
	case "toml":
		var b strings.Builder
		for _, key := range keys {
			fmt.Fprintf(&b, "%s = %s\n", strconv.Quote(key), strconv.Quote(vars[key]))
		}
		return b.String(), nil
	default:
		return "", fmt.Errorf("unsupported format %q (want txt, json, yaml or toml)", format)
	}
}

// sortedKeys 返回排序后的键列表。
// sortedKeys returns the sorted keys of vars.
func sortedKeys(vars map[string]string) []string {
	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
