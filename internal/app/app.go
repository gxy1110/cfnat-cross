// Package app 负责把扫描、转发、调度、下发和 Web 管理组装成常驻服务。
package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cfnat-cross/internal/config"
	"cfnat-cross/internal/cron"
	"cfnat-cross/internal/logx"
	"cfnat-cross/internal/model"
	"cfnat-cross/internal/netmode"
	"cfnat-cross/internal/pool"
	"cfnat-cross/internal/proxy"
	"cfnat-cross/internal/publish"
	"cfnat-cross/internal/scanner"
)

// Version 由构建脚本注入。
var Version = "dev"

// App 是常驻服务。
type App struct {
	mu       sync.RWMutex
	cfg      *config.Config
	cfgPath  string
	dataDir  string
	log      *logx.Logger
	version  string
	started  time.Time
	snapshot model.Snapshot
	pool     *pool.Pool
	proxy    *proxy.Proxy

	scanning    atomic.Bool
	progress    scanner.Progress
	lastError   string
	lastAttempt time.Time
	reports     []publish.Report
	lastReport  time.Time

	baseCtx   context.Context
	httpSrv   *httpServer
	schedMu   sync.Mutex
	schedNext time.Time
	nmMu      sync.Mutex
	nmStatus  netmode.Status
	nmAt      time.Time
}

// New 加载数据并组装服务。
func New(dataDir, version string, log *logx.Logger) (*App, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(dataDir, "config.json")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	a := &App{
		cfg:     cfg,
		cfgPath: cfgPath,
		dataDir: dataDir,
		log:     log,
		version: version,
		started: time.Now(),
	}
	a.pool = pool.New(cfg.Serve.Strategy)
	a.proxy = proxy.New(a.pool, log)
	a.baseCtx = context.Background()
	a.loadSnapshot()
	if len(a.snapshot.Results) > 0 {
		n := cfg.Scan.Num
		results := a.snapshot.Results
		if n > 0 && len(results) > n {
			results = results[:n]
		}
		a.pool.Replace(results)
		log.Infof("已载入上次优选结果：%d 个 IP（%s）", len(results), a.snapshot.UpdatedAt.Format("2006-01-02 15:04:05"))
		a.progress = scanner.Progress{Phase: "完成", Done: len(results), Total: len(results), Valid: len(results), Percent: 100}
	}
	return a, nil
}

// Log 返回日志器。
func (a *App) Log() *logx.Logger { return a.log }

// DataDir 返回数据目录。
func (a *App) DataDir() string { return a.dataDir }

// Config 返回当前配置（只读，不要修改）。
func (a *App) Config() *config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// Version 返回版本号。
func (a *App) Version() string { return a.version }

// Run 启动所有服务并阻塞到 ctx 结束。
func (a *App) Run(ctx context.Context) error {
	a.baseCtx = ctx
	cfg := a.Config()
	if cfg.Serve.Enabled {
		if err := a.proxy.Start(cfg.Serve); err != nil {
			a.log.Errorf("%v", err)
		}
	}
	if cfg.Web.Enabled {
		if err := a.startWeb(ctx); err != nil {
			a.log.Errorf("管理界面启动失败: %v", err)
		}
	}
	go a.scheduleLoop(ctx)

	if cfg.Schedule.Enabled && cfg.Schedule.RunOnStart && a.staleForScan() {
		go func() {
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
				if err := a.TriggerScan("startup", nil); err != nil {
					a.log.Warnf("启动优选未执行: %v", err)
				}
			}
		}()
	}

	<-ctx.Done()
	a.log.Infof("收到退出信号，正在停止服务…")
	a.stopWeb(context.Background())
	a.proxy.Stop()
	a.saveSnapshot()
	return nil
}

func (a *App) staleForScan() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if len(a.snapshot.Results) == 0 {
		return true
	}
	return time.Since(a.snapshot.UpdatedAt) > 10*time.Minute
}

// TriggerScan 异步触发一次优选。
func (a *App) TriggerScan(trigger string, override *config.ScanConfig) error {
	if !a.scanning.CompareAndSwap(false, true) {
		return errors.New("已有优选任务在运行")
	}

	go func() {
		if _, err := a.Scan(a.baseCtx, trigger, override); err != nil {
			a.log.Errorf("优选失败: %v", err)
		}
	}()
	return nil
}

