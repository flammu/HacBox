# 参与 HacBox 开发 · Contributing to HacBox

[English](#english)

欢迎反馈问题、完善翻译和文档、修复 Bug 或开发新功能。中文和英文都可以。

## 提交 Issue 或 PR

- **反馈问题**　先看看[已有讨论](https://github.com/hacrubin/HacBox/issues)。请尽量提供版本、平台、复现步骤和预期结果。涉及配置时，使用虚构数据做一个最小示例。
- **提交改动**　从 `main` 新建分支，向 `main` 提交 PR。小修复可以直接发 PR。较大的改动建议先开 Issue 讨论，避免重复工作。
- **写清效果**　标题说清用户能感知的变化，例如「修复切换节点后流量统计未刷新」。正文说明为什么改、如何验证。界面变化可附截图。还没测的部分写出来就好。

提交前，请检查日志和截图，隐去订阅链接、节点地址、账号和凭据。请勿提交个人配置、签名密钥或本机构建产物。

## English

Bug reports, translations, documentation fixes and code changes are all welcome. Feel free to write in English or Chinese.

- **Report a problem.** Search [existing issues](https://github.com/hacrubin/HacBox/issues) and include the version, platform, steps and expected result. Use fictional data in configuration examples.
- **Open a PR.** Branch from `main` and target `main`. Small fixes can go straight to a PR. For larger changes, an issue can help avoid duplicate work.
- **Describe the result.** Give the PR a descriptive title, explain why the change helps and describe what you tested. Screenshots are useful for UI changes. Mention any gaps in testing.

Redact subscription URLs, server addresses, accounts and credentials from logs and screenshots. Keep personal configs, signing keys and build artifacts out of commits.

## 按改动选择检查 · Testing your change

只跑相关检查即可。修复 Bug 时，尽量加一个能复现原问题的测试。路由、DNS 或数据迁移的改动，请说明实际出口、解析路径或升级后数据是否保留。

Run the checks relevant to your change. A regression test helps with bug fixes. For routing, DNS or migration changes, describe the observed outbound, resolver path or data retained after upgrading.

| 改动 / Area | 本地检查 / Local checks |
| --- | --- |
| Go | 在改动的模块目录运行下方命令。Run the command below in the affected module (`core-shared`, `core-daemon` or `libcore`). |
| Android | `./gradlew testDebugUnitTest` or `gradlew.bat testDebugUnitTest` |
| Desktop | 在 `desktop/` 下运行 / From `desktop/` run `cargo fmt --all -- --check` and `cargo test --workspace`. |
| 更新源 / Update feed | `node --test scripts/test_update_feed.mjs` |

```sh
go test -tags "with_gvisor,with_quic,with_wireguard,with_utls,with_clash_api,with_openvpn,with_openconnect,with_tailscale" ./...
```

Android 首次构建或 Go 内核有变动时先重建 AAR。桌面端首次构建时先同步 Rune 补丁。工具链版本和具体步骤见 [CI](workflows/ci.yml)。

Before the first Android build or after changing the Go core, rebuild the AAR. Before the first desktop build, sync the Rune patch. See [CI](workflows/ci.yml) for toolchain versions and setup steps.
