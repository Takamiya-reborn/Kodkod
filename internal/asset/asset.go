package asset

import (
	"io/fs"
	"os"
	"path/filepath"
)

var (
	dnscryptSource  fs.FS
	windivertSource fs.FS
)

// embed 子路径（根包注入的资源FS根为 third_party/assets）
const (
	dnscryptSubPath  = "third_party/assets/dnscrypt-proxy"
	windivertSubPath = "third_party/assets/windivert"
)

// SetSource 注入第三方资源FS
func SetSource(dnscrypt fs.FS, windivert fs.FS) {
	dnscryptSource = dnscrypt
	windivertSource = windivert
}

// ExtractSub 解压子目录到目标路径
func ExtractSub(source fs.FS, sub string, target string) error {
	if err := os.MkdirAll(target, 0755); err != nil {
		return err
	}
	entries, err := fs.ReadDir(source, sub)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		dstPath := filepath.Join(target, entry.Name())
		if entry.IsDir() {
			os.MkdirAll(dstPath, 0755)
			continue
		}
		data, err := fs.ReadFile(source, sub+"/"+entry.Name())
		if err != nil {
			return err
		}
		os.WriteFile(dstPath, data, 0644)
	}
	return nil
}
// ExtractAll releases the third-party resources to the exe directory
func ExtractAll(baseDir string) (string, error) {
	dErr := ExtractSub(dnscryptSource, dnscryptSubPath, filepath.Join(baseDir, "dnscrypt-proxy"))
	wErr := ExtractSub(windivertSource, windivertSubPath, baseDir)
	if dErr != nil {
		return baseDir, dErr
	}
	return baseDir, wErr
}
