package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectorDiscovery(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake")
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HZ_CODEX", bin+"missing")
	t.Setenv("HZ_OPENCODE", bin+"missing")
	t.Setenv("HZ_CLAUDE", bin)
	t.Setenv("MARKER", bin+".called")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
test "$1" = --version || exit 1
touch "$MARKER"
echo '2.1.152 (Claude Code) private-info'
`), 0700); err != nil {
		t.Fatal(err)
	}
	h := Handler(fixed(), host)
	get := func(path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "http://"+host+path, nil))
		if rec.Code != 200 {
			t.Fatal(rec.Code, path)
		}
		return rec.Body.String()
	}
	get("/connectors")
	if !strings.Contains(get("/registry.js"), "Claude Code") {
		t.Fatal("missing connector")
	}
	if _, err := os.Stat(bin + ".called"); !os.IsNotExist(err) {
		t.Fatal("version probe during page load")
	}
	data := get("/api/connectors")
	if !strings.Contains(data, `"version":"2.1.152"`) || strings.Contains(data, "private-info") || strings.Contains(data, dir) {
		t.Fatal(data)
	}
}
