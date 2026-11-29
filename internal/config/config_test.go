package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultNormalize(t *testing.T) {
	c := Default()
	c.Scan.Task = 0
	c.Scan.Delay = 0
	c.Scan.IPNum = 0
	c.Scan.Num = 999
	c.Serve.Strategy = "bad"
	c.Normalize()
	if c.Scan.Task != 200 || c.Scan.Delay != 600 || c.Scan.IPNum != 20 || c.Scan.Num != 20 {
		t.Fatalf("unexpected scan normalize: %+v", c.Scan)
	}
	if c.Serve.Strategy != "least-conn" {
		t.Fatalf("strategy = %q", c.Serve.Strategy)
	}
}

func TestMaskAndKeepSecrets(t *testing.T) {
	c := Default()
	c.Publish.GitHub.Token = "ghp_secret"
	c.Publish.Cloudflare.APIToken = "cf_secret"
	c.Web.Password = "pass"
	masked := c.MaskSecrets()
	if masked.Publish.GitHub.Token != "***" || masked.Web.Password != "***" {
		t.Fatalf("not masked: %+v", masked)
	}
	next := masked.Clone()
	next.KeepSecrets(c)
	if next.Publish.GitHub.Token != "ghp_secret" || next.Publish.Cloudflare.APIToken != "cf_secret" || next.Web.Password != "pass" {
		t.Fatalf("secrets not restored: %+v", next)
	}
	// 显式清空不应被恢复。
	next2 := Default()
	next2.KeepSecrets(c)
	if next2.Publish.GitHub.Token != "" {
		t.Fatalf("empty token should stay empty, got %q", next2.Publish.GitHub.Token)
	}
}

func TestLoadWithBOM(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	c := Default()
	c.SetPath(path)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte{0xEF, 0xBB, 0xBF}, data...), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load with BOM: %v", err)
	}
	if loaded.Scan.Task != c.Scan.Task {
		t.Fatalf("task = %d", loaded.Scan.Task)
	}
}

func TestColoList(t *testing.T) {
	c := Default()
	c.Scan.Colo = " hkg, SJC ,, lax "
	got := c.ColoList()
	if len(got) != 3 || got[0] != "HKG" || got[2] != "LAX" {
		t.Fatalf("colo list = %v", got)
	}
}
