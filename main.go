package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"kodkod/internal/accel"
	"kodkod/internal/hostsfile"
	"kodkod/internal/logbuf"
	"kodkod/internal/probe"
	"kodkod/internal/tray"
)

//go:embed all:frontend/dist
var assetsFS embed.FS

const version = "0.3.0"

// config 是持久化设置（exe 目录 config.json，绿色可携）。
type config struct {
	Targets map[string]bool `json:"targets"` // 加速对象开关：GitHub / Steam
	AutoOn  bool            `json:"autoOn"`  // 应用启动时自动加速
	Tray    bool            `json:"tray"`    // 应用关闭时最小化到托盘
}

func defaultConfig() *config {
	return &config{
		Targets: map[string]bool{"GitHub": true, "Steam": true},
	}
}

// state 是加速运行状态。
type state struct {
	mu  sync.Mutex
	on  bool
	err string
}

func (s *state) set(on bool, errStr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.on, s.err = on, errStr
}

func (s *state) get() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.on, s.err
}

// app 是绑定到前端的接口对象。
type app struct {
	ctx        context.Context
	tbl        *probe.Table
	ring       *logbuf.LogRing
	st         *state
	total      int
	probeHosts []string
	group      map[string]string // 域名 → 加速对象

	cfg     *config
	cfgPath string

	trayOn atomic.Bool

	stopRefresher chan struct{}
	refresherWG   sync.WaitGroup
	closing       atomic.Bool // 退出标记：置位后不再写 hosts
	hostsMu       sync.Mutex  // 串行化 hosts 写入/还原
	applyHosts    func() error
	removeHosts   func() error
}

// ---- 持久化 ----

func loadConfig() (*config, string) {
	exe, err := os.Executable()
	if err == nil {
		p := filepath.Join(filepath.Dir(exe), "config.json")
		if data, err := os.ReadFile(p); err == nil {
			c := defaultConfig()
			if json.Unmarshal(data, c) == nil {
				return c, p
			}
		}
		return defaultConfig(), p
	}
	return defaultConfig(), "config.json"
}

// openLogFile 返回 exe 同目录下的日志文件句柄（绿色可携）。
// 超过 5MB 时轮转为 kodkod.log.old，避免无限增长。
// 找不到可写位置时返回 nil（日志仍走 stdout 与前端面板）。
func openLogFile() *os.File {
	p := "kodkod.log"
	if exe, err := os.Executable(); err == nil {
		p = filepath.Join(filepath.Dir(exe), "kodkod.log")
	}
	if fi, err := os.Stat(p); err == nil && fi.Size() > 5<<20 {
		_ = os.Remove(p + ".old")
		_ = os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil
	}
	return f
}

func (a *app) saveConfig() {
	data, _ := json.MarshalIndent(a.cfg, "", "  ")
	if err := os.WriteFile(a.cfgPath, data, 0644); err != nil {
		// exe 目录不可写（如 Program Files），退回用户目录
		if home, e := os.UserConfigDir(); e == nil {
			dir := filepath.Join(home, "kodkod")
			_ = os.MkdirAll(dir, 0755)
			_ = os.WriteFile(filepath.Join(dir, "config.json"), data, 0644)
		}
	}
}

// ---- 绑定给前端的设置方法 ----

// GetConfig 返回当前设置。
func (a *app) GetConfig() *config { return a.cfg }

// SetTarget 开关加速对象（GitHub / Steam），即时重新同步 hosts。
func (a *app) SetTarget(name string, on bool) {
	if _, ok := a.cfg.Targets[name]; !ok {
		return
	}
	a.cfg.Targets[name] = on
	a.saveConfig()
	log.Printf("加速对象 %s: %v", name, on)
	if on2, _ := a.st.get(); on2 {
		_ = a.applyHosts() // 按新分组重新同步
	}
}

// SetAutoOn 开关「启动时自动加速」，同时立即生效/停止。
func (a *app) SetAutoOn(on bool) {
	a.cfg.AutoOn = on
	a.saveConfig()
	if on {
		a.st.set(true, "")
		log.Println("自动加速已开启")
		_ = a.applyHosts()
	} else {
		a.st.set(false, "")
		_ = a.removeHosts()
		log.Println("自动加速已关闭")
	}
}

// SetTray 开关「关闭时最小化到托盘」。
func (a *app) SetTray(on bool) {
	a.cfg.Tray = on
	a.saveConfig()
	if on {
		a.startTray()
	} else {
		tray.Stop()
		a.trayOn.Store(false)
	}
	log.Printf("关闭时最小化到托盘: %v", on)
}

// ---- 数据接口 ----

