package server

import (
	stdlog "log"

	"github.com/Takamiya-reborn/kodkod/internal/log"
)

// httpErrorLogger net/http错误转发内存日志
var httpErrorLogger = stdlog.New(httpErrorWriter{}, "", stdlog.LstdFlags)

// httpErrorWriter 适配stdlog到内存日志
type httpErrorWriter struct{}

func (httpErrorWriter) Write(p []byte) (int, error) {
	log.Error("net/http: %s", string(p))
	return len(p), nil
}
