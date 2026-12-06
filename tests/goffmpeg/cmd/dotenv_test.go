package main

import (
	"os"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	vars := parseDotEnv([]byte("# comment\n" +
		"\n" +
		"A=1\n" +
		"export B=two words\n" +
		"C=\"quoted value\"\n" +
		"D='single'\n" +
		"EMPTY=\n" +
		"NOEQUALS\n"))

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
	for key, value := range want {
		if vars[key] != value {
			t.Errorf("%s = %q, want %q", key, vars[key], value)
		}
	}
}

func TestApplyDotEnv(t *testing.T) {
	t.Setenv("GOFFMPEG_DOTENV_TEST", "old")
	applyDotEnv(map[string]string{"GOFFMPEG_DOTENV_TEST": "new"})
	if got := os.Getenv("GOFFMPEG_DOTENV_TEST"); got != "new" {
		t.Errorf("GOFFMPEG_DOTENV_TEST = %q, want %q", got, "new")
	}
}
