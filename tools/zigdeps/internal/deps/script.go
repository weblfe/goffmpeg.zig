package deps

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// ScriptKind 表示 script 条目的 JSON 形态。
// ScriptKind identifies the JSON shape of a script entry.
type ScriptKind int

const (
	// ScriptCommand 是单条命令行。
	// ScriptCommand is a single command line.
	ScriptCommand ScriptKind = iota
	// ScriptList 是按顺序执行的多条命令行。
	// ScriptList is a list of command lines executed in order.
	ScriptList
	// ScriptValues 是并发执行的命名子命令集合。
	// ScriptValues is a set of named commands executed concurrently.
	ScriptValues
)

// Script 是 scripts 字段中的一个条目，支持三种 JSON 形态：
//
//	"key": "command"
//	"key": ["command 1", "command 2"]
//	"key": {"sub": "command a", "other": "command b"}
//
// Script is one scripts entry. It accepts a string, a string array, or an
// object of named commands.
type Script struct {
	Kind     ScriptKind        `json:"-"`
	Command  string            `json:"-"`
	Commands []string          `json:"-"`
	Values   map[string]string `json:"-"`
}

func (s *Script) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return fmt.Errorf("empty script value")
	}
	switch b[0] {
	case '"':
		s.Kind = ScriptCommand
		return json.Unmarshal(b, &s.Command)
	case '[':
		s.Kind = ScriptList
		return json.Unmarshal(b, &s.Commands)
	case '{':
		s.Kind = ScriptValues
		return json.Unmarshal(b, &s.Values)
	default:
		return fmt.Errorf("script must be a string, an array, or an object")
	}
}

func (s Script) MarshalJSON() ([]byte, error) {
	switch s.Kind {
	case ScriptCommand:
		return json.Marshal(s.Command)
	case ScriptList:
		if s.Commands == nil {
			s.Commands = []string{}
		}
		return json.Marshal(s.Commands)
	case ScriptValues:
		if s.Values == nil {
			s.Values = map[string]string{}
		}
		return json.Marshal(s.Values)
	default:
		return nil, fmt.Errorf("invalid script kind %d", s.Kind)
	}
}

func (s Script) validate(name string) error {
	switch s.Kind {
	case ScriptCommand:
		if strings.TrimSpace(s.Command) == "" {
			return fmt.Errorf("script %q: empty command", name)
		}
	case ScriptList:
		if len(s.Commands) == 0 {
			return fmt.Errorf("script %q: empty command list", name)
		}
		for i, c := range s.Commands {
			if strings.TrimSpace(c) == "" {
				return fmt.Errorf("script %q: command %d is empty", name, i+1)
			}
		}
	case ScriptValues:
		if len(s.Values) == 0 {
			return fmt.Errorf("script %q: empty concurrent command set", name)
		}
		for k, c := range s.Values {
			if strings.TrimSpace(k) == "" || strings.TrimSpace(c) == "" {
				return fmt.Errorf("script %q: empty subcommand name or command", name)
			}
		}
	default:
		return fmt.Errorf("script %q: invalid kind", name)
	}
	return nil
}

// RunScript 读取状态文件中的 scripts 条目并执行。
//
// RunScript loads a scripts entry from build.zig.zon.json and executes it.
// The name defaults to "default".
func RunScript(opt Options, name string) error {
	if err := opt.Normalize(); err != nil {
		return err
	}
	if name == "" {
		name = "default"
	}

	// 项目根的 .env 注入当前进程环境，脚本及其子进程都能读取。
	// The project .env is applied to the process so scripts and their child
	// processes can read it.
	if err := ApplyDotEnv(opt.Root); err != nil {
		return err
	}

	st, err := LoadState(opt.StatePath())
	if err != nil {
		return err
	}
	sc, ok := st.Scripts[name]
	if !ok {
		names := make([]string, 0, len(st.Scripts))
		for k := range st.Scripts {
			names = append(names, k)
		}
		sort.Strings(names)
		if len(names) == 0 {
			return fmt.Errorf("no scripts in %s; run `zigdeps init-script` first", opt.StateName)
		}
		return fmt.Errorf("script %q not found; available: %s", name, strings.Join(names, ", "))
	}
	if err := sc.validate(name); err != nil {
		return err
	}
	if sc.Kind == ScriptValues {
		return runConcurrent(opt.Root, name, sc.Values)
	}
	return runSequential(opt.Root, name, scriptCommands(sc))
}

