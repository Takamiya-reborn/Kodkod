package intercept

import (
	"github.com/miekg/dns"

	"github.com/Takamiya-reborn/kodkod/internal/log"
	"sync"
)

// Runner 运行拦截器
type Runner struct {
	mu     sync.Mutex
	diverts []*Divert
}

// NewRunner 创建 Runner
func NewRunner() *Runner {
	return &Runner{diverts: make([]*Divert, 0)}
}

// IsAvailable 检查 WinDivert 可用
func IsAvailable() bool {
	InitDLL("")
	return wdLL.Load() == nil
}

// StartDnsInterceptor 开始拦截 DNS 流量
// 拦截 UDP 53 包并伪造响应
func (r *Runner) StartDnsInterceptor(match func(string) bool) error {
	ic := NewDnsInterceptor(match)
	divert, err := OpenDivert(ic.Filter(), LayerNetwork)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.diverts = append(r.diverts, divert)
	r.mu.Unlock()
	go func() {
		packet := make([]byte, 65535)
		for {
			length, addr, err := divert.Recv(packet)
			if err != nil {
				log.Error("dns recv failed: %v", err)
				return
			}
			log.Debug("dns packet received %d bytes", length)
			modified, respLen := InterceptDnsPacket(packet[:length], ic)
			if modified {
				newAddr := *addr
				if newAddr.Flags&FlagLoopback == 0 {
					newAddr.Flags &^= FlagOutbound
				}
				newAddr.Flags |= FlagImpostor
				divert.CalcChecksums(packet, respLen, &newAddr)
				divert.Send(packet, respLen, &newAddr)
				continue
			}
			divert.Send(packet, length, addr)
		}
	}()
	return nil
}

// InterceptDnsPacket 解析 DNS 并返回伪造响应
// 返回 是否修改 以及新响应的长度
func InterceptDnsPacket(data []byte, ic *DnsInterceptor) (bool, int) {
	udpOffset, ok := getUDPHeaderOffset(data)
	if !ok {
		return false, len(data)
	}
	_, dst, ok := getUDPPorts(data)
	if !ok || dst != 53 {
		return false, len(data)
	}
	payloadOffset := udpOffset + 8
	payload := data[payloadOffset:]
	msg := new(dns.Msg)
	if err := msg.Unpack(payload); err != nil {
		log.Debug("dns unpack failed: %v", err)
		return false, len(data)
	}
	if len(msg.Question) == 0 {
		return false, len(data)
	}
	first := msg.Question[0]
	if !ic.IsIntercept(&first) {
		log.Debug("dns not intercepted: %s type=%d", first.Name, first.Qtype)
		return false, len(data)
	}
	log.Debug("dns hijacked: %s", first.Name)
	response := ic.BuildResponse(msg)
	respBytes, packErr := response.Pack()
	if packErr != nil {
		return false, len(data)
	}
	return applyNewUDPPayload(data, payloadOffset, respBytes)
}

// applyNewUDPPayload 用新的DNS payload 替换原有 payload
// 返回 是否修改 以及新数据总长度
func applyNewUDPPayload(data []byte, udpOffset int, payload []byte) (bool, int) {
	newTotal := udpOffset + 8 + len(payload)
	if newTotal > len(data) {
		return false, len(data)
	}
	// 复制 payload 到 udpOffset+8 之后
	for i, b := range payload {
		data[udpOffset+8+i] = b
	}
	// 反转 IP 地址（响应方向）
	reverseIP(data)
	// 反转 UDP 端口
	swapPorts(data, udpOffset)
	// 更新 IP 总长度和 UDP 长度
	updateLengths(data, udpOffset, len(payload))
	return true, newTotal
}

// StartTcpInterceptors 开始 TCP 端口重定向
func (r *Runner) StartTcpInterceptor(oldPort int, newPort int) error {
	ic := NewTcpInterceptor(oldPort, newPort)
	if ic.OldPort == ic.NewPort {
		return nil
	}
	divert, err := OpenDivert(ic.Filter(), LayerNetwork)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.diverts = append(r.diverts, divert)
	r.mu.Unlock()
	go func() {
		packet := make([]byte, 65535)
		for {
			length, addr, err := divert.Recv(packet)
			if err != nil {
				return
			}
			if ic.RewritePacket(packet[:length]) {
				newAddr := *addr
				newAddr.Flags |= FlagImpostor
				divert.CalcChecksums(packet, length, &newAddr)
				divert.Send(packet, length, &newAddr)
				continue
			}
			divert.Send(packet, length, addr)
		}
	}()
	return nil
}

// Stop 停止所有拦截
func (r *Runner) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.diverts {
		d.ShutdownRecv()
	}
	for _, d := range r.diverts {
		d.Close()
	}
	r.diverts = r.diverts[:0]
}
