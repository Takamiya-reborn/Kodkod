package resolver

import (
	"encoding/json"
)

// storedEntry 持久化条目
type storedEntry struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// decodeStored 解析持久化数据
func decodeStored(data []byte) (map[string]int, error) {
	result := make(map[string]int)
	var entries []storedEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	for _, entry := range entries {
		result[entry.Host] = entry.Port
	}
	return result, nil
}

// encodeStored 编码持久化数据
func encodeStored(stored map[string]int) ([]byte, error) {
	entries := make([]storedEntry, 0)
	for host, port := range stored {
		entries = append(entries, storedEntry{Host: host, Port: port})
	}
	return json.MarshalIndent(entries, "", "  ")
}
