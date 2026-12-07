package deps

import (
	"strings"
	"testing"
)

// TestRenderBuildZigMixedCAndCpp 验证混合 C/C++ 项目的生成规则。
func TestRenderBuildZigMixedCAndCpp(t *testing.T) {
	groups := []sourceGroup{{
		name:         "root",
		includePaths: []string{"include"},
		files:        []string{"foo.c", "bar.cpp"},
	}}
	out := renderBuildZig(GenSpec{Name: "mytest"}, groups, []string{"include"}, true, true)

	wants := []string{
		"-std=gnu11",
		"-std=gnu++17",
		"fn isCppSource(file: []const u8) bool",
		".c++",
		"const flags = if (isCppSource(file)) cppflags else cflags;",
		"link_libc = !is_freestanding",
		"link_libcpp = !is_freestanding",
		`lib.installHeadersDirectory(b.path("include")`,
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("generated build.zig missing %q\n%s", want, out)
		}
	}
}

// TestRenderBuildZigCOnly 验证纯 C 项目不引入 C++ 参数。
func TestRenderBuildZigCOnly(t *testing.T) {
	groups := []sourceGroup{{
		name:  "root",
		files: []string{"foo.c"},
	}}
	out := renderBuildZig(GenSpec{Name: "myclib"}, groups, nil, true, false)

	if !strings.Contains(out, "-std=gnu11") {
		t.Errorf("pure C build should use gnu11\n%s", out)
	}
	for _, unwanted := range []string{"cppflags", "-std=gnu++17", "link_libcpp"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("pure C build should not contain %q\n%s", unwanted, out)
		}
	}
}