// Scan 同步执行一次优选，并完成落盘、下发与 IP 池更新。
func (a *App) Scan(ctx context.Context, trigger string, override *config.ScanConfig) ([]model.Result, error) {
	cfg := a.Config().Clone()
	sc := cfg.Scan
	if override != nil {
		sc = *override
	}
	sc.Num = cfg.Scan.Num
	sc.IPNum = cfg.Scan.IPNum
	if sc.IPNum <= 0 {
		sc.IPNum = 20
	}
	if sc.Num <= 0 || sc.Num > sc.IPNum {
		sc.Num = sc.IPNum
	}

	a.mu.Lock()
	a.progress = scanner.Progress{Phase: "准备"}
	a.lastError = ""
	a.lastAttempt = time.Now()
	a.mu.Unlock()

	started := time.Now()
	summary := model.ScanSummary{ID: newID(), StartedAt: started, Trigger: trigger, Colo: sc.Colo, IPVersion: sc.IPVersion}

	if err := a.runHook(ctx, "优选前", cfg.Hooks.PreScan, cfg.Hooks); err != nil {
		a.log.Warnf("优选前钩子失败: %v", err)
	}
	defer func() {
		if cfg.Hooks.PostScan != "" {
			// 后置钩子用独立的超时上下文，避免主任务取消后网络停在直连模式。
			hctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Hooks.Timeout)*time.Second)
			defer cancel()
			if err := a.runHook(hctx, "优选后", cfg.Hooks.PostScan, cfg.Hooks); err != nil {
				a.log.Warnf("优选后钩子失败: %v", err)
			}
		}
	}()

	results, err := scanner.New(sc, a.log, a.dataDir).Run(ctx, scanner.Options{}, func(p scanner.Progress) {
		a.mu.Lock()
		a.progress = p
		a.mu.Unlock()
	})
	summary.FinishedAt = time.Now()
	summary.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		a.mu.RLock()
		summary.Tested = a.progress.Total
		a.mu.RUnlock()
		summary.Error = err.Error()
		a.mu.Lock()
		a.lastError = err.Error()
		a.progress = scanner.Progress{Phase: "失败", Note: err.Error()}
		a.mu.Unlock()
		a.appendHistory(summary)
		a.saveSnapshot()
		a.finishScan()
		return nil, err
	}

	a.mu.RLock()
	tested := a.progress.Total
	a.mu.RUnlock()
	summary.Tested = tested
	summary.Valid = len(results)
	summary.Kept = len(results)
	if len(results) > 0 {
		sum := 0
		for _, r := range results {
			sum += r.DelayMs
		}
		summary.AvgDelayMs = sum / len(results)
	}

	a.mu.Lock()
	a.snapshot.Results = results
	a.snapshot.UpdatedAt = time.Now()
	a.reports = nil
	a.mu.Unlock()
	a.appendHistory(summary)
	a.saveSnapshot()

	n := cfg.Scan.Num
	if n <= 0 || n > len(results) {
		n = len(results)
	}
	a.pool.Replace(results[:n])
	a.pool.SetStrategy(cfg.Serve.Strategy)

	reports := a.publisher().Publish(ctx, results)
	a.mu.Lock()
	a.reports = reports
	a.lastReport = time.Now()
	a.progress = scanner.Progress{Phase: "完成", Done: summary.Tested, Total: summary.Tested, Valid: len(results), Percent: 100}
	a.mu.Unlock()
	a.finishScan()
	a.log.Infof("优选完成：%d 个 IP，用时 %.1fs", len(results), time.Since(started).Seconds())
	return results, nil
}

func (a *App) finishScan() {
	a.scanning.Store(false)
}

func (a *App) runHook(ctx context.Context, name, command string, cfg config.HooksConfig) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	shell := strings.TrimSpace(cfg.ShellPath)
	var cmd *exec.Cmd
	if shell != "" {
		cmd = exec.CommandContext(hctx, shell, "-c", command)
	} else if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(hctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(hctx, "/bin/sh", "-c", command)
	}
	a.log.Infof("%s命令: %s", name, command)
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		a.log.Infof("%s输出: %s", name, truncate(strings.TrimSpace(string(out)), 500))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// SetConfig 保存并应用新配置。
func (a *App) SetConfig(next *config.Config) error {
	if next == nil {
		return errors.New("配置为空")
	}
	next.Normalize()
	old := a.Config()
	next.KeepSecrets(old)
	next.SetPath(a.cfgPath)
	if err := next.Save(); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg = next
	a.mu.Unlock()
	a.pool.SetStrategy(next.Serve.Strategy)

	// 仅在转发配置变化时重启监听，避免保存其他参数时断开连接。
	if old.Serve != next.Serve {
		if next.Serve.Enabled {
			if err := a.proxy.Start(next.Serve); err != nil {
				a.log.Errorf("%v", err)
			}
		} else {
			a.proxy.Stop()
		}
	}
	// 管理界面地址/账号变化时异步重启，避免掐断当前请求。
	if old.Web != next.Web {
		go func() {
			time.Sleep(300 * time.Millisecond)
			a.restartWeb()
		}()
	}
	a.log.Infof("配置已保存并生效")
	return nil
}

