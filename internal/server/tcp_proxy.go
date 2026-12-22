package server

import (
	"io"
	"net"
	"time"
)

// TcpProxy TCP 反向代理
type TcpProxy struct {
	resolver ReverseResolver
}

// NewTcpProxy 创建 TCP 反向代理
func NewTcpProxy(resolver ReverseResolver) *TcpProxy {
	return &TcpProxy{resolver: resolver}
}

// Serve 监听端口并转发到目标
func (p *TcpProxy) Serve(localPort int, targetHost string, targetPort int) {
	address := net.JoinHostPort("127.0.0.1", intToStr(localPort))
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return
	}
	for {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		go p.handleConn(conn, targetHost, targetPort)
	}
}

// handleConn 单连接转发
func (p *TcpProxy) handleConn(conn net.Conn, host string, port int) {
	addresses := p.resolver.Resolve(host, port)
	var upstream net.Conn
	for _, addr := range addresses {
		c, dialErr := net.DialTimeout("tcp",
			net.JoinHostPort(addr.String(), intToStr(port)), 10*time.Second)
		if dialErr != nil {
			continue
		}
		upstream = c
		break
	}
	if upstream == nil {
		conn.Close()
		return
	}
	go io.Copy(conn, upstream)
	go io.Copy(upstream, conn)
	conn.Close()
}
