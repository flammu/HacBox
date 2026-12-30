# macOS TUN 后台服务

## 安装和升级

在 macOS 13 或更高版本的 Apple Silicon Mac 上，将完整的 `HacBox.app` 放入“应用程序”，以当前登录用户身份打开。所有安装包都包含 TUN 助手。使用本地代理或系统代理时无需安装该服务。

1. 进入 HacBox 的“设置 → 系统与性能 → TUN 后台服务”，选择“安装并授权”。
2. 在 macOS 对话框中完成管理员授权。若 macOS 另行提示检查后台项目，请在系统设置中确认。
3. 回到 HacBox 刷新权限状态。显示“已就绪”后启用 TUN 并连接。
4. 应用更新只替换应用包。核心或助手变化后，请关闭 TUN 并选择“重新授权”，再恢复连接。若旧版曾用 SMAppService 注册同名服务，请先在旧版中移除它。
5. 要卸载服务，关闭 TUN，在同一设置行选择“移除”并确认管理员授权。移除成功后再删除应用。

界面和核心始终以普通用户身份运行。独立二进制和使用 `--data-dir` 隔离启动的桌面实例无法申请或使用这项权限。

## 构建和权限边界

[构建脚本](../../../docs/macos.md)只使用本机临时签名，不需要 Developer ID、Apple 公证或 Network Extension。安装时，核心调用 macOS 管理员授权对话框，系统执行内置的固定安装脚本。应用不接收或保存管理员密码。

| 路径 | 用途 |
| --- | --- |
| `Contents/MacOS/hacbox-core` | 应用内的普通用户核心，负责请求授权和使用隧道 |
| `Contents/Library/LaunchServices/hacbox-tun-helper` | 应用内的服务源文件，复制后复核 SHA-256 和本地签名 |
| `/Library/PrivilegedHelperTools/com.hacrubin.hacbox.tun` | root 持有的服务副本，按需运行 |
| `/Library/LaunchDaemons/com.hacrubin.hacbox.tun.plist` | 系统级 launchd 配置，记录固定服务路径、获准用户 UID 和核心代码目录哈希 |

管理员授权只适用于安装时的核心和用户。核心与服务通过 [XPC 对端要求](https://developer.apple.com/documentation/xpc/xpc_connection_set_peer_code_signing_requirement(_:_:)) 核对标识和代码目录哈希，核心还检查服务以 root 身份运行。服务只接受获准用户在当前控制台发起的请求。它只接收 MTU、IPv6 开关、严格路由开关和有限数量的旁路网段，不读取用户配置文件，不运行外部命令。

## 网络行为与限制

- 系统分配空闲的 `utun` 接口。IPv4 使用 `172.19.0.1/30`，启用 IPv6 时增加 `fdfe:dcba:9877::1/126`。MTU 范围为 1280 至 9000。如果本机地址与隧道重叠，启动将失败。请先检查其他 VPN 或虚拟机的网段。
- 核心通过 XPC 接收文件描述符。用户态协议栈就绪后，服务才添加分段路由和 DNS。保留物理默认路由，使用最长前缀匹配。更具体的已有路由仍然优先。遇到会覆盖现有非默认路由的冲突时，严格模式拒绝启动，普通模式保留原路由并跳过冲突网段。隧道 DNS 地址冲突会直接阻止启动。
- 解析器指向 `172.19.0.2` 和可选的 `fdfe:dcba:9877::2`，通过 [SystemConfiguration 临时键](https://developer.apple.com/documentation/systemconfiguration/scdynamicstoreaddtemporaryvalue(_:_:_:)) 发布。此方式保留各网络服务的持久 DNS 设置。更具体的域名解析规则、限定接口的流量和应用自带的加密解析器仍受各自策略影响。严格路由不提供 Windows WFP 级别的全局阻断保证。
- 休眠唤醒由 IOKit 通知，后台核心继续监听。当前 sing-tun 的 macOS 默认接口监视器依赖 IPv4 网关，唤醒后仅有 IPv6 时会等待 IPv4 路由恢复。
- 关闭窗口后若选择保留后台连接，隧道随核心继续工作。停止连接、退出核心或注销时释放 DNS 会话和接口。最后一个文件描述符关闭后，系统回收接口路由。服务不主动删除第三方路由。无活动租约且持续空闲时服务会退出，下一次请求可由 launchd 再次启动。
- 核心会检测 XPC 中断，并每 30 秒核对包内二进制、控制台用户、临时 DNS 和隧道路由归属。检查失败会释放当前租约并触发网络恢复流程。用户撤销权限后，重新连接前需要再次批准。

## 验收

在仓库根目录运行以下检查。它们使用临时安装目录、模拟设备、内存中的路由消息和只读事件订阅，无需管理员权限。

```sh
cd core-daemon
go test -race ./cmd/hacbox-tun-helper ./internal/mactun/... ./internal/elevate
go test ./internal/engine ./internal/rpc -run 'Test(MacTunnel|DarwinGateway|IPv6OnlyDoesNotPrematurelyRecoverOrThrash|RoutePause|ConsecutiveSuspendResume)'
```

实机验收需要可恢复的专用测试网络和完整的应用包。使用 Apple Silicon Mac 进行测试。下列命令仅读取本机状态，可在连接前、连接中和断开后对比输出。其他 VPN 的 `utun` 编号可能变化，请按地址识别 HacBox 接口。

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
5. 升级到核心已变化的应用，确认旧服务无法接收新版请求。完成重新授权和移除，检查服务文件及后台任务已清理。
