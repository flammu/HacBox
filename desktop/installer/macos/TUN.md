# macOS TUN 后台服务

## 安装和升级

使用 macOS 13 或更高版本。将经过 Apple 公证的完整 `HacBox.app` 放入“应用程序”，以当前登录用户身份打开。Apple 的 [SMAppService](https://developer.apple.com/documentation/servicemanagement/smappservice) 负责注册应用包内的 LaunchDaemon。

1. 进入 HacBox 的“设置 → 系统与性能 → TUN 后台服务”，选择“安装并授权”。
2. 在系统设置中找到“通用”下的登录项，按提示由管理员批准 HacBox 在后台运行。不同系统版本的面板名称略有差异。
3. 回到 HacBox 刷新权限状态。显示“已就绪”后，关闭透明代理，启用 TUN 并连接。
4. 更新前先断开并关闭 TUN，退出旧版本和后台核心。替换完整应用后打开新版本，刷新权限状态。若服务尚未就绪，选择“重新注册”。应用会等待旧服务退出，再注册新版本。遇到签名身份变化时，先用旧版界面移除原服务。
5. 要卸载服务，关闭 TUN，在同一设置行选择“移除”。确认移除后再删除应用。

注册和移除从桌面设置发起。无需以管理员身份启动界面或核心，也没有供用户注册服务的 CLI 命令。临时签名构建、独立二进制和使用 `--data-dir` 隔离启动的桌面实例无法申请或使用这项权限。

## 构建和权限边界

按照 [macOS 构建说明](../../../docs/macos.md) 使用 `scripts/build_desktop_macos.sh`。正式分发需要同一团队的 Developer ID Application 签名和 Apple 公证。构建脚本读取 `HACBOX_MACOS_SIGN_IDENTITY` 和 `HACBOX_MACOS_NOTARY_PROFILE`。TUN 独立于[按应用透明代理扩展](transparent/README.md)。

| 应用包内路径 | 用途 |
| --- | --- |
| `Contents/MacOS/HacBox` | 主应用，标识为 `com.hacrubin.hacbox`，验证发起请求的核心并管理 SMAppService |
| `Contents/MacOS/hacbox-core` | 当前用户的 sing-box 核心，标识为 `com.hacrubin.hacbox.core` |
| `Contents/Library/LaunchDaemons/com.hacrubin.hacbox.tun.plist` | 通过 BundleProgram 指向包内服务，由 launchd 按需启动 |
| `Contents/Library/LaunchServices/hacbox-tun-helper` | 标识为 `com.hacrubin.hacbox.tun` 的特权服务，仅管理一个连接所属的隧道 |

双方通过 [XPC 对端签名要求](https://developer.apple.com/documentation/xpc/xpc_connection_set_peer_code_signing_requirement(_:_:)) 校验签名团队、标识和已安装二进制的代码目录哈希。服务只接受当前控制台用户的请求。它只接收 MTU、IPv6 开关、严格路由开关和有限数量的旁路网段，不读取用户配置文件，不运行外部命令。

## 网络行为与限制

- 系统分配空闲的 `utun` 接口。IPv4 使用 `172.19.0.1/30`，启用 IPv6 时增加 `fdfe:dcba:9877::1/126`。MTU 范围为 1280 至 9000。如果本机地址与隧道重叠，启动将失败。请先检查其他 VPN 或虚拟机的网段。
- 核心通过 XPC 接收文件描述符。用户态协议栈就绪后，服务才添加分段路由和 DNS。保留物理默认路由，使用最长前缀匹配。更具体的已有路由仍然优先。遇到会覆盖现有非默认路由的冲突时，严格模式拒绝启动，普通模式保留原路由并跳过冲突网段。隧道 DNS 地址冲突会直接阻止启动。
- 解析器指向 `172.19.0.2` 和可选的 `fdfe:dcba:9877::2`，通过 [SystemConfiguration 临时键](https://developer.apple.com/documentation/systemconfiguration/scdynamicstoreaddtemporaryvalue(_:_:_:)) 发布。此方式保留各网络服务的持久 DNS 设置。更具体的域名解析规则、限定接口的流量和应用自带的加密解析器仍受各自策略影响。严格路由不提供 Windows WFP 级别的全局阻断保证。
- 休眠唤醒由 IOKit 通知，后台核心继续监听。当前 sing-tun 的 macOS 默认接口监视器依赖 IPv4 网关，唤醒后仅有 IPv6 时会等待 IPv4 路由恢复。
- 关闭窗口后若选择保留后台连接，隧道随核心继续工作。停止连接、退出核心或注销时释放 DNS 会话和接口。最后一个文件描述符关闭后，系统回收接口路由。服务不主动删除第三方路由。无活动租约且持续空闲时服务会退出，下一次请求可由 launchd 再次启动。
- 核心会检测 XPC 中断，并每 30 秒核对包内二进制、控制台用户、临时 DNS 和隧道路由归属。检查失败会释放当前租约并触发网络恢复流程。用户撤销权限后，重新连接前需要再次批准。

## 验收

在仓库根目录运行以下检查。它们使用模拟设备、内存中的路由消息和只读事件订阅，无需管理员权限。

```sh
cd core-daemon
go test -race ./cmd/hacbox-tun-helper ./internal/mactun/... ./internal/elevate
go test ./internal/engine ./internal/rpc -run 'Test(MacTunnel|DarwinGateway|IPv6OnlyDoesNotPrematurelyRecoverOrThrash|RoutePause|ConsecutiveSuspendResume)'
```

实机验收需要可恢复的专用测试网络和已签名、公证的发行包。使用 Apple Silicon Mac 进行测试。下列命令仅读取本机状态，可在连接前、连接中和断开后对比输出。其他 VPN 的 `utun` 编号可能变化，请按地址识别 HacBox 接口。

```sh
ifconfig
netstat -rn -f inet
netstat -rn -f inet6
scutil --dns
```

1. 先拒绝授权，验证 TUN 不会启动。再从界面申请并批准，验证状态刷新成功，普通用户仍拥有 GUI 和核心进程。
2. 对比开启和关闭 IPv6 的结果。用受控测试域名和目标验证系统解析、TCP、UDP、局域网旁路以及按应用路由。检查默认网关未被替换。
3. 使用预先配置的冲突网络检验拒绝启动和回滚。检查原有 VPN 路由、用户 DNS 和其他域名规则得到保留。
4. 验证关闭窗口保留连接、后台重新接入、睡眠唤醒、切换 Wi-Fi、切换登录用户及核心异常退出。复核没有遗留 HacBox 接口或解析器。
5. 在服务获准后撤销批准，验证旧租约回收。完成一次应用升级、重新注册和移除，确认旧服务不能继续接收新版请求。
