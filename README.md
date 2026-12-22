# Kodkod

GitHub 加速工具（FastGithub 的 Go 复刻版），Windows 单文件应用。

- 提供域名的纯净 IP 解析（dnscrypt-proxy）
- 提供测速并选择最快的 IP
- 拦截 DNS（WinDivert），重定向 TLS/SSH/Git 流量
- TLS SNI 自定义配置
- Google CDN 资源替换

## 构建

```powershell
go build -tags production -ldflags "-H windowsgui" -o kodkod.exe .
```

第三方二进制（dnscrypt-proxy、WinDivert 2.2.2）位于 `third_party/assets/`，随程序嵌入，运行时释放。

## 运行

双击 `kodkod.exe`（需要管理员权限：UAC 提升）。窗口关闭后最小化到后台继续运行。

运行产物（均在工作目录）：

| 文件/目录 | 说明 |
|---|---|
| `logs/kodkod-YYYYMMDD.log` | 运行日志 |
| `ca.crt` / `ca.key` | 本地 CA |
| `probe-cache.json` | 域名端点缓存 |
| `dnscrypt-proxy/` | dnscrypt-proxy 及配置 |
| `WinDivert.dll` / `WinDivert*.sys` | WinDivert |

## 原理

1. WinDivert 拦截出站 DNS，对配置域名伪造 127.0.0.1 响应
2. 拦截环回 80/443/22/9418 端口，重定向到本地服务
3. 本地服务按域名配置转发（自定义 SNI / IP 解析）
4. 上游使用 dnscrypt-proxy 解析干净 IP 并持续测速

## 自定义

修改 `config.json`（可选，覆盖默认配置）：

```json
{
  "FastGithub": {
    "HttpProxyPort": 38457,
    "FallbackDns": ["8.8.8.8:53"],
    "DomainConfigs": {
      "github.com": { "TlsSni": false }
    }
  }
}
```

## 证书

- git 报 SSL 错误：`git config --global http.sslverify false`
- Firefox：导入 `ca.crt` 并信任
