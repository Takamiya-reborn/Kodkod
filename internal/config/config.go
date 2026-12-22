package config

import (
	"net"
	"strconv"
	"strings"
	"time"
)

// ResponseConfig 响应配置（阻断请求直接响应）
type ResponseConfig struct {
	StatusCode   int    `json:"StatusCode"`
	ContentType  string `json:"ContentType"`
	ContentValue string `json:"ContentValue"`
}

// DomainConfig 域名配置
type DomainConfig struct {
	TLSSni                bool            `json:"TlsSni"`
	TLSSniPattern         string          `json:"TlsSniPattern"`
	TLSIgnoreNameMismatch bool            `json:"TlsIgnoreNameMismatch"`
	IPAddress             string          `json:"IPAddress"`
	Timeout               string          `json:"Timeout"`
	Destination           string          `json:"Destination"`
	Response              *ResponseConfig `json:"Response"`
}

// GetTimeout 获取请求超时时长，格式 "00:02:00"
func (c *DomainConfig) GetTimeout() time.Duration {
	if c.Timeout == "" {
		return 0
	}
	parts := strings.Split(c.Timeout, ":")
	if len(parts) != 3 {
		return 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	s, _ := strconv.Atoi(parts[2])
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second
}

// GetIPAddress 获取自定义IP
func (c *DomainConfig) GetIPAddress() net.IP {
	if c.IPAddress == "" {
		return nil
	}
	return net.ParseIP(c.IPAddress)
}

// SniPattern SNI表达式的变量
const (
	SniPatternDomain    = "@domain"
	SniPatternIPAddress = "@ipaddress"
	SniPatternRandom    = "@random"
)

// GetSniValue 获取SNI值
// TLSSni=false 返回空表示不发送SNI
// TLSSni=true 且无表达式时使用域名
func (c *DomainConfig) GetSniValue(domain string) string {
	if !c.TLSSni {
		return ""
	}
	value := c.TLSSniPattern
	if value == "" {
		return domain
	}
	// 应用 @domain 与 @random 位置变量
	value = replaceIgnoreCase(value, SniPatternDomain, domain)
	return replaceIgnoreCase(value,
		SniPatternRandom,
		strconv.FormatInt(time.Now().UnixNano()/int64(time.Millisecond), 10))
}

// ApplySniIPAddress 将 @ipaddress 变量替换为实际连接的IP
func ApplySniIPAddress(sniValue string, address net.IP) string {
	return replaceIgnoreCase(sniValue, SniPatternIPAddress, address.String())
}

// replaceIgnoreCase 大小写不敏感替换
func replaceIgnoreCase(value string, old string, new string) string {
	result := value
	offset := 0
	for {
		index := strings.Index(strings.ToLower(result[offset:]), strings.ToLower(old))
		if index < 0 {
			break
		}
		start := offset + index
		end := start + len(old)
		result = result[:start] + new + result[end:]
		offset = start + len(new)
	}
	return result
}
