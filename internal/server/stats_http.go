package server

import (
	"encoding/json"
	"net/http"

	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

// StatsSource 流量数据来源
type StatsSource interface {
	GetFlowStatistics() StatsSummary
}

// StatsSummary 统计概要
type StatsSummary = stats.Statistics

// statsSource 全局统计源
var statsSource StatsSource

// SetStatsSource 设置统计数据来源
func SetStatsSource(src StatsSource) {
	statsSource = src
}

// writeStats /flowStatistics 端点
func writeStats(w http.ResponseWriter) {
	if statsSource == nil {
		w.Write([]byte("{}"))
		return
	}
	stats := statsSource.GetFlowStatistics()
	enc, _ := json.Marshal(stats)
	w.Header().Add("Content-Type", "application/json")
	w.Write(enc)
}
