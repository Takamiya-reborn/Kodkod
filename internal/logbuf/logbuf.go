package logbuf

import (
	"sync"
	"time"

)

// LogLine 是一条日志记录，ID 单调递增用于增量拉取。
type LogLine struct {
	ID   int64  `json:"id"`
	T    string `json:"t"`
	Line string `json:"line"`
}

// LogRing 是有环缓冲，实现 io.Writer 直接挂在 log 包后面。
type LogRing struct {
	mu   sync.Mutex
	buf  []LogLine
	next int64
	cap  int
}

func NewLogRing(capacity int) *LogRing {
	return &LogRing{buf: make([]LogLine, 0, capacity), cap: capacity}
}

func (r *LogRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, raw := range splitLines(string(p)) {
		r.next++
		r.buf = append(r.buf, LogLine{ID: r.next, T: time.Now().Format("15:04:05"), Line: raw})
		if len(r.buf) > r.cap {
			r.buf = r.buf[len(r.buf)-r.cap:]
		}
	}
	return len(p), nil
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			line := s[start:i]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			if line != "" {
				out = append(out, line)
			}
			start = i + 1
		}
	}
	if start < len(s) && s[start:] != "" {
		out = append(out, s[start:])
	}
	return out
}

// After 返回 ID 大于 after 的日志。
func (r *LogRing) After(after int64) []LogLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []LogLine
	for _, l := range r.buf {
		if l.ID > after {
			out = append(out, l)
		}
	}
	return out
}

