<h1 align="center">Kodkod</h1>

<p align="center"><img src="build/logo.png" width="160" alt="Kodkod"></p>

_Kodkod（西班牙语 güiña），学名 Leopardus guigna，猫科豹猫属。美洲体型最小的野生猫科动物，体重仅 1.4–3.0 千克，栖息于智利与阿根廷的温带雨林及灌木丛，擅攀爬，捕食小型鸟类与啮齿类。独居、行踪隐秘，IUCN 红色名录易危（VU）。_

线路优化工具（系统代理模式），Windows 单文件，软件内有移除产生的证书的接口，真正零残留。本机工具，只做线路优化与防污染，不是代理。

<p>支持：<img src="https://img.shields.io/badge/GitHub-000?style=flat&logo=github&logoColor=white" alt="GitHub" valign="middle"> <img src="https://img.shields.io/badge/Steam-171d25?style=flat&logo=steam&logoColor=white" alt="Steam" valign="middle"></p>

- 进程内 DoH 多源并行解析，IP 测速选最快，握手失败的 IP 自动跳过
- 自动接管系统代理，退出时恢复
- Steam 游戏下载走国内 CDN，不经代理不受影响
- **steamcommunity.com 社区页无法优化**：DNS 污染 + SNI 阻断 + Valve IP 概率丢包，直连无解，需采用真正的加速器，加速器都有专线，可以从根本上解决问题，而且加速器加速商店都是免费的

## 构建

```powershell
.\build.ps1
```

## 运行

双击 kodkod.exe（管理员账户静默提权）。关闭窗口隐藏到托盘，左键单击显示主界面，右键单击打开菜单。托盘菜单选择“退出”才退出并恢复系统设置。

卸载 = 删除 exe。强杀进程有残留时执行：

```powershell
.\kodkod.exe uninstall
```

## 注意

- 与 Clash/V2Ray 等代理软件二选一，kodkod 启动会覆盖系统代理（退出恢复）
- Firefox 需手动导入信任根中的 `kodkod.crt`
- SSH (git@github.com) 和 git:// 协议不经代理，不优化
