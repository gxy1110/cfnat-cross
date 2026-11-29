// Package model 定义优选结果与运行时共享的数据结构。
package model

import "time"

// Result 是一条通过验证的 Cloudflare 边缘 IP。
type Result struct {
	IP        string  `json:"ip"`
	Port      int     `json:"port"`
	Colo      string  `json:"colo"`
	DelayMs   int     `json:"delay_ms"`
	SpeedMBps float64 `json:"speed_mbps"`
	Code      int     `json:"code"`
	Source    string  `json:"source"`
	CheckedAt string  `json:"checked_at"`
}

// Addr 返回可直接拨号的地址。
func (r Result) Addr() string {
	return joinHostPort(r.IP, r.Port)
}

// ScanSummary 是一次优选任务的摘要，用于历史和界面展示。
type ScanSummary struct {
	ID         string    `json:"id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	DurationMs int64     `json:"duration_ms"`
	Tested     int       `json:"tested"`
	Valid      int       `json:"valid"`
	Kept       int       `json:"kept"`
	Colo       string    `json:"colo"`
	IPVersion  int       `json:"ip_version"`
	AvgDelayMs int       `json:"avg_delay_ms"`
	Error      string    `json:"error,omitempty"`
	Trigger    string    `json:"trigger"` // schedule / manual / startup
}

// Snapshot 是持久化到磁盘的最近一次结果集合。
type Snapshot struct {
	UpdatedAt time.Time     `json:"updated_at"`
	Results   []Result      `json:"results"`
	History   []ScanSummary `json:"history"`
}

func joinHostPort(host string, port int) string {
	if port <= 0 {
		port = 443
	}
	if len(host) > 0 && host[0] == '[' {
		return host + ":" + itoa(port)
	}
	for i := 0; i < len(host); i++ {
		if host[i] == ':' {
			return "[" + host + "]:" + itoa(port)
		}
	}
	return host + ":" + itoa(port)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