// Status 返回当前测速结果与 hosts 状态（只含已启用的加速对象）。
func (a *app) Status() map[string]any {
	snap := a.tbl.Snapshot()
	keys := make([]string, 0, len(snap))
	for k := range snap {
		if g, ok := a.group[k]; ok && !a.cfg.Targets[g] {
			continue // 该加速对象已被关闭
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	domains := make([]map[string]any, 0, len(keys))
	for _, h := range keys {
		e := snap[h]
		domains = append(domains, map[string]any{
			"host": h, "ip": e.IPs[0], "ms": e.Latencies[0], "src": e.Src,
		})
	}
	on, herr := a.st.get()
	return map[string]any{
		"domains": domains, "total": len(keys),
		"hostsOn": on, "hostsErr": herr,
	}
}

// Logs 增量拉取日志。
func (a *app) Logs(after int64) []logbuf.LogLine {
	return a.ring.After(after)
}

// RefreshNow 立即重新测速。
func (a *app) RefreshNow() {
	go a.startRefresherRound()
}

// Quit 退出程序（走 OnShutdown 清理流程）。
func (a *app) Quit() {
	wruntime.Quit(a.ctx)
}

// ---- 后台逻辑 ----

// startRefresherRound 完整跑一轮测速，期间渐进同步 hosts。
func (a *app) startRefresherRound() {
	for i, h := range a.probeHosts {
		select {
		case <-a.stopRefresher:
			return
		default:
		}
		a.tbl.ProbeDomain(h)
		if i%4 == 3 || i == len(a.probeHosts)-1 {
			if on, _ := a.st.get(); on {
				_ = a.applyHosts()
			}
		}
	}
	printTable(a.tbl.Snapshot())
}

func (a *app) startup(ctx context.Context) {
	a.ctx = ctx

	// 绿色软件：先清掉上次异常退出可能残留的 hosts 条目。
	if err := hostsfile.RemoveHostsBlock(); err == nil {
		hostsfile.FlushDNS()
	}

	if a.cfg.AutoOn {
		a.st.set(true, "")
	}

	a.refresherWG.Add(1)
	go func() {
		defer a.refresherWG.Done()
		a.startRefresherRound()
		log.Printf("首轮测速完成")
		tk := time.NewTicker(refreshInterval)
		defer tk.Stop()
		for {
			select {
			case <-tk.C:
				a.startRefresherRound()
			case <-a.stopRefresher:
				return
			}
		}
	}()

	if a.cfg.Tray {
		a.startTray()
	}

	// 标题栏图标：go build 不会自动用 exe 资源图标，主动设置。
	go tray.SetWindowIcon("Kodkod")

	// Ctrl+C 也走正常清理。
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		wruntime.Quit(a.ctx)
	}()
}

// beforeClose 关闭窗口时若开启托盘则隐藏而不是退出。
func (a *app) beforeClose(ctx context.Context) bool {
	if a.trayOn.Load() {
		wruntime.WindowHide(ctx)
		return true // 拦截关闭
	}
	return false
}

func (a *app) shutdown(ctx context.Context) {
	// 退出顺序：先标记关闭（在途测速不再写 hosts）→ 立即还原 hosts
	// → 再等测速协程收尾。关窗瞬间 hosts 就干净了。
	tray.Stop()
	a.closing.Store(true)
	close(a.stopRefresher)
	_ = a.removeHosts()
	a.refresherWG.Wait()
	log.Printf("kodkod 已退出，hosts 已还原，无任何残留")
}

// startTray 启动托盘图标与菜单。
func (a *app) startTray() {
	if a.trayOn.Swap(true) {
		return // 已在运行
	}
	go tray.Run(tray.Opts{
		OnShow:   func() { wruntime.WindowShow(a.ctx) },
		OnToggle: func() { a.SetAutoOn(!a.cfg.AutoOn) },
		OnRefr:   func() { go a.startRefresherRound() },
		OnQuit: func() {
			// 先清托盘标记：beforeClose 见托盘开启会拦截关闭（隐藏窗口），
			// 不清掉的话菜单「退出」只会藏窗口，进程退不掉。
			a.trayOn.Store(false)
			wruntime.Quit(a.ctx)
		},
		IsOn: func() bool {
			on, _ := a.st.get()
			return on
		},
	})
}

var (
	refreshInterval = 30 * time.Minute
	probeTimeout    = 3 * time.Second
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime)

	var (
		probeOnly = flag.Bool("probe-only", false, "只测速并打印结果（控制台模式）")
		hosts     = flag.Bool("hosts", false, "启动即启用 hosts 加速（需管理员权限）")
		domFile   = flag.String("domains", "", "附加域名列表文件，每行一个域名")
		iMin      = flag.Int("interval", 30, "后台重新测速间隔（分钟）")
	)
	flag.Parse()
	refreshInterval = time.Duration(*iMin) * time.Minute

	probeHosts, group := loadDomains(*domFile)
	tbl := probe.NewTable(probeTimeout)
	ring := logbuf.NewLogRing(500)
	// 日志同时写：stdout（控制台构建时可见）+ kodkod.log + 前端日志面板。
	// windowsgui 构建下 stdout 无处显示，文件保证日志不丢。
	writers := []io.Writer{os.Stdout, ring}
	if lf := openLogFile(); lf != nil {
		defer lf.Close()
		writers = append(writers, lf)
	}
	log.SetOutput(io.MultiWriter(writers...))
	log.SetFlags(log.Ldate | log.Ltime)

	cfg, cfgPath := loadConfig()
	st := &state{}
	a := &app{
		tbl: tbl, ring: ring, st: st, probeHosts: probeHosts, group: group,
		cfg: cfg, cfgPath: cfgPath, stopRefresher: make(chan struct{}),
	}
	a.total = len(probeHosts)

	a.applyHosts = func() error {
		a.hostsMu.Lock()
		defer a.hostsMu.Unlock()
		if a.closing.Load() {
			return nil // 退出中，不再写
		}
		snap := tbl.Snapshot()
		entries := map[string]string{}
		for h, e := range snap {
			if g, ok := group[h]; ok && !cfg.Targets[g] {
				continue // 该加速对象已被关闭
			}
			entries[h] = e.IPs[0]
		}
		if len(entries) == 0 {
			// 没有可用结果或所有对象都关闭：清掉 hosts 即可
			if err := hostsfile.RemoveHostsBlock(); err == nil {
				hostsfile.FlushDNS()
			}
			return nil
		}
		err := hostsfile.WriteHostsBlock(entries)
		if err != nil {
			st.set(true, err.Error())
		} else {
			hostsfile.FlushDNS()
			st.set(true, "")
			log.Printf("已写入 hosts（%d 条），加速生效", len(entries))
		}
		return err
	}
	a.removeHosts = func() error {
		a.hostsMu.Lock()
		defer a.hostsMu.Unlock()
		err := hostsfile.RemoveHostsBlock()
		if err == nil {
			hostsfile.FlushDNS()
			log.Println("已从 hosts 移除 kodkod 条目")
		}
		return err
	}

	if *probeOnly {
		runProbeOnly(tbl, probeHosts, probeTimeout)
		return
	}

	if *hosts {
		a.st.set(true, "")
	}

	dist, err := fs.Sub(assetsFS, "frontend/dist")
	if err != nil {
		log.Fatalf("内嵌资源不可用: %v", err)
	}

	log.Printf("kodkod %s — GitHub/Steam 连接优化（测速选 IP + hosts 映射，非代理）", version)
	err = wails.Run(&options.App{
		Title:     "Kodkod",
		Width:     760, Height: 540,
		MinWidth:  620, MinHeight: 440,
		BackgroundColour: &options.RGBA{R: 255, G: 255, B: 255, A: 255},
		AssetServer: &assetserver.Options{Assets: dist},
		OnStartup:   a.startup,
		OnBeforeClose: a.beforeClose,
		OnShutdown:  a.shutdown,
		Bind:        []interface{}{a},
		Windows: &windows.Options{
			WindowIsTranslucent: false,
		},
	})
	if err != nil {
		log.Fatalf("窗口启动失败: %v", err)
	}
}

