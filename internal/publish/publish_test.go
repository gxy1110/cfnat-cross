package publish

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cfnat-cross/internal/config"
	"cfnat-cross/internal/logx"
	"cfnat-cross/internal/model"
)

func sampleResults() []model.Result {
	return []model.Result{
		{IP: "104.16.0.1", Port: 443, Colo: "HKG", DelayMs: 33, SpeedMBps: 12.5, Code: 200},
		{IP: "172.64.0.2", Port: 443, Colo: "SJC", DelayMs: 88, Code: 200},
	}
}

func TestWriteFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	p := New(cfg, dir, logx.New(10, "", false))
	if err := p.WriteFiles(sampleResults()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "best.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "104.16.0.1:443\n172.64.0.2:443\n" {
		t.Fatalf("best.txt = %q", data)
	}
	csv, err := os.ReadFile(filepath.Join(dir, "best.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(csv), "HKG") || !strings.Contains(string(csv), "12.50") {
		t.Fatalf("best.csv = %s", csv)
	}
}

func TestRenderSubscriptionTemplate(t *testing.T) {
	dir := t.TempDir()
	tpl := filepath.Join(dir, "tpl.txt")
	if err := os.WriteFile(tpl, []byte("ip={{ip}}\nport={{port}}\nall:\n{{ips}}\ncount={{count}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Publish.Sub.Enabled = true
	cfg.Publish.Sub.Template = tpl
	p := New(cfg, dir, logx.New(10, "", false))
	out, err := p.RenderSubscription(sampleResults())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ip=104.16.0.1", "port=443", "count=2", "172.64.0.2:443"} {
		if !strings.Contains(out, want) {
			t.Fatalf("subscription missing %q:\n%s", want, out)
		}
	}
}

func TestRenderText(t *testing.T) {
	got := RenderText(sampleResults())
	if !strings.Contains(got, "104.16.0.1:443") || !strings.Contains(got, "HKG") {
		t.Fatalf("RenderText = %q", got)
	}
}

func TestCFNewURL(t *testing.T) {
	cases := []struct{ domain, uuid, want string }{
		{"example.workers.dev", "abc", "https://example.workers.dev/abc/api/preferred-ips"},
		{"https://example.com/", "/abc/", "https://example.com/abc/api/preferred-ips"},
		{"http://127.0.0.1:8787", "u", "http://127.0.0.1:8787/u/api/preferred-ips"},
	}
	for _, c := range cases {
		if got := cfnewURL(c.domain, c.uuid); got != c.want {
			t.Fatalf("cfnewURL(%q,%q) = %q, want %q", c.domain, c.uuid, got, c.want)
		}
	}
}
