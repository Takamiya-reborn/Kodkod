package stats

import (
	"sync"
	"time"
)

// Stats 5 秒滑动窗口流量统计
type Stats struct {
	mu       sync.Mutex
	read     []tick
	write    []tick
	totalRead  uint64
	totalWrite uint64
}

// tick 一个流量样本
type tick struct {
	at     time.Time
	length int
}

// FlowType 流量方向
type FlowType int

const (
	Read  FlowType = iota  // 收到数据
	Write                  // 发送数据
)

const intervalSeconds = 5

// OnFlow 记录一次流量
func (s *Stats) OnFlow(flowType FlowType, length int) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if flowType == Read {
		s.totalRead += uint64(length)
		s.read = append(s.read, tick{now, length})
	} else {
		s.totalWrite += uint64(length)
		s.write = append(s.write, tick{now, length})
	}
}

// Statistics 流量统计结果
type Statistics struct {
	TotalRead  uint64  `json:"totalRead"`
	TotalWrite uint64  `json:"totalWrite"`
	ReadRate   float64 `json:"readRate"`
	WriteRate  float64 `json:"writeRate"`
}

// GetFlowStatistics 获取当前速率与总量
func (s *Stats) GetFlowStatistics() Statistics {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	sumRead := 0
	s.read, sumRead = clean(s.read, now)
	sumWrite := 0
	s.write, sumWrite = clean(s.write, now)
	return Statistics{
		TotalRead:  s.totalRead,
		TotalWrite: s.totalWrite,
		ReadRate:   float64(sumRead) / intervalSeconds,
		WriteRate:  float64(sumWrite) / intervalSeconds,
	}
}

// clean 清理过期样本并求和
func clean(ticks []tick, now time.Time) ([]tick, int) {
	sum := 0
	keep := ticks[:0]
	for _, t := range ticks {
		if now.Sub(t.at) < intervalSeconds*time.Second {
			sum += t.length
			keep = append(keep, t)
		}
	}
	return keep, sum
}