// loadDomains 返回参与测速的域名列表和 域名→加速对象 映射。
func loadDomains(file string) ([]string, map[string]string) {
	group := accel.HostGroup()
	probeHosts := make([]string, 0, len(group))
	for h := range group {
		probeHosts = append(probeHosts, h)
	}
	if file == "" {
		return probeHosts, group
	}
	data, err := os.ReadFile(file)
	if err != nil {
		log.Fatalf("读取域名文件失败: %v", err)
	}
	seen := map[string]bool{}
	for _, h := range probeHosts {
		seen[h] = true
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		probeHosts = append(probeHosts, line) // 自定义域名不属于任何组，始终写入
	}
	return probeHosts, group
}

func runProbeOnly(tbl *probe.Table, hosts []string, timeout time.Duration) {
	log.Printf("开始测速: %d 个域名, 探测超时 %s", len(hosts), timeout)
	failed := 0
	for _, h := range hosts {
		ips := tbl.ProbeDomain(h)
		if len(ips) > 0 {
			log.Printf("%-40s %-16s %4d ms", h, ips[0], tbl.Snapshot()[h].Latencies[0])
		} else {
			failed++
			log.Printf("%-40s %s", h, "无可用 IP")
		}
	}
	log.Printf("完成: %d 个域名可用, %d 个失败", len(hosts)-failed, failed)
}

func printTable(snap map[string]probe.Entry) {
	if len(snap) == 0 {
		log.Printf("测速完成但没有域名可用")
		return
	}
	keys := make([]string, 0, len(snap))
	for k := range snap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("测速结果 (%d 个域名可用):\n", len(snap)))
	for _, h := range keys {
		e := snap[h]
		b.WriteString(fmt.Sprintf("  %-40s %-16s %4d ms\n", h, e.IPs[0], e.Latencies[0]))
	}
	log.Print(b.String())
}
