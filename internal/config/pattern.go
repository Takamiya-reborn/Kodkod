package config

import (
	"regexp"
	"strings"
)

// DomainPattern 域名表达式, '*' 通配
type DomainPattern struct {
	domainPattern string
	regex         *regexp.Regexp
}

// NewDomainPattern 创建表达式
func NewDomainPattern(domainPattern string) *DomainPattern {
	regexPattern := regexp.QuoteMeta(domainPattern)
	regexPattern = strings.ReplaceAll(regexPattern, `\*`, `[^\.]*`)
	return &DomainPattern{
		domainPattern: domainPattern,
		regex:         regexp.MustCompile(`(?i)^` + regexPattern + `$`),
	}
}

// IsMatch 域名匹配
func (p *DomainPattern) IsMatch(domain string) bool {
	return p.regex.MatchString(domain)
}

// Compare 排序: 分段数, 右向左逐段, '*' 最大
func (p *DomainPattern) Compare(other *DomainPattern) int {
	if other == nil {
		return 1
	}
	x := strings.Split(p.domainPattern, ".")
	y := strings.Split(other.domainPattern, ".")
	if value := len(x) - len(y); value != 0 {
		return value
	}
	for i := len(x) - 1; i >= 0; i-- {
		px := strings.ReplaceAll(x[i], "*", "\uffff")
		py := strings.ReplaceAll(y[i], "*", "\uffff")
		if value := strings.Compare(px, py); value != 0 {
			return value
		}
	}
	return 0
}

// String 文本表示
func (p *DomainPattern) String() string {
	return p.domainPattern
}