// runSequential 按顺序执行命令行，出错时保留终端输出并停止。
// runSequential runs commands in order and stops at the first failure.
func runSequential(root, key string, commands []string) error {
	start := time.Now()
	for i, raw := range commands {
		line, missing := expandEnv(raw)
		for _, m := range missing {
			fmt.Fprintf(os.Stderr, "[%s] warn: variable %s is not set\n", key, m)
		}
		fmt.Printf("[%s] (%d/%d) %s\n", key, i+1, len(commands), line)
		fmt.Printf("[%s][%s]\n", key, line)

		cmd := shellCommand(line)
		cmd.Dir = root
		// 将当前进程环境变量传递给子进程
		cmd.Env = os.Environ()
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			elapsed := formatElapsed(time.Since(start))
			fmt.Fprintf(os.Stderr, "[%s] command %d/%d failed after %s: %v\n", key, i+1, len(commands), elapsed, err)
			return fmt.Errorf("[%s] command %d/%d failed after %s: %w", key, i+1, len(commands), elapsed, err)
		}
	}
	fmt.Printf("[%s] completed %d command(s) in %s\n", key, len(commands), formatElapsed(time.Since(start)))
	return nil
}

// runConcurrent 并发执行命名子命令，全部结束后统一输出结果。
// runConcurrent runs named commands concurrently and prints results after all
// of them finish.
func runConcurrent(root, key string, values map[string]string) error {
	start := time.Now()
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	type result struct {
		name   string
		line   string
		output []byte
		err    error
	}
	results := make([]result, len(keys))
	var wg sync.WaitGroup
	for i, name := range keys {
		line, missing := expandEnv(values[name])
		for _, m := range missing {
			fmt.Fprintf(os.Stderr, "[%s][%s] warn: variable %s is not set\n", key, name, m)
		}
		fmt.Printf("[%s][%s] (concurrent) %s\n", key, name, line)
		results[i] = result{name: name, line: line}

		wg.Add(1)
		go func(i int, line string) {
			defer wg.Done()
			cmd := shellCommand(line)
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			results[i].output = out
			results[i].err = err
		}(i, line)
	}
	wg.Wait()

	var failures []string
	for _, r := range results {
		fmt.Printf("[%s][%s][%s]\n", key, r.name, r.line)
		if len(r.output) > 0 {
			_, _ = os.Stdout.Write(r.output)
			if r.output[len(r.output)-1] != '\n' {
				fmt.Println()
			}
		}
		if r.err != nil {
			fmt.Fprintf(os.Stderr, "[%s][%s] command failed: %v\n", key, r.name, r.err)
			failures = append(failures, r.name)
		}
	}
	if len(failures) > 0 {
		elapsed := formatElapsed(time.Since(start))
		fmt.Fprintf(os.Stderr, "[%s] concurrent commands failed after %s: %s\n", key, elapsed, strings.Join(failures, ", "))
		return fmt.Errorf("[%s] concurrent commands failed after %s: %s", key, elapsed, strings.Join(failures, ", "))
	}
	fmt.Printf("[%s] completed %d concurrent command(s) in %s\n", key, len(keys), formatElapsed(time.Since(start)))
	return nil
}

// formatElapsed 把耗时格式化为毫秒精度的简短字符串。
// formatElapsed renders a duration with millisecond precision.
func formatElapsed(d time.Duration) string {
	if rounded := d.Round(time.Millisecond); rounded > 0 {
		return rounded.String()
	}
	return "0s"
}

// selfVar 是命令行中的自身可执行文件占位符。
// selfVar is the placeholder for the running zigdeps executable.
const selfVar = "$zigdeps$"

var (
	selfOnce sync.Once
	selfPath string
	selfErr  error
)

// selfExecutable 返回当前 zigdeps 可执行文件的绝对路径。
// selfExecutable returns the absolute path of the running zigdeps binary.
func selfExecutable() (string, error) {
	selfOnce.Do(func() {
		selfPath, selfErr = os.Executable()
		if selfErr != nil {
			return
		}
		if abs, err := filepath.Abs(selfPath); err == nil {
			selfPath = abs
		}
	})
	return selfPath, selfErr
}

// quotePath 在路径包含空白时为 shell 加双引号。
// quotePath wraps a path in double quotes when it contains whitespace.
func quotePath(p string) string {
	if strings.ContainsAny(p, " \t") {
		return `"` + p + `"`
	}
	return p
}

