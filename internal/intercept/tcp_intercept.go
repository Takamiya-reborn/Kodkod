package intercept

// TcpInterceptor TCP 端口重定向拦截
type TcpInterceptor struct {
	OldPort int
	NewPort int
}

// NewTcpInterceptor 创建 TCP 拦截器
func NewTcpInterceptor(oldPort int, newPort int) *TcpInterceptor {
	return &TcpInterceptor{OldPort: oldPort, NewPort: newPort}
}

// Filter 拦截规则
func (i *TcpInterceptor) Filter() string {
	if i.OldPort == i.NewPort {
		return "false"
	}
	return "loopback and (tcp.DstPort == " +
		itoa(i.OldPort) + " or tcp.SrcPort == " +
		itoa(i.NewPort) + ")"
}

// RewritePacket 改写包端口
// 返回 true 表示包被修改
func (i *TcpInterceptor) RewritePacket(data []byte) bool {
	packet, ok := parseIPPacket(data)
	if !ok || packet.Proto != 6 {
		return false
	}
	offset := packet.HeaderLen
	if offset+4 > len(data) {
		return false
	}
	src := uint16(data[offset])<<8 | uint16(data[offset+1])
	dst := uint16(data[offset+2])<<8 | uint16(data[offset+3])
	if int(dst) == i.OldPort {
		setTcpPort(data, offset, src, uint16(i.NewPort))
		return true
	}
	if int(src) == i.NewPort {
		setTcpPort(data, offset, uint16(i.OldPort), dst)
		return true
	}
	return false
}

// setTcpPort 写入源/目的端口
func setTcpPort(data []byte, offset int, src uint16, dst uint16) {
	data[offset] = byte(src >> 8)
	data[offset+1] = byte(src)
	data[offset+2] = byte(dst >> 8)
	data[offset+3] = byte(dst)
}
