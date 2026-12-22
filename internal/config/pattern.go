package config

import (
	"regexp"
	"strings"
)

// DomainPattern 域名表达式
// '*' 表示除 '.' 之外任意 0 到多个字符
type DomainPattern struct {
	domainPattern string
	regex         *regexp.Regexp
}

// NewDomainPattern 创建域名表达式
func NewDomainPattern(domainPattern string) *DomainPattern {
	regexPattern := regexp.QuoteMeta(domainPattern)
	regexPattern = strings.ReplaceAll(regexPattern, `\*`, `[^\.]*`)
	return &DomainPattern{
		domainPattern: domainPattern,
		regex:         regexp.MustCompile(`(?i)^` + regexPattern + `$`),
	}
}

// IsMatch 是否与指定域名匹配
func (p *DomainPattern) IsMatch(domain string) bool {
	return p.regex.MatchString(domain)
}

// Compare 与另一个表达式比较（排序用）：
// 先比较分段数量，再从右向左逐段比较，'*' 视为最大值
// 实际域名的优先级高于通配符表达式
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
