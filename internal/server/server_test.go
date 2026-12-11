package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"dockyboty/internal/auth"
)

func TestServer_HealthzAndStaticAndAuth(t *testing.T) {
	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<html>DockyBoty</html>")},
	}
	verifier := auth.NewVerifier("token", 123, time.Hour, false)
	srv := New(":0", verifier, nil, nil, nil, nil, staticFS, nil)

	// /healthz is public
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /healthz 200, got %d", rec.Code)
	}

	// /api/me requires auth
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected /api/me 401 without initData, got %d", rec.Code)
	}

	// / serves embedded index.html with no-cache + ETag
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected / 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "DockyBoty") {
		t.Fatalf("unexpected static body: %q", rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected Cache-Control: no-cache, got %q", rec.Header().Get("Cache-Control"))
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag")
	}

	// Conditional request with matching ETag -> 304
	req304 := httptest.NewRequest(http.MethodGet, "/", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}
}

func TestServer_GzipAndVersionedImmutableAssets(t *testing.T) {
	staticFS := fstest.MapFS{
		"index.html":  {Data: []byte(`<html><link rel="stylesheet" href="/css/app.css"><script type="module" src="/js/app.js"></script></html>`)},
		"css/app.css": {Data: []byte("body { background: #000; }\n" + strings.Repeat("/* pad */", 40))},
		"js/app.js":   {Data: []byte("export const ok = true;\n")},
	}
	verifier := auth.NewVerifier("token", 123, time.Hour, true)
	srv := New(":0", verifier, nil, nil, nil, nil, staticFS, nil)

	// 1) index.html rewrites /css/ and /js/ to /v/<assetVer>/... and compresses with gzip
	reqIdx := httptest.NewRequest(http.MethodGet, "/", nil)
	reqIdx.Header.Set("Accept-Encoding", "gzip")
	recIdx := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recIdx, reqIdx)
	if recIdx.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recIdx.Code)
	}
	if recIdx.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip, got %q", recIdx.Header().Get("Content-Encoding"))
	}
	gzr, err := gzip.NewReader(recIdx.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	bodyBytes, err := io.ReadAll(gzr)
	_ = gzr.Close()
	if err != nil {
		t.Fatalf("read gunzipped index: %v", err)
	}
	html := string(bodyBytes)
	wantPrefix := "/v/" + srv.assetVer + "/"
	if !strings.Contains(html, wantPrefix+"css/app.css") || !strings.Contains(html, wantPrefix+"js/app.js") {
		t.Fatalf("expected versioned asset URLs with %q, got %s", wantPrefix, html)
	}

	// 2) Versioned asset returns immutable Cache-Control + gzip
	reqAsset := httptest.NewRequest(http.MethodGet, wantPrefix+"css/app.css", nil)
	reqAsset.Header.Set("Accept-Encoding", "gzip")
	recAsset := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAsset, reqAsset)
	if recAsset.Code != http.StatusOK {
		t.Fatalf("expected 200 for versioned asset, got %d", recAsset.Code)
	}
	if !strings.Contains(recAsset.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control, got %q", recAsset.Header().Get("Cache-Control"))
	}
	if recAsset.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip on versioned CSS, got %q", recAsset.Header().Get("Content-Encoding"))
	}
}
