package dns

import (
	"errors"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/log"
)

// ErrFamilyUnavailable 候选全为被判定不可达的协议族(如无IPv6路由时仅剩AAAA)
var ErrFamilyUnavailable = errors.New("address family unreachable")

// ipv6GatePeriod IPv6不可达记忆时长: 被动过期自动恢复, 再次失败自动续期
const ipv6GatePeriod = 5 * time.Minute

// familyGate IPv6协议族不可达记忆: 无IPv6路由时AAAA候选必然拨号失败,
// 命中网络不可达类错误后整体暂停AAAA候选, 避免纯IPv6域名死循环拨号、
// 测速缓存被反复清空殃及全站排序; IPv6恢复路由后最多一个记忆周期内自动回归
var familyGate struct {
	mu    sync.Mutex
	until time.Time
}

// NoteDialFailure 拨号失败分类: IPv6地址命中网络不可达类错误时记录协议族不可达
func NoteDialFailure(addr net.IP, err error) {
	if err == nil || addr == nil || addr.To4() != nil || !networkUnreachable(err) {
		return
	}
	familyGate.mu.Lock()
	armed := time.Now().Before(familyGate.until)
	familyGate.until = time.Now().Add(ipv6GatePeriod)
	familyGate.mu.Unlock()
	if !armed {
		log.Info("ipv6 network unreachable, aaaa candidates paused for %v", ipv6GatePeriod)
	}
}

// IPv6Unavailable IPv6协议族是否处于不可达记忆期
func IPv6Unavailable() bool {
	familyGate.mu.Lock()
	defer familyGate.mu.Unlock()
	return time.Now().Before(familyGate.until)
}

// FilterAddresses 按协议族可用性过滤候选: IPv6记忆期内剔除纯IPv6地址,
// IPv4与IPv4映射地址不受影响; 全被剔除时返回空, 由调用方快速失败或走兜底
func FilterAddresses(addresses []net.IP) []net.IP {
	if !IPv6Unavailable() {
		return addresses
	}
	out := make([]net.IP, 0, len(addresses))
	for _, addr := range addresses {
		if addr.To4() != nil {
			out = append(out, addr)
		}
	}
	return out
}

// networkUnreachable 网络层不可达类错误: 整个协议族无路由, 而非单个IP故障
func networkUnreachable(err error) bool {
	return errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.ENETDOWN)
}
