<div align="center">

<img src="public/logo.png" width="96" alt="Kodkod logo" />

# Kodkod

</div>

轻量的 GitHub / Steam **连接优化**工具。测出每个加速域名延迟最低的可用 IP,
写入系统 hosts 让直连更快——**不是代理,不接管流量,零注入,绿色无残留**。

## 特点

- **不是代理**:不改系统代理、不监听流量端口、不装证书、不改注册表、
  不注入任何进程。Clash / v2ray 等代理工具可以照常使用,互不影响
- **绿色无残留**:运行期的唯一系统写入是 hosts 文件里的 kodkod 标记块;
  关闭软件自动还原,异常退出(强杀/断电)后下次启动也会先清扫。设置保存在 exe 旁的 config.json,删除即恢复默认
- **自动过滤假 IP**:测速走真实 TLS 握手并强制证书校验,
  被污染/劫持的 IP 自动淘汰
- 单个二进制(~7.6MB),纯 Go 标准库,零第三方依赖,内嵌原生 JS 管理页

## 模块

| 模块       | 目录                  | 职责                                                                             |
| ---------- | --------------------- | -------------------------------------------------------------------------------- |
| 测速引擎   | `internal/probe/`     | DoH(阿里/DNSPod/Cloudflare)+ 系统 DNS + 内置 GitHub IP 段收集候选,TLS 握手测延迟 |
| hosts 加速 | `internal/hostsfile/` | 把测速结果写入/移除 hosts 的 kodkod 管理块,带坏块保护                            |
| 原生客户端 | `frontend/dist/`      | Wails (WebView2) 原生窗口:主页仪表盘 + 设置页,内嵌编译无运行时解压               |
| 日志缓冲   | `internal/logbuf/`    | 有环日志缓冲,页面增量拉取                                                        |
| 域名表     | `internal/accel/`     | GitHub + Steam 内置加速对象（设置页可分组开关）                                  |
| 托盘       | `internal/tray/`      | 纯 syscall 系统托盘图标与菜单，关窗可最小化到托盘                                |

## 用法

```powershell
go build -ldflags "-s -w" -o kodkod.exe .

.\kodkod.exe            # 启动,浏览器打开 http://127.0.0.1:8118
```

管理页两个 tab:

- **日志**:实时测速日志 + 各域名最优 IP / 延迟表格
- **设置**:hosts 加速开关(写入需管理员权限,可点「以管理员身份重启」)、
  立即重新测速

也可以纯命令行使用:

```powershell
.\kodkod.exe -probe-only        # 只测速,打印结果
.\kodkod.exe -hosts             # 启动即开启 hosts 加速
.\kodkod.exe -port 9000         # 换管理页端口
.\kodkod.exe -interval 15m      # 后台重测间隔
```

## 原理与边界

- 测速候选:DoH 并发查询 + 系统 DNS + GitHub 官方 IP 段采样;
  每轮全败自动重试,旧结果保留不清空
- hosts 方式对所有应用生效(浏览器、git、Steam 客户端);
  若走 Clash 等代理,该部分流量由代理自己解析域名,不冲突
- **已知限制**:对明文 SNI 阻断的域名(如部分地区网络的`raw.githubusercontent.com`)
  换 IP 无解——ClientHello 里的 SNI 是明文的,这是所有不做 MITM 的透明优化工具的原理性限制
