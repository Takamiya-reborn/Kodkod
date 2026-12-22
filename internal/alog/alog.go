package alog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Logger 轮转日志：控制台 + 按日分片的文件 + 内存环形缓冲
type Logger struct {
	mu       sync.Mutex
	ring     []Line
	capacity int
	file     *os.File
	fileDate string
	dir      string
}

// Line 一条日志
type Line struct {
	Time  time.Time
	Level string
	Text  string
}

var defaultLogger = New("logs")

// New 创建日志器
func New(dir string) *Logger {
	return &Logger{
		ring:     make([]Line, 0, 1000),
		capacity: 1000,
		dir:      dir,
	}
}

// SetLevel 获取当前时间戳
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
	l.writeConsole(line)
	l.writeFilePath(line)
	l.mu.Unlock()
}

// writeConsole 写入标准输出
func (l *Logger) writeConsole(line Line) {
	fmt.Fprintf(os.Stdout, "%s [%s] %s\n",
		line.Time.Format("2006-01-02T15:04:05.999Z07:00"),
		line.Level,
		line.Text)
}

// writeFilePath 写入按日轮转的日志文件
func (l *Logger) writeFilePath(line Line) {
	date := line.Time.Format("20060102")
	if l.file == nil || date != l.fileDate {
		if l.file != nil {
			l.file.Close()
		}
		os.MkdirAll(l.dir, 0755)
		path := filepath.Join(l.dir, "kodkod-"+date+".log")
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			return
		}
		l.file = file
		l.fileDate = date
	}
	fmt.Fprintf(l.file, "%s [%s] %s\n",
		line.Time.Format("2006-01-02T15:04:05.999Z07:00"),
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

// Close 关闭日志文件
func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

// 默认日志器的便捷函数
func Info(format string, args ...any)  { defaultLogger.Log("info", format, args...) }
func Warn(format string, args ...any)  { defaultLogger.Log("warn", format, args...) }
func Error(format string, args ...any) { defaultLogger.Log("error", format, args...) }
func Debug(format string, args ...any) { defaultLogger.Log("debug", format, args...) }

// Default 获取默认日志器
func Default() *Logger { return defaultLogger }
