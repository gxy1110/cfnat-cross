package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"cfnat-cross/internal/model"
)

type cfRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

type cfResp struct {
	Success bool       `json:"success"`
	Errors  []cfErr    `json:"errors"`
	Result  []cfRecord `json:"result"`
}

type cfErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (p *Publisher) cloudflare(ctx context.Context, results []model.Result) Report {
	cfg := p.cfg.Publish.Cloudflare
	if strings.TrimSpace(cfg.APIToken) == "" || strings.TrimSpace(cfg.ZoneID) == "" || strings.TrimSpace(cfg.Record) == "" {
		return Report{Target: "cloudflare", Message: "API Token / Zone ID / 记录名不能为空"}
	}
	best := results[0]
	if cfg.Type == "AAAA" && !strings.Contains(best.IP, ":") {
		return Report{Target: "cloudflare", Message: "当前最优 IP 不是 IPv6，无法写入 AAAA"}
	}
	if cfg.Type == "A" && strings.Contains(best.IP, ":") {
		return Report{Target: "cloudflare", Message: "当前最优 IP 是 IPv6，无法写入 A"}
	}
	base := fmt.Sprintf("https://api.cloudflare.com/client/v4/zones/%s/dns_records", url.PathEscape(cfg.ZoneID))
	q := fmt.Sprintf("%s?type=%s&name=%s", base, url.QueryEscape(cfg.Type), url.QueryEscape(cfg.Record))

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, q, nil)
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return Report{Target: "cloudflare", Message: err.Error()}
	}
	var list cfResp
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	_ = json.Unmarshal(body, &list)
	if resp.StatusCode != http.StatusOK || !list.Success {
		return Report{Target: "cloudflare", Message: fmt.Sprintf("查询失败 HTTP %d: %s", resp.StatusCode, cfErrors(list.Errors, body))}
	}

	payload := map[string]any{
		"type":    cfg.Type,
		"name":    cfg.Record,
		"content": best.IP,
		"ttl":     cfg.TTL,
		"proxied": cfg.Proxied,
		"comment": "cfnat-cross 自动下发",
	}
	data, _ := json.Marshal(payload)
	if len(list.Result) > 0 {
		rec := list.Result[0]
		if rec.Content == best.IP {
			return Report{Target: "cloudflare", OK: true, Message: fmt.Sprintf("%s 已是 %s，无需更新", cfg.Record, best.IP)}
		}
		req, _ = http.NewRequestWithContext(ctx, http.MethodPut, base+"/"+rec.ID, bytes.NewReader(data))
	} else {
		req, _ = http.NewRequestWithContext(ctx, http.MethodPost, base, bytes.NewReader(data))
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err = httpClient.Do(req)
	if err != nil {
		return Report{Target: "cloudflare", Message: err.Error()}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out cfResp
	_ = json.Unmarshal(rb, &out)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !out.Success {
		return Report{Target: "cloudflare", Message: fmt.Sprintf("写入失败 HTTP %d: %s", resp.StatusCode, cfErrors(out.Errors, rb))}
	}
	return Report{Target: "cloudflare", OK: true, Message: fmt.Sprintf("%s → %s", cfg.Record, best.IP)}
}

func cfErrors(errs []cfErr, raw []byte) string {
	if len(errs) == 0 {
		return truncate(string(raw), 200)
	}
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		parts = append(parts, fmt.Sprintf("%d %s", e.Code, e.Message))
	}
	return strings.Join(parts, "; ")
}
