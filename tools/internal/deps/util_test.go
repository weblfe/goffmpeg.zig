package deps

import "testing"

func TestParseGitURL(t *testing.T) {
	cases := []struct {
		raw  string
		repo string
		ref  string
	}{
		{
			raw:  "git+https://github.com/allyourcodebase/mbedtls#3aa71a19acc173ae57b6a1114d62f2fdfd22960c",
			repo: "https://github.com/allyourcodebase/mbedtls",
			ref:  "3aa71a19acc173ae57b6a1114d62f2fdfd22960c",
		},
		{
			raw:  "git+https://github.com/Mbed-TLS/mbedtls.git?ref=v3.6.4#c765c831e5c2a0971410692f92f7a81d6ec65ec2",
			repo: "https://github.com/Mbed-TLS/mbedtls.git",
			ref:  "c765c831e5c2a0971410692f92f7a81d6ec65ec2",
		},
		{
			raw:  "git+https://github.com/allyourcodebase/zlib.git?ref=v1.3.2",
			repo: "https://github.com/allyourcodebase/zlib.git",
			ref:  "v1.3.2",
		},
		{
			raw:  "git+file:///E:/agent_projects/repo#abc123",
			repo: "file:///E:/agent_projects/repo",
			ref:  "abc123",
		},
	}
	for _, c := range cases {
		repo, ref, err := parseGitURL(c.raw)
		if err != nil {
			t.Fatalf("parseGitURL(%q): %v", c.raw, err)
		}
		if repo != c.repo || ref != c.ref {
			t.Fatalf("parseGitURL(%q) = (%q, %q), want (%q, %q)", c.raw, repo, ref, c.repo, c.ref)
		}
	}
}

func TestArchiveExt(t *testing.T) {
	cases := map[string]string{
		"https://example.com/a.tar.gz":            ".tar.gz",
		"https://example.com/a.tar.gz?download=1": ".tar.gz",
		"https://example.com/a.zip#fragment":      ".zip",
		"https://example.com/a.tar.xz":            ".tar.xz",
		"https://example.com/a":                   ".tar.gz",
	}
	for in, want := range cases {
		if got := archiveExt(in); got != want {
			t.Fatalf("archiveExt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestURLClassification(t *testing.T) {
	if !isGitURL("git+https://example.com/repo") {
		t.Fatal("git+https should be a git URL")
	}
	if isGitURL("https://example.com/a.tar.gz") {
		t.Fatal("plain https is not a git URL")
	}
	if !isHTTPURL("https://example.com/a.tar.gz") || !isHTTPURL("http://example.com/a") {
		t.Fatal("http(s) should be remote archive URLs")
	}
	if isHTTPURL("deps/a.tar.gz") {
		t.Fatal("local path must not be treated as remote")
	}
}
