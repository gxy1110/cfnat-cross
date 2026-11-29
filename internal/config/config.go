// Package config 负责配置的默认值、加载、保存与校验。
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config 是整个程序的持久化配置。
// 运行时由 app 通过原子指针替换，因此这里不持有锁。
type Config struct {
	Web      WebConfig      `json:"web"`
	Scan     ScanConfig     `json:"scan"`
	Serve    ServeConfig    `json:"serve"`
	Schedule ScheduleConfig `json:"schedule"`
	Network  NetworkConfig  `json:"network"`
	Publish  PublishConfig  `json:"publish"`
	Hooks    HooksConfig    `json:"hooks"`
	Log      LogConfig      `json:"log"`

	path string
}

// WebConfig 是管理界面的配置。
type WebConfig struct {
	Enabled  bool   `json:"enabled"`
	Listen   string `json:"listen"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// ScanConfig 是优选参数，字段含义与 cfnat 保持一致并做了扩展。
type ScanConfig struct {
	Colo       string  `json:"colo"`        // 数据中心，逗号分隔，如 HKG,SJC；留空不限
	Delay      int     `json:"delay"`       // 有效延迟上限（毫秒）
	IPNum      int     `json:"ipnum"`       // 提取的有效 IP 数量
	Num        int     `json:"num"`         // 转发负载 IP 数量
	Task       int     `json:"task"`        // 并发数
	Port       int     `json:"port"`        // 目标端口
	TLS        bool    `json:"tls"`         // 目标端口是否为 TLS
	Code       int     `json:"code"`        // 期望的 HTTP 状态码
	Domain     string  `json:"domain"`      // 用于验证的域名（Host/SNI）
	IPVersion  int     `json:"ip_version"`  // 4 或 6
	Random     bool    `json:"random"`      // true=在 CIDR 中随机抽样；false=使用完整列表
	Sample     int     `json:"sample"`      // 随机抽样数量
	Timeout    int     `json:"timeout"`     // 单个 IP 总超时（毫秒）
	Source     string  `json:"source"`      // official / file
	IPFile     string  `json:"ip_file"`     // source=file 时的 IP 列表路径
	SpeedTest  bool    `json:"speed_test"`  // 是否做下载测速
	SpeedURL   string  `json:"speed_url"`   // 下载测速地址
	SpeedTop   int     `json:"speed_top"`   // 对前 N 个低延迟 IP 测速
	SpeedTime  int     `json:"speed_time"`  // 单个 IP 测速秒数
	MinSpeed   float64 `json:"min_speed"`   // 最低下载速度 MB/s，0 表示不限
	Rank       string  `json:"rank"`        // 排序依据：latency / speed / score
	MaxRuntime int     `json:"max_runtime"` // 整轮最长秒数，0 表示不限
}

// ServeConfig 是中转代理的配置。
type ServeConfig struct {
	Enabled     bool   `json:"enabled"`
	Addr        string `json:"addr"`
	DialTimeout int    `json:"dial_timeout"` // 毫秒
	IdleTimeout int    `json:"idle_timeout"` // 秒
	MaxConns    int    `json:"max_conns"`
	Retries     int    `json:"retries"`
	Strategy    string `json:"strategy"` // round-robin / least-conn / random
}

// ScheduleConfig 是定时优选配置。
type ScheduleConfig struct {
	Enabled    bool   `json:"enabled"`
	Cron       string `json:"cron"` // 5 段 cron，如 0 */6 * * *
	Interval   string `json:"interval"`
	Jitter     int    `json:"jitter"` // 秒
	RunOnStart bool   `json:"run_on_start"`
}

// NetworkConfig 是树莓派 netmode 网络模式切换脚本的配置。
type NetworkConfig struct {
	Enabled bool   `json:"enabled"`
	Command string `json:"command"` // 默认 /usr/local/sbin/netmode
	Timeout int    `json:"timeout"` // 秒
}

// PublishConfig 是“下发最优 IP”的配置。
type PublishConfig struct {
	Webhook    WebhookConfig    `json:"webhook"`
	GitHub     GitHubConfig     `json:"github"`
	Cloudflare CloudflareConfig `json:"cloudflare"`
	CFNew      CFNewConfig      `json:"cfnew"`
	Sub        SubConfig        `json:"sub"`
}

// WebhookConfig 把结果 POST 到自定义地址。
type WebhookConfig struct {
	Enabled bool              `json:"enabled"`
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	// Body 支持 {{json}} {{text}} {{ips}} {{count}} {{time}} 占位符；
	// 留空则发送结构化 JSON。
	Body string `json:"body"`
}

// GitHubConfig 把 IP 列表写入 GitHub 仓库文件。
type GitHubConfig struct {
	Enabled bool   `json:"enabled"`
	Repo    string `json:"repo"`
	Token   string `json:"token"`
	Path    string `json:"path"`
	Branch  string `json:"branch"`
}

// CloudflareConfig 把最优 IP 写入 Cloudflare DNS 记录。
type CloudflareConfig struct {
	Enabled  bool   `json:"enabled"`
	APIToken string `json:"api_token"`
	ZoneID   string `json:"zone_id"`
	Record   string `json:"record"`
	Type     string `json:"type"` // A / AAAA
	Proxied  bool   `json:"proxied"`
	TTL      int    `json:"ttl"`
}

// CFNewConfig 上报到 byJoey/cfnew 面板（edgetunnel 的优选 IP 列表）。
type CFNewConfig struct {
	Enabled bool   `json:"enabled"`
	Domain  string `json:"domain"`
	UUID    string `json:"uuid"`
	Limit   int    `json:"limit"`
	Clear   bool   `json:"clear"`
}

// SubConfig 用模板生成订阅，并通过 HTTP 下发。
type SubConfig struct {
	Enabled  bool   `json:"enabled"`
	Token    string `json:"token"`
	Template string `json:"template"` // 模板文件路径，支持占位符
	File     string `json:"file"`     // 同时写入的本地文件
}

// HooksConfig 允许在优选前后执行命令（例如切换网络模式）。
type HooksConfig struct {
	PreScan   string `json:"pre_scan"`
	PostScan  string `json:"post_scan"`
	Timeout   int    `json:"timeout"` // 秒
	ShellPath string `json:"shell_path"`
}

// LogConfig 是日志配置。
type LogConfig struct {
	MaxLines int  `json:"max_lines"`
	Verbose  bool `json:"verbose"`
}

// Default 返回带默认值的配置。
func Default() *Config {
	return &Config{
		Web: WebConfig{
			Enabled: true,
			Listen:  "0.0.0.0:8080",
		},
		Scan: ScanConfig{
			Delay:     600,
			IPNum:     20,
			Num:       10,
			Task:      200,
			Port:      443,
			TLS:       true,
			Code:      200,
			Domain:    "cloudflaremirrors.com/debian",
			IPVersion: 4,
			Random:    true,
			Sample:    4096,
			Timeout:   3000,
			Source:    "official",
			SpeedTest: false,
			SpeedURL:  "https://cloudflaremirrors.com/debian/ls-lR.gz",
			SpeedTop:  10,
			SpeedTime: 3,
			Rank:      "latency",
		},
		Serve: ServeConfig{
			Enabled:     true,
			Addr:        "0.0.0.0:1234",
			DialTimeout: 3000,
			IdleTimeout: 300,
			MaxConns:    1024,
			Retries:     2,
			Strategy:    "least-conn",
		},
		Schedule: ScheduleConfig{
			Enabled:    true,
			Cron:       "0 */6 * * *",
			Jitter:     60,
			RunOnStart: true,
		},
		Network: NetworkConfig{
			Enabled: true,
			Command: "/usr/local/sbin/netmode",
			Timeout: 30,
		},
		Publish: PublishConfig{
			Webhook: WebhookConfig{Method: "POST"},
			GitHub:  GitHubConfig{Path: "cloudflare_ips.txt", Branch: "main"},
			Cloudflare: CloudflareConfig{
				Type: "A",
				TTL:  60,
			},
			CFNew: CFNewConfig{Limit: 10, Clear: true},
			Sub:   SubConfig{File: "sub.txt"},
		},
		Hooks: HooksConfig{Timeout: 60},
		Log:   LogConfig{MaxLines: 800},
	}
}

// Load 读取配置；文件不存在时创建默认配置。
func Load(path string) (*Config, error) {
	cfg := Default()
	cfg.path = path
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := cfg.Save(); err != nil {
				return nil, err
			}
			return cfg, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}
	cfg.Normalize()
	if err := cfg.Save(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Path 返回配置文件路径。
func (c *Config) Path() string { return c.path }

// SetPath 设置配置文件路径（用于从 HTTP 接收的新配置）。
func (c *Config) SetPath(p string) { c.path = p }

// Clone 返回深拷贝，调用方可安全修改。
func (c *Config) Clone() *Config {
	b, _ := json.Marshal(c)
	out := Default()
	_ = json.Unmarshal(b, out)
	out.path = c.path
	return out
}

// Save 原子写入配置文件。
func (c *Config) Save() error {
	if c.path == "" {
		return errors.New("配置路径为空")
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// Normalize 修正扫描参数的越界值。
func (s *ScanConfig) Normalize() {
	if s.Task <= 0 {
		s.Task = 200
	}
	if s.Task > 2000 {
		s.Task = 2000
	}
	if s.Delay <= 0 {
		s.Delay = 600
	}
	if s.Timeout <= 0 {
		s.Timeout = s.Delay + 2000
	}
	if s.IPNum <= 0 {
		s.IPNum = 20
	}
	if s.Num <= 0 {
		s.Num = 10
	}
	if s.Num > s.IPNum {
		s.Num = s.IPNum
	}
	if s.Port <= 0 || s.Port > 65535 {
		s.Port = 443
	}
	if s.Code <= 0 {
		s.Code = 200
	}
	if s.IPVersion != 6 {
		s.IPVersion = 4
	}
	if s.Sample <= 0 {
		s.Sample = 4096
	}
	if s.Sample > 200000 {
		s.Sample = 200000
	}
	if s.IPNum > s.Sample {
		s.IPNum = s.Sample
	}
	if s.Source != "file" {
		s.Source = "official"
	}
	if s.SpeedTop <= 0 {
		s.SpeedTop = 10
	}
	if s.SpeedTime <= 0 {
		s.SpeedTime = 3
	}
	if s.SpeedTime > 30 {
		s.SpeedTime = 30
	}
	if s.SpeedURL == "" {
		s.SpeedURL = "https://cloudflaremirrors.com/debian/ls-lR.gz"
	}
	if s.Domain == "" {
		s.Domain = "cloudflaremirrors.com/debian"
	}
	if s.MaxRuntime < 0 {
		s.MaxRuntime = 0
	}
	switch s.Rank {
	case "latency", "speed", "score":
	default:
		s.Rank = "latency"
	}
}

// Normalize 修正越界和无意义的配置值。
func (c *Config) Normalize() {
	c.Scan.Normalize()
	v := &c.Serve
	if v.Addr == "" {
		v.Addr = "0.0.0.0:1234"
	}
	if v.DialTimeout <= 0 {
		v.DialTimeout = 3000
	}
	if v.IdleTimeout <= 0 {
		v.IdleTimeout = 300
	}
	if v.MaxConns <= 0 {
		v.MaxConns = 1024
	}
	if v.Retries < 0 {
		v.Retries = 0
	}
	switch v.Strategy {
	case "round-robin", "least-conn", "random":
	default:
		v.Strategy = "least-conn"
	}

	if c.Schedule.Cron == "" && c.Schedule.Interval == "" {
		c.Schedule.Cron = "0 */6 * * *"
	}
	if c.Schedule.Jitter < 0 {
		c.Schedule.Jitter = 0
	}
	if c.Network.Command == "" {
		c.Network.Command = "/usr/local/sbin/netmode"
	}
	if c.Network.Timeout <= 0 {
		c.Network.Timeout = 30
	}
	if c.Hooks.Timeout <= 0 {
		c.Hooks.Timeout = 60
	}
	if c.Log.MaxLines <= 0 {
		c.Log.MaxLines = 800
	}
	if c.Publish.GitHub.Path == "" {
		c.Publish.GitHub.Path = "cloudflare_ips.txt"
	}
	if c.Publish.GitHub.Branch == "" {
		c.Publish.GitHub.Branch = "main"
	}
	if c.Publish.CFNew.Limit <= 0 {
		c.Publish.CFNew.Limit = 10
	}
	if c.Publish.Cloudflare.Type != "AAAA" {
		c.Publish.Cloudflare.Type = "A"
	}
	if c.Publish.Cloudflare.TTL <= 0 {
		c.Publish.Cloudflare.TTL = 60
	}
}

// ColoList 把配置中的数据中心字段拆成大写列表。
func (c *Config) ColoList() []string {
	out := make([]string, 0, 4)
	for _, p := range strings.Split(c.Scan.Colo, ",") {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// MaskSecrets 返回用于界面展示的副本，敏感字段替换为掩码。
func (c *Config) MaskSecrets() *Config {
	out := c.Clone()
	out.Publish.GitHub.Token = mask(out.Publish.GitHub.Token)
	out.Publish.Cloudflare.APIToken = mask(out.Publish.Cloudflare.APIToken)
	out.Publish.CFNew.UUID = mask(out.Publish.CFNew.UUID)
	out.Web.Password = mask(out.Web.Password)
	out.Publish.Sub.Token = mask(out.Publish.Sub.Token)
	for k, v := range out.Publish.Webhook.Headers {
		if isSecretHeader(k) {
			out.Publish.Webhook.Headers[k] = mask(v)
		}
	}
	return out
}

// KeepSecrets 用旧配置中的真实值填充新配置里未改动的掩码字段。
func (c *Config) KeepSecrets(old *Config) {
	if isMask(c.Publish.GitHub.Token) {
		c.Publish.GitHub.Token = old.Publish.GitHub.Token
	}
	if isMask(c.Publish.Cloudflare.APIToken) {
		c.Publish.Cloudflare.APIToken = old.Publish.Cloudflare.APIToken
	}
	if isMask(c.Publish.CFNew.UUID) {
		c.Publish.CFNew.UUID = old.Publish.CFNew.UUID
	}
	if isMask(c.Web.Password) {
		c.Web.Password = old.Web.Password
	}
	if isMask(c.Publish.Sub.Token) {
		c.Publish.Sub.Token = old.Publish.Sub.Token
	}
	for k, v := range c.Publish.Webhook.Headers {
		if isMask(v) {
			if ov, ok := old.Publish.Webhook.Headers[k]; ok {
				c.Publish.Webhook.Headers[k] = ov
			}
		}
	}
}

func mask(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return "***"
}

func isMask(s string) bool { return s == "***" }

func isSecretHeader(k string) bool {
	k = strings.ToLower(k)
	return strings.Contains(k, "token") || strings.Contains(k, "key") || strings.Contains(k, "secret") || strings.Contains(k, "auth")
}

// ParseIntList 解析逗号分隔的整数，供命令行参数使用。
func ParseIntList(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			out = append(out, n)
		}
	}
	return out
}
