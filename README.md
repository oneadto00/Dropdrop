<p align="center">
  <img src="assets/icon/dropdrop-icon.svg" alt="Dropdrop Icon" width="128" height="128" />
</p>

<h1 align="center">Dropdrop</h1>

<p align="center">
  <a href="https://github.com/oneadto00/Dropdrop/actions/workflows/ci.yml"><img src="https://github.com/oneadto00/Dropdrop/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/oneadto00/Dropdrop/actions/workflows/release.yml"><img src="https://github.com/oneadto00/Dropdrop/actions/workflows/release.yml/badge.svg" alt="Release" /></a>
  <a href="https://github.com/oneadto00/Dropdrop/releases/latest"><img src="https://img.shields.io/github/v/release/oneadto00/Dropdrop?include_prereleases&label=Release" alt="Latest Release" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="License: Apache-2.0" /></a>
</p>

<p align="center">
  <a href="core/go.mod"><img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go" /></a>
  <a href="ui/package.json"><img src="https://img.shields.io/badge/Vue-3-4FC08D?logo=vuedotjs&logoColor=white" alt="Vue 3" /></a>
  <a href="apps/desktop/wails.json"><img src="https://img.shields.io/badge/Wails-v2-DF0000?logo=go&logoColor=white" alt="Wails v2" /></a>
  <a href="apps/apple/Package.swift"><img src="https://img.shields.io/badge/Swift-6-F05138?logo=swift&logoColor=white" alt="Swift 6" /></a>
  <a href="apps/android/app/build.gradle.kts"><img src="https://img.shields.io/badge/Kotlin-2.1-7F52FF?logo=kotlin&logoColor=white" alt="Kotlin" /></a>
</p>

轻量、纯粹、零缓存的局域网端到端加密文件与定向剪切板工具。采用 **纯 Go 核心引擎（`CGO_ENABLED=0`）+ 本地内置 WebView 统一界面 + 三套极薄原生外壳（Apple / Android / Desktop）** 架构，支持 **Windows、macOS、iOS、Android、Linux** 任意设备一键成为宿主机。

## 下载与安装

前往 [Releases](https://github.com/oneadto00/Dropdrop/releases/latest) 获取各平台最新构建与 `SHA256SUMS.txt`（采用开源无开发者账号分发方式）：

| 平台 | 发布产物 | 安装说明 |
| --- | --- | --- |
| **Windows** | `Dropdrop-windows-amd64.exe` | 绿色单文件，双击即用（Win10/11 内置 WebView2） |
| **Linux** | `Dropdrop-linux-amd64.deb` / `.tar.gz` | Debian/Ubuntu 执行 `sudo apt install ./Dropdrop-linux-amd64.deb` |
| **Android** | `Dropdrop-android.apk` | 下载 APK 直接安装（需允许未知来源应用） |
| **macOS** | `Dropdrop-macos.dmg` | 拖入「应用程序」；开源 ad-hoc 签名首次打开如遇拦截执行 `xattr -cr /Applications/Dropdrop.app` |
| **iOS** | `Dropdrop-ios-unsigned.ipa` | 未签名开源包，支持通过 AltStore / SideStore / TrollStore 或 Xcode 免费个人账号自签安装 |

## 核心特性

- **动态宿主与局域网自动发现**
  - 网内尚无宿主机时，首台打开 APP 的设备仅显示唯一的 **「启动」** 按钮，点击后在物理局域网网卡随机空闲端口拉起服务并开启 UDP 多播/广播自动发现。
  - 其余设备打开 APP 后自动发现并接入，跳过启动页直接进入传输界面（企业路由隔离网络支持扫码/手动连接码兜底）。
- **端到端加密文件传输（暂存密文 · 2 分钟未取自焚 · 单次取完即删）**
  - App 间底层采用**内存临时证书 TLS 1.3**（公钥指纹绑定，零证书弹窗）。
  - 文件清单（含文件名）与内容均在发送端本机 Go 内核使用 **`XChaCha20-Poly1305`** 按 64 KiB 分块流式加密，通过 **6 位取件码（`Argon2id` 绑定宿主证书指纹）** 与 **256-bit 二维码密钥** 双槽封装；宿主机全程零知识，仅在 `os.Root` 沙盒暂存匿名密文。
  - 发送端传完密文即可关闭 APP；单次提取完成或中断、2 分钟超时、宿主机停止时，均立即覆写密钥槽头部并删除密文文件，不保留任何缓存或失效墓碑；内置连续 3 次无效尝试熔断保护。
- **五端在线识别与定向授权剪切板（非明文 · 宿主机零留存）**
  - 实时识别在线设备系统类型（`Windows` / `macOS` / `iOS` / `Android` / `Linux`）。
  - 必须先选中唯一在线目标设备，经发送端**「允许读取本机剪切板」**弹窗确认后，以每帧随机掩码封装并定向单播转发；仅目标设备弹出**「允许写入本机剪切板」**确认框，其余在线设备零通知，宿主机不落盘、不缓存。

## 仓库结构

```text
dropdrop/
├── assets/icon/          # 主图标 SVG 与多端生成图标资产
├── core/                 # 纯 Go 零 CGO 核心引擎（宿主与客户端一体）
│   ├── crypto/           # XChaCha20-Poly1305 流式 E2EE 与 Argon2id 双槽密钥封装
│   ├── spool/            # os.Root 匿名密文暂存池（2 分钟自焚、单次原子提取即删）
│   ├── discovery/        # 物理网卡优选与 UDP 多播/广播自动发现
│   ├── transport/        # 内存临时证书 TLS 1.3 服务端/客户端与 SSE 流
│   ├── clipboard/        # 五端在线注册表、路由 AAD 掩码与零留存定向单播交换
│   ├── engine/           # 统一生命周期与收发编排门面
│   ├── bridge/           # 三端共享的单一 JSON RPC Bridge 分发器
│   └── mobile/           # gomobile bind 导出层（供 Apple / Android 绑定）
├── ui/                   # 三端共用的本地 WebView 界面（Vue 3 + TypeScript + Vite）
├── apps/
│   ├── desktop/          # Windows / Linux 壳（Go + Wails v2，系统 WebView2 / WebKitGTK）
│   ├── android/          # Android 壳（Kotlin + WebViewAssetLoader + ForegroundService）
│   └── apple/            # Apple 壳（Swift + WKWebView + XcodeGen，覆盖 iOS / iPadOS / macOS）
├── tests/suites/         # 归类测试套件（crypto / spool / cluster / bridge / clipboard）
└── scripts/              # UI 同步、图标生成、移动端绑定、Linux 打包与统一测试脚本
```

## 本地构建与测试

环境要求：Go `1.26+`、Node.js `22+`（仅用于构建本地 WebView 静态资源；macOS 另可运行 Apple Swift 自检）。

```sh
# 1. 安装 UI 构建依赖并同步静态产物到三端外壳
npm --prefix ui ci
npm --prefix ui run build
node scripts/sync-ui.mjs

# 2. 运行全部单元测试与归类测试套件（ui / unit / crypto / spool / cluster / bridge / clipboard / apple）
./scripts/run-test-suites.sh all

# 3. 单独运行某个套件
./scripts/run-test-suites.sh crypto
./scripts/run-test-suites.sh cluster
./scripts/run-test-suites.sh clipboard
```

各套件明细见 [tests/README.md](tests/README.md)。
