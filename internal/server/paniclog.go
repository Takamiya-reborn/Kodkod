package server

import (
	"log"
	"os"
)

// fileErrorLogger net/http panic写文件(定位崩溃)
var fileErrorLogger = log.New(panicWriter(), "", log.LstdFlags)

func panicWriter() *os.File {
	f, _ := os.OpenFile("http_panic.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	return f
}
