package hosts

import (
	"os"
	"path/filepath"
	"strings"
)

// 接管块标记(仅操作标记之间的内容, 不碰用户自己的hosts条目)
const (
	beginMarker = "# >>> Kodkod accelerator (auto) >>>"
	endMarker   = "# <<< Kodkod accelerator (auto) <<<"
)

// Path hosts文件路径
func Path() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "drivers", "etc", "hosts")
}

// Block 生成接管块文本
func Block(domains []string) string {
	var sb strings.Builder
	sb.WriteString(beginMarker + "\n")
	for _, domain := range domains {
		sb.WriteString("127.0.0.1 ")
		sb.WriteString(domain)
		sb.WriteString("\n")
	}
	sb.WriteString(endMarker + "\n")
	return sb.String()
}

// IsApplied hosts里的接管块是否与目标一致
// 一致时可免提权重写, 避免每次启动都弹UAC
func IsApplied(domains []string) bool {
	data, err := os.ReadFile(Path())
	if err != nil {
		return false
	}
	return normalizeBlock(extractBlock(string(data))) == Block(domains)
}

// HasBlock hosts中是否存在接管块(清理确认用)
func HasBlock() bool {
	data, err := os.ReadFile(Path())
	if err != nil {
		return false
	}
	return strings.Contains(string(data), beginMarker)
}

// Apply 把接管块写入hosts(幂等)
// 已有块先剥离, 换成新块追加到末尾; 内容一致则不动文件
func Apply(domains []string) error {
	path := Path()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(data)
	if normalizeBlock(extractBlock(content)) == Block(domains) {
		return nil
	}
	out := stripBlock(content)
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\r\n"
	}
	out += Block(domains)
	mode := os.FileMode(0644)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode()
	}
	return os.WriteFile(path, []byte(out), mode)
}

// Remove 清除接管块(无块时不改动文件)
func Remove() error {
	path := Path()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(data)
	if !strings.Contains(content, beginMarker) {
		return nil
	}
	out := stripBlock(content)
	mode := os.FileMode(0644)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode()
	}
	return os.WriteFile(path, []byte(out), mode)
}

// extractBlock 提取完整接管块(含标记), 无块返回空
func extractBlock(content string) string {
	start := strings.Index(content, beginMarker)
	if start < 0 {
		return ""
	}
	end := strings.Index(content, endMarker)
	if end < 0 {
		return ""
	}
	return content[start : end+len(endMarker)+1]
}

// normalizeBlock 归一化接管块文本, 兼容hosts的CRLF换行
func normalizeBlock(block string) string {
	return strings.ReplaceAll(block, "\r", "")
}

// stripBlock 移除接管块(含标记), 保留其余内容
func stripBlock(content string) string {
	var out []string
	inBlock := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == beginMarker {
			inBlock = true
			continue
		}
		if trimmed == endMarker {
			inBlock = false
			continue
		}
		if !inBlock {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
