// Package scanner 实现 Cloudflare 边缘 IP 的延迟与下载测速。
package scanner

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/csv"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cfnat-cross/internal/config"
	"cfnat-cross/internal/iputil"
	"cfnat-cross/internal/logx"
	"cfnat-cross/internal/model"
)

// Progress 描述扫描进度。
type Progress struct {
	Phase     string  `json:"phase"`
	Done      int     `json:"done"`
	Total     int     `json:"total"`
	Valid     int     `json:"valid"`
	ElapsedMs int64   `json:"elapsed_ms"`
	Note      string  `json:"note"`
	Percent   float64 `json:"percent"`
}

// Scanner 执行一次完整的优选流程。
type Scanner struct {
	cfg   config.ScanConfig
	log   *logx.Logger
	dir   string
	rnd   *rand.Rand
	start time.Time
}

// New 创建扫描器。dir 用于缓存官方 IP 段。
func New(cfg config.ScanConfig, log *logx.Logger, dir string) *Scanner {
	return &Scanner{
		cfg: cfg,
		log: log,
		dir: dir,
		rnd: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// Options 预留扫描行为开关。
type Options struct {
	SkipSpeed bool
}

// Run 执行扫描并返回按延迟排序的结果。
func (s *Scanner) Run(ctx context.Context, opts Options, onProgress func(Progress)) ([]model.Result, error) {
	s.start = time.Now()
	report := func(p Progress) {
		if onProgress == nil {
			return
		}
		p.ElapsedMs = time.Since(s.start).Milliseconds()
		if p.Total > 0 {
			p.Percent = float64(p.Done) / float64(p.Total) * 100
		}
		onProgress(p)
	}

	report(Progress{Phase: "准备", Note: "生成待测 IP"})
	items, err := s.candidates(ctx)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("没有可测试的 IP，请检查 IP 段或自定义列表")
	}
	s.log.Infof("开始优选：%d 个候选 IP，并发 %d，延迟上限 %dms，数据中心 %q", len(items), s.cfg.Task, s.cfg.Delay, s.cfg.Colo)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.cfg.MaxRuntime > 0 {
		var cancelTimeout context.CancelFunc
		runCtx, cancelTimeout = context.WithTimeout(runCtx, time.Duration(s.cfg.MaxRuntime)*time.Second)
		defer cancelTimeout()
	}

	type probeResult struct {
		res model.Result
		ok  bool
	}
	jobs := make(chan iputil.Item, s.cfg.Task*2)
	results := make(chan probeResult, s.cfg.Task*2)
	var done, valid atomic.Int64

	var wg sync.WaitGroup
	workers := s.cfg.Task
	if workers > len(items) {
		workers = len(items)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				if runCtx.Err() != nil {
					results <- probeResult{}
					continue
				}
				res, ok := s.probe(runCtx, item)
				results <- probeResult{res: res, ok: ok}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, item := range items {
			select {
			case <-runCtx.Done():
				return
			case jobs <- item:
			}
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	go func() {
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				report(Progress{Phase: "延迟测速", Done: int(done.Load()), Total: len(items), Valid: int(valid.Load())})
			}
		}
	}()

	all := make([]model.Result, 0, s.cfg.IPNum*2)
	for r := range results {
		n := done.Add(1)
		if r.ok {
			valid.Add(1)
			all = append(all, r.res)
		}
		if n%256 == 0 {
			report(Progress{Phase: "延迟测速", Done: int(n), Total: len(items), Valid: int(valid.Load())})
		}
	}
	report(Progress{Phase: "延迟测速", Done: len(items), Total: len(items), Valid: len(all)})
	if len(all) == 0 {
		return nil, fmt.Errorf("没有符合条件（延迟 ≤ %dms、数据中心 %q）的 IP", s.cfg.Delay, s.cfg.Colo)
	}

	sort.Slice(all, func(i, j int) bool { return all[i].DelayMs < all[j].DelayMs })

	if s.cfg.SpeedTest && !opts.SkipSpeed && len(all) > 0 {
		n := s.cfg.SpeedTop
		if n > len(all) {
			n = len(all)
		}
		report(Progress{Phase: "下载测速", Done: 0, Total: n, Valid: len(all), Note: fmt.Sprintf("对前 %d 个低延迟 IP 测速", n)})
		s.speedTest(runCtx, all[:n], func(doneN int) {
			report(Progress{Phase: "下载测速", Done: doneN, Total: n, Valid: len(all)})
		})
		if s.cfg.MinSpeed > 0 {
			filtered := all[:0]
			for _, r := range all {
				if r.SpeedMBps >= s.cfg.MinSpeed {
					filtered = append(filtered, r)
				}
			}
			all = filtered
		}
		if len(all) == 0 {
			return nil, fmt.Errorf("没有达到最低下载速度 %.2f MB/s 的 IP", s.cfg.MinSpeed)
		}
	}

	if s.cfg.Rank != "" && s.cfg.Rank != "latency" && (!s.cfg.SpeedTest || opts.SkipSpeed) {
		s.log.Warnf("排序依据为 %s，但下载测速未开启，将退化为延迟优先", s.cfg.Rank)
	}
	rankResults(all, s.cfg.Rank)
	if len(all) > s.cfg.IPNum {
		all = all[:s.cfg.IPNum]
	}
	for i := range all {
		all[i].Port = s.cfg.Port
		all[i].CheckedAt = time.Now().Format("2006-01-02 15:04:05")
	}
	report(Progress{Phase: "完成", Done: len(items), Total: len(items), Valid: len(all)})
	return all, nil
}

// 综合得分的权重：延迟 60%，下载速度 40%。
const (
	scoreDelayWeight = 0.6
	scoreSpeedWeight = 0.4
)

// rankResults 按配置的排序依据重排结果。
func rankResults(all []model.Result, mode string) {
	switch mode {
	case "speed":
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].SpeedMBps != all[j].SpeedMBps {
				return all[i].SpeedMBps > all[j].SpeedMBps
			}
			return all[i].DelayMs < all[j].DelayMs
		})
	case "score":
		maxDelay := 1
		maxSpeed := 0.0
		for _, r := range all {
			if r.DelayMs > maxDelay {
				maxDelay = r.DelayMs
			}
			if r.SpeedMBps > maxSpeed {
				maxSpeed = r.SpeedMBps
			}
		}
		score := func(r model.Result) float64 {
			delayScore := 1 - float64(r.DelayMs)/float64(maxDelay)
			speedScore := 0.0
			if maxSpeed > 0 {
				speedScore = r.SpeedMBps / maxSpeed
			}
			return scoreDelayWeight*delayScore + scoreSpeedWeight*speedScore
		}
		sort.SliceStable(all, func(i, j int) bool {
			si, sj := score(all[i]), score(all[j])
			if si != sj {
				return si > sj
			}
			if all[i].DelayMs != all[j].DelayMs {
				return all[i].DelayMs < all[j].DelayMs
			}
			return all[i].SpeedMBps > all[j].SpeedMBps
		})
	default: // latency
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].DelayMs != all[j].DelayMs {
				return all[i].DelayMs < all[j].DelayMs
			}
			return all[i].SpeedMBps > all[j].SpeedMBps
		})
	}
}

