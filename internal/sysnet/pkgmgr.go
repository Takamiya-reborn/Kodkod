package sysnet

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// 镜像源与官方源常量
const (
	// npmmirrorRegistry 淘宝npm镜像源
	npmmirrorRegistry = "https://registry.npmmirror.com"
	// npmOfficialRegistry npm官方源(识别时容忍尾部斜杠)
	npmOfficialRegistry = "https://registry.npmjs.org"
	// tunaIndexURL 清华TUNA PyPI镜像源
	tunaIndexURL = "https://pypi.tuna.tsinghua.edu.cn/simple"
	// pypiOfficialPrefix 官方PyPI源前缀
	pypiOfficialPrefix = "https://pypi.org/simple"
	// electronMirror electron二进制镜像(npmmirror)
	electronMirror = "https://npmmirror.com/mirrors/electron/"
	// electronBuilderBinariesMirror electron-builder二进制镜像(npmmirror)
	electronBuilderBinariesMirror = "https://npmmirror.com/mirrors/electron-builder-binaries/"
	// electronMirrorEnv / electronBuilderBinariesMirrorEnv 镜像环境变量名
	electronMirrorEnv                = "ELECTRON_MIRROR"
	electronBuilderBinariesMirrorEnv = "ELECTRON_BUILDER_BINARIES_MIRROR"
	// envRegistryPath HKCU下用户环境变量所在键
	envRegistryPath = "Environment"
)

// 包级快照: 单实例进程内使用, 记录接管前的原值(空串=接管前无此键)与文件是否接管前已存在
var (
	pkgmgrTaken   bool
	npmrcSnapshot = map[string]string{}
	pipSnapshot   = map[string]string{}
	npmrcExisted  bool
	pipExisted    bool

	// sendMessageTimeout user32的SendMessageTimeoutW, 广播环境变量变更用
	sendMessageTimeout = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
)

// TakeOverPackageManager 接管npm/pip配置: proxy/https-proxy与pip proxy无条件接管,
// 镜像源仅原为官方源(或未配置)时临时切换, 用户自定义源不动
func TakeOverPackageManager(port int) {
	if pkgmgrTaken {
		return
	}
	pkgmgrTaken = true
	takeOverNpmrc(port)
	takeOverPipIni(port)
	EnsureElectronMirrorEnv()
}

// RestorePackageManager 按快照精确还原npm/pip配置, 幂等可重复调用
func RestorePackageManager() {
	if !pkgmgrTaken {
		return
	}
	pkgmgrTaken = false
	restoreNpmrc()
	restorePipIni()
}

// CleanPackageManagerResidue 识别式清理npm/pip代理残留: 值等于本机代理或镜像源才删键,
// 跨进程无快照, guard兜底与uninstall用; 文件不存在直接返回不创建
func CleanPackageManagerResidue(port int) {
	cleanNpmrcResidue(port)
	cleanPipIniResidue(port)
}

// takeOverNpmrc 接管~/.npmrc: proxy/https-proxy无条件切本机代理,
// registry仅官方源/未配置时切npmmirror
func takeOverNpmrc(port int) {
	path := npmrcPath()
	if path == "" {
		return
	}
	raw, readErr := os.ReadFile(path)
	existed := readErr == nil
	content := ""
	if existed {
		content = string(raw)
	}
	lines := splitLines(content)

	for _, key := range []string{"proxy", "https-proxy"} {
		old := getNpmKey(lines, key)
		if _, snapshotted := npmrcSnapshot[key]; !snapshotted {
			npmrcSnapshot[key] = old
		}
		lines = setNpmKey(lines, key, addr(port))
	}
	// electron镜像不再写npmrc(改走用户环境变量EnsureElectronMirrorEnv常驻补写):
	// electron_mirror不是npm认识的键, npm 11+每次执行都告警Unknown user config
	// registry 仅官方源/未配置时切镜像, 用户自定义源一律不动
	if v := npmValue(getNpmKey(lines, "registry")); v == "" || isNpmOfficial(v) {
		if _, snapshotted := npmrcSnapshot["registry"]; !snapshotted {
			npmrcSnapshot["registry"] = getNpmKey(lines, "registry")
		}
		lines = setNpmKey(lines, "registry", npmmirrorRegistry)
	}
	npmrcExisted = existed
	_ = os.WriteFile(path, []byte(joinLines(lines)), 0o644)
}

