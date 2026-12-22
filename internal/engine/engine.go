package engine

import (
	"path/filepath"
	"net"
	"os"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/asset"
	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/dns"
	"github.com/Takamiya-reborn/kodkod/internal/intercept"
	"github.com/Takamiya-reborn/kodkod/internal/server"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

// Engine 引擎统一装配
type Engine struct {
	mu          sync.Mutex
	running     bool
	workDir     string
	cfg         config.Options
	merged      *config.Config
	dnscryptMgr *dns.Manager
	resolver    *dns.DomainResolver
	runner      *intercept.Runner
	servers     *server.Servers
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
		log.Error("engine start failed: %v", err)
	}
}

func (e *Engine) Start() error {
	log.Info("engine starting...")
	// 提取缺失的第三方文件
	exeDir, _ := os.Getwd()
	if e.workDir == "" {
		e.workDir = exeDir
	}
	dnscryptDir, windivertDir, extErr := asset.ExtractAll(exeDir)
	if extErr != nil {
		log.Warn("extract assets failed: %v", extErr)
	}
	// 加载配置
	appFS := config.AppFS()
	loaded, cfgErr := config.Load(appFS, "config.json")
	if cfgErr != nil {
		log.Warn("config load failed: %v", cfgErr)
		return cfgErr
	}
	e.merged = loaded.Build()
	log.Info("config loaded: proxyPort=%d domains=%d", e.merged.HTTPProxyPort, len(e.merged.GetDomainPatterns()))

	// 4. dnscrypt 启动
	dnscryptPort := portFrom(5533)
	intercept.InitDLL(windivertDir)
	mgr := dns.New(dnscryptDir)
	dnsEndpoint, err := mgr.Start(dnscryptPort)
	log.Info("dnscrypt started")
	if err != nil {
		log.Warn("dnscrypt start failed: %v", err)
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
	client := dns.NewDnsClient(dnsEndpoint, fallbackAddrs)
	probeCache := filepath.Join(e.workDir, "probe-cache.json")
	ipService := dns.NewIPAddressService(client)

	domainResolver := dns.NewDomainResolver(ipService, probeCache)
	domainResolver.Load()
	log.Info("probe cache loaded")
	domainResolver.TestSpeed()
	go runTestSpeed(domainResolver)
	e.resolver = domainResolver


	// 3. 证书
	log.Info("starting certs...")
	certService := &cert.Service{}
	if err := certService.Start(e.workDir); err != nil {
		log.Warn("cert init failed: %v", err)
	}
	cert.InstallCA(e.workDir, "Kodkod")
	log.Info("ca installed")

	// 4. 启动拦截器
	log.Info("starting interceptors...")
	runner := intercept.NewRunner()
	if err := runner.StartDnsInterceptor(func(domain string) bool {
		return e.merged.IsMatch(domain)
	}); err != nil {
		log.Warn("dns intercept failed: %v", err)
	}
	ports := server.Ports{
		HTTP:  server.GetAvailablePort(80),
		HTTPS: server.GetAvailablePort(443),
		SSH:   server.GetAvailablePort(22),
		Git:   server.GetAvailablePort(9418),
	}
	runner.StartTcpInterceptor(80, ports.HTTP)
	runner.StartTcpInterceptor(443, ports.HTTPS)
	runner.StartTcpInterceptor(22, ports.SSH)
	runner.StartTcpInterceptor(9418, ports.Git)
	log.Info("tcp interceptors done")
	e.runner = runner
	log.Info("servers starting...")

	// 5. 启动代理服务
	statsInst := &stats.Stats{}
	servers, err := server.StartServers(ports, e.merged, certService, domainResolver, statsInst)
	if err != nil {
		log.Warn("servers start failed: %v", err)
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
func runTestSpeed(resolver *dns.DomainResolver) {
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
