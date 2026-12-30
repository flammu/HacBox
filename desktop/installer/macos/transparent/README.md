# HacBox transparent proxy for macOS

The standard HacBox package excludes this extension. This directory retains development and test code for a Developer ID [Network Extension system extension](https://developer.apple.com/documentation/technotes/tn3134-network-extension-provider-deployment). The extension uses [NETransparentProxyProvider](https://developer.apple.com/documentation/networkextension/netransparentproxyprovider) on macOS 13 and later.

## Building and testing without approval

From the repository root, run the native checks on an Apple Silicon Mac.

```sh
bash desktop/installer/macos/transparent/build.sh --check
(cd core-daemon && go test -race ./internal/winbridge/...)
```

The check script compiles the provider, links the host and callback test executable, and validates synthetic provisioning profiles. It runs the test executable natively. The Go tests use temporary Unix sockets. These checks do not sign, install, activate, or configure an extension.

## Standalone development inputs

The regular build and release workflows do not consume these variables. Only the standalone extension staging script uses them when preparing a separately authorized host for development.

| Environment variable | Required value |
| --- | --- |
| `HACBOX_MACOS_SIGN_IDENTITY` | Developer ID Application signing identity for the team |
| `HACBOX_MACOS_APP_PROFILE` | Path to the Developer ID provisioning profile for `com.hacrubin.hacbox`, including System Extension installation and Network Extensions |
| `HACBOX_MACOS_TRANSPARENT_PROFILE` | Path to the same team's Developer ID provisioning profile for `com.hacrubin.hacbox.transparent`, including Network Extensions |

Both profiles must authorize [App Proxy as a system extension](https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.networking.networkextension). The build uses the macOS team-prefixed app group `TEAMID.com.hacrubin.hacbox.network`. It preserves the host's existing camera permission and grants the extension only its own capabilities. Omitting both profiles leaves the extension out of the app. Providing one profile or an ad-hoc identity with profiles fails the build.

The host runs only from the signed bundle in Applications. A matching signed GUI parent and a confirmation dialog are required for installation or removal. The packaged desktop core performs read-only status queries and starts sessions. Isolated desktop instances skip this integration.

## Runtime boundaries

- Each activation uses a private Unix socket, an ephemeral session token, and kernel peer credentials. Only a profile marker is persisted in Network Extension preferences. No application selection or session token is saved there.
- The provider resolves the source process through its audit token and checks the desktop UID, process path and allowlist before accepting a flow. Unknown identities, the HacBox processes, other users, local networks and port 53 are excluded. macOS keeps its existing DNS and system proxy behavior.
- An empty list stays in standby. A rule update closes previously selected flows that no longer match. The core reports active only after the provider applies its settings and macOS confirms the connection. Losing the host or control connection tears down the session.
- UDP relays retain per-datagram destinations and preserve a bound local endpoint. For TCP, Network Extension exposes no original source port. The router uses a logical port and a same-family interface address when available, otherwise a loopback address. Actual egress follows the existing HacBox route. A UDP socket is admitted using its first remote endpoint. An admitted socket that later addresses an excluded endpoint is closed to avoid sending excluded datagrams through the proxy.

## Signed Mac acceptance

1. Use a notarized release in Applications and a non-root desktop account. Confirm that an ordinary build without the two profiles and a desktop launched with `--data-dir` both report the extension unavailable.
2. From HacBox settings cancel installation once, then install and approve the system requests. Check that availability changes after approval and that existing unrelated VPN preferences remain untouched.
3. Start with an empty list. Select a test application and compare its TCP and UDP connections against an unselected application using a controlled test endpoint. Check IPv4, IPv6, helper processes inside the selected bundle, and reconnecting after a network-interface change.
4. Remove the application while a connection is active. Verify the old connection closes and new connections are handled by macOS. Check normal stop, restart, sleep and wake, and loss of the core. Verify no active session remains without its owning core.
5. Remove the extension through HacBox. Follow any restart prompt, confirm that the HacBox-specific profile is gone, and verify that the unrelated VPN preferences are unchanged.
