package deps

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePathManifest(t *testing.T, root string) {
	t.Helper()
	manifest := `.{ 
    .name = .test,
    .version = "0.0.0",
    .fingerprint = 0x1234,
    .dependencies = .{
        .dep = .{ .path = "deps/dep" },
    },
}
`
	if err := os.WriteFile(filepath.Join(root, "build.zig.zon"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRestoresMissingPathForGen(t *testing.T) {
	root := t.TempDir()
	writePathManifest(t, root)

	st := &State{
		Version: 1,
		Manifests: map[string]*ManifestState{
			"build.zig.zon": {Dependencies: map[string]*StateDep{
				"dep": {
					Kind:          "archive",
					OriginalURL:   "https://example.com/dep.tar.gz",
					OriginalEntry: `.{ .url = "https://example.com/dep.tar.gz", .hash = "N-V-test" }`,
					LocalPath:     "deps/dep",
					PathFromRoot:  "deps/dep",
				},
			}},
		},
	}
	if err := SaveState(filepath.Join(root, "build.zig.zon.json"), st); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	opt := Options{
		Root:     root,
		DryRun:   true,
		Logger:   log.New(&buf, "", 0),
		Generate: []GenSpec{{Name: "dep", Version: "1.0.0"}},
	}
	if err := Fetch(context.Background(), opt); err != nil {
		t.Fatalf("Fetch: %v\nlog:\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "restore missing dependency dep") {
		t.Errorf("missing restore log:\n%s", buf.String())
	}
}

func TestFetchMissingPathWithoutStateIsActionable(t *testing.T) {
	root := t.TempDir()
	writePathManifest(t, root)

	var buf bytes.Buffer
	opt := Options{
		Root:     root,
		Logger:   log.New(&buf, "", 0),
		Generate: []GenSpec{{Name: "dep", Version: "1.0.0"}},
	}
	err := Fetch(context.Background(), opt)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "zigdeps reset") {
		t.Errorf("error should suggest reset: %v", err)
	}
}
