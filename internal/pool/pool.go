// Package pool 管理可用 IP 池，为转发代理提供负载均衡与故障剔除。
package pool

import (
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"cfnat-cross/internal/model"
)

type entry struct {
	res       model.Result
	active    atomic.Int64
	fails     int
	failUntil time.Time
}

// Lease 是一次 IP 租用，Done 时必须归还。
type Lease struct {
	p    *Pool
	e    *entry
	once sync.Once
}

// Result 返回租用的 IP。
func (l *Lease) Result() model.Result { return l.e.res }

// Done 归还租用；ok=false 表示连接失败，会短暂降低该 IP 的优先级。
func (l *Lease) Done(ok bool) {
	l.once.Do(func() {
		l.e.active.Add(-1)
		l.p.mu.Lock()
		defer l.p.mu.Unlock()
		if ok {
			l.e.fails = 0
			l.e.failUntil = time.Time{}
		} else {
			l.e.fails++
			backoff := time.Duration(l.e.fails*l.e.fails) * 5 * time.Second
			if backoff > 5*time.Minute {
				backoff = 5 * time.Minute
			}
			l.e.failUntil = time.Now().Add(backoff)
		}
	})
}

// Pool 是并发安全的 IP 池。
type Pool struct {
	mu       sync.Mutex
	entries  []*entry
	strategy string
	rr       uint64
	updated  time.Time
}

// New 创建 IP 池。
func New(strategy string) *Pool {
	if strategy == "" {
		strategy = "least-conn"
	}
	return &Pool{strategy: strategy}
}

// Replace 用新一轮结果替换 IP 池。
func (p *Pool) Replace(results []model.Result) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// 复用同 IP 的 entry，保证正在传输的连接持有的 lease 仍然有效。
	old := make(map[string]*entry, len(p.entries))
	for _, e := range p.entries {
		old[e.res.IP] = e
	}
	entries := make([]*entry, 0, len(results))
	for _, r := range results {
		e, ok := old[r.IP]
		if !ok {
			e = &entry{}
		}
		e.res = r
		e.fails = 0
		e.failUntil = time.Time{}
		entries = append(entries, e)
	}
	p.entries = entries
	p.updated = time.Now()
}

// SetStrategy 动态切换调度策略。
func (p *Pool) SetStrategy(s string) {
	p.mu.Lock()
	p.strategy = s
	p.mu.Unlock()
}

// Len 返回池中 IP 数量。
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

// Updated 返回池的更新时间。
func (p *Pool) Updated() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.updated
}

// List 返回当前池中的结果副本（按池内顺序）。
func (p *Pool) List() []model.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]model.Result, 0, len(p.entries))
	for _, e := range p.entries {
		out = append(out, e.res)
	}
	return out
}

// Stats 返回每个 IP 的活跃连接数。
func (p *Pool) Stats() map[string]int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]int64, len(p.entries))
	for _, e := range p.entries {
		out[e.res.IP] = e.active.Load()
	}
	return out
}

// Pick 选择一个 IP；exclude 用于同一次连接内的重试去重。
func (p *Pool) Pick(exclude map[string]struct{}) (*Lease, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.entries) == 0 {
		return nil, false
	}
	now := time.Now()
	candidates := make([]*entry, 0, len(p.entries))
	for _, e := range p.entries {
		if _, bad := exclude[e.res.IP]; bad {
			continue
		}
		if !e.failUntil.IsZero() && now.Before(e.failUntil) {
			continue
		}
		candidates = append(candidates, e)
	}
	if len(candidates) == 0 {
		// 全部处于失败冷却：退化为按排除条件选，保证有网可用。
		for _, e := range p.entries {
			if _, bad := exclude[e.res.IP]; !bad {
				candidates = append(candidates, e)
			}
		}
	}
	if len(candidates) == 0 {
		return nil, false
	}

	var chosen *entry
	switch p.strategy {
	case "round-robin":
		p.rr++
		chosen = candidates[int(p.rr)%len(candidates)]
	case "random":
		chosen = candidates[rand.Intn(len(candidates))]
	default: // least-conn
		chosen = candidates[0]
		for _, c := range candidates[1:] {
			ca, cb := c.active.Load(), chosen.active.Load()
			if ca < cb || (ca == cb && c.res.DelayMs < chosen.res.DelayMs) {
				chosen = c
			}
		}
	}
	chosen.active.Add(1)
	return &Lease{p: p, e: chosen}, true
}

// Prune 移除连续失败过多的 IP，返回剩余数量。
func (p *Pool) Prune(maxFails int) int {
	if maxFails <= 0 {
		maxFails = 5
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := p.entries[:0]
	for _, e := range p.entries {
		if e.fails < maxFails || e.active.Load() > 0 {
			kept = append(kept, e)
		}
	}
	p.entries = kept
	return len(p.entries)
}

// SortByDelay 对池内顺序按延迟排序。
func (p *Pool) SortByDelay() {
	p.mu.Lock()
	defer p.mu.Unlock()
	sort.SliceStable(p.entries, func(i, j int) bool {
		return p.entries[i].res.DelayMs < p.entries[j].res.DelayMs
	})
}
