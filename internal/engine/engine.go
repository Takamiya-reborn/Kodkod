package engine

import (
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/dns"
	"github.com/Takamiya-reborn/kodkod/internal/hosts"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/server"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
	"github.com/Takamiya-reborn/kodkod/internal/sysnet"
	"github.com/Takamiya-reborn/kodkod/internal/uu"
)

// Engine 引擎生命周期
type Engine struct {
	mu          sync.Mutex
	running     bool
	tookOver    bool // 已接管系统代理
	gitProxied  bool // 已接管git代理
	pkgmgr      bool // 已接管npm/pip配置
	cfg         *config.Config
	resolver    *dns.DomainResolver
	certs       *cert.Service
	servers     *server.Server
	statsInst   stats.Stats
	hostsActive bool // 已接管客户端流量(hosts+443)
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
	// 清理信号先于守护子进程创建, 保证信号对象由主进程(中完整性)建立
	sysnet.InitCleanupSignal()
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
	cfg := e.cfg
	ipService := dns.NewIPAddressService(client, func(domain string, addr net.IP) string {
		if entry, ok := cfg.TryGetDomainConfig(domain); ok {
			return config.ApplySniIPAddress(entry.Config.GetSniValue(domain), addr)
		}
		return domain
	})
	e.resolver = dns.NewDomainResolver(ipService, client, "")
	go runTestSpeed(e.resolver)

	// 证书: 先免提权安装, 残留再弹UAC
	certService := &cert.Service{}
	// CRL端口须在颁发证书前设置
	certService.SetCRLPort(e.cfg.HTTPProxyPort)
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
			// 同名旧CA残留, 需提权清理
			log.Info("requesting CA install (UAC)")
			if err := elevateInstallCert(); err != nil {
				log.Warn("CA install request failed: %v", err)
			}
			go waitCAInstalled(certService)
		}
	}

	// 代理服务器: 先同步监听成功, 失败则不动系统设置直接报错,
	// 避免代理已指向但端口未监听的空窗/悬空
	servers, startErr := server.Start(e.cfg.HTTPProxyPort, e.cfg, certService, e.resolver, &e.statsInst)
	if startErr != nil {
		log.Error("proxy listen %d failed: %v", e.cfg.HTTPProxyPort, startErr)
		return startErr
	}
	e.servers = servers

	// 系统代理接管(含Clash冲突警告): 监听就绪后才引导流量过来
	if conflict := sysnet.TakeOver(e.cfg.HTTPProxyPort); conflict {
		log.Warn("系统代理已被其他软件占用(如Clash), kodkod接管后退出时恢复")
	}
	e.tookOver = true
	sysnet.SetGitProxy(e.cfg.HTTPProxyPort)
	e.gitProxied = true
	// npm/pip双层接管: ~/.npmrc与pip.ini临时代理+镜像, 退出恢复(见pkgmgr.go)
	sysnet.TakeOverPackageManager(e.cfg.HTTPProxyPort)
	e.pkgmgr = true
	e.running = true

	// 客户端接管: hosts+443直连TLS
	go e.ensureClientTakeover()
	return nil
}

// ensureClientTakeover 接管客户端流量: 先443监听并挂守护子进程, 主进程退出由守护兜底清场
func (e *Engine) ensureClientTakeover() {
	domains := e.cfg.ClientHostsDomains()
	// UU在场让位: 本会话不接管hosts, 双方抢同名条目解析顺序不可控
	// 让位前先清自家残块(能直清则清, 清不掉交守护兜底/uninstall/下次启动自愈)
	if uu.Detected() {
		e.removeStaleBlock(nil)
		if hosts.HasBlock() {
			// 直清失败(无管理员权限)时提权补一刀: 残块置顶先到先得劫持解析,
			// 而让位模式没有443监听, 残块域名一律拒连, 比一次UAC授权严重
			if hosts.ElevateRemove() == nil {
				for i := 0; i < 60; i++ {
					time.Sleep(500 * time.Millisecond)
					if !hosts.HasBlock() {
						break
					}
				}
			} else {
				log.Warn("UU让位: hosts残块提权清除被拒绝, 残块域名可能拒连")
			}
		}
		log.Info("UU加速器在场, kodkod让出hosts接管, 仅代理模式生效")
		return
	}
	// 残留自愈前置: 关机被截杀时主进程与守护一起死, 启动即清与本会话目标不一致的旧块
	e.removeStaleBlock(domains)
	if len(domains) == 0 {
		log.Info("client takeover skipped: no hosts domains")
		return
	}
	if !e.servers.ListenDirect(443) {
		// 443被占无法承接hosts流量, 接管块必须撤, 否则域名钉死死端口
		e.removeStaleBlock(nil)
		return
	}
	// 上会话守护可能仍在清场, 先等它退出, 避免新块被旧守护误清
	for i := 0; i < 10 && sysnet.GuardAlive(sysnet.GuardPid()); i++ {
		time.Sleep(500 * time.Millisecond)
	}
	e.mu.Lock()
	e.hostsActive = true
	e.mu.Unlock()
	if hosts.IsApplied(domains) && sysnet.GuardAlive(sysnet.GuardPid()) {
		// 块已在且守护存活, 免提权
		log.Info("client takeover active (hosts+443): %d domains", len(domains))
		go e.watchUU()
		return
	}
	if err := hosts.ElevateAccelerate(os.Getpid(), e.cfg.HTTPProxyPort, domains); err != nil {
		log.Warn("client takeover skipped: %v", err)
		e.removeStaleBlock(domains)
		return
	}
	// 轮询等UAC写入完成
	for i := 0; i < 60; i++ {
		time.Sleep(500 * time.Millisecond)
		if hosts.IsApplied(domains) {
			log.Info("client takeover active (hosts+443): %d domains", len(domains))
			go e.watchUU()
			return
		}
	}
	e.removeStaleBlock(domains)
	log.Warn("client takeover not confirmed: UAC未确认或hosts写入失败, 仅代理模式生效")
}