func (s *Scanner) candidates(ctx context.Context) ([]iputil.Item, error) {
	port := s.cfg.Port
	if port <= 0 {
		port = 443
	}
	if s.cfg.Source == "file" && strings.TrimSpace(s.cfg.IPFile) != "" {
		f, err := openFile(s.cfg.IPFile)
		if err != nil {
			return nil, fmt.Errorf("打开 IP 列表失败: %w", err)
		}
		defer f.Close()
		items, err := iputil.ParseList(f, port)
		if err != nil {
			return nil, err
		}
		return s.sampleItems(items), nil
	}

	v6 := s.cfg.IPVersion == 6
	cache := ""
	if s.dir != "" {
		name := "cidrs-v4.txt"
		if v6 {
			name = "cidrs-v6.txt"
		}
		cache = s.dir + "/" + name
	}
	cidrs, ferr := iputil.FetchOfficial(ctx, v6, cache)
	if ferr != nil {
		s.log.Warnf("%v", ferr)
	}
	if len(cidrs) == 0 {
		return nil, fmt.Errorf("没有可用的 Cloudflare IP 段")
	}
	if !s.cfg.Random {
		var items []iputil.Item
		for _, c := range cidrs {
			expanded, err := iputil.ExpandCIDR(c, 200000)
			if err != nil {
				s.log.Warnf("%v", err)
				continue
			}
			for _, ip := range expanded {
				items = append(items, iputil.Item{IP: ip, Port: port})
			}
			if len(items) >= 200000 {
				break
			}
		}
		return s.sampleItems(items), nil
	}
	ips := iputil.Sample(cidrs, s.cfg.Sample, s.rnd)
	items := make([]iputil.Item, 0, len(ips))
	for _, ip := range ips {
		items = append(items, iputil.Item{IP: ip, Port: port})
	}
	return items, nil
}

