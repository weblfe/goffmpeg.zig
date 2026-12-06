package deps

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func discardLogger() *log.Logger { return log.New(io.Discard, "", 0) }

func TestCleanBuildRemovesTargets(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "zig-global")
	targets := []string{
		filepath.Join(root, ".zig-cache"),
		filepath.Join(root, "zig-out"),
		cache,
	}
	for _, dir := range targets {
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sub", "x"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	err := CleanBuild(CleanBuildOptions{Root: root, GlobalCache: cache, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("CleanBuild: %v", err)
	}
	for _, dir := range targets {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err = %v", dir, err)
		}
	}
	if _, err := os.Stat(root); err != nil {
		t.Errorf("project root should stay: %v", err)
	}
}

func TestCleanBuildDryRun(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "zig-global")
	for _, dir := range []string{filepath.Join(root, ".zig-cache"), filepath.Join(root, "zig-out"), cache} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	err := CleanBuild(CleanBuildOptions{Root: root, GlobalCache: cache, DryRun: true, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("CleanBuild: %v", err)
	}
	for _, dir := range []string{filepath.Join(root, ".zig-cache"), filepath.Join(root, "zig-out"), cache} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s should stay in dry-run: %v", dir, err)
		}
	}
}

func TestCleanBuildRefusesProjectRootAndAncestors(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "project")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(parent, "zig-global"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, cache := range []string{root, parent} {
		err := CleanBuild(CleanBuildOptions{Root: root, GlobalCache: cache, Logger: discardLogger()})
		if err == nil {
			t.Fatalf("expected refusal for %s", cache)
		}
		if _, statErr := os.Stat(root); statErr != nil {
			t.Fatalf("project root was removed: %v", statErr)
		}
	}
}