// OverrideWebListen 仅修改内存中的管理界面监听地址（命令行 -listen），不落盘。
func (a *App) OverrideWebListen(addr string) {
	if strings.TrimSpace(addr) == "" {
		return
	}
	next := a.Config().Clone()
	next.Web.Enabled = true
	next.Web.Listen = addr
	a.mu.Lock()
	a.cfg = next
	a.mu.Unlock()
}

// StartServe 手动启动转发。
func (a *App) StartServe() error {
	cfg := a.Config()
	return a.proxy.Start(cfg.Serve)
}

// StartServeWith 用指定配置启动转发（命令行 -addr 覆盖时使用）。
func (a *App) StartServeWith(cfg config.ServeConfig) error {
	return a.proxy.Start(cfg)
}

// StopServe 手动停止转发。
func (a *App) StopServe() { a.proxy.Stop() }

// RestartServe 重启转发。
func (a *App) RestartServe() error { return a.StartServe() }

// Results 返回最近一次优选结果。
func (a *App) Results() []model.Result {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]model.Result, len(a.snapshot.Results))
	copy(out, a.snapshot.Results)
	return out
}

// History 返回优选历史。
func (a *App) History() []model.ScanSummary {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]model.ScanSummary, len(a.snapshot.History))
	copy(out, a.snapshot.History)
	return out
}

// Push 用当前结果重新执行下发。
func (a *App) Push(ctx context.Context) ([]publish.Report, error) {
	results := a.Results()
	if len(results) == 0 {
		return nil, errors.New("还没有优选结果")
	}
	reports := a.publisher().Publish(ctx, results)
	a.mu.Lock()
	a.reports = reports
	a.lastReport = time.Now()
	a.mu.Unlock()
	return reports, nil
}

// Subscription 渲染订阅内容。
func (a *App) Subscription() (string, error) {
	return a.publisher().RenderSubscription(a.Results())
}

// Netmode 返回当前的网络模式，带 5 秒缓存。
func (a *App) Netmode(force bool) netmode.Status {
	cfg := a.Config()
	if !cfg.Network.Enabled {
		return netmode.Status{Command: cfg.Network.Command, Mode: "unknown", Error: "未启用网络模式切换"}
	}
	a.nmMu.Lock()
	defer a.nmMu.Unlock()
	if !force && !a.nmAt.IsZero() && time.Since(a.nmAt) < 5*time.Second {
		return a.nmStatus
	}
	st := netmode.Get(a.baseCtx, cfg.Network.Command, 6*time.Second)
	a.nmStatus = st
	a.nmAt = time.Now()
	return st
}

// SetNetmode 手动切换网络模式（static / dhcp / toggle）。
func (a *App) SetNetmode(mode string) (netmode.Status, error) {
	if a.isScanning() {
		return netmode.Status{Mode: "unknown"}, errors.New("优选进行中，请等本轮结束后再切换网络模式")
	}
	cfg := a.Config()
	if !cfg.Network.Enabled {
		return netmode.Status{Mode: "unknown"}, errors.New("未启用网络模式切换，请先在参数设置里开启")
	}
	a.nmMu.Lock()
	prev := a.nmStatus
	a.nmMu.Unlock()

	ctx, cancel := context.WithTimeout(a.baseCtx, time.Duration(cfg.Network.Timeout)*time.Second)
	defer cancel()
	st, err := netmode.Set(ctx, cfg.Network.Command, mode, time.Duration(cfg.Network.Timeout)*time.Second)
	if st.Command == "" {
		st.Command = cfg.Network.Command
	}
	a.nmMu.Lock()
	if err != nil && st.Mode == "unknown" {
		// 切换失败时保留上一次的状态展示，避免界面显示 unknown。
		st = prev
		st.Error = err.Error()
	}
	a.nmStatus = st
	a.nmAt = time.Now()
	a.nmMu.Unlock()
	return st, err
}

func (a *App) publisher() *publish.Publisher {
	return publish.New(a.Config(), a.dataDir, a.log)
}

// Status 汇总运行时状态。
func (a *App) Status() Status {
	a.mu.RLock()
	cfg := a.cfg
	snap := a.snapshot
	progress := a.progress
	scanning := a.scanning.Load()
	lastErr := a.lastError
	reports := append([]publish.Report(nil), a.reports...)
	started := a.started
	a.mu.RUnlock()

	a.schedMu.Lock()
	next := a.schedNext
	a.schedMu.Unlock()

	poolResults := a.pool.List()
	last := model.ScanSummary{}
	if len(snap.History) > 0 {
		last = snap.History[0]
	}
	return Status{
		Version:    a.version,
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
		DataDir:    a.dataDir,
		ConfigPath: a.cfgPath,
		UptimeSec:  int64(time.Since(started).Seconds()),
		Now:        time.Now(),
		Scanning:   scanning,
		Progress:   progress,
		Results:    snap.Results,
		Pool:       poolResults,
		Proxy:      a.proxy.Stats(),
		LastScan:   last,
		History:    snap.History,
		Reports:    reports,
		LastError:  lastErr,
		Schedule: ScheduleStatus{
			Enabled:  cfg.Schedule.Enabled,
			Cron:     cfg.Schedule.Cron,
			Interval: cfg.Schedule.Interval,
			Next:     next,
		},
		Config: cfg.MaskSecrets(),
	}
}