func (s *Scanner) sampleItems(items []iputil.Item) []iputil.Item {
	if s.cfg.Random && len(items) > s.cfg.Sample {
		s.rnd.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		items = items[:s.cfg.Sample]
	}
	return items
}

func (s *Scanner) probe(ctx context.Context, item iputil.Item) (model.Result, bool) {
	start := time.Now()
	timeout := time.Duration(s.cfg.Timeout) * time.Millisecond
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	host, reqPath := splitDomain(s.cfg.Domain)
	addr := item.Addr()
	var conn net.Conn
	var err error
	d := &net.Dialer{}
	if s.cfg.TLS {
		td := &tls.Dialer{
			NetDialer: d,
			Config: &tls.Config{
				ServerName:         host,
				InsecureSkipVerify: true, // 仅用于测速，不校验证书
				NextProtos:         []string{"http/1.1"},
				MinVersion:         tls.VersionTLS12,
			},
		}
		conn, err = td.DialContext(dialCtx, "tcp", addr)
	} else {
		conn, err = d.DialContext(dialCtx, "tcp", addr)
	}
	if err != nil {
		return model.Result{}, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: Mozilla/5.0 (cfnat-cross)\r\nAccept: */*\r\nCache-Control: no-cache\r\nConnection: close\r\n\r\n", reqPath, host)
	if _, err := io.WriteString(conn, req); err != nil {
		return model.Result{}, false
	}
	br := bufio.NewReaderSize(conn, 4096)
	httpReq := &http.Request{Method: http.MethodGet}
	resp, err := http.ReadResponse(br, httpReq)
	if err != nil {
		return model.Result{}, false
	}
	delay := int(time.Since(start).Milliseconds())
	code := resp.StatusCode
	colo := parseColo(resp.Header.Get("Cf-Ray"))
	_ = resp.Body.Close()

	if s.cfg.Code > 0 && code != s.cfg.Code {
		return model.Result{}, false
	}
	if delay <= 0 {
		delay = 1
	}
	if s.cfg.Delay > 0 && delay > s.cfg.Delay {
		return model.Result{}, false
	}
	if colos := s.cfg.Colo; strings.TrimSpace(colos) != "" {
		if colo == "" || !coloMatch(colo, colos) {
			return model.Result{}, false
		}
	}
	return model.Result{
		IP:      item.IP,
		Port:    item.Port,
		Colo:    colo,
		DelayMs: delay,
		Code:    code,
		Source:  s.cfg.Source,
	}, true
}

func (s *Scanner) speedTest(ctx context.Context, list []model.Result, onDone func(int)) {
	targets := s.speedTargets()
	if len(targets) == 0 {
		s.log.Warnf("下载测速地址无效: %q", s.cfg.SpeedURL)
		return
	}

	workers := 4
	if workers > len(list) {
		workers = len(list)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	var done atomic.Int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				speed := s.downloadSpeed(ctx, list[idx].IP, targets)
				list[idx].SpeedMBps = speed
				if onDone != nil {
					onDone(int(done.Add(1)))
				}
			}
		}()
	}
	for i := range list {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()
}

type speedTarget struct {
	host string
	port int
	path string
	tls  bool
}

func (s *Scanner) speedTargets() []speedTarget {
	urls := []string{
		s.cfg.SpeedURL,
		"https://www.cloudflare.com/",
		"https://cloudflaremirrors.com/archlinux/iso/latest/archlinux-x86_64.iso",
	}
	seen := map[string]bool{}
	out := make([]speedTarget, 0, len(urls))
	for _, raw := range urls {
		raw = strings.TrimSpace(raw)
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			continue
		}
		port := 443
		if u.Port() != "" {
			if n, err := strconv.Atoi(u.Port()); err == nil {
				port = n
			}
		} else if u.Scheme == "http" {
			port = 80
		}
		out = append(out, speedTarget{host: u.Hostname(), port: port, path: u.RequestURI(), tls: u.Scheme == "https"})
	}
	return out
}

func (s *Scanner) downloadSpeed(ctx context.Context, ip string, targets []speedTarget) float64 {
	for _, t := range targets {
		speed, ok := s.downloadOne(ctx, ip, t)
		if ok {
			return speed
		}
	}
	return 0
}

func (s *Scanner) downloadOne(ctx context.Context, ip string, t speedTarget) (float64, bool) {
	timeout := time.Duration(s.cfg.Timeout) * time.Millisecond
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addr := net.JoinHostPort(ip, strconv.Itoa(t.port))
	d := &net.Dialer{}
	var conn net.Conn
	var err error
	if t.tls {
		td := &tls.Dialer{
			NetDialer: d,
			Config: &tls.Config{
				ServerName:         t.host,
				InsecureSkipVerify: true,
				NextProtos:         []string{"http/1.1"},
				MinVersion:         tls.VersionTLS12,
			},
		}
		conn, err = td.DialContext(dialCtx, "tcp", addr)
	} else {
		conn, err = d.DialContext(dialCtx, "tcp", addr)
	}
	if err != nil {
		s.log.Debugf("测速连接 %s 失败: %v", addr, err)
		return 0, false
	}
	defer conn.Close()
	dur := time.Duration(s.cfg.SpeedTime) * time.Second
	if dur <= 0 {
		dur = 5 * time.Second
	}
	_ = conn.SetDeadline(time.Now().Add(dur + 5*time.Second))
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: Mozilla/5.0 (cfnat-cross)\r\nAccept: */*\r\nConnection: close\r\n\r\n", t.path, t.host)
	if _, err := io.WriteString(conn, req); err != nil {
		s.log.Debugf("测速写请求 %s 失败: %v", addr, err)
		return 0, false
	}
	br := bufio.NewReaderSize(conn, 32*1024)
	httpReq := &http.Request{Method: http.MethodGet}
	resp, err := http.ReadResponse(br, httpReq)
	if err != nil {
		s.log.Debugf("测速读响应 %s 失败: %v", addr, err)
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		s.log.Debugf("测速状态码异常 %s (%s): %d", addr, t.host, resp.StatusCode)
		return 0, false
	}

	start := time.Now()
	_ = conn.SetReadDeadline(start.Add(dur))
	var total int64
	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		total += int64(n)
		if err != nil {
			break
		}
		if time.Since(start) >= dur {
			break
		}
	}
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 || total <= 0 {
		s.log.Debugf("测速 %s 无数据：%d 字节，%.2fs", addr, total, elapsed)
		return 0, false
	}
	speed := float64(total) / elapsed / 1000 / 1000
	s.log.Debugf("测速 %s (%s)：%d 字节，%.2fs，%.2f MB/s", addr, t.host, total, elapsed, speed)
	return speed, true
}

