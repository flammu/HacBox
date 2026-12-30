# 在 macOS 上构建和使用 HacBox

仅支持运行 macOS 13 及以上系统的 Apple Silicon（ARM64）Mac。将完整的 `HacBox.app` 拖入“应用程序”，用当前用户打开。应用界面、CLI 和 Go 核心都使用普通用户权限。

## 选择连接方式

导入订阅或节点，选择节点后连接。首页和菜单栏根据安装包中的组件和系统授权状态显示可用模式。

| 方式 | 适用场景 | 所需条件 |
| --- | --- | --- |
| 本地代理 | 在目标应用里填写 `127.0.0.1` 和混合端口，默认 `2080`。点击首页的“本地代理”复制 HTTP 或 SOCKS5 地址 | 所有构建 |
| 系统代理 | 使用当前网络位置中启用的网络服务，让遵循系统代理设置的应用接入 | 所有构建，macOS 可能要求授权更改代理设置 |
| TUN | 使用虚拟网卡和临时 DNS，按应用、目标网段和路由规则处理 TCP 与 UDP | 含 Developer ID 签名的 [TUN 后台服务](../desktop/installer/macos/TUN.md)，管理员批准后台运行 |
| 按应用透明代理 | 选择要接管的应用或进程，可搭配系统代理。未选择应用时待机 | 含获授权的[网络扩展](../desktop/installer/macos/transparent/README.md)，用户批准扩展及网络配置 |

TUN 和透明代理互斥。关闭单个模式后，混合端口可继续使用。点击“断开”才会停止本地监听。启动时若保存的模式缺少必要组件或授权，HacBox 会关闭这两个模式和自动连接，请检查代理范围后再连接。

1. 使用已签名的发行包时，进入“设置 → 系统与性能”，在“TUN 后台服务”或“透明代理网络扩展”中点击“安装并授权”。
2. 按 macOS 提示批准，在 HacBox 中刷新权限状态。确认组件就绪后再启用对应模式。透明代理需要额外选择应用。
3. 关闭对应模式后可以移除组件。升级后如提示服务未就绪，在同一位置重新注册。卸载应用前请先断开、关闭开发工具代理并移除已安装的组件。

### 分流和开发工具

- 路由规则支持进程名、程序路径、路径正则和应用包，预设可匹配包内辅助进程。本地与系统代理只处理进入混合端口的流量。原生内核通过本机套接字识别来源，无法确认归属的共享套接字或受限进程会显示为未知。
- “设置 → 开发工具代理”可分别配置 Git、npm、pip 和 Cargo。开启后请保持 HacBox 连接。更改混合端口会同步已启用的工具，关闭开关时恢复原配置。若文件已被修改或属于其他配置目录，检查提示并手动确认，避免覆盖新设置。
- TUN 支持 IPv4、可选 IPv6、MTU、协议栈和旁路网段。更具体的已有路由仍然优先。严格模式会拒绝有冲突的路由，无法提供 Windows WFP 级别的全局阻断。当前唤醒恢复依赖 IPv4 默认网关。
- 透明代理排除本地网络、端口 53、其他用户和 HacBox 自身的连接。macOS 没有向扩展提供原始 TCP 源端口，连接记录使用逻辑端口。UDP 依据首次目的地址选择套接字，之后发向排除地址时会关闭该套接字。

## 日常使用和恢复

- **登录启动**可在安装后的应用中设置。按需在系统设置中批准后台项目，手动打开应用仍会显示窗口。
- **退出和后台运行**可通过菜单栏或 `⌘Q` 操作。启用关闭到托盘时，关闭窗口会保留连接。若选择退出界面并保留内核，下次启动会尝试接回同一后台会话。
- **命令行**默认关闭本地访问。启用后可用 `/Applications/HacBox.app/Contents/MacOS/hacbox-cli status --json` 检查状态。更多操作见 [CLI 与 MCP 指南](agent-setup.md)。
- **更新**会校验包的 SHA-256。目录可写的 Developer ID 安装可自动应用同团队签名、同架构的新版本 ZIP。更新助手再次校验文件、版本与签名，等旧界面退出后交换应用目录。新版启动失败或在前 10 秒内退出会触发回滚。结果保存在数据目录的 `updates/last-apply-result.json` 和 `updates/apply-update.log`。临时签名、DMG 或目录无法写入时，请退出应用并手动替换完整的 `.app`。

系统代理按网络服务分别保存。断开时会恢复仍由 HacBox 控制的 HTTP、HTTPS、SOCKS、PAC、自动发现及绕过设置，保留用户中途修改的字段。同一用户的所有数据目录共用恢复文件 `~/Library/Application Support/HacBox/macos-proxy.json`，同一时间只能有一个核心接管系统代理。请勿将恢复文件发给他人。

异常退出后，重新打开应用会尝试恢复代理。如果原端口仍有程序监听，恢复会推迟。确认界面和后台核心都已退出后，可手动重试

```bash
/Applications/HacBox.app/Contents/MacOS/hacbox-core --recover-sysproxy
```

如果需要恢复旧版本保存在自定义数据目录里的记录，请带上原来的 `--data-dir` 参数。如果设置已写入磁盘但未生效，HacBox 会保留恢复文件，下次重试时让系统应用当前设置。恢复失败时请保留原有的公司网络和 PAC 配置，核对系统设置中各个网络服务的代理选项。

## 构建与分发

在 Mac 上安装 Xcode Command Line Tools、Git、rustup、Go 1.26、Python 3 和 Node.js 22 或更高版本。首次构建需要联网获取依赖和仪表盘。在仓库根目录运行

