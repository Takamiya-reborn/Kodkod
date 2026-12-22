package intercept

import (
	"encoding/binary"
	"net"
)

// IPPacket IP 包头解析
type IPPacket struct {
	IPv6    bool
	Src     net.IP
	Dst     net.IP
	Proto   uint8
	HeaderLen int
	TotalLen  int
}

// parseIPPacket 解析 IPv4/IPv6 包头
func parseIPPacket(data []byte) (*IPPacket, bool) {
	if len(data) < 40 {
		return nil, false
	}
	version := data[0] >> 4
	if version == 4 {
		if len(data) < 20 {
			return nil, false
		}
		ihl := (data[0] & 0x0F) * 4
		if int(ihl) < 20 {
			return nil, false
		}
		totalLen := binary.BigEndian.Uint16(data[2:4])
		return &IPPacket{
			IPv6:      false,
			Src:       net.IPv4(data[12], data[13], data[14], data[15]),
			Dst:       net.IPv4(data[16], data[17], data[18], data[19]),
			Proto:     data[9],
			HeaderLen: int(ihl),
			TotalLen:  int(totalLen),
		}, true
	}
	if version == 6 {
		return &IPPacket{
			IPv6:      true,
			Src:       net.IP(data[8:24]),
			Dst:       net.IP(data[24:40]),
			Proto:     data[6],
			HeaderLen: 40,
			TotalLen:  40 + int(binary.BigEndian.Uint16(data[4:6])),
		}, true
	}
	return nil, false
}

// reverseIP 反转 IPv4/IPv6 报头的源/目标地址
func reverseIP(data []byte) {
	version := data[0] >> 4
	if version == 4 {
		copySrc := data[12:16]
		copyDst := data[16:20]
		for i := 0; i < 4; i++ {
			data[12+i] = copyDst[i]
			data[16+i] = copySrc[i]
		}
		return
	}
	src := make([]byte, 16)
	dst := make([]byte, 16)
	copy(src, data[8:24])
	copy(dst, data[24:40])
	for i := 0; i < 16; i++ {
		data[8+i] = dst[i]
		data[24+i] = src[i]
	}
}
