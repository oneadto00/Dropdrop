# Dropdrop V2 测试套件说明

所有核心单元测试保留在各自模块内（开发同步维护），MVP 验收与回归套件统一归类于 `tests/suites/`，本地与 CI 均通过 `scripts/run-test-suites.sh` 执行。

| 套件 | 位置 | 校验重点 |
| --- | --- | --- |
| `ui` | `ui/src/__tests__/app.test.ts` | 启动页唯一「启动」按钮、自动发现跳过启动页、双圆球文件收发与零冗余表单校验 |
| `unit` | `core/**`, `apps/desktop/internal/shell` | 加密、2 分钟暂存池、网卡优选、UDP 发现、TLS 1.3 指纹锁定、统一 Bridge 与桌面壳单测（含 `-race`） |
| `crypto` | `tests/suites/crypto` | 跨宿主机指纹域隔离、0B~多块边界、7 类篡改/截断/尾随字节攻击拒绝 |
| `spool` | `tests/suites/spool` | 2 分钟超时自焚、无墓碑侧信道泄露、32 并发原子单次认领、停服清零 |
| `cluster` | `tests/suites/cluster` | 5 类系统（iOS 宿主 + Windows/Android/Linux/macOS）自动发现、发完关端、取件码/扫码解密即焚全链路 |
| `bridge` | `tests/suites/bridge` | 三端（Desktop / Android / Apple）内置 WebView 产物 SHA-256 一致性与错误码契约校验 |
| `clipboard` | `tests/suites/clipboard` | 五端在线识别、严格定向单播（其余在线设备零通知）、离线即拒与宿主机零留存验证 |
| `apple` | `apps/apple/Tests` & `DropdropAppleSelfTest` | Apple Swift 壳防休眠保活、系统剪贴板读写桥接、打包网页资源校验与 Bridge 路由 |
| `android` | `apps/android/app/src/test` | Android Kotlin 壳前台服务、系统剪贴板读写桥接、SAF 选文件与默认保存目录注入（CI `ubuntu-latest` Gradle 执行） |

## 本地运行

```sh
./scripts/run-test-suites.sh all
# 或按单个套件运行：
./scripts/run-test-suites.sh crypto
./scripts/run-test-suites.sh cluster
```
