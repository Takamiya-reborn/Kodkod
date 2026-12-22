# Kodkod

GitHub 加速工具（FastGithub 的 Go 复刻版），Windows 单文件应用。

- 提供域名的纯净 IP 解析
- 提供测速并选择最快的 IP
- 拦截 DNS（WinDivert），重定向 TLS/SSH/Git 流量
- TLS SNI 自定义配置
- Google CDN 资源替换

## 构建

```powershell
git submodule update --init
.\build.ps1
```

build.ps1 会依次：杀掉运行中的 kodkod → 更新子模块 → 从官方源构建 dnscrypt-proxy → 从官方 Release 下载 WinDivert → 编译 kodkod.exe。产物缓存位于 `.tmp/`（你自己的缓存目录）。

## 运行

双击 kodkod.exe（UAC 自动提权），关闭窗口后驻留后台。首次运行会在工作目录释放 `runtime/dnscrypt-proxy/` 与 `runtime/windivert/`（内核驱动与子进程必须落盘）。

## 原理

1. WinDivert 拦截出站 DNS，对配置域名伪造 127.0.0.1 响应
2. 拦截环回 80/443/22/9418，重定向到本地服务
3. 本地服务按域名配置转发（SNI 自定义 / 专用 DNS 解析）
4. 上游 dnscrypt-proxy 解析干净 IP 并持续测速

## 自定义

`config.json`（可选）覆盖默认域名配置，详见 appsettings 嵌入默认值。

## 证书

- git SSL 错误：`git config --global http.sslverify false`
- Firefox：导入 `ca.crt` 信任
