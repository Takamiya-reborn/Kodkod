package log

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Logger 内存环形缓冲日志（UI读取），无文件输出
// 纯绿色：磁盘零日志文件
type Logger struct {
	mu       sync.Mutex
	ring     []Line
	capacity int
}

// Line 一条日志
type Line struct {
	Time  time.Time
	Level string
	Text  string
}

// New 创建日志器
func New(dir string) *Logger {
	return &Logger{
		ring:     make([]Line, 0, 1000),
		capacity: 1000,
	}
}

// Log 记录一条日志
func (l *Logger) Log(level string, format string, args ...any) {
	now := time.Now()
	text := format
	if len(args) > 0 {
		text = fmt.Sprintf(format, args...)
	}
	line := Line{Time: now, Level: strings.ToUpper(level), Text: text}
	l.mu.Lock()
	l.ring = append(l.ring, line)
	if len(l.ring) > l.capacity {
		l.ring = l.ring[len(l.ring)-l.capacity:]
	}
	l.mu.Unlock()
	// 控制台输出（windowsgui 模式下不可见，开发时有用）
	fmt.Fprintf(os.Stdout, "%s [%s] %s\n",
		now.Format("2006-01-02T15:04:05.999"),
		line.Level,
		line.Text)
}

// Recent 获取最近 n 条日志
func (l *Logger) Recent(n int) []Line {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 {
		n = len(l.ring)
	}
	start := 0
	if len(l.ring) > n {
		start = len(l.ring) - n
	}
	result := make([]Line, 0, n)
	result = append(result, l.ring[start:]...)
	return result
}

// Default 获取默认日志器
func Default() *Logger { return defaultLogger }

// 便捷函数
func Info(format string, args ...any)  { defaultLogger.Log("info", format, args...) }
func Warn(format string, args ...any)	{ defaultLogger.Log("warn", format, args...) }
func Error(format string, args ...any)	{ defaultLogger.Log("error", format, args...) }
func Debug(format string, args ...any) { defaultLogger.Log("debug", format, args...) }

// defaultLogger 全局实例
var defaultLogger = New("")