```bash
./scripts/build_desktop_macos.sh
(cd desktop/dist && shasum -a 256 -c ./*-macos-*.sha256)
```

请用原生 ARM64 终端运行脚本，生成 `macos-arm64.zip` 和 `macos-arm64.dmg` 后缀的安装包及各自的校验文件。构建会逐个检查可执行文件的架构和最低系统版本。

### 签名组件

默认本地构建和普通 CI 使用临时签名。此时 TUN 助手无法注册，透明代理扩展不会打入应用，更新走手动安装。正式发行时按需要在受信任的构建机上配置环境变量。

| 变量 | 值和作用 |
| --- | --- |
| `HACBOX_MACOS_SIGN_IDENTITY` | 钥匙串中的 Developer ID Application 身份。签名主程序、核心、CLI、TUN 助手、更新助手和 DMG |
| `HACBOX_MACOS_APP_PROFILE` | 主应用 `com.hacrubin.hacbox` 的 Developer ID 描述文件路径，允许安装系统扩展和使用 App Proxy |
| `HACBOX_MACOS_TRANSPARENT_PROFILE` | 扩展 `com.hacrubin.hacbox.transparent` 的同团队描述文件路径，允许 App Proxy 系统扩展 |
| `HACBOX_MACOS_NOTARY_PROFILE` | 已配置的 notarytool 钥匙串配置名。设置后构建会向 Apple 提交应用和 DMG，等待公证、装订并验证票据，再计算校验值 |

两个描述文件须成对提供。只构建 TUN 版时可同时省略。描述文件、证书和凭据请保留在受信任的构建机上。分发前请核对 [Apple 网络扩展部署要求](https://developer.apple.com/documentation/technotes/tn3134-network-extension-provider-deployment)、[公证流程](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow)和 [NOTICE](../NOTICE)。

[macOS 工作流](../.github/workflows/macos.yml)仅在发行工作流传入版本标签且仓库变量 `HACBOX_MACOS_SIGNED_RELEASE` 为 `true` 时选择签名构建机。专用 ARM64 运行器使用 `hacbox-macos-signed-arm64` 标签，并预先配置上表的四项变量。只允许受信任的发布工作流和已审核的代码使用该运行器。普通分支检查使用托管运行器，不发布产物。

普通推送使用 `macos-ci` 配置，保留发行版的运行方式，关闭 ThinLTO 以缩短链接时间。同一分支的新推送会取消前一次尚未完成的推送检查。手动运行和正式发行均使用完整的 `release-thin` 配置。两种配置都会生成 ZIP 和 DMG 并验证打包后的应用。

## 开发验证

调试桌面端时可在仓库根目录构建内核，再用临时数据目录运行

```bash
./scripts/build_desktop_macos.sh --core-only
cd desktop
bash scripts/sync-rune-patch.sh
cargo run --locked -p hacbox-desktop -- --data-dir "$(mktemp -d)"
```

桌面端带 `--data-dir` 启动时，首页的系统代理开关会显示「隔离」并禁用。此时可以验证本地 HTTP 和 SOCKS5 代理，无法修改系统代理、授权网络组件或更改开发工具配置。

要使用系统代理，请退出隔离窗口，直接打开应用，或在 `desktop` 目录运行 `cargo run --locked -p hacbox-desktop -- --show`。普通启动会读取默认数据目录或设置中指定的目录，不会自动导入临时目录里的订阅。开启系统代理时，macOS 可能要求确认网络设置变更。

即使指向相同数据目录，隔离实例也只接回隔离的后台核心，普通实例只接回普通核心。单独运行 `hacbox-core` 时，`--data-dir` 仅指定数据目录。

在仓库根目录运行以下检查。若目录中有多个版本，请将通配符替换为目标 ZIP 文件名。第一个脚本检查两个安装包的 SHA-256、架构和签名，只读挂载 DMG 并比对应用内容，再验证更新助手、启动退出、后台接回、HTTP 和 SOCKS5 的 TCP 与 UDP 分流。脚本使用回环网络、临时用户目录和独立的代理配置。

```bash
./scripts/test_macos_distribution.sh desktop/dist/*-macos-arm64.zip
bash desktop/installer/macos/transparent/build.sh --check
(cd core-daemon && go test -race ./internal/mactun/... ./cmd/hacbox-tun-helper ./cmd/hacbox-update ./internal/winbridge/... ./internal/sysproxy)
```

### 实机验收

1. 在 Apple Silicon Mac 上从“应用程序”启动，检查窗口、菜单栏、登录启动、后台接回和退出。仅在导入二维码时请求摄像头权限，拒绝后仍可通过文本导入。
2. 验证 HTTP 和 SOCKS5 分流及开发工具配置恢复。在测试网络记录原代理、PAC 和绕过列表，检查断开、异常退出、切换 Wi-Fi 及唤醒后的恢复，再手动修改单个协议验证修改得到保留。
3. 使用签名公证包，按 [TUN 验收清单](../desktop/installer/macos/TUN.md#验收) 和[透明代理验收清单](../desktop/installer/macos/transparent/README.md#signed-mac-acceptance)测试批准、拒绝、撤销、IPv4/IPv6、TCP/UDP、DNS、旁路、规则变更和异常回收。
4. 在可恢复的安装目录用同团队签名的两个版本测试更新。确认错误架构、签名或校验值无法替换应用，正常更新能启动，模拟启动失败会回滚。检查更新结果文件并核对服务及扩展状态。
