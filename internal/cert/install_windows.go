package cert

import (
	"os"
	"os/exec"
)

// InstallCA 安装并信任CA证书到 LocalMachine\Root
// 先删除同名旧证书，再添加新证书
func InstallCA(dir string, commonName string) error {
	caCertPath := CertFilePath(dir)
	if _, err := os.Stat(caCertPath); err != nil {
		return err
	}
	// 删除同名旧证书（忽略错误）
	exec.Command("certutil", "-delstore", "Root", commonName).Run()
	// 添加新证书
	output, err := exec.Command("certutil", "-addstore", "Root", caCertPath).CombinedOutput()
	if err != nil {
		return err
	}
	_ = output
	return nil
}
