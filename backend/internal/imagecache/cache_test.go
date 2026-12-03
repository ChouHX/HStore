package imagecache

import (
	"strings"
	"testing"
)

func TestURLForAddsCacheableExt(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://cdn.example.com/a/b.png?x=1", ".png"},
		{"https://cdn.example.com/a/b.WEBP", ".webp"},
		{"https://cdn.example.com/a/noext", ".jpg"},
		{"https://cdn.example.com/a/b.php?id=1", ".jpg"},
	}
	for _, tc := range cases {
		got := URLFor(tc.in)
		if !strings.HasPrefix(got, "/api/img/") || !strings.HasSuffix(got, tc.want) {
			t.Errorf("URLFor(%q) = %q, want prefix /api/img/ and suffix %q", tc.in, got, tc.want)
		}
		keyWithExt := strings.TrimPrefix(got, "/api/img/")
		base, _, _ := strings.Cut(keyWithExt, ".")
		if !keyRe.MatchString(base) {
			t.Errorf("base key %q should match keyRe", base)
		}
	}
	if got := URLFor("/favicon.svg"); got != "/favicon.svg" {
		t.Errorf("local url should stay unchanged, got %q", got)
	}
}
