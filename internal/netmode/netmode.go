// Package netmode 封装树莓派上的 netmode 网络模式切换脚本。
package netmode

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Status 是 netmode 的当前状态。
type Status struct {
	Available bool   `json:"available"`
	Mode      string `json:"mode"` // static / dhcp / unknown
	Path      string `json:"path"`
	Address   string `json:"address"`
	Route     string `json:"route"`
	DNS       string `json:"dns"`
	Raw       string `json:"raw"`
	Error     string `json:"error,omitempty"`
	Command   string `json:"command"`
	CheckedAt string `json:"checked_at"`
}

// Available 判断命令是否存在。
func Available(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return false
	}
	if strings.ContainsAny(cmd, `/\`) {
		st, err := os.Stat(cmd)
		return err == nil && !st.IsDir()
	}
	_, err := exec.LookPath(cmd)
	return err == nil
}

// Get 执行 `netmode status` 并解析。
func Get(ctx context.Context, cmd string, timeout time.Duration) Status {
	st := Status{Command: cmd, Mode: "unknown", CheckedAt: time.Now().Format("2006-01-02 15:04:05")}
	if !Available(cmd) {
		st.Error = "未找到 netmode 命令"
		return st
	}
	st.Available = true
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, cmd, "status").CombinedOutput()
	st.Raw = truncate(strings.TrimSpace(string(out)), 2000)
	parseInto(&st, string(out))
	if err != nil {
		st.Error = fmt.Sprintf("执行 status 失败: %v", err)
		return st
	}
	if st.Mode == "" {
		st.Mode = "unknown"
	}
	return st
}

// Set 切换模式：static / dhcp / toggle。
func Set(ctx context.Context, cmd, mode string, timeout time.Duration) (Status, error) {
	switch mode {
	case "static", "dhcp", "toggle":
	default:
		return Status{Command: cmd, Mode: "unknown"}, fmt.Errorf("不支持的模式: %s", mode)
	}
	if !Available(cmd) {
		return Status{Command: cmd, Mode: "unknown", Error: "未找到 netmode 命令"}, fmt.Errorf("未找到 netmode 命令: %s", cmd)
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, cmd, mode).CombinedOutput()
	raw := truncate(strings.TrimSpace(string(out)), 2000)
	if err != nil {
		return Status{Command: cmd, Available: true, Mode: "unknown", Raw: raw, Error: fmt.Sprintf("切换失败: %v", err)}, fmt.Errorf("切换失败: %v\n%s", err, raw)
	}
	// 脚本内部已经等待应用完成并打印了状态，这里再查一次以拿到结构化结果。
	st := Get(ctx, cmd, 6*time.Second)
	if st.Raw == "" {
		st.Raw = raw
	}
	return st, nil
}

func parseInto(st *Status, out string) {
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		key := strings.ToLower(strings.TrimSpace(parts[0]))
		val := strings.TrimSpace(parts[1])
		switch key {
		case "mode":
			st.Mode = strings.ToLower(val)
		case "path":
			st.Path = val
		case "address":
			st.Address = val
		case "route":
			st.Route = val
		case "dns":
			st.DNS = val
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