// takeOverPipIni 接管%AppData%\pip\pip.ini的[global]节: proxy无条件接管,
// index-url仅官方源/未配置时切清华TUNA
func takeOverPipIni(port int) {
	path := pipIniPath()
	if path == "" {
		return
	}
	raw, readErr := os.ReadFile(path)
	existed := readErr == nil
	content := ""
	if existed {
		content = string(raw)
	}
	lines := splitLines(content)

	old := getIniKey(lines, "proxy")
	if _, snapshotted := pipSnapshot["proxy"]; !snapshotted {
		pipSnapshot["proxy"] = old
	}
	lines = setIniKey(lines, "proxy", addr(port))

	// index-url 仅官方源/未配置时切TUNA, 用户自定义源不动
	if v := strings.ToLower(strings.TrimSpace(getIniKey(lines, "index-url"))); v == "" || strings.HasPrefix(v, pypiOfficialPrefix) {
		if _, snapshotted := pipSnapshot["index-url"]; !snapshotted {
			pipSnapshot["index-url"] = getIniKey(lines, "index-url")
		}
		lines = setIniKey(lines, "index-url", tunaIndexURL)
	}
	pipExisted = existed
	_ = os.MkdirAll(filepath.Dir(path), 0o755) // pip目录可能不存在, 一并创建
	_ = os.WriteFile(path, []byte(joinLines(lines)), 0o644)
}

// restoreNpmrc 按快照还原npmrc: 旧值空→删键, 非空→写回; 接管时新建且还原后无键值行则删文件
func restoreNpmrc() {
	path := npmrcPath()
	if path == "" || len(npmrcSnapshot) == 0 {
		npmrcSnapshot = map[string]string{}
		return
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		npmrcSnapshot = map[string]string{} // 文件已消失, 无可还原
		return
	}
	lines := splitLines(string(raw))
	for key, old := range npmrcSnapshot {
		if old == "" {
			lines = deleteNpmKey(lines, key)
		} else {
			lines = setNpmKey(lines, key, old)
		}
	}
	npmrcSnapshot = map[string]string{}
	content := joinLines(lines)
	if !npmrcExisted && isEmptyConfig(content) {
		_ = os.Remove(path) // 用完即走: 接管时新建的空配置删文件
		return
	}
	_ = os.WriteFile(path, []byte(content), 0o644)
}

// restorePipIni 按快照还原pip.ini: 旧值空→删键, 非空→写回; 接管时新建且还原后无键值行则删文件
func restorePipIni() {
	path := pipIniPath()
	if path == "" || len(pipSnapshot) == 0 {
		pipSnapshot = map[string]string{}
		return
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		pipSnapshot = map[string]string{} // 文件已消失, 无可还原
		return
	}
	lines := splitLines(string(raw))
	for key, old := range pipSnapshot {
		if old == "" {
			lines = deleteIniKey(lines, key)
		} else {
			lines = setIniKey(lines, key, old)
		}
	}
	pipSnapshot = map[string]string{}
	content := joinLines(lines)
	if !pipExisted && isEmptyConfig(content) {
		_ = os.Remove(path) // 用完即走: 接管时新建的空配置删文件
		return
	}
	_ = os.WriteFile(path, []byte(content), 0o644)
}

// cleanNpmrcResidue 识别式清理npmrc残留: proxy/https-proxy等于本机代理则删键,
// registry等于npmmirror则删键(删键即恢复npm默认官方源)
func cleanNpmrcResidue(port int) {
	path := npmrcPath()
	if path == "" {
		return
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		return
	}
	lines := splitLines(string(raw))
	target := addr(port)
	dirty := false
	for _, key := range []string{"proxy", "https-proxy"} {
		if npmValue(getNpmKey(lines, key)) == target {
			lines = deleteNpmKey(lines, key)
			dirty = true
		}
	}
	if npmValue(getNpmKey(lines, "registry")) == npmmirrorRegistry {
		lines = deleteNpmKey(lines, "registry")
		dirty = true
	}
	for _, m := range [...]struct{ key, url string }{
		{"electron_mirror", electronMirror},
		{"electron_builder_binaries_mirror", electronBuilderBinariesMirror},
	} {
		if npmValue(getNpmKey(lines, m.key)) == m.url {
			lines = deleteNpmKey(lines, m.key)
			dirty = true
		}
	}
	if dirty {
		_ = os.WriteFile(path, []byte(joinLines(lines)), 0o644)
	}
}

