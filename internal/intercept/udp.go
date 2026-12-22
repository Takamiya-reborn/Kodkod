package intercept

import (
	"encoding/binary"
)

// UDPPortOff UDP 源端口位置
func getUDPHeaderOffset(data []byte) (int, bool) {
	packet, ok := parseIPPacket(data)
	if !ok || packet.Proto != 17 {
		return 0, false
	}
	offset := packet.HeaderLen
	if packet.IPv6 {
		// 跳过 IPv6 扩展头
		offset = 40
		for {
			if offset+2 > len(data) {
				return 0, false
			}
			next := data[offset]
			if next == 17 || next == 6 || next == 58 {
				offset += 8 * int(data[offset+1]) / 1
				break
			}
			offset += 8 + 8*int(data[offset+1])
			if offset >= len(data) {
				return 0, false
			}
		}
	}
	return offset, true
}

// getUDPPorts 获取源/目的端口
func getUDPPorts(data []byte) (uint16, uint16, bool) {
	offset, ok := getUDPHeaderOffset(data)
	if !ok {
		return 0, 0, false
	}
	src := binary.BigEndian.Uint16(data[offset : offset+2])
	dst := binary.BigEndian.Uint16(data[offset+2 : offset+4])
	return src, dst, true
}

// swapPorts 反转 UDP 端口
func swapPorts(data []byte, udpOffset int) {
	src := data[udpOffset : udpOffset+2]
	dst := data[udpOffset+2 : udpOffset+4]
	copyTemp := make([]byte, 2)
	copy(copyTemp, src)
	copy(src, dst)
	copy(dst, copyTemp)
}

// updateLengths 更新 IP 总长度和 UDP 长度字段
func updateLengths(data []byte, udpOffset int, payloadLen int) {
	udpLen := 8 + payloadLen
	version := data[0] >> 4
	// UDP 长度
	data[udpOffset+4] = byte(udpLen >> 8)
	data[udpOffset+5] = byte(udpLen)
	if version == 4 {
		totalLen := udpOffset + udpLen
		data[2] = byte(totalLen >> 8)
		data[3] = byte(totalLen)
	} else if version == 6 {
		payloadIPv6 := udpOffset - 40 + udpLen
		data[4] = byte(payloadIPv6 >> 8)
		data[5] = byte(payloadIPv6)
	}
}