// watchUU 运行中监测UU进出场, 通知守护子进程让位/收回hosts块(免UAC)
// 每5秒一次进程快照枚举(约6ms, 实测): UU写hosts必在主进程启动之后, 5秒级让位先于其落笔
// 守护已死时: 让位方向有权限则直清兜底, 收回方向守零UAC原则只能等下次启动
func (e *Engine) watchUU() {
	last := false
	for {
		time.Sleep(5 * time.Second)
		e.mu.Lock()
		if !e.running || !e.hostsActive {
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()
		now := uu.Running()
		if now == last {
			continue
		}
		last = now
		if now {
			log.Info("检测到UU启动, 通知守护让位撤除hosts块")
		} else {
			log.Info("UU已退出, 通知守护收回hosts块")
		}
		sysnet.SignalSyncSignal()
	}
}

// removeStaleBlock 清理接管块: nil=无条件清任何块, 否则仅清与目标不一致的旧块.
// 只直清不弹UAC: 非管理员清不掉时交给提权重写/守护兜底/uninstall
func (e *Engine) removeStaleBlock(domains []string) {
	if !hosts.HasBlock() {
		return
	}
	if domains != nil && hosts.IsApplied(domains) {
		return
	}
	if err := hosts.Remove(); err != nil {
		log.Debug("stale hosts block cleanup skipped: %v", err)
		return
	}
	hosts.FlushDns()
	log.Info("stale hosts takeover block removed on startup")
}

// waitCAInstalled 后台等UAC安装完成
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

// Stop 停止并恢复系统设置, CA保持信任不删除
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
	if e.pkgmgr {
		sysnet.RestorePackageManager()
		e.pkgmgr = false
	}
	// hosts接管块退出清理: 零残留, 不再落盘保留(落盘保留会毒化UU和Steam)
	cleanupHostsBlock()
	e.running = false
}

// cleanupHostsBlock 清理hosts接管块: 先直清(本进程提权时免UAC), 失败则提权子进程清
func cleanupHostsBlock() {
	if !hosts.HasBlock() {
		return
	}
	// 直接清理: 本进程有管理员权限时免弹UAC
	if err := hosts.Remove(); err == nil && !hosts.HasBlock() {
		hosts.FlushDns()
		log.Info("hosts takeover block removed on exit")
		return
	}
	// 守护子进程在场: 发信号让它立即清场并轮询确认, 免UAC弹窗
	// 信号触发时守护已收"代理已恢复"的Stop顺序(信号只在Restore之后发出), 不会误恢复
	if sysnet.SignalCleanupSignal() {
		for i := 0; i < 12; i++ {
			time.Sleep(300 * time.Millisecond)
			if !hosts.HasBlock() {
				log.Info("hosts takeover block removed by guard on exit")
				return
			}
		}
		// 未确认也交给守护兜底(它还在等主进程退出), 但保留UAC兜底以防守护已死
		log.Warn("guard cleanup not confirmed on exit, falling back to elevated remove")
	}
	if err := hosts.ElevateRemove(); err != nil {
		log.Warn("hosts cleanup skipped on exit: %v", err)
		return
	}
	// 轮询等UAC子进程清理完成
	for i := 0; i < 10; i++ {
		time.Sleep(300 * time.Millisecond)
		if !hosts.HasBlock() {
			log.Info("hosts takeover block removed on exit")
			return
		}
	}
	log.Warn("hosts cleanup not confirmed on exit: UAC未确认, 可在设置页手动清理")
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
	DomainGroups []config.DomainGroup
	CATrusted    bool
}

// SaveCA 把CA写回磁盘, 供提权子进程加载
func (e *Engine) SaveCA() bool {
	e.mu.Lock()
	certService := e.certs
	e.mu.Unlock()
	if certService == nil {
		return false
	}
	return certService.SaveToDisk() == nil
}

// IsCATrusted 查询CA信任状态
func (e *Engine) IsCATrusted() bool {
	e.mu.Lock()
	certService := e.certs
	e.mu.Unlock()
	if certService == nil {
		return false
	}
	return certService.IsInstalled()
}

// ReinstallCA 手动重装CA, 返回是否已受信任
func (e *Engine) ReinstallCA() bool {
	e.mu.Lock()
	certService := e.certs
	e.mu.Unlock()
	if certService == nil {
		return false
	}
	if err := certService.InstallCA(); err != nil {
		return false
	}
	return certService.IsInstalled()
}

// GetSettingsInfo 获取设置页信息
func (e *Engine) GetSettingsInfo() SettingsInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := SettingsInfo{FallbackDns: []string{}, DomainGroups: []config.DomainGroup{}}
	if e.cfg != nil {
		info.ProxyAddress = fmt.Sprintf("127.0.0.1:%d", e.cfg.HTTPProxyPort)
		info.FallbackDns = e.cfg.FallbackDns
		info.DomainCount = len(e.cfg.GetDomainPatterns())
		info.DomainGroups = e.cfg.GetDomainGroups()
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