// cleanPipIniResidue 识别式清理pip.ini残留: [global]节proxy等于本机代理或
// index-url等于TUNA则删键, 文件不存在直接返回
func cleanPipIniResidue(port int) {
	path := pipIniPath()
	if path == "" {
		return
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		return
	}
	lines := splitLines(string(raw))
	target := addr(port)
	dirty := false
	if npmValue(getIniKey(lines, "proxy")) == target {
		lines = deleteIniKey(lines, "proxy")
		dirty = true
	}
	if npmValue(getIniKey(lines, "index-url")) == tunaIndexURL {
		lines = deleteIniKey(lines, "index-url")
		dirty = true
	}
	if dirty {
		_ = os.WriteFile(path, []byte(joinLines(lines)), 0o644)
	}
}

// electronEnvSpec 镜像环境变量定义
type electronEnvSpec struct {
	name string
	url  string
}

// electronEnvSpecs electron镜像环境变量与默认值。
// 镜像不走npmrc——electron_mirror不是npm认识的键, npm 11+每次执行都告警
// Unknown user config, npm 12起不再传递未知键; 环境变量是@electron/get
// (ELECTRON_MIRROR)与electron-builder(ELECTRON_BUILDER_BINARIES_MIRROR)
// 官方支持的通道
var electronEnvSpecs = []electronEnvSpec{
	{electronMirrorEnv, electronMirror},
	{electronBuilderBinariesMirrorEnv, electronBuilderBinariesMirror},
}

// EnsureElectronMirrorEnv 常驻写入electron镜像环境变量: 仅未设置时补默认值,
// 已有值(含用户自定义)则尊重用户。不做退出还原——镜像配置作为持久设置,
// 设置页提供打开Windows环境变量编辑器的入口供人工维护
func EnsureElectronMirrorEnv() {
	dirty := false
	for _, s := range electronEnvSpecs {
		if v, ok := getEnvVarValue(s.name); ok && strings.TrimSpace(v) != "" {
			continue
		}
		if setEnvVarValue(s.name, s.url) {
			dirty = true
		}
	}
	if dirty {
		broadcastEnvChange()
	}
}

// RemoveElectronMirrorEnv 拔U盘: 删kodkod补的electron镜像环境变量,
// 仅值等于默认镜像URL时删(说明是kodkod写入的), 用户自定义值不动。
// 供uninstall调用, 补上常驻写入侧的卸载闭环
func RemoveElectronMirrorEnv() {
	dirty := false
	for _, s := range electronEnvSpecs {
		v, ok := getEnvVarValue(s.name)
		if !ok || v != s.url {
			continue
		}
		key, err := registry.OpenKey(registry.CURRENT_USER, envRegistryPath, registry.SET_VALUE)
		if err != nil {
			continue
		}
		err = key.DeleteValue(s.name)
		key.Close()
		if err == nil {
			dirty = true
		}
	}
	if dirty {
		broadcastEnvChange()
	}
}

// getEnvVarValue 读HKCU\Environment单个值, 不存在返回ok=false
func getEnvVarValue(name string) (string, bool) {
	key, err := registry.OpenKey(registry.CURRENT_USER, envRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer key.Close()
	v, _, err := key.GetStringValue(name)
	if err != nil {
		return "", false
	}
	return v, true
}

// setEnvVarValue 写HKCU\Environment单个值
func setEnvVarValue(name string, value string) bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, envRegistryPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	return key.SetStringValue(name, value) == nil
}

// broadcastEnvChange 广播WM_SETTINGCHANGE(Environment), Explorer收到后新开的
// 终端/进程才能读到新环境变量; 已开着的终端不重读, 属系统行为
func broadcastEnvChange() {
	name, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	_, _, _ = sendMessageTimeout.Call(
		0xFFFF, // HWND_BROADCAST
		0x001A, // WM_SETTINGCHANGE
		0, 0,
		0x0002, // SMTO_ABORTIFHUNG
		2000,   // 毫秒, 挂死窗口直接跳过
		0,
		uintptr(unsafe.Pointer(name)),
	)
}

// npmrcPath ~/.npmrc路径, 取不到主目录返回空串
func npmrcPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".npmrc")
}

// pipIniPath %AppData%\pip\pip.ini路径, AppData缺失返回空串
func pipIniPath() string {
	appData := os.Getenv("AppData")
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "pip", "pip.ini")
}

// splitLines 按行拆分, 容忍CRLF: 行尾\r去掉, 重组用\n
func splitLines(content string) []string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// joinLines 重组行: 用\n连接
func joinLines(lines []string) string {
	return strings.Join(lines, "\n")
}

