package engine

import (
	"path/filepath"
	"net"
	"os"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/alog"
	"github.com/Takamiya-reborn/kodkod/internal/asset"
	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/dnscrypt"
	"github.com/Takamiya-reborn/kodkod/internal/intercept"
	"github.com/Takamiya-reborn/kodkod/internal/proxy"
	"github.com/Takamiya-reborn/kodkod/internal/resolver"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

// Engine 引擎统一装配
type Engine struct {
	mu          sync.Mutex
	running     bool
	workDir     string
	cfg         config.Options
	merged      *config.Config
	dnscryptMgr *dnscrypt.Manager
	resolver    *resolver.DomainResolver
	runner      *intercept.Runner
	servers     *proxy.Servers
	statsInst   *stats.Stats
	stopCh      chan struct{}
}

// New 创建引擎
func New() *Engine {
	return &Engine{}
}

// Start 启动引擎全流程
func Run() {
	if err := defaultEngine.Start(); err != nil {
		alog.Error("engine start failed: %v", err)
	}
}

func (e *Engine) Start() error {
	alog.Info("engine starting...")
	// 1. 释放资源
	if e.workDir == "" {
		exeDir, _ := os.Getwd()
		workDir, err := asset.ExtractAll(exeDir)
		if err != nil {
			alog.Warn("extract assets failed: %v", err)
		}
		e.workDir = workDir
	}
	// 加载配置
	appFS := config.AppFS()
	loaded, cfgErr := config.Load(appFS, "config.json")
	if cfgErr != nil {
		alog.Warn("config load failed: %v", cfgErr)
		return cfgErr
	}
	e.merged = loaded.Build()
	alog.Info("config loaded: proxyPort=%d domains=%d", e.merged.HTTPProxyPort, len(e.merged.GetDomainPatterns()))

	// 4. dnscrypt 启动
	dnscryptPort := portFrom(5533)
	intercept.InitDLL(e.workDir)
	mgr := dnscrypt.New(filepath.Join(e.workDir, "dnscrypt-proxy"))
	dnscryptEndpoint, err := mgr.Start(dnscryptPort)
	alog.Info("dnscrypt started")
	if err != nil {
		alog.Warn("dnscrypt start failed: %v", err)
	}
	e.dnscryptMgr = mgr
	// 2. 解析器
	fallbacks := e.merged.GetFallbackEndpoints()
	fallbackAddrs := make([]*net.UDPAddr, 0)
	for _, fb := range fallbacks {
		fallbackAddrs = append(fallbackAddrs, &net.UDPAddr{
			IP:   fb.IP,
			Port: fb.Port,
		})
	}
	client := resolver.NewDnsClient(dnscryptEndpoint, fallbackAddrs)
	probeCache := filepath.Join(e.workDir, "probe-cache.json")
	ipService := resolver.NewIPAddressService(client)

	domainResolver := resolver.NewDomainResolver(ipService, probeCache)
	domainResolver.Load()
	alog.Info("probe cache loaded")
	domainResolver.TestSpeed()
	go runTestSpeed(domainResolver)
	e.resolver = domainResolver


	// 3. 证书
	alog.Info("starting certs...")
	certService := &cert.Service{}
	if err := certService.Start(e.workDir); err != nil {
		alog.Warn("cert init failed: %v", err)
	}
	cert.InstallCA(e.workDir, "Kodkod")
	alog.Info("ca installed")

	// 4. 启动拦截器
	alog.Info("starting interceptors...")
	runner := intercept.NewRunner()
	if err := runner.StartDnsInterceptor(func(domain string) bool {
		return e.merged.IsMatch(domain)
	}); err != nil {
		alog.Warn("dns intercept failed: %v", err)
	}
	ports := proxy.Ports{
		HTTP:  proxy.GetAvailablePort(80),
		HTTPS: proxy.GetAvailablePort(443),
		SSH:   proxy.GetAvailablePort(22),
		Git:   proxy.GetAvailablePort(9418),
	}
	runner.StartTcpInterceptor(80, ports.HTTP)
	runner.StartTcpInterceptor(443, ports.HTTPS)
	runner.StartTcpInterceptor(22, ports.SSH)
	runner.StartTcpInterceptor(9418, ports.Git)
	alog.Info("tcp interceptors done")
	e.runner = runner
	alog.Info("servers starting...")

	// 5. 启动代理服务
	statsInst := &stats.Stats{}
	servers, err := proxy.StartServers(ports, e.merged, certService, domainResolver, statsInst)
	if err != nil {
		alog.Warn("servers start failed: %v", err)
	}
	e.servers = servers
	e.running = true
	return nil
}

// portFrom 从指定端口开始寻找可用的UDP端口
func portFrom(minPort int) int {
	for port := minPort; port < 65535; port++ {
		addr := net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}
		conn, err := net.ListenPacket("udp", addr.String())
		if err == nil {
			conn.Close()
			return port
		}
	}
	return minPort
}

// runTestSpeed 后台测速循环
func runTestSpeed(resolver *resolver.DomainResolver) {
	for {
		time.Sleep(1 * time.Second)
		resolver.TestSpeed()
	}
}

// Stop 停止引擎
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.runner != nil {
		e.runner.Stop()
	}
	if e.dnscryptMgr != nil {
		e.dnscryptMgr.Stop()
	}
	if e.servers != nil {
		e.servers.Stop()
	}
	// 恢复 hosts / ProxyOverride（由 intercept 内部处理）
	e.running = false
}

// defaultEngine 全局引擎实例
var defaultEngine = New()

// Default 获取全局引擎
func Default() *Engine { return defaultEngine }

// StatsSummary 当前统计
func (e *Engine) StatsSummary() stats.Statistics {
	if e.servers != nil {
		return stats.Statistics{}
	}
	return stats.Statistics{}
}
