// Package logx 提供带环形缓冲、可订阅的并发安全日志。
package logx

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Line 是一条日志。
type Line struct {
	Seq   int64  `json:"seq"`
	Time  string `json:"time"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// Logger 同时把日志写到标准错误、可选文件和内存环形缓冲区。
type Logger struct {
	mu      sync.RWMutex
	ring    []Line
	max     int
	seq     int64
	subs    map[int]chan Line
	subSeq  int
	file    *os.File
	verbose bool
}

// New 创建日志器；max 为环形缓冲最多保留的行数。
func New(max int, filePath string, verbose bool) *Logger {
	if max <= 0 {
		max = 500
	}
	l := &Logger{
		ring:    make([]Line, 0, max),
		max:     max,
		subs:    make(map[int]chan Line),
		verbose: verbose,
	}
	if filePath != "" {
		_ = os.MkdirAll(filepath.Dir(filePath), 0o755)
		f, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			l.file = f
		}
	}
	return l
}

// Close 关闭日志文件。
func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	for id, ch := range l.subs {
		close(ch)
		delete(l.subs, id)
	}
}

func (l *Logger) write(level, text string) {
	now := time.Now()
	line := Line{Time: now.Format("2006-01-02 15:04:05"), Level: level, Text: text}
	line.Seq = atomic.AddInt64(&l.seq, 1)

	out := fmt.Sprintf("%s [%s] %s\n", line.Time, level, text)
	fmt.Fprint(os.Stderr, out)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_, _ = l.file.WriteString(out)
	}
	l.ring = append(l.ring, line)
	if len(l.ring) > l.max {
		l.ring = l.ring[len(l.ring)-l.max:]
	}
	for _, ch := range l.subs {
		select {
		case ch <- line:
		default:
			// 订阅者慢时丢弃，避免阻塞业务。
		}
	}
}

// Infof 记录普通日志。
func (l *Logger) Infof(format string, args ...any) { l.write("INFO", fmt.Sprintf(format, args...)) }

// Warnf 记录警告日志。
func (l *Logger) Warnf(format string, args ...any) { l.write("WARN", fmt.Sprintf(format, args...)) }

// Errorf 记录错误日志。
func (l *Logger) Errorf(format string, args ...any) { l.write("ERROR", fmt.Sprintf(format, args...)) }

// Debugf 仅在开启详细日志时记录。
func (l *Logger) Debugf(format string, args ...any) {
	if l.verbose {
		l.write("DEBUG", fmt.Sprintf(format, args...))
	}
}

// Snapshot 返回序号大于 since 的日志行，以及当前最大序号。
func (l *Logger) Snapshot(since int64) ([]Line, int64) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Line, 0, 64)
	for _, line := range l.ring {
		if line.Seq > since {
			out = append(out, line)
		}
	}
	return out, atomic.LoadInt64(&l.seq)
}

// Subscribe 订阅实时日志；取消函数可重复调用。
func (l *Logger) Subscribe() (<-chan Line, func()) {
	ch := make(chan Line, 128)
	l.mu.Lock()
	id := l.subSeq
	l.subSeq++
	l.subs[id] = ch
	l.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			l.mu.Lock()
			if c, ok := l.subs[id]; ok {
				delete(l.subs, id)
				close(c)
			}
			l.mu.Unlock()
		})
	}
	return ch, cancel
}
