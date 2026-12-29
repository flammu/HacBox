# 在 macOS 上构建和使用 HacBox

本预览版面向 macOS 13 及以上版本，支持 Apple Silicon 和 Intel。桌面程序、命令行工具和 Go 内核打包在同一个 `HacBox.app` 内，以当前用户身份运行。上游是否提供下载以对应版本的发布页为准。

## 从源码构建

在 Mac 上安装 Xcode Command Line Tools、Git、rustup、Go 1.26 和 Node.js 22 或更高版本。使用本机架构的终端，在仓库根目录运行

```bash
./scripts/build_desktop_macos.sh
(cd desktop/dist && shasum -a 256 -c ./*-macos-*.sha256)
```

脚本使用仓库锁定的 Rust 工具链和 Rune 版本。首次构建需要联网下载依赖和仪表盘。产物在 `desktop/dist/`，Apple Silicon 文件名带 `macos-arm64`，Intel 带 `macos-x64`。打开 DMG，将完整的 `HacBox.app` 拖入“应用程序”后启动。也可解压同架构的 ZIP。

本地构建和普通 CI 默认使用临时签名，未经过 Apple 公证。维护者可以用 `HACBOX_MACOS_SIGN_IDENTITY` 指定本机钥匙串中的 Developer ID Application 证书。分发前请查看 [Apple 公证说明](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)和项目的 [NOTICE](../NOTICE)。

## 连接

导入订阅或节点，选择节点后连接。首次启动有两种选择。

| 方式 | 使用方法 | 影响范围 |
| --- | --- | --- |
| 本地代理 | 在目标应用中选 HTTP 或 SOCKS5，地址填 `127.0.0.1`，端口以 HacBox 显示的混合端口为准，默认 `2080` | 只有配置过的应用通过 HacBox 连接。系统代理设置保持不变 |
| 系统代理 | 打开“系统代理”，按 macOS 提示授权修改网络设置 | 当前网络位置中已启用且支持代理的网络服务。遵循系统代理的应用会自动使用 HacBox |

点击首页的“本地代理”可查看端口并复制 HTTP 或 SOCKS5 地址。已连接时关闭“系统代理”，本地代理会继续运行。点击“断开”才会停止本地监听。

路由规则可选择已安装应用和运行中的进程，只对已进入内核的连接生效。暂不支持 TUN 和按应用透明接管。如果旧配置启用了其中之一，首次读取时会关闭这两个选项和自动连接，请检查代理范围后再连接。

## 日常使用

- **登录启动**可在安装后的应用中设置。若 macOS 要求确认，请在系统设置的登录项中批准。手动打开应用仍会显示窗口。
- **退出**请使用菜单栏的退出命令或 `⌘Q`。启用关闭到托盘时，关闭窗口会保留连接。
- **更新**下载并校验匹配架构的包后，HacBox 会在 Finder 显示文件。退出应用，再替换整个 `.app`。
- **命令行**默认关闭本地访问。在设置中启用后，可用 `/Applications/HacBox.app/Contents/MacOS/hacbox-cli status --json` 检查状态。更多操作见 [CLI 与 MCP 指南](agent-setup.md)。

## 代理恢复

HacBox 在变更前按网络服务保存相关代理设置。断开时，它会检查各协议的开关、地址和端口，保留用户中途改过的代理或绕过列表。恢复文件 `macos-proxy.json` 位于当前数据目录，默认是 `~/Library/Application Support/HacBox`。不要将恢复文件发给他人。

异常退出后，重新打开应用会尝试清理仍指向旧端口的设置。如果该端口仍有程序监听，恢复会推迟，以免打断后台内核。确认 HacBox 和后台内核都已退出后，也可以手动重试

```bash
/Applications/HacBox.app/Contents/MacOS/hacbox-core --recover-sysproxy
```

使用 `--data-dir` 启动过独立配置的用户，请在重试时带上相同的目录参数。恢复失败时请对照系统设置中各网络服务的代理选项检查，保留原有的公司网络或 PAC 配置。

## 开发验证

只调试桌面界面时可以先构建内核，再指定一个临时数据目录

```bash
./scripts/build_desktop_macos.sh --core-only
cd desktop
bash scripts/sync-rune-patch.sh
cargo run --locked -p hacbox-desktop -- --data-dir "$(mktemp -d)"
```

临时目录只隔离应用数据。调试时选本地代理，避免修改系统网络设置。打包后的自检可在仓库根目录执行 `node scripts/test_desktop_macos.mjs "/path/to/HacBox.app"`，它会使用独立配置检查 CLI 和内核，分别通过 HTTP 和 SOCKS5 访问本地测试服务，再验证正常启动、模拟登录时的最小化启动及通过 AppKit 退出。代理写入和恢复测试使用独立的临时网络配置，不会提交到系统。

### 在测试 Mac 上手动验收

1. 分别在 Apple Silicon 和 Intel 上从“应用程序”启动，检查窗口控制、菜单栏、关闭再打开和退出行为。
2. 选本地代理并连接，验证 HTTP 和 SOCKS5。切换节点、断开，确认系统网络设置保持原样。
3. 在可恢复的测试网络中记录原代理和绕过列表，打开系统代理，检查授权、断开恢复、切换 Wi-Fi 及唤醒。再次连接后手动更改一个协议的代理，确认断开时能保留修改。
4. 在系统设置里允许或拒绝登录启动，验证正常启动和最小化启动。仅在导入二维码时请求摄像头权限，确认拒绝后仍能通过文本导入。
