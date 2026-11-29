package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"cfnat-cross/internal/model"
)

type cfnewItem struct {
	IP   string `json:"ip"`
	Port int    `json:"port"`
	Name string `json:"name"`
}

func (p *Publisher) cfnew(ctx context.Context, results []model.Result) Report {
	cfg := p.cfg.Publish.CFNew
	if strings.TrimSpace(cfg.Domain) == "" || strings.TrimSpace(cfg.UUID) == "" {
		return Report{Target: "cfnew", Message: "Worker 域名或 UUID 为空"}
	}
	limit := cfg.Limit
	if limit <= 0 || limit > len(results) {
		limit = len(results)
	}
	items := make([]cfnewItem, 0, limit)
	for _, r := range results[:limit] {
		items = append(items, cfnewItem{IP: r.IP, Port: r.Port, Name: fmt.Sprintf("%s-%dms", coloName(r.Colo), r.DelayMs)})
	}
	api := cfnewURL(cfg.Domain, cfg.UUID)

	if cfg.Clear {
		body, _ := json.Marshal(map[string]bool{"all": true})
		req, _ := http.NewRequestWithContext(ctx, http.MethodDelete, api, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpClient.Do(req)
		if err != nil {
			return Report{Target: "cfnew", Message: "清空失败: " + err.Error()}
		}
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return Report{Target: "cfnew", Message: fmt.Sprintf("清空失败 HTTP %d: %s", resp.StatusCode, truncate(string(rb), 160))}
		}
	}

	data, _ := json.Marshal(items)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api, bytes.NewReader(data))
	if err != nil {
		return Report{Target: "cfnew", Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return Report{Target: "cfnew", Message: err.Error()}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Report{Target: "cfnew", Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(rb), 160))}
	}
	return Report{Target: "cfnew", OK: true, Message: fmt.Sprintf("已上报 %d 个 IP", len(items))}
}

func cfnewURL(domain, uuid string) string {
	d := strings.TrimSpace(domain)
	scheme := "https"
	if strings.HasPrefix(strings.ToLower(d), "http://") {
		scheme = "http"
		d = d[len("http://"):]
	} else if strings.HasPrefix(strings.ToLower(d), "https://") {
		d = d[len("https://"):]
	}
	d = strings.TrimSuffix(d, "/")
	if i := strings.Index(d, "/"); i >= 0 {
		d = d[:i]
	}
	return fmt.Sprintf("%s://%s/%s/api/preferred-ips", scheme, d, strings.Trim(uuid, "/"))
}
