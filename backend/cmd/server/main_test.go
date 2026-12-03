package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"hstore/backend/internal/db"
	"hstore/backend/internal/httpapi"
)

func TestWithStaticHeadersAndInlineInit(t *testing.T) {
	t.Setenv("FAKA_DB_PATH", filepath.Join(t.TempDir(), "test.db"))
	if _, err := db.Open(); err != nil {
		t.Fatalf("open db: %v", err)
	}
	dist := fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><html><head><title>HShop</title></head><body><div id=\"root\"></div></body></html>")},
		"favicon.svg":      {Data: []byte("<svg></svg>")},
		"assets/app-1.js":  {Data: []byte("console.log(1)")},
	}
	h := withStaticFS(httpapi.New().Handler(), dist)

	// 1. 首页 GET / 应内联 window.__HSTORE_INIT__ 且禁止公共缓存
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Errorf("GET / Cache-Control should contain no-store, got %q", w.Header().Get("Cache-Control"))
	}
	if !strings.Contains(w.Body.String(), "window.__HSTORE_INIT__=") {
		t.Errorf("GET / should inline window.__HSTORE_INIT__")
	}

	// 2. SPA 子路由回退 index.html（不内联首页商品数据）
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/orders", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("GET /orders status=%d", w2.Code)
	}
	if w2.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("GET /orders Cache-Control=%q, want no-cache", w2.Header().Get("Cache-Control"))
	}
	if strings.Contains(w2.Body.String(), "window.__HSTORE_INIT__=") {
		t.Errorf("GET /orders should not inline homepage bootstrap data")
	}

	// 3. /assets/* 带 immutable 长效缓存，/favicon.svg 带 public 缓存
	w3 := httptest.NewRecorder()
	h.ServeHTTP(w3, httptest.NewRequest(http.MethodGet, "/favicon.svg", nil))
	if w3.Code != http.StatusOK || !strings.Contains(w3.Header().Get("Cache-Control"), "public") {
		t.Errorf("GET /favicon.svg status=%d cc=%q", w3.Code, w3.Header().Get("Cache-Control"))
	}
	w4 := httptest.NewRecorder()
	h.ServeHTTP(w4, httptest.NewRequest(http.MethodGet, "/assets/app-1.js", nil))
	if w4.Code != http.StatusOK || !strings.Contains(w4.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("GET /assets/app-1.js status=%d cc=%q", w4.Code, w4.Header().Get("Cache-Control"))
	}
}
