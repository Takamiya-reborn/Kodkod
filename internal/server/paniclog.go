package server

import (
	stdlog "log"

	"github.com/Takamiya-reborn/kodkod/internal/log"
)

// httpErrorLogger net/http内部错误/panic转发到内存日志(UI日志页可见,零文件)
var httpErrorLogger = stdlog.New(httpErrorWriter{}, "", stdlog.LstdFlags)

// httpErrorWriter 适配stdlib log到内存日志器
type httpErrorWriter struct{}

func (httpErrorWriter) Write(p []byte) (int, error) {
	log.Error("net/http: %s", string(p))
	return len(p), nil
}
