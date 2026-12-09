# Dropdrop

轻量、纯粹、零缓存的局域网端到端加密文件与定向剪切板工具。采用 **纯 Go 核心引擎（`CGO_ENABLED=0`）+ 本地内置 WebView 统一界面 + 三套极薄原生外壳（Apple / Android / Desktop）** 架构，支持 **Windows、macOS、iOS、Android、Linux** 任意设备一键成为宿主机。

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
│   └── apple/            # Apple 壳（Swift + WKWebView，覆盖 iOS / iPadOS / macOS）
├── tests/suites/         # 归类测试套件（crypto / spool / cluster / bridge / clipboard）
├── scripts/              # UI 同步、移动端绑定与统一测试套件脚本
└── .github/workflows/    # 多平台 CI 门禁与 Release 自动发布流水线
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

## CI/CD 与多端构建

- **持续验证**（`.github/workflows/ci.yml`）：每次推送或 PR 自动运行 WebView UI 校验、Linux/macOS/Windows 三平台 Go `-race` 核心与套件测试、Windows/Linux 桌面端构建、Android `gomobile AAR` + JUnit + Debug APK、Apple `swift test` + `DropdropCore.xcframework`。
- **发版流水线**（`.github/workflows/release.yml`）：推送 `v*` 标签先执行完整 CI 门禁，通过后自动生成 `SHA256SUMS.txt` 并发布多平台产物至 GitHub Release。

## 开源许可

本项目采用 **Apache License, Version 2.0**（`Apache-2.0`），详见 [LICENSE](LICENSE) 和 [NOTICE](NOTICE)。
