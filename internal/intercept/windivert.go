package intercept

import (
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

var (
	wdLL              *syscall.LazyDLL
	procOpen          *syscall.LazyProc
	procRecv          *syscall.LazyProc
	procSend          *syscall.LazyProc
	procShutdown      *syscall.LazyProc
	procClose         *syscall.LazyProc
	procCalcChecksums *syscall.LazyProc
	initOnce          sync.Once
)

// InitDLL 初始化 WinDivert.dll（优先使用指定目录）
func InitDLL(dir string) {
	initOnce.Do(func() {
		if dir != "" {
			wdLL = syscall.NewLazyDLL(filepath.Join(dir, "WinDivert.dll"))
		} else {
			wdLL = syscall.NewLazyDLL("WinDivert.dll")
		}
		procOpen = wdLL.NewProc("WinDivertOpen")
		procRecv = wdLL.NewProc("WinDivertRecv")
		procSend = wdLL.NewProc("WinDivertSend")
		procShutdown = wdLL.NewProc("WinDivertShutdown")
		procClose = wdLL.NewProc("WinDivertClose")
		procCalcChecksums = wdLL.NewProc("WinDivertHelperCalcChecksums")
	})
}

// WindivertLayer 重定向层
type WindivertLayer uint8

const (
	LayerNetwork WindivertLayer = 0 // 网络层（WinDivert v2 定义 NETWORK=0）
)

// WindivertAddress 网络包地址（24字节）
type WindivertAddress struct {
	Timestamp int64
	Layer     uint8
	Event     uint8
	Flags     uint8
	Reserved1 uint8
	Reserved2 uint32
	IfIdx     int32
	SubIfIdx  int32
}

// Flags 位标志（位于 Flags 字节）
const (
	FlagSniffed     = 1
	FlagOutbound    = 2
	FlagLoopback    = 4
	FlagImpostor    = 8
	FlagIPv6        = 16
	FlagIPChecksum  = 32
	FlagTCPChecksum = 64
	FlagUDPChecksum = 128
)

// Divert WinDivert 实例
type Divert struct {
	handle uintptr
}

// OpenDivert 打开 WinDivert 实例
func OpenDivert(filter string, layer WindivertLayer) (*Divert, error) {
	InitDLL("")
	filterPtr, _ := syscall.BytePtrFromString(filter)
	handle, _, err := procOpen.Call(
		uintptr(unsafe.Pointer(filterPtr)),
		uintptr(layer),
		0,
		0,
	)
	if handle == 0 || handle == ^uintptr(0) {
		return nil, err
	}
	return &Divert{handle: handle}, nil
}

// Recv 读取一个包
func (d *Divert) Recv(packet []byte) (int, *WindivertAddress, error) {
	var recvLen uint32
	var addr WindivertAddress
	ok, _, err := procRecv.Call(
		d.handle,
		uintptr(unsafe.Pointer(&packet[0])),
		uintptr(len(packet)),
		uintptr(unsafe.Pointer(&recvLen)),
		uintptr(unsafe.Pointer(&addr)),
	)
	if ok == 0 {
		return 0, nil, err
	}
	return int(recvLen), &addr, nil
}

// Send 发送一个包
func (d *Divert) Send(packet []byte, length int, addr *WindivertAddress) error {
	var sendLen uint32
	ok, _, err := procSend.Call(
		d.handle,
		uintptr(unsafe.Pointer(&packet[0])),
		uintptr(length),
		uintptr(unsafe.Pointer(&sendLen)),
		uintptr(unsafe.Pointer(addr)),
	)
	if ok == 0 {
		return err
	}
	return nil
}

// RecvAsync 非阻塞读包（配合 Overlapped）
func (d *Divert) ShutdownRecv() {
	procShutdown.Call(d.handle, 1)
}

// Close 关闭 WinDivert 实例
func (d *Divert) Close() {
	procClose.Call(d.handle)
}

// CalcChecksums 重新计算包的校验和
func (d *Divert) CalcChecksums(packet []byte, length int, addr *WindivertAddress) {
	procCalcChecksums.Call(
		uintptr(unsafe.Pointer(&packet[0])),
		uintptr(length),
		uintptr(unsafe.Pointer(addr)),
		0,
	)
}