func splitDomain(d string) (host, path string) {
	d = strings.TrimSpace(d)
	if d == "" {
		return "cloudflaremirrors.com", "/debian"
	}
	if strings.Contains(d, "://") {
		if u, err := url.Parse(d); err == nil {
			p := u.RequestURI()
			if p == "" {
				p = "/"
			}
			return u.Hostname(), p
		}
	}
	if i := strings.IndexByte(d, '/'); i >= 0 {
		host, path = d[:i], d[i:]
	} else {
		host, path = d, "/"
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if path == "" {
		path = "/"
	}
	return host, path
}

func parseColo(cfRay string) string {
	cfRay = strings.TrimSpace(cfRay)
	if cfRay == "" {
		return ""
	}
	if i := strings.LastIndexByte(cfRay, '-'); i >= 0 && i < len(cfRay)-1 {
		return strings.ToUpper(cfRay[i+1:])
	}
	return ""
}

func coloMatch(colo, list string) bool {
	for _, p := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(p), colo) {
			return true
		}
	}
	return false
}

// WriteCSV 把结果写成 CSV。
func WriteCSV(w io.Writer, results []model.Result) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"IP", "端口", "数据中心", "延迟(ms)", "下载速度(MB/s)", "状态码", "测速时间"})
	for _, r := range results {
		_ = cw.Write([]string{
			r.IP,
			strconv.Itoa(r.Port),
			r.Colo,
			strconv.Itoa(r.DelayMs),
			fmt.Sprintf("%.2f", r.SpeedMBps),
			strconv.Itoa(r.Code),
			r.CheckedAt,
		})
	}
	cw.Flush()
	return cw.Error()
}
