package config

import (
	"net"
	"strconv"
	"strings"
	"time"
)

// ResponseConfig 阻断响应配置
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
	Tunnel                bool            `json:"Tunnel"` // 直连隧道不MITM: 多源解析竞速拨号后TLS原样透传, 用于不信任系统证书库的客户端(npm/pip自带CA包)
	IPAddress             string          `json:"IPAddress"`
	Timeout               string          `json:"Timeout"`
	Destination           string          `json:"Destination"`
	Response              *ResponseConfig `json:"Response"`
}

// GetTimeout 超时时长, 格式 "00:02:00"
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

// GetIPAddress 自定义IP
func (c *DomainConfig) GetIPAddress() net.IP {
	if c.IPAddress == "" {
		return nil
	}
	return net.ParseIP(c.IPAddress)
}

// SniPattern SNI变量
const (
	SniPatternDomain    = "@domain"
	SniPatternIPAddress = "@ipaddress"
	SniPatternRandom    = "@random"
)

// GetSniValue SNI值, false表示不发SNI
func (c *DomainConfig) GetSniValue(domain string) string {
	if !c.TLSSni {
		return ""
	}
	value := c.TLSSniPattern
	if value == "" {
		return domain
	}
	value = replaceIgnoreCase(value, SniPatternDomain, domain)
	return replaceIgnoreCase(value,
		SniPatternRandom,
		strconv.FormatInt(time.Now().UnixNano()/int64(time.Millisecond), 10))
}

// ApplySniIPAddress 替换 @ipaddress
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