// Status 是 /api/status 的响应。
type Status struct {
	Version    string              `json:"version"`
	Platform   string              `json:"platform"`
	DataDir    string              `json:"data_dir"`
	ConfigPath string              `json:"config_path"`
	UptimeSec  int64               `json:"uptime_sec"`
	Now        time.Time           `json:"now"`
	Scanning   bool                `json:"scanning"`
	Progress   scanner.Progress    `json:"progress"`
	Results    []model.Result      `json:"results"`
	Pool       []model.Result      `json:"pool"`
	Proxy      proxy.Stats         `json:"proxy"`
	LastScan   model.ScanSummary   `json:"last_scan"`
	History    []model.ScanSummary `json:"history"`
	Reports    []publish.Report    `json:"reports"`
	LastError  string              `json:"last_error"`
	Schedule   ScheduleStatus      `json:"schedule"`
	Config     *config.Config      `json:"config"`
}

// ScheduleStatus 是调度状态。
type ScheduleStatus struct {
	Enabled  bool      `json:"enabled"`
	Cron     string    `json:"cron"`
	Interval string    `json:"interval"`
	Next     time.Time `json:"next"`
}

func (a *App) scheduleLoop(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.maybeScheduledScan(ctx)
		}
	}
}

func (a *App) maybeScheduledScan(ctx context.Context) {
	cfg := a.Config()
	if !cfg.Schedule.Enabled {
		a.setNext(time.Time{})
		return
	}
	next := a.computeNext(cfg)
	a.setNext(next)
	if next.IsZero() || time.Now().Before(next) {
		return
	}
	if a.isScanning() {
		return
	}
	a.log.Infof("到达定时优选时间（%s）", next.Format("2006-01-02 15:04:05"))
	if err := a.TriggerScan("schedule", nil); err != nil {
		a.log.Warnf("定时优选跳过: %v", err)
	}
}

func (a *App) computeNext(cfg *config.Config) time.Time {
	var base time.Time
	a.mu.RLock()
	if !a.snapshot.UpdatedAt.IsZero() {
		base = a.snapshot.UpdatedAt
	}
	if a.lastAttempt.After(base) {
		base = a.lastAttempt
	}
	a.mu.RUnlock()
	now := time.Now()
	if base.IsZero() || base.After(now) {
		base = now
	}
	var next time.Time
	if strings.TrimSpace(cfg.Schedule.Interval) != "" {
		d, err := cron.ParseInterval(cfg.Schedule.Interval)
		if err != nil {
			return time.Time{}
		}
		next = base.Add(d)
	} else if strings.TrimSpace(cfg.Schedule.Cron) != "" {
		expr, err := cron.Parse(cfg.Schedule.Cron)
		if err != nil {
			return time.Time{}
		}
		next = expr.Next(base)
	}
	if next.IsZero() {
		return next
	}
	if cfg.Schedule.Jitter > 0 {
		var b [2]byte
		_, _ = rand.Read(b[:])
		j := int(b[0])<<8 | int(b[1])
		next = next.Add(time.Duration(j%cfg.Schedule.Jitter) * time.Second)
	}
	return next
}

func (a *App) isScanning() bool {
	return a.scanning.Load()
}

func (a *App) setNext(t time.Time) {
	a.schedMu.Lock()
	a.schedNext = t
	a.schedMu.Unlock()
}

func (a *App) appendHistory(sum model.ScanSummary) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.snapshot.History = append([]model.ScanSummary{sum}, a.snapshot.History...)
	if len(a.snapshot.History) > 50 {
		a.snapshot.History = a.snapshot.History[:50]
	}
}

func (a *App) loadSnapshot() {
	path := filepath.Join(a.dataDir, "results.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var snap model.Snapshot
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &snap); err != nil {
		a.log.Warnf("读取历史结果失败: %v", err)
		return
	}
	a.snapshot = snap
}

func (a *App) saveSnapshot() {
	a.mu.RLock()
	snap := a.snapshot
	a.mu.RUnlock()
	snap.Results = append([]model.Result(nil), snap.Results...)
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(a.dataDir, "results.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		a.log.Warnf("保存结果失败: %v", err)
		return
	}
	_ = os.Rename(tmp, path)
}

func newID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
