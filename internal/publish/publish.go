// Package publish 负责把优选结果写入本地文件并下发到各类目标。
package publish

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cfnat-cross/internal/config"
	"cfnat-cross/internal/logx"
	"cfnat-cross/internal/model"
)

// Report 是一个下发目标的执行结果。
type Report struct {
	Target  string `json:"target"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Publisher 执行本地落盘与远端下发。
type Publisher struct {
	cfg *config.Config
	dir string
	log *logx.Logger
}

// New 创建下发器。
func New(cfg *config.Config, dir string, log *logx.Logger) *Publisher {
	return &Publisher{cfg: cfg, dir: dir, log: log}
}

// Publish 写入本地文件并依次执行启用的远端目标。
func (p *Publisher) Publish(ctx context.Context, results []model.Result) []Report {
	var reports []Report
	if len(results) == 0 {
		return append(reports, Report{Target: "file", OK: false, Message: "没有可下发的结果"})
	}
	if err := p.writeFiles(results); err != nil {
		reports = append(reports, Report{Target: "file", OK: false, Message: err.Error()})
	} else {
		reports = append(reports, Report{Target: "file", OK: true, Message: fmt.Sprintf("已写入 %s", p.dir)})
	}

	if p.cfg.Publish.Webhook.Enabled {
		reports = append(reports, p.webhook(ctx, results))
	}
	if p.cfg.Publish.GitHub.Enabled {
		reports = append(reports, p.github(ctx, results))
	}
	if p.cfg.Publish.Cloudflare.Enabled {
		reports = append(reports, p.cloudflare(ctx, results))
	}
	if p.cfg.Publish.CFNew.Enabled {
		reports = append(reports, p.cfnew(ctx, results))
	}
	if p.cfg.Publish.Sub.Enabled {
		reports = append(reports, p.subscription(results))
	}
	for _, r := range reports {
		if r.OK {
			p.log.Infof("下发 %s：%s", r.Target, r.Message)
		} else {
			p.log.Warnf("下发 %s 失败：%s", r.Target, r.Message)
		}
	}
	return reports
}

// WriteFiles 单独写入本地结果文件（也供 Web API 调用）。
func (p *Publisher) WriteFiles(results []model.Result) error { return p.writeFiles(results) }

func (p *Publisher) writeFiles(results []model.Result) error {
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return err
	}
	var txt strings.Builder
	for _, r := range results {
		fmt.Fprintf(&txt, "%s:%d\n", r.IP, r.Port)
	}
	if err := writeAtomic(filepath.Join(p.dir, "best.txt"), []byte(txt.String()), 0o644); err != nil {
		return err
	}

	var csvBuf strings.Builder
	cw := csv.NewWriter(&csvBuf)
	_ = cw.Write([]string{"IP", "端口", "数据中心", "延迟(ms)", "下载速度(MB/s)", "状态码", "测速时间"})
	for _, r := range results {
		_ = cw.Write([]string{r.IP, fmt.Sprint(r.Port), r.Colo, fmt.Sprint(r.DelayMs), fmt.Sprintf("%.2f", r.SpeedMBps), fmt.Sprint(r.Code), r.CheckedAt})
	}
	cw.Flush()
	if err := writeAtomic(filepath.Join(p.dir, "best.csv"), []byte(csvBuf.String()), 0o644); err != nil {
		return err
	}

	type snapshot struct {
		UpdatedAt time.Time      `json:"updated_at"`
		Count     int            `json:"count"`
		Results   []model.Result `json:"results"`
	}
	data, _ := json.MarshalIndent(snapshot{UpdatedAt: time.Now(), Count: len(results), Results: results}, "", "  ")
	if err := writeAtomic(filepath.Join(p.dir, "best.json"), append(data, '\n'), 0o644); err != nil {
		return err
	}
	return nil
}

// RenderText 生成用于通知/文件的纯文本列表。
func RenderText(results []model.Result) string {
	var b strings.Builder
	for _, r := range results {
		fmt.Fprintf(&b, "%s:%d", r.IP, r.Port)
		if r.Colo != "" || r.DelayMs > 0 {
			fmt.Fprintf(&b, "  # %s %dms", r.Colo, r.DelayMs)
		}
		if r.SpeedMBps > 0 {
			fmt.Fprintf(&b, " %.2fMB/s", r.SpeedMBps)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
