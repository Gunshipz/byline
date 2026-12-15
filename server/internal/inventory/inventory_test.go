package inventory

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollect_PluginCopiesAndVoiceFiles(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"1.1.0", "1.4.1"} {
		dir := filepath.Join(home, ".claude", "plugins", "cache", "byline", "byline", v, "skills", "byline")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "skill.json"), []byte(`{"version":"`+v+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	voice := filepath.Join(home, ".byline")
	if err := os.MkdirAll(voice, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(voice, "brief.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	e := Env{Getenv: func(string) string { return "" }, Home: home, Self: "/bin/byline-mcp", Version: "1.4.1"}
	if code := Run([]string{"--json"}, e, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var r struct{ Items []Item }
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	var versions []string
	found := map[string]bool{}
	for _, it := range r.Items {
		if it.Name == "Claude Code plugin" && it.Found {
			versions = append(versions, it.Version)
		}
		found[it.Name] = it.Found
	}
	if strings.Join(versions, ",") != "1.1.0,1.4.1" {
		t.Errorf("plugin copies: got %v", versions)
	}
	if !found["Voice folder"] || !found["Voice file brief.md"] || found["Voice file profile.md"] {
		t.Errorf("voice items wrong: %v", found)
	}
}

func TestCollect_ClaudeConfigDir(t *testing.T) {
	cfg := t.TempDir()
	dir := filepath.Join(cfg, "plugins", "cache", "byline", "byline", "1.4.1", "skills", "byline")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skill.json"), []byte(`{"version":"1.4.1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return cfg
		}
		return ""
	}
	for _, it := range Collect(Env{Getenv: env, Home: t.TempDir()}) {
		if it.Name == "Claude Code plugin" {
			if !it.Found || it.Version != "1.4.1" {
				t.Fatalf("want the copy under CLAUDE_CONFIG_DIR, got %+v", it)
			}
			return
		}
	}
	t.Fatal("no plugin item")
}

func TestCollect_NoPluginInstalled(t *testing.T) {
	items := Collect(Env{Getenv: func(string) string { return "" }, Home: t.TempDir()})
	for _, it := range items {
		if it.Name == "Claude Code plugin" && it.Found {
			t.Fatalf("found a plugin in an empty home: %+v", it)
		}
	}
}