// parseKeyValue 解析key=value行: 忽略行内空格, 注释与节头不算键值行
func parseKeyValue(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "[") {
		return "", "", false
	}
	i := strings.Index(trimmed, "=")
	if i <= 0 {
		return "", "", false
	}
	key := strings.TrimSpace(trimmed[:i])
	value := strings.TrimSpace(trimmed[i+1:])
	return key, value, true
}

// npmValue npmrc值归一化: trim空格与成对引号, 比较用
func npmValue(value string) string {
	v := strings.TrimSpace(value)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	}
	return v
}

// isNpmOfficial 官方npm源识别: 精确值或带尾部斜杠
func isNpmOfficial(v string) bool {
	return v == npmOfficialRegistry || v == npmOfficialRegistry+"/"
}

// getNpmKey 读npmrc键值, 不存在返回空串
func getNpmKey(lines []string, key string) string {
	for _, line := range lines {
		if k, v, ok := parseKeyValue(line); ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// setNpmKey npmrc设键: 已有键改值, 无则文件尾追加(不破坏文件尾空行)
func setNpmKey(lines []string, key string, value string) []string {
	for i, line := range lines {
		if k, _, ok := parseKeyValue(line); ok && strings.EqualFold(k, key) {
			lines[i] = key + "=" + value
			return lines
		}
	}
	entry := key + "=" + value
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines[len(lines)-1] = entry
		lines = append(lines, "")
	} else {
		lines = append(lines, entry)
	}
	return lines
}

// deleteNpmKey npmrc删键: 移除该键所有行
func deleteNpmKey(lines []string, key string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if k, _, ok := parseKeyValue(line); ok && strings.EqualFold(k, key) {
			continue
		}
		out = append(out, line)
	}
	return out
}

// getIniKey 读[global]节键值, 节或键不存在返回空串
func getIniKey(lines []string, key string) string {
	start, end := findGlobalSection(lines)
	if start < 0 {
		return ""
	}
	for _, line := range lines[start+1 : end] {
		if k, v, ok := parseKeyValue(line); ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// setIniKey [global]节设键: 节内已有改值, 没有则节头后插入, 节不存在则文件尾追加节
func setIniKey(lines []string, key string, value string) []string {
	start, end := findGlobalSection(lines)
	if start < 0 {
		// 节不存在: 文件尾追加[global]+键值行, 不破坏尾部空行
		entry := []string{"[global]", key + "=" + value}
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			return insertLines(lines, len(lines)-1, entry)
		}
		return insertLines(lines, len(lines), entry)
	}
	for i := start + 1; i < end; i++ {
		if k, _, ok := parseKeyValue(lines[i]); ok && strings.EqualFold(k, key) {
			lines[i] = key + "=" + value
			return lines
		}
	}
	// 节内无该键: 节头后插入
	return insertLines(lines, start+1, []string{key + "=" + value})
}

// deleteIniKey [global]节删键: 节不存在视为无残留, 不创建文件
func deleteIniKey(lines []string, key string) []string {
	start, end := findGlobalSection(lines)
	if start < 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if i > start && i < end {
			if k, _, ok := parseKeyValue(line); ok && strings.EqualFold(k, key) {
				continue
			}
		}
		out = append(out, line)
	}
	return out
}

// findGlobalSection 定位[global]节范围 [start,end), start<0表示节不存在
func findGlobalSection(lines []string) (int, int) {
	start := -1
	for i, line := range lines {
		name := sectionName(line)
		if name == "" {
			continue
		}
		if start >= 0 {
			// 已进入global节, 遇到下一个节头结束
			return start, i
		}
		if name == "global" {
			start = i
		}
	}
	if start >= 0 {
		// 到文件尾
		return start, len(lines)
	}
	return -1, -1
}

// sectionName 解析节头行: 非节头返回空串, 节名小写化
func sectionName(line string) string {
	name := strings.TrimSpace(line)
	if !strings.HasPrefix(name, "[") {
		return ""
	}
	name = name[1:]
	if i := strings.Index(name, "]"); i >= 0 {
		name = name[:i]
	}
	return strings.ToLower(strings.TrimSpace(name))
}

// insertLines 在idx处插入若干行
func insertLines(lines []string, idx int, added []string) []string {
	out := make([]string, 0, len(lines)+len(added))
	out = append(out, lines[:idx]...)
	out = append(out, added...)
	out = append(out, lines[idx:]...)
	return out
}

// isEmptyConfig 剩余内容无任何键值行视为空配置(仅注释/节头/空白), 新建文件可删除
func isEmptyConfig(content string) bool {
	for _, line := range splitLines(content) {
		if _, _, ok := parseKeyValue(line); ok {
			return false
		}
	}
	return true
}
