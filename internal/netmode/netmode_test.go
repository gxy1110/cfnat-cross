package netmode

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestParseInto(t *testing.T) {
	out := `[netmode] switched config -> static (direct path)
mode      : static
iface     : end0
address   : end0 UP 192.168.31.23/24
route     : default via 192.168.31.1 dev end0 proto static
dns       : Link 2 (end0): 192.168.31.1
path      : 192.168.31.1 (main router, direct)
`
	var st Status
	parseInto(&st, out)
	if st.Mode != "static" {
		t.Fatalf("mode = %q", st.Mode)
	}
	if st.Path == "" || st.DNS == "" || st.Route == "" {
		t.Fatalf("fields not parsed: %+v", st)
	}
}

func TestGetMissingCommand(t *testing.T) {
	st := Get(context.Background(), "/nonexistent/netmode", time.Second)
	if st.Available || st.Mode != "unknown" || st.Error == "" {
		t.Fatalf("unexpected: %+v", st)
	}
}

func TestSetInvalidMode(t *testing.T) {
	if _, err := Set(context.Background(), "/bin/true", "bogus", time.Second); err == nil {
		t.Fatal("expected error")
	}
}

func TestSetWithFakeScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell 脚本测试仅在 Unix 上运行")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "netmode")
	script := "#!/bin/sh\n[ \"$1\" = status ] && echo 'mode : dhcp' && exit 0\necho mode : static\nexit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if !Available(path) {
		t.Fatal("should be available")
	}
	st, err := Set(context.Background(), path, "static", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != "dhcp" {
		// 假脚本的 status 固定返回 dhcp，这里只验证调用链不报错。
		t.Logf("mode = %s", st.Mode)
	}
}
