package zon

import (
	"strings"
	"testing"
)

const sample = `// top comment must survive
.{
    .name = .proj,
    .version = "0.0.0",
    .fingerprint = 0x1234,
    .dependencies = .{
        .alpha = .{
            .url = "git+https://github.com/acme/alpha#deadbeef",
            .hash = "alpha-1.0.0-AAAA",
            .lazy = true,
            .instances = .{ "zlib" },
        },
        .beta = .{
            .url = "https://example.com/beta-1.0.tar.gz",
            .hash = "beta-1.0.0-BBBB",
        },
        .local = .{
            .url = "deps/local.tar.gz",
            .hash = "local-CCCC",
        },
    },
    .paths = .{""},
}
`

func TestParseAndRewriteGitDependency(t *testing.T) {
	doc, err := Parse(sample)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	depsField := doc.Field("dependencies")
	if depsField == nil {
		t.Fatal("missing dependencies field")
	}
	depsStruct, err := doc.StructAt(depsField.ValueStart)
	if err != nil {
		t.Fatalf("struct at dependencies: %v", err)
	}
	alpha := findField(t, depsStruct, "alpha")
	alphaStruct, err := doc.StructAt(alpha.ValueStart)
	if err != nil {
		t.Fatalf("alpha struct: %v", err)
	}
	urlField := alphaStruct.Field("url")
	hashField := alphaStruct.Field("hash")
	if urlField == nil || hashField == nil {
		t.Fatal("alpha should have url and hash")
	}

	edits := []Edit{doc.EditReplaceName(*urlField, "path")}
	valueEdit, err := doc.EditReplaceString(*urlField, "deps/alpha")
	if err != nil {
		t.Fatalf("replace string: %v", err)
	}
	edits = append(edits, valueEdit)
	edits = append(edits, doc.EditRemoveField(sample, *hashField))

	out, err := ApplyEdits(sample, edits)
	if err != nil {
		t.Fatalf("apply edits: %v", err)
	}

	if !strings.Contains(out, `.path = "deps/alpha"`) {
		t.Fatalf("expected path rewrite, got:\n%s", out)
	}
	if strings.Contains(out, "git+https://github.com/acme/alpha") {
		t.Fatalf("original URL still present:\n%s", out)
	}
	if !strings.Contains(out, `.instances = .{ "zlib" }`) {
		t.Fatalf("unknown field .instances should be preserved:\n%s", out)
	}
	if !strings.Contains(out, "// top comment must survive") {
		t.Fatalf("comment should be preserved:\n%s", out)
	}
	// 其它依赖必须保持不变 / other dependencies must be untouched
	if !strings.Contains(out, "https://example.com/beta-1.0.tar.gz") {
		t.Fatalf("beta dependency changed unexpectedly")
	}

	// 恢复：用原始依赖结构体文本替换当前值，应逐字节还原。
	// Restore: replace the current value with the original entry text.
	doc2, err := Parse(out)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	depsStruct2, err := doc2.StructAt(doc2.Field("dependencies").ValueStart)
	if err != nil {
		t.Fatalf("reparse dependencies: %v", err)
	}
	alpha2 := findField(t, depsStruct2, "alpha")
	start, end := doc2.ValueSpan(*alpha2)
	restored, err := ApplyEdits(out, []Edit{{Start: start, End: end, Replacement: doc.RawValue(*alpha)}})
	if err != nil {
		t.Fatalf("restore edits: %v", err)
	}
	if restored != sample {
		t.Fatalf("restore is not byte-identical:\n--- want ---\n%s\n--- got ---\n%s", sample, restored)
	}
}

func findField(t *testing.T, s *Struct, name string) *Field {
	t.Helper()
	f := s.Field(name)
	if f == nil {
		t.Fatalf("field %q not found", name)
	}
	return f
}

func TestQuoteUnquoteRoundTrip(t *testing.T) {
	cases := []string{
		"plain",
		`with "quotes"`,
		`back\slash`,
		"line\nbreak",
		`deps/openh264`,
	}
	for _, in := range cases {
		got, err := Unquote(Quote(in))
		if err != nil {
			t.Fatalf("unquote(%q): %v", in, err)
		}
		if got != in {
			t.Fatalf("round trip mismatch: want %q got %q", in, got)
		}
	}
}
