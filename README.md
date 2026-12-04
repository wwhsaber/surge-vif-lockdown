# Surge VIF Lockdown

一个基于 [MyGo](https://github.com/egoist/mygo)（纯 Go + Metal 原生 UI，无 Electron / 无 cgo）构建的 macOS 菜单栏工具，为 **Surge Mac 增强模式（VIF）** 提供**零配置、内核级断路保护（Kill Switch）**。

**无需修改 Surge 配置，无需安装任何 Surge 模块**——软件自动识别 Surge 虚拟网卡（`utun*`），一键完成路由绑定与内核断路保护。

## 工作原理

点击 **「开启 Lockdown」** 后，软件会在 macOS 内核路由表中构造 4 层最长前缀匹配（LPM）优先级：

```text
1. 局域网 / 回环 / 容器 / Tailscale (/4 ~ /32)    ──► 永远豁免，断网时 NAS / SSH 仍可达
2. Surge 虚拟网卡 (/2，自动绑定至 -interface utunX) ──► Surge 存活时接管全部公网流量
3. 内核 Reject Routes (/1，指向 127.0.0.1 -reject) ──► Surge 崩溃导致 utunX 消失后 0ms 阻断
4. 物理网卡 default (/0，带 scoped 标志)            ──► 仅 Surge 自身通过 IP_BOUND_IF 出网
```

- **零空窗断网**：`/2` 路由直接绑定在 Surge 的 `utunX` 网卡上；Surge 一旦崩溃或退出，`utunX` 被内核销毁，`/2` 路由自动消失，流量立刻落入内核常驻的 `/1` 拒绝路由。
- **自动恢复（内置后台 Helper）**：安装可选的后台守护 Helper（`LaunchDaemon`）后，Surge 崩溃重启并重建新 `utun` 网卡时，Helper 会在 1 秒内自动把 `/2` 路由重新绑定到新网卡，实现无感恢复联网；如用户主动点击 `Release`，Helper 不会擅自重新锁定。

## 主要功能

- **开箱即用**：无需修改 Surge 配置文件或安装 `.sgmodule`。
- **原生苹果风格**：采用 macOS `VibrancyPopover` 毛玻璃材质、原生 `SF Symbols` 与控制中心式开关，支持浅色/深色模式自适应。
- **动态菜单栏图标**：未锁定（空心盾牌）/ 已保护（**Apple 绿色盾牌**）/ 断网阻断（**红色 `BLOCKED` 告警**）/ Surge 恢复待重绑（橙色 `REBIND`）。
- **实时路由诊断**：展示 Surge 虚拟网卡、IPv4/IPv6 Reject 路由、`1.1.1.1` 实时出口探测、物理网卡与天然豁免网段。
- **GitHub 自动更新**：内置 MyGo Sparkle 风格签名自动更新，定期检查 `wwhsaber/surge-vif-lockdown` 最新 Release 并支持一键下载重启更新。
- **原生管理员授权**：调用 macOS 原生管理员授权弹窗（支持 Touch ID），无需在终端手动 `sudo`。
- **单二进制双模式**：同一个二进制既可作为菜单栏 App 运行，也可在终端或 `LaunchDaemon` 中以 CLI / `watch` 守护模式运行。

## 快速开始

1. 打开 Surge Mac 并确保已开启 **增强模式（VIF）**。
2. 运行打包好的 `Surge VIF Lockdown.app`，点击顶部菜单栏盾牌图标打开控制面板。
3. 直接点击 **「开启 Lockdown」**（可选勾选 **「同步封堵 IPv6」**），输入密码/Touch ID 完成授权即可。
4. （可选）点击面板下方的 **「安装 Helper」**，即可获得开机自动锁定 + Surge 重启后自动无感恢复联网能力。
5. 如需解除，随时点击 **「Release 解除锁定」**。

## CLI 用法

```bash
# 查看当前状态（无需 sudo）
"/Applications/Surge VIF Lockdown.app/Contents/MacOS/Surge VIF Lockdown" status

# 开启 Lockdown（自动识别 Surge utun 并绑定 /2 + 写入 /1 Reject）
sudo "/Applications/Surge VIF Lockdown.app/Contents/MacOS/Surge VIF Lockdown" lock [--ipv6] [--force]

# Surge 重启后手动重新绑定新 utun
sudo "/Applications/Surge VIF Lockdown.app/Contents/MacOS/Surge VIF Lockdown" rebind

# 一键解除所有 Reject 与 /2 路由
sudo "/Applications/Surge VIF Lockdown.app/Contents/MacOS/Surge VIF Lockdown" release
```

## 开发与打包

前置要求：Go 1.27+（macOS）。

```bash
# 运行全部单元测试与 UI 视图测试
CGO_ENABLED=0 go test -v ./...

# MyGo 静态检查
go tool mygo vet .

# 开发模式（热重载）
go tool mygo dev

# 打包为 macOS Universal .app 与 .dmg（含签名自动更新清单，输出在 build/ 目录）
MYGO_UPDATER_PRIVATE_KEY="$(cat ~/Library/Application\ Support/mygo/update-keys/mygo-update.key)" \
  go tool mygo build -platform darwin/universal
```

## 注意事项

- **无人值守设备（如 Mac mini）**：局域网直连子网与 Tailscale 内网路由（`100.64.0.0/10`）前缀长于 `/1` 天然豁免；但 Tailscale 连接公网控制服务器 / DERP 中继是否豁免取决于 `tailscaled` 的网卡绑定行为，建议在本地实测后再决定是否安装后台 Helper。
- 本工具仅防 **Surge VIF 虚拟网卡消失** 导致的回退直连，不拦截 Surge 规则中正常命中的 `DIRECT` 流量。

## License

MIT
