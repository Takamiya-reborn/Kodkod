package intercept

import (

	"github.com/miekg/dns"
	"strings"
)

// DnsInterceptor DNS UDP 53 端口拦截
type DnsInterceptor struct {
	matchFunc  func(domain string) bool
}

// NewDnsInterceptor 创建 DNS 拦截器
func NewDnsInterceptor(match func(string) bool) *DnsInterceptor {
	return &DnsInterceptor{matchFunc: match}
}

// filter 拦截规则
func (i *DnsInterceptor) Filter() string {
	return "udp.DstPort == 53"
}

// IsIntercept 判断是否需要伪造响应
func (i *DnsInterceptor) IsIntercept(question *dns.Question) bool {
	if question == nil {
		return false
	}
	if question.Qtype != dns.TypeA && question.Qtype != dns.TypeAAAA {
		return false
	}
	name := strings.ToLower(strings.TrimSuffix(question.Name, "."))
	return i.matchFunc(name)
}



// BuildResponse 创建伪造响应
func (i *DnsInterceptor) BuildResponse(request *dns.Msg) *dns.Msg {
	response := new(dns.Msg)
	response.SetReply(request)
	for _, q := range request.Question {
		if q.Qtype == dns.TypeA {
			rr, _ := dns.NewRR(q.Name + " 300 IN A 127.0.0.1")
			if rr != nil {
				response.Answer = append(response.Answer, rr)
			}
		} else if q.Qtype == dns.TypeAAAA {
			rr, _ := dns.NewRR(q.Name + " 300 IN AAAA ::1")
			if rr != nil && response != nil {
				response.Answer = append(response.Answer, rr)
			}
		}
	}
	return response
}