// expandEnv 替换 $zigdeps$、$env:NAME 与 ${NAME}。
// expandEnv replaces $zigdeps$, $env:NAME and ${NAME}.
func expandEnv(s string) (string, []string) {
	var missing []string
	if strings.Contains(s, selfVar) {
		if exe, err := selfExecutable(); err == nil {
			s = strings.ReplaceAll(s, selfVar, quotePath(exe))
		} else {
			missing = append(missing, selfVar)
		}
	}
	out := envPattern.ReplaceAllStringFunc(s, func(m string) string {
		sub := envPattern.FindStringSubmatch(m)
		name := sub[1]
		if name == "" {
			name = sub[2]
		}
		if v, ok := lookupEnv(name); ok {
			return v
		}
		missing = append(missing, name)
		return ""
	})
	return out, missing
}

var envPattern = regexp.MustCompile(`\$env:([A-Za-z_][A-Za-z0-9_]*)|\$\{([^}]+)\}`)

// lookupEnv 读取环境变量；Windows 上回退到大小写不敏感匹配。
// lookupEnv reads an environment variable, falling back to a case-insensitive
// match on Windows.
func lookupEnv(name string) (string, bool) {
	if v, ok := os.LookupEnv(name); ok {
		return v, true
	}
	if runtime.GOOS == "windows" {
		for _, entry := range os.Environ() {
			k, v, ok := strings.Cut(entry, "=")
			if ok && strings.EqualFold(k, name) {
				return v, true
			}
		}
	}
	return "", false
}

// AddScript 向 build.zig.zon.json 的 scripts 追加一条命令。
//
// AddScript appends a command to a scripts entry. An existing string becomes a
// command list; an existing list is extended.
func AddScript(opt Options, name, command string) error {
	if err := opt.Normalize(); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	command = strings.TrimSpace(command)
	if name == "" {
		return fmt.Errorf("script name must not be empty")
	}
	if command == "" {
		return fmt.Errorf("command must not be empty")
	}

	st, err := LoadState(opt.StatePath())
	if err != nil {
		return err
	}
	if st.Scripts == nil {
		st.Scripts = map[string]Script{}
	}
	sc, ok := st.Scripts[name]
	if !ok {
		sc = Script{Kind: ScriptCommand, Command: command}
	} else {
		switch sc.Kind {
		case ScriptCommand:
			sc = Script{Kind: ScriptList, Commands: []string{sc.Command, command}}
		case ScriptList:
			sc.Commands = append(append([]string(nil), sc.Commands...), command)
		case ScriptValues:
			return fmt.Errorf("script %q is a concurrent command object; edit %s manually", name, opt.StateName)
		}
	}
	st.Scripts[name] = sc
	if err := SaveState(opt.StatePath(), st); err != nil {
		return err
	}
	opt.Logger.Printf("script %q now has %d command(s)", name, len(scriptCommands(sc)))
	return nil
}

// InitScripts 写入默认的跨平台构建命令。
//
// InitScripts writes the default cross-platform build commands.
func InitScripts(opt Options) error {
	if err := opt.Normalize(); err != nil {
		return err
	}
	st, err := LoadState(opt.StatePath())
	if err != nil {
		return err
	}
	if st.Scripts == nil {
		st.Scripts = map[string]Script{}
	}
	st.Scripts["default"] = Script{
		Kind:     ScriptList,
		Commands: append([]string(nil), defaultBuildCommands...),
	}
	if err := SaveState(opt.StatePath(), st); err != nil {
		return err
	}
	opt.Logger.Printf("script \"default\" initialized with %d commands", len(defaultBuildCommands))
	return nil
}

// defaultBuildCommands 是 init-script 写入的默认构建命令。
// defaultBuildCommands are written by init-script.
var defaultBuildCommands = []string{
	"zig build -Dtarget=x86_64-windows-gnu -Doptimize=ReleaseFast --prefix zig-out/windows-x86_64-gnu",
	"zig build -Dtarget=x86_64-linux-gnu -Doptimize=ReleaseFast --prefix zig-out/linux-x86_64",
	"zig build -Dtarget=x86_64-macos -Doptimize=ReleaseFast --prefix zig-out/macos-x86_64",
	"zig build -Dtarget=aarch64-macos -Doptimize=ReleaseFast --prefix zig-out/macos-aarch64",
}

// scriptCommands 返回脚本包含的命令条数。
// scriptCommands returns the number of command lines in a script.
func scriptCommands(s Script) []string {
	switch s.Kind {
	case ScriptCommand:
		return []string{s.Command}
	case ScriptList:
		return s.Commands
	case ScriptValues:
		out := make([]string, 0, len(s.Values))
		for _, v := range s.Values {
			out = append(out, v)
		}
		return out
	}
	return nil
}
