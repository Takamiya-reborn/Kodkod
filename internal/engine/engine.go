package engine

import (
	"fmt"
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
	mu         sync.Mutex
	running    bool
	tookOver   bool // 已接管系统代理(panic路径Stop时据此决定是否恢复)
	gitProxied bool // 已接管git代理
	cfg        *config.Config
	resolver   *dns.DomainResolver
	certs      *cert.Service
	servers    *server.Server
	statsInst  stats.Stats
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
	loaded, cfgErr := config.Load(config.AppFS())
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

	// 证书: 未信任时先试免提权安装(CurrentUser Root),不干净再弹UAC清理
	certService := &cert.Service{}
	e.certs = certService
	if err := certService.Start(); err != nil {
		log.Warn("cert init failed: %v", err)
	}
	if certService.IsInstalled() {
		log.Info("ca already trusted")
	} else {
		if err := certService.InstallCA(); err != nil {
			log.Warn("ca silent install failed: %v", err)
		}
		if certService.IsInstalled() {
			log.Info("ca installed")
		} else {
			// 本机存储仍有同名旧CA等残留,需提权安装清理
			log.Info("requesting CA install (UAC)")
			if err := elevateInstallCert(); err != nil {
				log.Warn("CA install request failed: %v", err)
			}
			go waitCAInstalled(certService)
		}
	}

	// 系统代理接管(含Clash冲突警告)
	if conflict := sysnet.TakeOver(e.cfg.HTTPProxyPort); conflict {
		log.Warn("系统代理已被其他软件占用(如Clash), kodkod接管后退出时恢复")
	}
	e.tookOver = true
	sysnet.SetGitProxy(e.cfg.HTTPProxyPort)
	e.gitProxied = true

	// 代理服务器
	e.servers = server.Start(e.cfg.HTTPProxyPort, e.cfg, certService, e.resolver, &e.statsInst)
	e.running = true
	return nil
}

// waitCAInstalled 后台等待UAC安装完成并报告结果
func waitCAInstalled(certService *cert.Service) {
	for i := 0; i < 60; i++ {
		time.Sleep(500 * time.Millisecond)
		if certService.IsInstalled() {
			log.Info("ca installed successfully")
			return
		}
	}
	log.Warn("CA安装未完成: MITM域名的HTTPS请求会被浏览器/git拒绝, 请重启程序并在UAC弹窗中确认")
}

// runTestSpeed 测速循环
func runTestSpeed(resolver *dns.DomainResolver) {
	for {
		time.Sleep(5 * time.Minute)
		resolver.TestSpeed()
	}
}

// Stop 停止并恢复系统设置
// CA保持信任不删除: CA持久化在LOCALAPPDATA,装一次即可,
// 退出弹"根证书存储"删除确认框违背无感设计,仅uninstall子命令清理证书
// 按接管标记恢复, Start中途panic(已接管但running未置位)也能正确恢复
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tookOver {
		sysnet.Restore()
		e.tookOver = false
	}
	if e.gitProxied {
		sysnet.RestoreGitProxy()
		e.gitProxied = false
	}
	e.running = false
}

// StatsSummary 统计
func (e *Engine) StatsSummary() stats.Statistics {
	return e.statsInst.GetFlowStatistics()
}

// SettingsInfo 设置页展示信息
type SettingsInfo struct {
	ProxyAddress string
	FallbackDns  []string
	DomainCount  int
	CATrusted    bool
}

// GetSettingsInfo 获取设置页信息(只读, 供UI展示)
func (e *Engine) GetSettingsInfo() SettingsInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := SettingsInfo{FallbackDns: []string{}}
	if e.cfg != nil {
		info.ProxyAddress = fmt.Sprintf("127.0.0.1:%d", e.cfg.HTTPProxyPort)
		info.FallbackDns = e.cfg.FallbackDns
		info.DomainCount = len(e.cfg.GetDomainPatterns())
	}
	if e.certs != nil {
		info.CATrusted = e.certs.IsInstalled()
	}
	return info
}

// elevateInstallCert 弹UAC子进程安装证书
func elevateInstallCert() error {
	return cert.ElevateInstallCert()
}
