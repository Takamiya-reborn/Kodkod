package accel

import (
	"net"
	"strings"
)

// Set 维护加速域名匹配规则。
// 规则形式："foo.com" 精确匹配；".foo.com" 匹配 foo.com 及其任意子域名。
type Set struct {
	rules []rule
}

type rule struct {
	wild bool
	name string
}

func NewSet(list []string) *Set {
	ds := &Set{}
	seen := map[string]bool{}
	for _, r := range list {
		r = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(r, ".")))
		r = strings.TrimPrefix(r, "*")
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		if strings.HasPrefix(r, ".") {
			ds.rules = append(ds.rules, rule{wild: true, name: r})
		} else {
			ds.rules = append(ds.rules, rule{name: r})
		}
	}
	return ds
}

func (ds *Set) Match(host string) bool {
	host = NormalizeHost(host)
	if host == "" {
		return false
	}
	for _, r := range ds.rules {
		if host == r.name {
			return true
		}
		if r.wild && strings.HasSuffix(host, r.name) {
			return true
		}
	}
	return false
}

func NormalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	if h, _, err := net.SplitHostPort(host); err == nil && isValidHost(h) {
		host = h
	}
	return host
}

// isValidHost 防止把 IPv6 地址等 SplitHostPort 误拆的结果当作主机名。
func isValidHost(h string) bool {
	return h != "" && strings.Contains(h, ".") && !strings.Contains(h, ":")
}

// Rules 是默认加速规则。
var Rules = []string{
	// GitHub
	"github.com",
	".github.com",
	".githubusercontent.com",
	".githubassets.com",
	".github.io",
	// Steam
	"steampowered.com",
	".steampowered.com",
	"steamcommunity.com",
	".steamcommunity.com",
	".steamstatic.com",
	".steamcontent.com",
	".steamserver.net",
}

// Target 是一个加速对象（设置页里可独立开关）。
type Target struct {
	Name  string
	Hosts []string
}

// Targets 是内置加速对象。
var Targets = []Target{
	{"GitHub", []string{
		"github.com",
		"api.github.com",
		"gist.github.com",
		"codeload.github.com",
		"collector.github.com",
		"raw.githubusercontent.com",
		"gist.githubusercontent.com",
		"cloud.githubusercontent.com",
		"camo.githubusercontent.com",
		"avatars.githubusercontent.com",
		"objects.githubusercontent.com",
		"release-assets.githubusercontent.com",
	}},
	{"Steam", []string{
		"store.steampowered.com",
		"api.steampowered.com",
		"login.steampowered.com",
		"checkout.steampowered.com",
		"help.steampowered.com",
		"steamcommunity.com",
		"api.steamcommunity.com",
		"store.akamai.steamstatic.com",
		"cdn.cloudflare.steamstatic.com",
	}},
}

// HostGroup 返回 域名→加速对象名 的映射。
func HostGroup() map[string]string {
	m := map[string]string{}
	for _, t := range Targets {
		for _, h := range t.Hosts {
			m[h] = t.Name
		}
	}
	return m
}
