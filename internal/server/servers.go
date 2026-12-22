package server

import (
	"fmt"
	"net"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

// Ports 端口分配结果
type Ports struct {
	HTTP  int
	HTTPS int
	SSH   int
	Git   int
}

// Servers 所有本地监听服务
type Servers struct {
	Ports   Ports
	httpLn  net.Listener
	tlsSrv  *TlsServer
	stopCh  chan struct{}
}

// GetAvailablePort 从指定端口开始寻找可用TCP端口
func GetAvailablePort(minPort int) int {
	for port := minPort; port < 65535; port++ {
		if CanListenTCP(port) {
			return port
		}
	}
	return minPort
}

// CanListenTCP 测试端口是否可监听
func CanListenTCP(port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
		if err != nil {
			return false
		}
		ln.Close()
	}
	return true
}

// StartServers 启动全部服务
// sslEnabled 表示是否启用TLS（443）
func StartServers(ports Ports, cfg *config.Config, certs *cert.Service, resolver ReverseResolver, stats *stats.Stats) (*Servers, error) {
	s := &Servers{
		Ports:  ports,
		stopCh: make(chan struct{}),
	}
	statsSource = stats

	// HTTPS（443）
	tlsSrv := NewTlsServer(cfg, certs, resolver)
	s.tlsSrv = tlsSrv
	go tlsSrv.ListenAndServeTLS(ports.HTTPS)
	// HTTP（80）
	go s.listenHTTP(ports.HTTP, cfg, resolver)
	// SSH（22）
	go NewTcpProxy(resolver).Serve(ports.SSH, "github.com", 22)
	// Git（9418）
	go NewTcpProxy(resolver).Serve(ports.Git, "github.com", 9418)
	return s, nil
}

// Stop 停止所有服务
func (s *Servers) Stop() {
	if s.stopCh != nil {
		select {
		case <-s.stopCh:
		default:
			close(s.stopCh)
		}
	}
}
