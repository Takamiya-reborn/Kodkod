package config

import (
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"sort"
	"strconv"
)

// Options 配置选项
type Options struct {
	HTTPProxyPort int
	FallbackDns   []string
	DomainConfigs []*DomainConfigEntry
}

// DomainConfigEntry 域名配置条目
type DomainConfigEntry struct {
	Pattern *DomainPattern
	Config  *DomainConfig
}

// netEndpoint 网络端点
type netEndpoint struct {
	IP   net.IP
	Port int
}

// parseEndpoint 解析 "ip:port"
func parseEndpoint(value string) *netEndpoint {
	host, portStr, err := net.SplitHostPort(value)
	if err != nil {
		return nil
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	return &netEndpoint{IP: ip, Port: port}
}

// stripJSONComments 移除 JSON 中的 // 与 /* */ 注释
func stripJSONComments(data []byte) []byte {
	// 移除 UTF-8 BOM
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	out := make([]byte, 0, len(data))
	i := 0
	inString := false
	for i < len(data) {
		c := data[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(data) {
				out = append(out, data[i+1])
				i++
			} else if c == '"' {
				inString = false
			}
			i++
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			i++
			continue
		}
		if c == '/' && i+1 < len(data) {
			if data[i+1] == '/' {
				for i < len(data) && data[i] != '\n' {
					i++
				}
				continue
			}
			if data[i+1] == '*' {
				i += 2
				for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
					i++
				}
				i += 2
				continue
			}
		}
		out = append(out, c)
		i++
	}
	return out
}

// Load 加载配置：embedded appsettings 为默认，config.json 覆盖
func Load(appsettings fs.FS, configPath string) (*Options, error) {
	files := make([][]byte, 0)
	if mainData, err := fs.ReadFile(appsettings, "appsettings.json"); err == nil {
		files = append(files, mainData)
	}
	if names, err := fs.Glob(appsettings, "appsettings.*.json"); err == nil {
		sort.Strings(names)
		for _, name := range names {
			if subData, err := fs.ReadFile(appsettings, name); err == nil {
				files = append(files, subData)
			}
		}
	}
	options := &Options{
		HTTPProxyPort: 38457,
		FallbackDns: []string{
			"8.8.8.8:53",
			"119.29.29.29:53",
			"114.114.114.114:53",
		},
	}
	for _, data := range files {
		mergeInto(options, data)
	}
	if configPath != "" {
		if cfgData, err := os.ReadFile(configPath); err == nil {
			mergeInto(options, cfgData)
		}
	}
	return options, nil
}

// mergeInto 合并 JSON 配置到 options（支持注释）
func mergeInto(options *Options, data []byte) {
	cleaned := stripJSONComments(data)
	var root struct {
		FastGithub struct {
			HTTPProxyPort int      `json:"HttpProxyPort"`
		FallbackDns   []string `json:"FallbackDns"`
		} `json:"FastGithub"`
	}
	if err := json.Unmarshal(cleaned, &root); err == nil {
		if root.FastGithub.HTTPProxyPort > 0 && root.FastGithub.HTTPProxyPort < 65536 {
			options.HTTPProxyPort = root.FastGithub.HTTPProxyPort
		}
		if len(root.FastGithub.FallbackDns) > 0 {
			options.FallbackDns = root.FastGithub.FallbackDns
		}
	}
	mergeDomainConfigs(options, cleaned)
}

// mergeDomainConfigs 合并所有域名配置
func mergeDomainConfigs(options *Options, data []byte) {
	var domains struct {
		FastGithub struct {
			DomainConfigs map[string]DomainConfig `json:"DomainConfigs"`
		} `json:"FastGithub"`
	}
	if err := json.Unmarshal(data, &domains); err == nil {
		for pattern, cfg := range domains.FastGithub.DomainConfigs {
			mergeDomainConfig(options, pattern, cfg)
		}
	}
}

// mergeDomainConfig 合并单个域名配置
func mergeDomainConfig(options *Options, pattern string, cfg DomainConfig) {
	for _, entry := range options.DomainConfigs {
		if entry.Pattern.String() == pattern {
			entry.Config = &cfg
			return
		}
	}
	options.DomainConfigs = append(options.DomainConfigs, &DomainConfigEntry{
		Pattern: NewDomainPattern(pattern),
		Config:  &cfg,
	})
}

// Build 排序域名条目，生成最终配置模型
func (o *Options) Build() *Config {
	sort.SliceStable(o.DomainConfigs, func(i, j int) bool {
		return o.DomainConfigs[i].Pattern.Compare(o.DomainConfigs[j].Pattern) < 0
	})
	return &Config{
		HTTPProxyPort: o.HTTPProxyPort,
		FallbackDns:   o.FallbackDns,
		entries:       o.DomainConfigs,
		cache:         make(map[string]*DomainConfigEntry),
	}
}

// Config 已排序的配置模型
type Config struct {
	HTTPProxyPort int
	FallbackDns   []string
	entries       []*DomainConfigEntry
	cache         map[string]*DomainConfigEntry
}

// IsMatch 判断域名是否命中配置
func (c *Config) IsMatch(domain string) bool {
	_, ok := c.cache[domain]
	if ok {
		return true
	}
	for _, entry := range c.entries {
		if entry.Pattern.IsMatch(domain) {
			c.cache[domain] = entry
			return true
		}
	}
	return false
}

// TryGetDomainConfig 获取域名配置（含缓存）
func (c *Config) TryGetDomainConfig(domain string) (*DomainConfigEntry, bool) {
	if entry, ok := c.cache[domain]; ok {
		return entry, true
	}
	for _, entry := range c.entries {
		if entry.Pattern.IsMatch(domain) {
			c.cache[domain] = entry
			return entry, true
		}
	}
	return nil, false
}

// GetDomainPatterns 获取所有域名表达式
func (c *Config) GetDomainPatterns() []*DomainPattern {
	patterns := make([]*DomainPattern, 0)
	for _, entry := range c.entries {
		patterns = append(patterns, entry.Pattern)
	}
	return patterns
}

// GetFallbackEndpoints 解析备用DNS端点
func (c *Config) GetFallbackEndpoints() []*netEndpoint {
	endpoints := make([]*netEndpoint, 0)
	for _, dns := range c.FallbackDns {
		ep := parseEndpoint(dns)
		if ep != nil {
			endpoints = append(endpoints, ep)
		}
	}
	return endpoints
}
