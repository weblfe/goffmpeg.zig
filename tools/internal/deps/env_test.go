package deps

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	data := []byte("# comment\n" +
		"\n" +
		"A=1\n" +
		"export B=two words\n" +
		"C=\"quoted value\"\n" +
		"D='single'\n" +
		"EMPTY=\n" +
		"NOEQUALS\n")
	vars := ParseDotEnv(data)

	want := map[string]string{
		"A":     "1",
		"B":     "two words",
		"C":     "quoted value",
		"D":     "single",
		"EMPTY": "",
	}
	if len(vars) != len(want) {
		t.Fatalf("vars = %#v", vars)
	}
	for k, v := range want {
		if vars[k] != v {
			t.Errorf("%s = %q, want %q", k, vars[k], v)
		}
	}
}

func TestUpsertDotEnv(t *testing.T) {
	root := t.TempDir()

	path, err := UpsertDotEnv(root, []EnvKV{{Key: "A", Value: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, path); got != "A=1" {
		t.Errorf("created .env = %q", got)
	}

	// 手工写入注释和已有键，确保更新时保留其他行。
	if err := os.WriteFile(path, []byte("# keep me\nA=1\nC=3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := UpsertDotEnv(root, []EnvKV{{Key: "A", Value: "9"}, {Key: "B", Value: "2"}}); err != nil {
		t.Fatal(err)
	}
	want := "# keep me\nA=9\nC=3\nB=2"
	if got := readTrim(t, path); got != want {
		t.Errorf(".env = %q, want %q", got, want)
	}
}

func TestFormatEnv(t *testing.T) {
	vars := map[string]string{"B": "2", "A": "1"}

	cases := []struct {
		format string
		want   string
	}{
		{"txt", "A=1\nB=2\n"},
		{"yaml", "\"A\": \"1\"\n\"B\": \"2\"\n"},
		{"toml", "\"A\" = \"1\"\n\"B\" = \"2\"\n"},
	}
	for _, tc := range cases {
		got, err := FormatEnv(vars, tc.format)
		if err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}
		if got != tc.want {
			t.Errorf("%s = %q, want %q", tc.format, got, tc.want)
		}
	}

	got, err := FormatEnv(vars, "json")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"A": "1"`, `"B": "2"`} {
		if !strings.Contains(got, want) {
			t.Errorf("json = %q, missing %q", got, want)
		}
	}
	if _, err := FormatEnv(vars, "xml"); err == nil {
		t.Error("expected unsupported-format error")
	}
}

func TestFlattenZigEnv(t *testing.T) {
	zon := []byte(`.{
    .zig_exe = "D:\\softwares\\zig.exe",
    .global_cache_dir = "C:\\Users\\wei\\AppData\\Local\\zig",
    .env = .{
        .ZIG_GLOBAL_CACHE_DIR = null,
        .NIX_LDFLAGS = "-L/x",
    },
}`)
	vars := flattenZigEnv(zon)
	if vars["zig_exe"] != `D:\softwares\zig.exe` {
		t.Errorf("zig_exe = %q", vars["zig_exe"])
	}
	if vars["global_cache_dir"] != `C:\Users\wei\AppData\Local\zig` {
		t.Errorf("global_cache_dir = %q", vars["global_cache_dir"])
	}
	if _, ok := vars["ZIG_GLOBAL_CACHE_DIR"]; ok {
		t.Error("null env entries should be skipped")
	}
	if vars["NIX_LDFLAGS"] != "-L/x" {
		t.Errorf("NIX_LDFLAGS = %q", vars["NIX_LDFLAGS"])
	}

	js := []byte(`{"zig_exe":"/usr/bin/zig","env":{"ZIG_LIB_DIR":null,"EXTRA":"y"}}`)
	vars = flattenZigEnv(js)
	if vars["zig_exe"] != "/usr/bin/zig" || vars["EXTRA"] != "y" {
		t.Errorf("json vars = %#v", vars)
	}
	if _, ok := vars["ZIG_LIB_DIR"]; ok {
		t.Error("null json entries should be skipped")
	}
}

func TestRunScriptInjectsDotEnv(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { _ = os.Unsetenv("ZIGDEPS_DOTENV_TEST") })
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("ZIGDEPS_DOTENV_TEST=hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &State{
		Version:   1,
		Manifests: map[string]*ManifestState{},
		Scripts: map[string]Script{
			"dotenv": {Kind: ScriptCommand, Command: writeCmd("dotenv.txt", "${ZIGDEPS_DOTENV_TEST}")},
		},
	}
	if err := SaveState(filepath.Join(root, "build.zig.zon.json"), st); err != nil {
		t.Fatal(err)
	}

	if err := RunScript(Options{Root: root, Logger: testLogger()}, "dotenv"); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(root, "dotenv.txt")); got != "hello" {
		t.Errorf("dotenv.txt = %q, want %q (shell: %s)", got, "hello", runtime.GOOS)
	}
}
