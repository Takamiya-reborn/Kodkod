# Kodkod

GitHub 加速工具（纯代理模式），Windows 单文件，零残留。

- 进程内 DoH 干净解析（223.5.5.5 / 1.1.1.1 / 8.8.8.8）
- IP 并发测速，自动选择最快
- TLS SNI 定制，绕过干扰
- 自动接管系统代理，退出时恢复

## 构建

```powershell
.\build.ps1
```

## 运行

双击 kodkod.exe（管理员账户静默提权）。关闭窗口会隐藏到系统托盘，程序继续运行；左键单击托盘图标可显示主界面，右键单击可打开菜单。从托盘菜单选择“退出”才会退出并恢复系统设置。

卸载 = 删除 exe。程序退出时会自动恢复系统代理、清除 git 配置、移除信任根中的 `kodkod.crt` 证书。

若进程被强杀有残留，执行一次清理命令：

```powershell
.\kodkod.exe uninstall
```

## 原理

1. 本地 HTTP 代理 (127.0.0.1:38457)，浏览器和 git 自动接管
2. CONNECT 隧道：配置域名 TLS 中间人转发（SNI 定制），其余直连
3. DoH 解析真实 IP，TCP 连接测速选最快
4. 自签证书自动装入 Windows 信任根

## 注意

- **代理软件冲突**：Clash/V2Ray 等同样接管系统代理，kodkod 启动会覆盖其设置（退出恢复）。建议二选一
- Firefox 需手动导入证书（可运行 exe 后从信任根导出 `kodkod.crt`）
- SSH (git@github.com) 和 git:// 协议不经代理，不加速

## 自定义

config.json（可选）覆盖域名配置。
