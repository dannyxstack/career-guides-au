package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFallbackDirServesFromFallbackWhenPrimaryMissing(t *testing.T) {
	fb := t.TempDir()
	if err := os.WriteFile(filepath.Join(fb, "post.svg"), []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	pri := t.TempDir()
	if err := os.WriteFile(filepath.Join(pri, "new.svg"), []byte("<svg>new</svg>"), 0o644); err != nil {
		t.Fatal(err)
	}
	get := func(primary, path string) (int, string) {
		h := http.StripPrefix("/static/blog/", NoListing(http.FileServer(FallbackDir{Primary: http.Dir(primary), Fallback: http.Dir(fb)})))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Body.String()
	}
	if c, b := get(pri, "/static/blog/new.svg"); c != 200 || b != "<svg>new</svg>" {
		t.Fatalf("primary file: %d %q", c, b)
	}
	if c, _ := get(pri, "/static/blog/post.svg"); c != 200 {
		t.Fatalf("file only in fallback: %d", c)
	}
	if c, _ := get(filepath.Join(pri, "gone"), "/static/blog/post.svg"); c != 200 {
		t.Fatalf("whole primary dir missing: %d", c)
	}
	if c, _ := get(pri, "/static/blog/nope.svg"); c != 404 {
		t.Fatalf("missing everywhere: %d", c)
	}
	if c, _ := get(pri, "/static/blog/"); c != 404 {
		t.Fatalf("listing must stay hidden: %d", c)
	}
}
