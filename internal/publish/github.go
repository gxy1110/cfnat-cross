package publish

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cfnat-cross/internal/model"
)

func (p *Publisher) github(ctx context.Context, results []model.Result) Report {
	cfg := p.cfg.Publish.GitHub
	repo := strings.Trim(strings.TrimSpace(cfg.Repo), "/")
	if repo == "" || strings.TrimSpace(cfg.Token) == "" {
		return Report{Target: "github", Message: "仓库或 Token 为空"}
	}
	if !strings.Contains(repo, "/") {
		return Report{Target: "github", Message: "仓库格式应为 owner/repo"}
	}
	path := strings.TrimSpace(cfg.Path)
	if path == "" {
		path = "cloudflare_ips.txt"
	}
	path = strings.TrimPrefix(path, "/")

	var sb strings.Builder
	for _, r := range results {
		fmt.Fprintf(&sb, "%s:%d#%s-%dms\n", r.IP, r.Port, coloName(r.Colo), r.DelayMs)
	}
	api := fmt.Sprintf("https://api.github.com/repos/%s/contents/%s", repo, path)
	sha := ""
	{
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		req.Header.Set("Accept", "application/vnd.github+json")
		if resp, err := httpClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var meta struct {
					SHA string `json:"sha"`
				}
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				_ = json.Unmarshal(b, &meta)
				sha = meta.SHA
			}
		}
	}
	payload := map[string]string{
		"message": fmt.Sprintf("更新优选 IP（%d 个）%s", len(results), time.Now().Format("2006-01-02 15:04")),
		"content": base64.StdEncoding.EncodeToString([]byte(sb.String())),
	}
	if sha != "" {
		payload["sha"] = sha
	}
	if b := strings.TrimSpace(cfg.Branch); b != "" && b != "main" {
		payload["branch"] = b
	}
	data, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, api, bytes.NewReader(data))
	if err != nil {
		return Report{Target: "github", Message: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return Report{Target: "github", Message: err.Error()}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Report{Target: "github", Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(rb), 160))}
	}
	return Report{Target: "github", OK: true, Message: fmt.Sprintf("已更新 %s（%d 条）", path, len(results))}
}

func coloName(colo string) string {
	if colo == "" {
		return "未知"
	}
	return colo
}
