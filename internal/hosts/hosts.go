package hosts

import (
	"os"
	"path/filepath"
	"strings"
)

// 接管块标记, 只动标记间内容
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

// IsApplied 接管块是否与目标一致(一致免提权)
// 按生效条目比对, 容忍第三方工具混入的注释行(如UU的#uu_acc停用条目)
func IsApplied(domains []string) bool {
	data, err := os.ReadFile(Path())
	if err != nil {
		return false
	}
	return sameDomains(blockDomains(extractBlock(string(data))), domains)
}

// HasBlock 是否存在接管块
func HasBlock() bool {
	data, err := os.ReadFile(Path())
	if err != nil {
		return false
	}
	return strings.Contains(string(data), beginMarker)
}

// Apply 写入接管块(幂等, 一致则不动)
func Apply(domains []string) error {
	path := Path()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(data)
	if sameDomains(blockDomains(extractBlock(content)), domains) {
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

// Remove 清除接管块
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

// extractBlock 提取接管块, 无块返回空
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

// blockDomains 提取块内生效条目(非注释的127.0.0.1行)
func blockDomains(block string) []string {
	var domains []string
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(strings.ReplaceAll(line, "\r", ""))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 2 && fields[0] == "127.0.0.1" {
			domains = append(domains, fields[1])
		}
	}
	return domains
}

// sameDomains 条目列表是否一致(顺序无关)
func sameDomains(a []string, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, d := range a {
		seen[d]++
	}
	for _, d := range b {
		seen[d]--
		if seen[d] < 0 {
			return false
		}
	}
	return true
}

// stripBlock 移除接管块, 保留其余
// 块内第三方注释行(如UU的#uu_acc停用条目)不吞, 只清本工具写入的生效条目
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
		if inBlock && !strings.HasPrefix(trimmed, "#") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
