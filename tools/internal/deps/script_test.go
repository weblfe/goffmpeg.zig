package deps

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testLogger() *log.Logger { return discardLogger() }

func writeCmd(file, value string) string {
	if runtime.GOOS == "windows" {
		return "echo " + value + ">" + file
	}
	return "printf '%s' '" + value + "'> " + file
}

func failCmd() string {
	if runtime.GOOS == "windows" {
		return "exit 3"
	}
	return "false"
}

func TestScriptJSONShapes(t *testing.T) {
	cases := []struct {
		in   string
		kind ScriptKind
		n    int
	}{
		{`"echo hi"`, ScriptCommand, 1},
		{`["a", "b"]`, ScriptList, 2},
		{`{"a": "x", "b": "y"}`, ScriptValues, 2},
	}
	for _, tc := range cases {
		var s Script
		if err := json.Unmarshal([]byte(tc.in), &s); err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		if s.Kind != tc.kind {
			t.Errorf("%s: kind = %d, want %d", tc.in, s.Kind, tc.kind)
		}
		if got := len(scriptCommands(s)); got != tc.n {
			t.Errorf("%s: %d commands, want %d", tc.in, got, tc.n)
		}
		out, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("%s: marshal: %v", tc.in, err)
		}
		var again Script
		if err := json.Unmarshal(out, &again); err != nil {
			t.Fatalf("%s: round-trip: %v", tc.in, err)
		}
		if again.Kind != s.Kind {
			t.Errorf("%s: round-trip kind = %d, want %d", tc.in, again.Kind, s.Kind)
		}
	}
}

func TestAddScriptAndInitScripts(t *testing.T) {
	root := t.TempDir()
	opt := Options{Root: root, Logger: testLogger()}

	if err := AddScript(opt, "test", "echo one"); err != nil {
		t.Fatal(err)
	}
	if err := AddScript(opt, "test", "echo two"); err != nil {
		t.Fatal(err)
	}
	if err := InitScripts(opt); err != nil {
		t.Fatal(err)
	}

	st, err := LoadState(filepath.Join(root, "build.zig.zon.json"))
	if err != nil {
		t.Fatal(err)
	}
	test, ok := st.Scripts["test"]
	if !ok || test.Kind != ScriptList || len(test.Commands) != 2 {
		t.Fatalf("test script = %+v", test)
	}
	def, ok := st.Scripts["default"]
	if !ok || def.Kind != ScriptList || len(def.Commands) != len(defaultBuildCommands) {
		t.Fatalf("default script = %+v", def)
	}
}

func TestRunScriptSequentialAndEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ZIGDEPS_TEST_VALUE", "hello")
	st := &State{
		Version:   1,
		Manifests: map[string]*ManifestState{},
		Scripts: map[string]Script{
			"seq": {Kind: ScriptList, Commands: []string{
				writeCmd("a.txt", "one"),
				writeCmd("b.txt", "two"),
			}},
			"env": {Kind: ScriptCommand, Command: writeCmd("env.txt", "${ZIGDEPS_TEST_VALUE}")},
		},
	}
	if err := SaveState(filepath.Join(root, "build.zig.zon.json"), st); err != nil {
		t.Fatal(err)
	}

	if err := RunScript(Options{Root: root, Logger: testLogger()}, "seq"); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(root, "a.txt")); got != "one" {
		t.Errorf("a.txt = %q", got)
	}
	if got := readTrim(t, filepath.Join(root, "b.txt")); got != "two" {
		t.Errorf("b.txt = %q", got)
	}

	if err := RunScript(Options{Root: root, Logger: testLogger()}, "env"); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(root, "env.txt")); got != "hello" {
		t.Errorf("env.txt = %q", got)
	}
}

func TestRunScriptConcurrentAndFailure(t *testing.T) {
	root := t.TempDir()
	st := &State{
		Version:   1,
		Manifests: map[string]*ManifestState{},
		Scripts: map[string]Script{
			"par": {Kind: ScriptValues, Values: map[string]string{
				"left":  writeCmd("left.txt", "L"),
				"right": writeCmd("right.txt", "R"),
			}},
			"fail": {Kind: ScriptCommand, Command: failCmd()},
		},
	}
	if err := SaveState(filepath.Join(root, "build.zig.zon.json"), st); err != nil {
		t.Fatal(err)
	}

	if err := RunScript(Options{Root: root, Logger: testLogger()}, "par"); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(root, "left.txt")); got != "L" {
		t.Errorf("left.txt = %q", got)
	}
	if got := readTrim(t, filepath.Join(root, "right.txt")); got != "R" {
		t.Errorf("right.txt = %q", got)
	}

	if err := RunScript(Options{Root: root, Logger: testLogger()}, "fail"); err == nil {
		t.Fatal("expected failure")
	}
}

func TestRunScriptMissing(t *testing.T) {
	root := t.TempDir()
	st := &State{Version: 1, Manifests: map[string]*ManifestState{}}
	if err := SaveState(filepath.Join(root, "build.zig.zon.json"), st); err != nil {
		t.Fatal(err)
	}
	if err := RunScript(Options{Root: root, Logger: testLogger()}, "nope"); err == nil {
		t.Fatal("expected missing-script error")
	}
}

func TestExpandSelfExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}

	got, missing := expandEnv("run " + selfVar + " fetch")
	if len(missing) != 0 {
		t.Fatalf("missing = %v", missing)
	}
	want := "run " + quotePath(abs) + " fetch"
	if got != want {
		t.Errorf("expandEnv = %q, want %q", got, want)
	}
}

func TestShellCommandPreservesQuotes(t *testing.T) {
	root := t.TempDir()
	st := &State{
		Version:   1,
		Manifests: map[string]*ManifestState{},
		Scripts: map[string]Script{
			"quoted": {Kind: ScriptCommand, Command: `echo "a b">quoted.txt`},
		},
	}
	if err := SaveState(filepath.Join(root, "build.zig.zon.json"), st); err != nil {
		t.Fatal(err)
	}
	if err := RunScript(Options{Root: root, Logger: testLogger()}, "quoted"); err != nil {
		t.Fatal(err)
	}

	want := "a b"
	if runtime.GOOS == "windows" {
		want = `"a b"`
	}
	if got := readTrim(t, filepath.Join(root, "quoted.txt")); got != want {
		t.Errorf("quoted.txt = %q, want %q", got, want)
	}
}

func readTrim(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}
