package dnscrypt

import (
	"fmt"
	"strings"
)

// rewriteToml 重写配置：监听端口 / TTL / lb_strategy
// 保持原键名不变，仅替换值
func rewriteToml(content string, port int) string {
	replacements := map[string]string{
		"listen_addresses": fmt.Sprintf("['127.0.0.1:%d']", port),
		"lb_strategy":      "'ph'",
		"log_level":        "6",
		"cache_min_ttl":    "60",
		"cache_max_ttl":    "120",
		"cache_neg_min_ttl": "60",
		"cache_neg_max_ttl": "120",
	}
	listenReplaced := false
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		key := extractKey(trimmed)
		if value, ok := replacements[key]; ok && key != "" {
			comment := findTailComment(line)
			out = append(out, key+" = "+value+comment)
			if key == "listen_addresses" {
				listenReplaced = true
			}
			continue
		}
		out = append(out, line)
	}
	if !listenReplaced {
		out = append(out, "listen_addresses = ['127.0.0.1:"+itoa(port)+"']")
	}
	return strings.Join(out, "\n")
}

// extractKey 提取 "key = value" 的键
func extractKey(line string) string {
	index := strings.Index(line, "=")
	if index <= 0 {
		return ""
	}
	return strings.TrimSpace(strings.TrimSuffix(line[:index], " "))
}

// findTailComment 原行尾部注释
func findTailComment(line string) string {
	index := strings.Index(line, "#")
	if index > 0 {
		return " " + line[index:]
	}
	return ""
}

// itoa 端口转字符串
func itoa(port int) string {
	if port == 0 {
		return "0"
	}
	if port < 0 {
		return ""
	}
	digits := ""
	for port > 0 {
		digits = string(rune('0'+port%10)) + digits
		port = port / 10
	}
	return digits
}
