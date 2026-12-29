# HacBox Desktop

Rust desktop client for **Windows x64**, **Linux x64** and **macOS (Apple Silicon and Intel)**, built on [`anomalyco/rune`](https://github.com/anomalyco/rune) and powered by Go `core-daemon` (`sing-box`).

See the root [README](../README.md) ([English](../README.en.md)) for full features and downloads.

## Workspace Architecture

`desktop/` is a Rust Edition 2024 Cargo workspace (pinned to Rust `1.99.1` via [`rust-toolchain.toml`](./rust-toolchain.toml)):

- `crates/hacbox-platform` — OS capability traits (`AppPaths`, `SystemProxyHost`, `SessionEndHost`, `AutostartHost`, `UpdateApplier`, `PrivilegeUiHost`), release asset classification, and `win32/`, `linux/` and `macos/` backends. The macOS backend resolves bundle paths, monitors the system proxy and manages the login item.
- `crates/hacbox-core-client` — Typed JSON-RPC 2.0 client for `hacbox-core` (loopback TCP, Linux `AF_UNIX` + `SO_PEERCRED`, or stdio child), 80 RPC methods, `SnapshotVersionGuard`, stale-service SHA-256 check, and `stderr` ring buffer.
- `crates/hacbox-win-runtime` — Windows reliability host: hidden `WS_POPUP` `WM_QUERYENDSESSION`/`WM_ENDSESSION` watcher, `UserSessionSysProxy` cross-session orchestration, `LightweightController` (`TRAY`/`CORE`), and zero-UAC `WindowsNativeUpdateApplier` (`HacBox.exe` + `hacbox-core.exe --apply-update`).
- `crates/hacbox-linux-runtime` — Linux reliability host: `$APPIMAGE`-aware XDG autostart, `systemd`/`pkexec` privilege diagnostics, SNI tray host checks, and `.AppImage`/`.deb`/`.tar.gz` update applier.
- `crates/hacbox-updater` — GitHub Pages static manifest (`updates/latest.json`) + GitHub Releases API fallback, proxy-hedged metadata race, resumable downloads, and SHA-256 verification.
- `crates/hacbox-ui` — Rune + `rune-kit` design system: 8 `HACBOX_PALETTES` (Light/Dark/OLED), `ZH_CN`/`ZH_TW`/`EN` i18n, pure-Rust QR decoder (`rqrr` + `image`), panoramic Dashboard landmarks, charts, and reusable widgets.
- `apps/desktop` — `hacbox-desktop` application shell: single-instance lock, native system tray (`Shell_NotifyIcon` / D-Bus SNI / `NSStatusItem`), power/wake hooks, off-thread `RuntimeController`, all 13 screens, and 11 interactive modals.

## Prerequisites

- **Rust `1.99.1`** (`rustfmt`, `clippy`; auto-selected by `desktop/rust-toolchain.toml`)
  - **Linux**: zero `-dev` C headers required to compile (Rune dynamically loads Wayland/XKB/Fontconfig/Vulkan at runtime and speaks D-Bus in pure Rust).
  - **Windows**: MSVC Build Tools (`x86_64-pc-windows-msvc`).
  - **macOS** requires Xcode Command Line Tools and a native Go toolchain with CGO.
- **Go `1.26+`** (to compile `../core-daemon`)
- **Node.js `22+`** *(optional)* — only needed to regenerate icon assets (`node desktop/scripts/generate-icons.mjs`) or fetch offline `sing-box-dashboard` (`node scripts/fetch_singbox_dashboard.mjs`).

## Development & Verification

```bash
cd desktop
bash scripts/sync-rune-patch.sh

# Formatting, lints, and unit + headless Rune UI tests
cargo fmt --all -- --check
cargo clippy --workspace --all-targets -- -D warnings
cargo test --workspace

# Build optimized release-thin binary (low-RAM thin LTO)
cargo build --profile release-thin -p hacbox-desktop

# Run with a separate profile. Leave System Proxy off to preserve host network settings.
cargo run -p hacbox-desktop -- --data-dir /tmp/hacbox-dev
```

## Packaging & Installation

- **Windows x64** (compiles `hacbox-core.exe` + `hacbox-desktop.exe` -> `HacBox.exe`, stages `WinDivert`/rulesets/icons, and installs locally):
  ```powershell
  powershell -ExecutionPolicy Bypass -File .\scripts\install_desktop_win.ps1
  ```
- **Linux x64** (compiles `hacbox-core` + `hacbox-desktop` and builds `.tar.gz`, `.deb`, and `.AppImage` + `.sha256` sidecars in `desktop/dist/`):
  ```bash
  ./scripts/build_desktop_linux.sh
  ```

### macOS

The preview targets macOS 13 or later. Use an Apple Silicon or Intel Mac with Xcode Command Line Tools, Git, rustup, Go 1.26 and Node.js 22 or later. From the repository root, run

```bash
./scripts/build_desktop_macos.sh
(cd desktop/dist && shasum -a 256 -c ./*-macos-*.sha256)
```

The build selects the native architecture, syncs the pinned Rune checkout and fetches the dashboard if needed. It writes `HacBox-v<version>-macos-<arm64|x64>.{zip,dmg}` and SHA-256 files to `desktop/dist/`. Open the DMG and drag the complete app to Applications. The GUI, CLI and core live in `Contents/MacOS`, with rulesets, dashboard and notices in `Contents/Resources`.

For a cross build on a Mac, add the Rust target in the pinned workspace, for example `(cd desktop && rustup target add aarch64-apple-darwin)` for Apple Silicon. Then pass `--arch arm64` to the build script. Intel uses `x86_64-apple-darwin` and `--arch x64`. Check runtime behavior on the target hardware.

For a development run, build only the core, sync Rune and use a separate profile. Leave System Proxy off during testing.

```bash
./scripts/build_desktop_macos.sh --core-only
cd desktop
bash scripts/sync-rune-patch.sh
cargo run --locked -p hacbox-desktop -- --data-dir "$(mktemp -d)"
```

- Choose the **local HTTP and SOCKS mixed port** for individual apps, or **System Proxy** for apps that follow macOS preferences. Click **Local Proxy** on the dashboard to copy the HTTP or SOCKS5 address. Turning off System Proxy keeps the local listener running until you disconnect. The user-owned core uses SystemConfiguration. macOS can ask for permission. TUN and transparent interception are unavailable. When an older profile requested either mode, startup clears those flags and disables auto-connect so the user can review coverage.
- For **proxy recovery**, the core records the fields it changes in `macos-proxy.json` under the active profile, normally `~/Library/Application Support/HacBox`. Disconnecting restores owned settings by service ID. If the core crashes, reopening the app attempts recovery once the old port is inactive. To retry after quitting, run `/Applications/HacBox.app/Contents/MacOS/hacbox-core --recover-sysproxy`. Pass the same `--data-dir` if you used an explicit override.
- Set **login preferences** on the installed app. Approve the background item in System Settings when prompted. An update opens the verified download in Finder. Quit HacBox and replace the complete app.
- Local and CI builds use **ad hoc signatures** by default. Set `HACBOX_MACOS_SIGN_IDENTITY` to a Developer ID Application identity for hardened runtime signing on a configured Mac. [Apple notarization](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution) is a separate distribution step. Review [NOTICE](../NOTICE) before redistributing a modified build.
- The [macOS Desktop workflow](../.github/workflows/macos.yml) runs the Go and Rust suites, checks minimum OS versions, signatures and checksums, then launches the unpacked app and CLI with an isolated profile. It sends HTTP and SOCKS5 requests to a local test server. Ordinary checks do not publish packages. The desktop release workflow stages both architectures when maintainers select `macos` or `all`. In automatic mode, add `macos` or `darwin` to `release-notes/<tag>.platforms` to opt in. The `all` hint also includes macOS.
