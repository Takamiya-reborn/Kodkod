package engine

import (
	"net"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/dns"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/server"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
	"github.com/Takamiya-reborn/kodkod/internal/sysnet"
)

// Engine 引擎生命周期
type Engine struct {
	mu        sync.Mutex
	running   bool
	cfg       *config.Config
	resolver  *dns.DomainResolver
	certs     cert.Service
	servers   *server.Server
	statsInst stats.Stats
}

// New 引擎构造
func New() *Engine {
	return &Engine{}
}

// defaultEngine 单例
var defaultEngine = New()

// Default 获取单例
func Default() *Engine { return defaultEngine }

// Start 启动全部
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()

	log.Info("engine starting...")
	loaded, cfgErr := config.Load(config.AppFS(), "config.json")
	if cfgErr != nil {
		return cfgErr
	}
	e.cfg = loaded.Build()
	log.Info("config loaded: proxyPort=%d domains=%d", e.cfg.HTTPProxyPort, len(e.cfg.GetDomainPatterns()))

	// 解析器(DoH+TCP备用)
	fallbacks := make([]*net.UDPAddr, 0)
	for _, fb := range e.cfg.GetFallbackEndpoints() {
		fallbacks = append(fallbacks, &net.UDPAddr{IP: fb.IP, Port: fb.Port})
	}
	client := dns.NewDnsClient(fallbacks)
	ipService := dns.NewIPAddressService(client)
	e.resolver = dns.NewDomainResolver(ipService, "")
	go runTestSpeed(e.resolver)

	// 证书(内存生成+安装)
	certService := &cert.Service{}
	if err := certService.Start(); err != nil {
		log.Warn("cert init failed: %v", err)
	}
	// CA已在信任根则跳过; 缺失则弹UAC子进程安装(仅一次)
	if certService.IsInstalled() {
		log.Info("ca already trusted")
	} else {
		log.Info("requesting CA install (UAC)")
		if err := elevateInstallCert(); err != nil {
			log.Warn("CA install request failed: %v", err)
		}
	}

	// 系统代理接管(含Clash冲突警告)
	if conflict := sysnet.TakeOver(e.cfg.HTTPProxyPort); conflict {
		log.Warn("系统代理已被其他软件占用(如Clash), kodkod接管后退出时恢复")
	}
	sysnet.SetGitProxy(e.cfg.HTTPProxyPort)

	// 代理服务器
	e.servers = server.Start(e.cfg.HTTPProxyPort, e.cfg, certService, e.resolver, &e.statsInst)
	e.running = true
	return nil
}

// runTestSpeed 测速循环
func runTestSpeed(resolver *dns.DomainResolver) {
	for {
		time.Sleep(1 * time.Second)
		resolver.TestSpeed()
	}
}

// Stop 停止并恢复系统设置
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running == false {
		return
	}
	sysnet.Restore()
	sysnet.RestoreGitProxy()
	cert.RemoveCA("Kodkod")
	e.running = false
}

// StatsSummary 统计
func (e *Engine) StatsSummary() stats.Statistics {
	return e.statsInst.GetFlowStatistics()
}

// elevateInstallCert 弹UAC子进程安装证书
func elevateInstallCert() error {
	return cert.ElevateInstallCert()
}
