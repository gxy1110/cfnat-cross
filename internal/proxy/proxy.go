// Package proxy 实现 cfnat 同款的 TCP 转发：监听本地端口，把连接转发到当前最优 IP。
package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"cfnat-cross/internal/config"
	"cfnat-cross/internal/logx"
	"cfnat-cross/internal/pool"
)

// Stats 是转发服务的实时统计。
type Stats struct {
	Running   bool      `json:"running"`
	Addr      string    `json:"addr"`
	Active    int64     `json:"active"`
	Total     int64     `json:"total"`
	Failed    int64     `json:"failed"`
	BytesUp   int64     `json:"bytes_up"`
	BytesDown int64     `json:"bytes_down"`
	StartedAt time.Time `json:"started_at"`
	LastError string    `json:"last_error"`
	PoolSize  int       `json:"pool_size"`
	Strategy  string    `json:"strategy"`
}

// Proxy 是 TCP 转发服务。
type Proxy struct {
	log  *logx.Logger
	pool *pool.Pool

	mu      sync.Mutex
	ln      net.Listener
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	cfg     config.ServeConfig
	started time.Time
	lastErr string

	active    atomic.Int64
	total     atomic.Int64
	failed    atomic.Int64
	bytesUp   atomic.Int64
	bytesDown atomic.Int64
}

// New 创建转发服务。
func New(p *pool.Pool, log *logx.Logger) *Proxy {
	return &Proxy{pool: p, log: log}
}

// Start 启动监听；重复调用会先停止旧实例。
func (p *Proxy) Start(cfg config.ServeConfig) error {
	p.Stop()
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		p.setErr(err.Error())
		return fmt.Errorf("监听 %s 失败: %w", cfg.Addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.ln = ln
	p.cancel = cancel
	p.cfg = cfg
	p.started = time.Now()
	p.lastErr = ""
	p.bytesUp.Store(0)
	p.bytesDown.Store(0)
	p.total.Store(0)
	p.failed.Store(0)
	p.mu.Unlock()

	p.wg.Add(2)
	go p.acceptLoop(ctx, ln, cfg)
	go p.janitor(ctx)
	p.log.Infof("转发服务已启动：%s → 最优 IP 池（%d 个，策略 %s）", cfg.Addr, p.pool.Len(), cfg.Strategy)
	return nil
}

// Stop 停止监听并等待连接结束（最多 3 秒）。
func (p *Proxy) Stop() {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	if p.ln != nil {
		_ = p.ln.Close()
	}
	p.ln = nil
	p.cancel = nil
	p.mu.Unlock()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

func (p *Proxy) acceptLoop(ctx context.Context, ln net.Listener, cfg config.ServeConfig) {
	defer p.wg.Done()
	var sem chan struct{}
	if cfg.MaxConns > 0 {
		sem = make(chan struct{}, cfg.MaxConns)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			p.log.Debugf("accept 失败: %v", err)
			continue
		}
		if sem != nil {
			select {
			case sem <- struct{}{}:
			default:
				p.failed.Add(1)
				_ = conn.Close()
				continue
			}
		}
		p.wg.Add(1)
		go func(c net.Conn) {
			defer p.wg.Done()
			if sem != nil {
				defer func() { <-sem }()
			}
			p.handle(ctx, c, cfg)
		}(conn)
	}
}

func (p *Proxy) handle(ctx context.Context, client net.Conn, cfg config.ServeConfig) {
	p.total.Add(1)
	p.active.Add(1)
	defer p.active.Add(-1)
	defer client.Close()
	if tc, ok := client.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}

	exclude := make(map[string]struct{}, cfg.Retries+1)
	var upstream net.Conn
	for attempt := 0; attempt <= cfg.Retries; attempt++ {
		lease, ok := p.pool.Pick(exclude)
		if !ok {
			break
		}
		res := lease.Result()
		exclude[res.IP] = struct{}{}
		d := net.Dialer{Timeout: time.Duration(cfg.DialTimeout) * time.Millisecond}
		conn, err := d.DialContext(ctx, "tcp", res.Addr())
		if err != nil {
			lease.Done(false)
			p.failed.Add(1)
			p.log.Debugf("连接 %s 失败: %v", res.Addr(), err)
			continue
		}
		lease.Done(true)
		upstream = conn
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		break
	}
	if upstream == nil {
		p.failed.Add(1)
		return
	}
	defer upstream.Close()

	idle := time.Duration(cfg.IdleTimeout) * time.Second
	if idle <= 0 {
		idle = 300 * time.Second
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n := pipe(upstream, client, idle)
		p.bytesUp.Add(n)
		closeWrite(upstream)
	}()
	go func() {
		defer wg.Done()
		n := pipe(client, upstream, idle)
		p.bytesDown.Add(n)
		closeWrite(client)
	}()
	wg.Wait()
}

func (p *Proxy) janitor(ctx context.Context) {
	defer p.wg.Done()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n := p.pool.Prune(5)
			if n == 0 {
				p.log.Warnf("IP 池已空，等待下一轮优选")
			}
		}
	}
}

// Stats 返回当前统计。
func (p *Proxy) Stats() Stats {
	p.mu.Lock()
	running := p.ln != nil
	addr := p.cfg.Addr
	strategy := p.cfg.Strategy
	started := p.started
	lastErr := p.lastErr
	p.mu.Unlock()
	return Stats{
		Running:   running,
		Addr:      addr,
		Active:    p.active.Load(),
		Total:     p.total.Load(),
		Failed:    p.failed.Load(),
		BytesUp:   p.bytesUp.Load(),
		BytesDown: p.bytesDown.Load(),
		StartedAt: started,
		LastError: lastErr,
		PoolSize:  p.pool.Len(),
		Strategy:  strategy,
	}
}

func (p *Proxy) setErr(s string) {
	p.mu.Lock()
	p.lastErr = s
	p.mu.Unlock()
}

func pipe(dst, src net.Conn, idle time.Duration) int64 {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		_ = src.SetReadDeadline(time.Now().Add(idle))
		n, rerr := src.Read(buf)
		if n > 0 {
			_ = dst.SetWriteDeadline(time.Now().Add(idle))
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return total
			}
			total += int64(n)
		}
		if rerr != nil {
			return total
		}
	}
}

func closeWrite(c net.Conn) {
	type closeWriter interface{ CloseWrite() error }
	if cw, ok := c.(closeWriter); ok {
		_ = cw.CloseWrite()
	}
}

// CheckPort 检查端口是否已被占用，供启动前提示使用。
func CheckPort(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}
