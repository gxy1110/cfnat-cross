package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cfnat-cross/internal/model"
)

var httpClient = &http.Client{Timeout: 25 * time.Second}

func (p *Publisher) webhook(ctx context.Context, results []model.Result) Report {
	cfg := p.cfg.Publish.Webhook
	if strings.TrimSpace(cfg.URL) == "" {
		return Report{Target: "webhook", Message: "URL 为空"}
	}
	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodPost
	}

	type item struct {
		IP        string  `json:"ip"`
		Port      int     `json:"port"`
		Colo      string  `json:"colo"`
		DelayMs   int     `json:"delay_ms"`
		SpeedMBps float64 `json:"speed_mbps"`
	}
	payload := struct {
		Time  string `json:"time"`
		Count int    `json:"count"`
		Text  string `json:"text"`
		IPs   []item `json:"ips"`
	}{
		Time:  time.Now().Format("2006-01-02 15:04:05"),
		Count: len(results),
		Text:  RenderText(results),
		IPs:   make([]item, 0, len(results)),
	}
	for _, r := range results {
		payload.IPs = append(payload.IPs, item{r.IP, r.Port, r.Colo, r.DelayMs, r.SpeedMBps})
	}
	data, _ := json.Marshal(payload)

	body := data
	contentType := "application/json"
	if strings.TrimSpace(cfg.Body) != "" {
		text := strings.ReplaceAll(cfg.Body, "{{json}}", string(data))
		text = strings.ReplaceAll(text, "{{text}}", payload.Text)
		text = strings.ReplaceAll(text, "{{ips}}", strings.Join(ipLines(results), "\n"))
		text = strings.ReplaceAll(text, "{{count}}", fmt.Sprint(len(results)))
		text = strings.ReplaceAll(text, "{{time}}", payload.Time)
		body = []byte(text)
		contentType = "text/plain; charset=utf-8"
	}

	req, err := http.NewRequestWithContext(ctx, method, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return Report{Target: "webhook", Message: err.Error()}
	}
	req.Header.Set("Content-Type", contentType)
	for k, v := range cfg.Headers {
		if isMasked(v) {
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Report{Target: "webhook", Message: err.Error()}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Report{Target: "webhook", Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(rb), 160))}
	}
	return Report{Target: "webhook", OK: true, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
}

func ipLines(results []model.Result) []string {
	out := make([]string, 0, len(results))
	for _, r := range results {
		out = append(out, fmt.Sprintf("%s:%d", r.IP, r.Port))
	}
	return out
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func isMasked(s string) bool { return s == "***" }
