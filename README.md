<h1 align="center"><b>Kodkod</b></h1>

<p align="center"><img src="build/logo.png" width="160" alt="Kodkod"></p>

<font color="gray">_güiña（Leopardus guigna），动物界—脊索动物门—哺乳纲—食肉目—猫科—豹猫属，美洲最小的野猫，栖于智利与阿根廷的温带雨林。"Kodkod"是马普切语对潘帕斯猫的误读。_</font>

**线路优化工具（系统代理模式），Windows 单文件，软件内有移除产生的证书的接口，真正零残留。本机工具，只做线路优化与防污染，不是代理**

<p>支持：<img src="https://img.shields.io/badge/GitHub-000?style=flat&logo=github&logoColor=white" alt="GitHub" valign="middle"> <img src="https://img.shields.io/badge/Steam-171d25?style=flat&logo=steam&logoColor=white" alt="Steam" valign="middle"> <img src="https://img.shields.io/badge/OneDrive-0078D4?style=flat&logo=onedrive&logoColor=white" alt="OneDrive" valign="middle"> <img src="https://img.shields.io/badge/npm-CB3837?style=flat&logo=npm&logoColor=white" alt="npm" valign="middle"> <img src="https://img.shields.io/badge/PyPI-3775A9?style=flat&logo=pypi&logoColor=white" alt="PyPI" valign="middle"></p>

- 进程内 DoH 多源并行解析，IP 测速选最快，握手失败的 IP 自动跳过
- 自动接管系统代理，退出时恢复
- Steam 游戏下载走国内 CDN，不经代理不受影响
- **Steam 商店连接不稳定**：商店走 Akamai 边缘，边缘 IP 由 DNS 动态分配，可能整批被墙（实测国内外 DNS 源会同时返回全部黑洞的边缘），时通时断，取决于实际网络情况；打不开时等几分钟重试（边缘轮换后可自行恢复），持续打不开需采用真正的加速器
- **steamcommunity.com 社区页无法优化**：DNS 污染 + SNI 阻断 + Valve IP 概率丢包，直连无解，需采用真正的加速器，加速器都有专线，可以从根本上解决问题，而且加速器加速商店都是免费的
- **OneDrive 个人版同步卡住/文件服务器连不上**：同步数据面（`*.files.1drv.com` / `microsoftpersonalcontent.com`）被污染或丢包，kodkod 多源解析选优后直连；企业版走 SharePoint，暂未覆盖
- **npm/PyPI/Electron 依赖拉取提速**：npm 不读系统代理也不信任系统证书库，kodkod 启动临时接管 `~/.npmrc`（proxy/https-proxy 代理 + registry 临时切 npmmirror，仅当前是官方源时）与 `pip.ini`（proxy 代理 + index-url 临时切清华 TUNA，仅当前是官方源时），退出恢复原配置；Electron 镜像不走 .npmrc（`electron_mirror` 不是 npm 认识的键，npm 11+ 每次告警 Unknown user config，npm 12 起不再传递），改常驻写入用户环境变量 `ELECTRON_MIRROR` / `ELECTRON_BUILDER_BINARIES_MIRROR` 指向 npmmirror（@electron/get 与 electron-builder 官方通道，仅未设置时补默认值，不退出还原），设置页"环境变量"提供打开 Windows 环境变量编辑器的入口供人工维护；Electron 二进制在 postinstall 里直连 GitHub Releases，代理与证书接管都够不着，不走镜像几乎必超时；registry.npmjs.org / pypi.org / files.pythonhosted.org 流量走多源解析+IP 竞速直连隧道（不 MITM，Node/pip 自带 CA 包）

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
- 浏览器代理切换类插件（SwitchyOmega 等）会覆盖系统代理且 kodkod 无法从外部修改，此类插件需切到"系统代理"模式才会走 kodkod；纯 DNS 污染类问题不受影响（hosts 接管在 DNS 层，仍生效）
- Firefox 需手动导入信任根中的 `kodkod.crt`
- SSH (git@github.com) 和 git:// 协议不经代理，不优化
- npm publish 前先退出 kodkod：运行期间 registry 被临时切到镜像，镜像不接受发布，退出即恢复官方源
