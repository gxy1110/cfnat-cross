// Package service 提供 Linux systemd 服务的安装、卸载与状态查询。
package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const unitPath = "/etc/systemd/system/cfnat-cross.service"

// Options 是安装参数。
type Options struct {
	DataDir string
	Binary  string
	User    string
}

// Install 写入 unit 文件并启动服务。
func Install(opts Options) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("当前系统 %s 不支持 systemd，请手动设置开机自启", runtime.GOOS)
	}
	if os.Geteuid() != 0 {
		return errors.New("安装 systemd 服务需要 root 权限，请使用 sudo")
	}
	bin := opts.Binary
	if strings.TrimSpace(bin) == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		bin, _ = filepath.EvalSymlinks(exe)
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = "/var/lib/cfnat"
	}
	user := opts.User
	if user == "" {
		user = "root"
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	unit := fmt.Sprintf(`[Unit]
Description=CFnat Cross - Cloudflare 优选 IP 与中转
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=%s
WorkingDirectory=%s
Environment=CFNAT_DATA_DIR=%s
ExecStart=%s run -data-dir %s
Restart=always
RestartSec=5
LimitNOFILE=1048576
# 优选与转发都需要直连网络；如需切换网络模式，请在配置里设置 hooks.pre_scan/post_scan。

[Install]
WantedBy=multi-user.target
`, user, dataDir, dataDir, bin, dataDir)
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := run("systemctl", "enable", "--now", "cfnat-cross"); err != nil {
		return err
	}
	fmt.Printf("服务已安装并启动：%s\n", unitPath)
	fmt.Printf("二进制: %s\n数据目录: %s\n", bin, dataDir)
	fmt.Println("查看状态: systemctl status cfnat-cross")
	fmt.Println("查看日志: journalctl -u cfnat-cross -f")
	return nil
}

// Uninstall 停止并删除服务。
func Uninstall() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("当前系统 %s 不支持 systemd", runtime.GOOS)
	}
	if os.Geteuid() != 0 {
		return errors.New("卸载 systemd 服务需要 root 权限，请使用 sudo")
	}
	_ = run("systemctl", "disable", "--now", "cfnat-cross")
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = run("systemctl", "daemon-reload")
	fmt.Println("服务已卸载（数据目录保留）")
	return nil
}

// Status 输出 systemctl 状态。
func Status() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("当前系统 %s 不支持 systemd", runtime.GOOS)
	}
	cmd := exec.Command("systemctl", "status", "cfnat-cross", "--no-pager")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err != nil {
		// systemctl status 在服务未运行时返回 3，这里不当作命令失败。
		return nil
	}
	return nil
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
