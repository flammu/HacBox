//! Image-1 Proxies & Profiles modals (1:1 Electron Prism):
//! - `QrImport` (dropzone + native `Tx::open_file` + clipboard CTA + borderless error)
//! - `NodeEditor` (all 23 protocols via `prism_select`, `CUSTOM` raw JSON, protocol-conditional
//!   fields, Transport sub-fields, TLS + Reality + uTLS + ALPN + ECH, Multiplex, `detourRef` Upstream)
//! - `ChainEditor` (continuous vertical chain track + single-tap searchable Hop Picker + `Entry → Exit`)
//! - `ImportDialog` (3-in-1 `订阅链接 | 粘贴导入 | 本地分组` + `"nodes"`/`"full"` + `1h..7d` presets)
//! - `GroupEditor` (dedicated Edit modal dispatching `AppCommand::SaveGroup` + Bound Routing Profile + UA presets)

use hacbox_core_client::{ProxyConfig, ProxyGroup, ProxyProfile};
use hacbox_ui::{
    AlertTone, HacGlyph, HacTheme, Placement, PrismButtonSize, PrismButtonVariant,
    PrismSelectOption, PrismSettingRowSpec, ResolvedLocale, SegmentOption, TextFieldSpec,
    ToastTone, UiStrings, chip_row, filter_chip, flag_text_inline, format_latency_ms, hac_icon,
    inline_alert_banner, labeled_password_input, labeled_text_input, labeled_textarea,
    latency_colors, prism_modal_form_group, prism_pill_button, prism_segmented_control,
    prism_segmented_control_inset, prism_select, prism_select_on_block, prism_setting_row_static,
    prism_switch_row, prism_top_icon_button, protocol_short_tag, search_pill, status_dot,
    tiny_tag_pill,
};
use rune::{Color, Cursor, El, FileDialogOptions, ScrollSpec, SurfaceFit, Tx, col, el, row, text};
use serde_json::Value;

use super::prism_modal_sheet;
use crate::app_state::{
    ActiveModal, ChainEditorDraft, GroupEditorDraft, HacAppState, ImportDraft, NodeEditorDraft,
    QrCameraPhase, QrImportDraft,
};
use crate::commands::AppCommand;

const ALL_23_PROTOCOLS: [&str; 23] = [
    "VLESS",
    "VMESS",
    "TROJAN",
    "SHADOWSOCKS",
    "SHADOWSOCKSR",
    "HYSTERIA2",
    "HYSTERIA",
    "TUIC",
    "ANYTLS",
    "SHADOWTLS",
    "SSH",
    "SNELL",
    "NAIVE",
    "JUICITY",
    "MIERU",
    "TRUSTTUNNEL",
    "MASQUE",
    "OPENCONNECT",
    "OPENVPN",
    "WIREGUARD",
    "SOCKS5",
    "HTTP",
    "CUSTOM",
];

const INTERVAL_PRESETS: [(i64, &str); 6] = [
    (1, "1h"),
    (6, "6h"),
    (12, "12h"),
    (24, "1d"),
    (72, "3d"),
    (168, "7d"),
];

pub(super) fn view_qr_import_modal(
    state: &HacAppState,
    draft: &QrImportDraft,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let t = &theme.tokens;
    let group_id = draft.group_id;
    let is_en = s.locale == ResolvedLocale::En;
    let busy = draft.stage.is_some();
    let active_tab = draft.tab.min(1);

    let stage_text = draft.stage.as_deref().map(|st| match st {
        "reading" => {
            if is_en {
                "Reading clipboard..."
            } else {
                "正在读取剪贴板…"
            }
        }
        "decoding" => {
            if is_en {
                "Decoding QR code..."
            } else {
                "正在识别二维码…"
            }
        }
        _ => {
            if is_en {
                "Importing..."
            } else {
                "正在导入…"
            }
        }
    });

    let tab_bar = prism_segmented_control(
        theme,
        "modal-qr-tab-seg",
        &[
            SegmentOption::new(s.qr_tab_image),
            SegmentOption::new(s.qr_tab_camera),
        ],
        active_tab,
        true,
        move |st: &mut HacAppState, idx| {
            let next_tab = idx.min(1);
            let prev_tab = match &st.modal {
                ActiveModal::QrImport(d) => d.tab,
                _ => 0,
            };
            if let ActiveModal::QrImport(ref mut d) = st.modal {
                d.tab = next_tab;
                d.error = None;
                if next_tab == 0 {
                    d.camera_phase = QrCameraPhase::Idle;
                    d.camera_error = None;
                }
            }
            if next_tab == 1 && prev_tab != 1 {
                st.dispatch(AppCommand::StartQrCameraScan { group_id });
            } else if next_tab == 0 && prev_tab == 1 {
                st.qr_camera_preview = None;
                st.dispatch(AppCommand::StopQrCameraScan);
            }
        },
    );

    let mut body: Vec<El> = vec![tab_bar];

    if active_tab == 0 {
        let dropzone = col()
            .key("modal-qr-pick-file")
            .role("button")
            .label(s.qr_dropzone_title)
            .focusable(true)
            .cursor(Cursor::Pointer)
            .w_full()
            .px(20.0)
            .py(24.0)
            .gap(10.0)
            .items_center()
            .radius(20.0)
            .continuous_corners()
            .fill(t.block)
            .border(1.0, t.card_border)
            .hover_fill(t.hover)
            .press_fill(t.pressed)
            .on_press(move |_st: &mut HacAppState, tx: &mut Tx| {
                let opts = FileDialogOptions::new()
                    .filter("Images", &["png", "jpg", "jpeg", "webp", "bmp"]);
                tx.open_file(opts, move |st: &mut HacAppState, res, _| {
                    if let Ok(Some(path)) = res {
                        if let ActiveModal::QrImport(ref mut d) = st.modal {
                            d.error = None;
                            d.stage = Some("decoding".to_string());
                        }
                        st.dispatch(AppCommand::ImportQrImageFile { path, group_id });
                    }
                });
            })
            .child(
                el().size(48.0, 48.0)
                    .radius(15.0)
                    .continuous_corners()
                    .fill(t.primary_soft)
                    .center()
                    .child(hac_icon(HacGlyph::QrCode, 24.0, t.primary, true)),
            )
            .child(
                text(stage_text.unwrap_or(s.qr_dropzone_title))
                    .font(theme.ty.row_title_medium)
                    .color(t.text),
            )
            .child(
                text(s.qr_dropzone_sub)
                    .font(theme.ty.caption)
                    .color(t.text_muted)
                    .wrap(),
            );

        body.push(dropzone);
        body.push(
            prism_pill_button(
                theme,
                "modal-qr-read-clipboard",
                s.qr_read_clipboard_btn,
                Some(HacGlyph::Clipboard),
                PrismButtonVariant::Primary,
                PrismButtonSize::Lg,
                busy,
                move |st: &mut HacAppState, tx: &mut Tx| {
                    st.read_qr_clipboard(tx, group_id);
                },
            )
            .w_full(),
        );
    } else {
        let retry_btn = prism_pill_button(
            theme,
            "modal-qr-camera-retry",
            s.qr_camera_retry,
            Some(HacGlyph::Sync),
            PrismButtonVariant::Secondary,
            PrismButtonSize::Sm,
            false,
            move |st: &mut HacAppState| {
                st.dispatch(AppCommand::StartQrCameraScan { group_id });
            },
        );

        let viewport_inner = if let Some(ref px) = state.qr_camera_preview
            && draft.camera_phase == QrCameraPhase::Streaming
        {
            el().w_full()
                .h_full()
                .child(
                    el().pin(Some(0.0), Some(0.0), Some(0.0), Some(0.0))
                        .pixels_fit(px, SurfaceFit::Fill),
                )
                .child(
                    el().pin(Some(0.0), Some(0.0), Some(0.0), Some(0.0))
                        .center()
                        .child(
                            el().size(144.0, 144.0)
                                .radius(18.0)
                                .continuous_corners()
                                .border(2.0, Color::WHITE.alpha(0.88)),
                        ),
                )
        } else {
            let (msg, show_retry) = match draft.camera_phase {
                QrCameraPhase::Opening => (s.qr_camera_opening.to_string(), false),
                QrCameraPhase::PermissionDenied => {
                    (s.qr_camera_permission_denied.to_string(), true)
                }
                QrCameraPhase::Unavailable => (s.qr_camera_unavailable.to_string(), false),
                QrCameraPhase::Error => (
                    draft
                        .camera_error
                        .clone()
                        .unwrap_or_else(|| s.qr_camera_unavailable.to_string()),
                    true,
                ),
                QrCameraPhase::Idle | QrCameraPhase::Streaming => {
                    (stage_text.unwrap_or(s.qr_camera_opening).to_string(), false)
                }
            };
            let mut center_col = col()
                .w_full()
                .h_full()
                .px(20.0)
                .gap(10.0)
                .center()
                .child(
                    el().size(44.0, 44.0)
                        .radius(14.0)
                        .continuous_corners()
                        .fill(t.primary_soft)
                        .center()
                        .child(hac_icon(HacGlyph::QrCode, 22.0, t.primary, true)),
                )
                .child(text(msg).font(theme.ty.caption).color(t.text_muted).wrap());
            if show_retry {
                center_col = center_col.child(retry_btn);
            }
            center_col
        };

        let viewport = el()
            .key("modal-qr-camera-viewport")
            .w_full()
            .h(224.0)
            .radius(18.0)
            .continuous_corners()
            .clip_rounded(18.0)
            .fill(t.block)
            .border(1.0, t.card_border)
            .child(viewport_inner);

        body.push(viewport);
        body.push(
            row().w_full().justify_center().child(
                text(s.qr_camera_hint)
                    .font(theme.ty.caption)
                    .color(t.text_muted)
                    .wrap(),
            ),
        );
    }

    if let Some(err) = draft.error.as_deref().filter(|e| !e.trim().is_empty()) {
        body.push(inline_alert_banner(
            theme,
            AlertTone::Danger,
            None,
            err,
            None,
        ));
    }

    prism_modal_sheet(
        theme,
        "modal-qr-import",
        s.import_qr_code,
        None,
        412.0,
        Some(480.0),
        body,
        vec![],
        layer,
    );
}

fn split_values(raw: &str) -> impl Iterator<Item = &str> {
    raw.split([',', '\n'])
        .map(str::trim)
        .filter(|v| !v.is_empty())
}
fn set_extra_list(extra: &mut std::collections::BTreeMap<String, Value>, key: &str, raw: &str) {
    let values: Vec<_> = split_values(raw).map(Value::from).collect();
    if values.is_empty() {
        extra.remove(key);
    } else {
        extra.insert(key.into(), Value::Array(values));
    }
}

fn set_extra_str(extra: &mut std::collections::BTreeMap<String, Value>, key: &str, val: &str) {
    let trimmed = val.trim();
    if trimmed.is_empty() {
        extra.remove(key);
    } else {
        extra.insert(key.to_string(), Value::String(trimmed.to_string()));
    }
}

fn valid_optional_uint(value: &str) -> bool {
    let value = value.trim();
    value.is_empty() || value.parse::<u32>().is_ok()
}

#[test]
fn node_numeric_fields_reject_invalid_text() {
    assert!(valid_optional_uint("") && valid_optional_uint(" 1200 ") && valid_optional_uint("0"));
    for bad in ["bad", "-1", "3.5", "4294967296"] {
        assert!(!valid_optional_uint(bad));
    }
}

fn set_extra_i64(extra: &mut std::collections::BTreeMap<String, Value>, key: &str, val: &str) {
    let trimmed = val.trim();
    if let Ok(n) = trimmed.parse::<i64>() {
        extra.insert(key.to_string(), Value::Number(n.into()));
    } else if trimmed.is_empty() {
        extra.remove(key);
    }
}

pub(super) fn view_node_editor_modal(
    state: &HacAppState,
    draft: &NodeEditorDraft,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let t = &theme.tokens;
    let is_edit = draft.id > 0;
    let is_en = s.locale == ResolvedLocale::En;
    let title = if is_edit { s.edit_node } else { s.add_node };
    let active_proto = if draft.protocol.trim().is_empty() {
        "VLESS".to_string()
    } else {
        draft.protocol.to_ascii_uppercase()
    };
    let is_custom = active_proto == "CUSTOM";

    let proto_options: Vec<PrismSelectOption> = ALL_23_PROTOCOLS
        .iter()
        .map(|p| PrismSelectOption::new(*p, *p))
        .collect();

    let top_row = row()
        .w_full()
        .gap(12.0)
        .items_start()
        .child(
            col()
                .grow(1.3)
                .shrink()
                .min_w(0.0)
                .child(labeled_text_input(
                    theme,
                    &TextFieldSpec::new("modal-node-name", s.node_remark_label)
                        .placeholder("HK-01 IEPL"),
                    &state.modal_edits.node_name,
                    |st: &mut HacAppState| &mut st.modal_edits.node_name,
                )),
        )
        .child(
            col()
                .grow(1.0)
                .shrink()
                .min_w(0.0)
                .gap(6.0)
                .child(
                    text(s.node_protocol_label)
                        .font(theme.ty.caption_medium)
                        .color(t.text_muted)
                        .pl(4.0),
                )
                .child(prism_select(
                    theme,
                    "modal-node-proto-select",
                    s.node_protocol_label,
                    &proto_options,
                    &active_proto,
                    state.is_popover_open("modal-node-proto-select"),
                    false,
                    Placement::BottomEnd,
                    |st: &mut HacAppState| st.toggle_popover("modal-node-proto-select"),
                    |st: &mut HacAppState, val: &str| {
                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                            d.protocol = val.to_string();
                        }
                    },
                    |st: &mut HacAppState| st.close_popover(),
                    layer,
                )),
        );

    let mut body: Vec<El> = vec![top_row];

    if !state.groups.is_empty() {
        let effective_gid =
            if draft.group_id > 0 && state.groups.iter().any(|g| g.id == draft.group_id) {
                draft.group_id
            } else {
                state
                    .groups
                    .iter()
                    .find(|g| g.id == state.effective_proxy_group_id())
                    .or_else(|| state.groups.first())
                    .map(|g| g.id)
                    .unwrap_or(1)
            };
        let selected_gid = effective_gid.to_string();
        let group_opts: Vec<PrismSelectOption> = state
            .groups
            .iter()
            .map(|g| PrismSelectOption::new(g.id.to_string(), g.name.clone()))
            .collect();
        let group_label = if is_en {
            "Target Group"
        } else {
            "所属分组"
        };
        body.push(
            col()
                .w_full()
                .gap(6.0)
                .child(
                    text(group_label)
                        .font(theme.ty.caption_medium)
                        .color(t.text_muted)
                        .pl(4.0),
                )
                .child(prism_select(
                    theme,
                    "modal-node-group-select",
                    group_label,
                    &group_opts,
                    &selected_gid,
                    state.is_popover_open("modal-node-group-select"),
                    false,
                    Placement::BottomStart,
                    |st: &mut HacAppState| st.toggle_popover("modal-node-group-select"),
                    |st: &mut HacAppState, val: &str| {
                        if let Ok(gid) = val.parse::<i64>()
                            && let ActiveModal::NodeEditor(ref mut d) = st.modal
                        {
                            d.group_id = gid;
                        }
                    },
                    |st: &mut HacAppState| st.close_popover(),
                    layer,
                )),
        );
    }

    if is_custom {
        body.push(labeled_textarea(
            theme,
            "modal-node-raw-json",
            s.node_raw_json_label,
            "{\n  \"type\": \"vless\",\n  \"server\": \"example.com\",\n  \"server_port\": 443\n}",
            None,
            11,
            &state.modal_edits.node_raw_json,
            |st: &mut HacAppState| &mut st.modal_edits.node_raw_json,
        ));
    } else {
        // Server + Port (3-col ratio)
        body.push(
            row()
                .w_full()
                .gap(10.0)
                .child(
                    col()
                        .grow(2.2)
                        .shrink()
                        .min_w(0.0)
                        .child(labeled_text_input(
                            theme,
                            &TextFieldSpec::new("modal-node-server", s.node_server_label)
                                .placeholder("node.example.com")
                                .mono(),
                            &state.modal_edits.node_server,
                            |st: &mut HacAppState| &mut st.modal_edits.node_server,
                        )),
                )
                .child(
                    col()
                        .grow(1.0)
                        .shrink()
                        .min_w(0.0)
                        .child(labeled_text_input(
                            theme,
                            &TextFieldSpec::new("modal-node-port", s.node_port_label)
                                .placeholder("443")
                                .mono(),
                            &state.modal_edits.node_port,
                            |st: &mut HacAppState| &mut st.modal_edits.node_port,
                        )),
                ),
        );

        // Protocol-conditional auth & specific fields
        let auth_label = if matches!(
            active_proto.as_str(),
            "VLESS" | "VMESS" | "TUIC" | "JUICITY"
        ) {
            s.node_uuid_label
        } else {
            s.node_password_label
        };

        if active_proto != "WIREGUARD" {
            body.push(
                row()
                    .w_full()
                    .gap(8.0)
                    .center_y()
                    .child(
                        col()
                            .grow(1.0)
                            .shrink()
                            .min_w(0.0)
                            .child(labeled_password_input(
                                theme,
                                &TextFieldSpec::new("modal-node-auth", auth_label).mono(),
                                &state.modal_edits.node_auth,
                                state.modal_edits.node_auth_revealed,
                                |st: &mut HacAppState| &mut st.modal_edits.node_auth,
                            )),
                    )
                    .child(col().pt(20.0).child(prism_top_icon_button(
                        theme,
                        "modal-node-auth-reveal",
                        if state.modal_edits.node_auth_revealed {
                            HacGlyph::EyeOff
                        } else {
                            HacGlyph::Eye
                        },
                        auth_label,
                        state.modal_edits.node_auth_revealed,
                        false,
                        |st: &mut HacAppState| {
                            st.modal_edits.node_auth_revealed = !st.modal_edits.node_auth_revealed;
                        },
                    ))),
            );
        }

        if matches!(active_proto.as_str(), "TUIC" | "JUICITY") {
            body.push(labeled_password_input(
                theme,
                &TextFieldSpec::new("modal-node-uuid-pass", s.node_password_label).mono(),
                &state.modal_edits.node_password,
                state.modal_edits.node_auth_revealed,
                |st: &mut HacAppState| &mut st.modal_edits.node_password,
            ));
        }
        match active_proto.as_str() {
            "VLESS" => {
                let flow_opts = [
                    PrismSelectOption::new("", if is_en { "None" } else { "无" }),
                    PrismSelectOption::new("xtls-rprx-vision", "xtls-rprx-vision"),
                    PrismSelectOption::new("xtls-rprx-vision-udp443", "xtls-rprx-vision-udp443"),
                ];
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .items_start()
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(6.0)
                                .child(
                                    text(s.node_flow_label)
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted)
                                        .pl(4.0),
                                )
                                .child(prism_select(
                                    theme,
                                    "modal-node-flow-select",
                                    s.node_flow_label,
                                    &flow_opts,
                                    &draft.flow,
                                    state.is_popover_open("modal-node-flow-select"),
                                    false,
                                    Placement::BottomStart,
                                    |st: &mut HacAppState| {
                                        st.toggle_popover("modal-node-flow-select")
                                    },
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.flow = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new(
                                        "modal-node-vless-enc",
                                        if is_en {
                                            "VLESS Encryption"
                                        } else {
                                            "VLESS 加密"
                                        },
                                    )
                                    .placeholder("none")
                                    .mono(),
                                    &state.modal_edits.node_vless_enc,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_vless_enc,
                                )),
                        ),
                );
                let tr = state.modal_edits.node_transport.text.trim();
                if !draft.flow.is_empty() && (!tr.is_empty() && !tr.eq_ignore_ascii_case("tcp")) {
                    body.push(inline_alert_banner(
                        theme,
                        AlertTone::Warning,
                        None,
                        if is_en {
                            "XTLS Vision flow requires TCP transport."
                        } else {
                            "XTLS Vision 流控需要搭配 TCP 传输协议使用。"
                        },
                        None,
                    ));
                }
            }
            "VMESS" => {
                let sec_opts = [
                    PrismSelectOption::new("auto", "auto"),
                    PrismSelectOption::new("aes-128-gcm", "aes-128-gcm"),
                    PrismSelectOption::new("chacha20-poly1305", "chacha20-poly1305"),
                    PrismSelectOption::new("none", "none"),
                    PrismSelectOption::new("zero", "zero"),
                ];
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .items_start()
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(6.0)
                                .child(
                                    text(s.node_cipher_label)
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted)
                                        .pl(4.0),
                                )
                                .child(prism_select(
                                    theme,
                                    "modal-node-vmess-sec",
                                    s.node_cipher_label,
                                    &sec_opts,
                                    &draft.security,
                                    state.is_popover_open("modal-node-vmess-sec"),
                                    false,
                                    Placement::BottomStart,
                                    |st: &mut HacAppState| {
                                        st.toggle_popover("modal-node-vmess-sec")
                                    },
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.security = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-alter-id", "AlterId")
                                        .placeholder("0")
                                        .mono(),
                                    &state.modal_edits.node_vmess_alter_id,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_vmess_alter_id,
                                )),
                        ),
                );
            }
            "SHADOWSOCKS" | "SHADOWSOCKSR" => {
                let plugin_opts = [
                    PrismSelectOption::new("", if is_en { "None" } else { "无插件" }),
                    PrismSelectOption::new("obfs-local", "obfs-local"),
                    PrismSelectOption::new("v2ray-plugin", "v2ray-plugin"),
                    PrismSelectOption::new("shadow-tls", "shadow-tls"),
                ];
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .items_start()
                        .child(
                            col()
                                .grow(1.2)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-method", s.node_cipher_label)
                                        .placeholder("2022-blake3-aes-128-gcm / aes-256-gcm")
                                        .mono(),
                                    &state.modal_edits.node_method,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_method,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(6.0)
                                .child(
                                    text(if is_en { "Plugin" } else { "插件" })
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted)
                                        .pl(4.0),
                                )
                                .child(prism_select(
                                    theme,
                                    "modal-node-ss-plugin",
                                    "Plugin",
                                    &plugin_opts,
                                    &draft.ss_plugin,
                                    state.is_popover_open("modal-node-ss-plugin"),
                                    false,
                                    Placement::BottomEnd,
                                    |st: &mut HacAppState| {
                                        st.toggle_popover("modal-node-ss-plugin")
                                    },
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.ss_plugin = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        ),
                );
                if !draft.ss_plugin.is_empty() {
                    body.push(labeled_text_input(
                        theme,
                        &TextFieldSpec::new(
                            "modal-node-ss-plugin-opts",
                            if is_en {
                                "Plugin Options"
                            } else {
                                "插件参数"
                            },
                        )
                        .placeholder("obfs=http;obfs-host=example.com")
                        .mono(),
                        &state.modal_edits.node_ss_plugin_opts,
                        |st: &mut HacAppState| &mut st.modal_edits.node_ss_plugin_opts,
                    ));
                }
            }
            "HYSTERIA2" | "HYSTERIA" => {
                let obfs_opts = [
                    PrismSelectOption::new("", if is_en { "None" } else { "无" }),
                    PrismSelectOption::new("salamander", "salamander"),
                ];
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-hy2-up", s.node_up_mbps)
                                        .placeholder("100")
                                        .mono(),
                                    &state.modal_edits.node_hy2_up,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_hy2_up,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-hy2-down", s.node_down_mbps)
                                        .placeholder("500")
                                        .mono(),
                                    &state.modal_edits.node_hy2_down,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_hy2_down,
                                )),
                        ),
                );
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .items_start()
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(6.0)
                                .child(
                                    text(s.node_obfs_type)
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted)
                                        .pl(4.0),
                                )
                                .child(prism_select(
                                    theme,
                                    "modal-node-obfs-type",
                                    s.node_obfs_type,
                                    &obfs_opts,
                                    &draft.obfs_type,
                                    state.is_popover_open("modal-node-obfs-type"),
                                    false,
                                    Placement::BottomStart,
                                    |st: &mut HacAppState| {
                                        st.toggle_popover("modal-node-obfs-type")
                                    },
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.obfs_type = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.2)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new(
                                        "modal-node-obfs-pass",
                                        s.node_obfs_password,
                                    )
                                    .mono(),
                                    &state.modal_edits.node_hy2_obfs_pass,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_hy2_obfs_pass,
                                )),
                        ),
                );
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .child(
                            col()
                                .grow(1.3)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new(
                                        "modal-node-hy2-ports",
                                        if is_en {
                                            "Port Hopping"
                                        } else {
                                            "端口跳跃"
                                        },
                                    )
                                    .placeholder("20000:50000")
                                    .mono(),
                                    &state.modal_edits.node_hy2_ports,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_hy2_ports,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new(
                                        "modal-node-hy2-hop",
                                        if is_en {
                                            "Hop Interval"
                                        } else {
                                            "跳跃间隔"
                                        },
                                    )
                                    .placeholder("30s")
                                    .mono(),
                                    &state.modal_edits.node_hy2_hop,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_hy2_hop,
                                )),
                        ),
                );
            }
            "TUIC" => {
                let cc_opts = [
                    PrismSelectOption::new("bbr", "bbr"),
                    PrismSelectOption::new("cubic", "cubic"),
                    PrismSelectOption::new("new_reno", "new_reno"),
                ];
                let udp_opts = [
                    PrismSelectOption::new("native", "native"),
                    PrismSelectOption::new("quic", "quic"),
                ];
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(6.0)
                                .child(
                                    text(if is_en { "Congestion" } else { "拥塞控制" })
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted),
                                )
                                .child(prism_select(
                                    theme,
                                    "modal-node-tuic-cc",
                                    "Congestion Control",
                                    &cc_opts,
                                    &draft.congestion_control,
                                    state.is_popover_open("modal-node-tuic-cc"),
                                    false,
                                    Placement::BottomStart,
                                    |st: &mut HacAppState| st.toggle_popover("modal-node-tuic-cc"),
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.congestion_control = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(6.0)
                                .child(
                                    text(if is_en { "UDP Relay" } else { "UDP 中继" })
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted),
                                )
                                .child(prism_select(
                                    theme,
                                    "modal-node-tuic-udp",
                                    "UDP Relay Mode",
                                    &udp_opts,
                                    &draft.udp_relay_mode,
                                    state.is_popover_open("modal-node-tuic-udp"),
                                    false,
                                    Placement::BottomEnd,
                                    |st: &mut HacAppState| st.toggle_popover("modal-node-tuic-udp"),
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.udp_relay_mode = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        ),
                );
                body.push(prism_modal_form_group(
                    theme,
                    vec![prism_switch_row(
                        theme,
                        "modal-node-tuic-0rtt",
                        None,
                        "Zero-RTT Handshake",
                        None,
                        draft.zero_rtt_handshake,
                        false,
                        |st: &mut HacAppState| {
                            if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                d.zero_rtt_handshake = !d.zero_rtt_handshake;
                            }
                        },
                    )],
                ));
            }
            "WIREGUARD" => {
                body.push(labeled_text_input(
                    theme,
                    &TextFieldSpec::new("modal-node-wg-priv", s.node_wg_private_key).mono(),
                    &state.modal_edits.node_wg_priv_key,
                    |st: &mut HacAppState| &mut st.modal_edits.node_wg_priv_key,
                ));
                body.push(labeled_text_input(
                    theme,
                    &TextFieldSpec::new("modal-node-wg-pub", s.node_wg_peer_public_key).mono(),
                    &state.modal_edits.node_wg_peer_pub,
                    |st: &mut HacAppState| &mut st.modal_edits.node_wg_peer_pub,
                ));
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .child(
                            col()
                                .grow(1.5)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-wg-addr", s.node_wg_local_addr)
                                        .placeholder("10.0.0.2/32")
                                        .mono(),
                                    &state.modal_edits.node_wg_addrs,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_wg_addrs,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-wg-mtu", "MTU")
                                        .placeholder("1280")
                                        .mono(),
                                    &state.modal_edits.node_wg_mtu,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_wg_mtu,
                                )),
                        ),
                );
                body.push(
                    row()
                        .w_full()
                        .gap(10.0)
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-wg-psk", "Pre-Shared Key")
                                        .mono(),
                                    &state.modal_edits.node_wg_psk,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_wg_psk,
                                )),
                        )
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-wg-res", "Reserved")
                                        .placeholder("0,0,0")
                                        .mono(),
                                    &state.modal_edits.node_wg_reserved,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_wg_reserved,
                                )),
                        ),
                );
            }
            "SOCKS5" | "HTTP" | "SSH" | "NAIVE" | "MIERU" | "OPENCONNECT" | "OPENVPN" => {
                body.push(labeled_text_input(
                    theme,
                    &TextFieldSpec::new("modal-node-user", s.node_username_label).mono(),
                    &state.modal_edits.node_username,
                    |st: &mut HacAppState| &mut st.modal_edits.node_username,
                ));
            }
            _ => {}
        }

        // Unified borderless `t.block` modal form group (Image 11 — Point 10):
        // Transport + TLS + Multiplex + Upstream Proxy sit cleanly inside ONE cohesive container
        // with 16pt-inset hairlines instead of 4 stacked bordered white pill boxes.
        let mut option_rows: Vec<El> = Vec::new();

        // Transport section for TCP-based protocols
        if matches!(
            active_proto.as_str(),
            "VLESS" | "VMESS" | "TROJAN" | "SHADOWSOCKS"
        ) {
            let cur_tr = {
                let raw = state.modal_edits.node_transport.text.trim();
                if raw.is_empty() {
                    "tcp".to_string()
                } else {
                    raw.to_ascii_lowercase()
                }
            };
            let tr_opts = [
                PrismSelectOption::new("tcp", "TCP"),
                PrismSelectOption::new("ws", "WebSocket (ws)"),
                PrismSelectOption::new("grpc", "gRPC"),
                PrismSelectOption::new("httpupgrade", "HTTPUpgrade"),
                PrismSelectOption::new("http", "HTTP/2 (h2)"),
                PrismSelectOption::new("xhttp", "XHTTP"),
                PrismSelectOption::new("quic", "QUIC"),
            ];
            let mut tr_section = col().w_full().child(prism_setting_row_static(
                theme,
                &PrismSettingRowSpec::new("modal-node-tr-row", s.node_transport_label)
                    .show_chevron(false),
                Some(prism_select_on_block(
                    theme,
                    "modal-node-tr-select",
                    s.node_transport_label,
                    &tr_opts,
                    &cur_tr,
                    state.is_popover_open("modal-node-tr-select"),
                    Placement::BottomEnd,
                    |st: &mut HacAppState| st.toggle_popover("modal-node-tr-select"),
                    |st: &mut HacAppState, v: &str| {
                        st.modal_edits.node_transport.replace_text(v);
                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                            d.transport = v.to_string();
                        }
                    },
                    |st: &mut HacAppState| st.close_popover(),
                    layer,
                )),
            ));
            if matches!(cur_tr.as_str(), "ws" | "httpupgrade" | "http" | "xhttp") {
                tr_section = tr_section.child(
                    col().w_full().px(14.0).pb(12.0).gap(8.0).child(
                        row()
                            .w_full()
                            .gap(10.0)
                            .child(
                                col()
                                    .grow(1.0)
                                    .shrink()
                                    .min_w(0.0)
                                    .child(labeled_text_input(
                                        theme,
                                        &TextFieldSpec::new(
                                            "modal-node-ws-host",
                                            s.node_transport_host_label,
                                        )
                                        .placeholder("cdn.example.com")
                                        .surface_card(true)
                                        .mono(),
                                        &state.modal_edits.node_ws_host,
                                        |st: &mut HacAppState| &mut st.modal_edits.node_ws_host,
                                    )),
                            )
                            .child(
                                col()
                                    .grow(1.0)
                                    .shrink()
                                    .min_w(0.0)
                                    .child(labeled_text_input(
                                        theme,
                                        &TextFieldSpec::new(
                                            "modal-node-ws-path",
                                            s.node_transport_path_label,
                                        )
                                        .placeholder("/")
                                        .surface_card(true)
                                        .mono(),
                                        &state.modal_edits.node_ws_path,
                                        |st: &mut HacAppState| &mut st.modal_edits.node_ws_path,
                                    )),
                            ),
                    ),
                );
                if cur_tr == "ws" {
                    tr_section = tr_section.child(
                        row()
                            .w_full()
                            .px(14.0)
                            .pb(12.0)
                            .gap(10.0)
                            .child(
                                el().grow(1.0).min_w(0.0).child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new("modal-node-ws-early", "Early Data")
                                        .mono()
                                        .surface_card(true),
                                    &state.modal_edits.node_ws_early_data,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_ws_early_data,
                                )),
                            )
                            .child(
                                el().grow(1.0).min_w(0.0).child(labeled_text_input(
                                    theme,
                                    &TextFieldSpec::new(
                                        "modal-node-ws-header",
                                        "Early Data Header",
                                    )
                                    .mono()
                                    .surface_card(true),
                                    &state.modal_edits.node_ws_early_header,
                                    |st: &mut HacAppState| &mut st.modal_edits.node_ws_early_header,
                                )),
                            ),
                    );
                }
            } else if cur_tr == "grpc" {
                tr_section = tr_section.child(
                    el().w_full().px(14.0).pb(12.0).child(labeled_text_input(
                        theme,
                        &TextFieldSpec::new("modal-node-grpc-svc", s.node_grpc_service_label)
                            .surface_card(true)
                            .mono(),
                        &state.modal_edits.node_grpc_service,
                        |st: &mut HacAppState| &mut st.modal_edits.node_grpc_service,
                    )),
                );
            }
            option_rows.push(tr_section);
        }

        // TLS + Reality + uTLS + ALPN + ECH section
        if active_proto != "WIREGUARD" && active_proto != "SSH" {
            let mut tls_section = col().w_full().child(prism_switch_row(
                theme,
                "modal-node-tls-toggle",
                None,
                s.node_enable_tls,
                None,
                draft.tls_enabled,
                false,
                |st: &mut HacAppState| {
                    if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                        d.tls_enabled = !d.tls_enabled;
                    }
                },
            ));
            if draft.tls_enabled {
                let fp_opts = [
                    PrismSelectOption::new("", if is_en { "Default" } else { "默认" }),
                    PrismSelectOption::new("chrome", "chrome"),
                    PrismSelectOption::new("firefox", "firefox"),
                    PrismSelectOption::new("safari", "safari"),
                    PrismSelectOption::new("ios", "ios"),
                    PrismSelectOption::new("android", "android"),
                    PrismSelectOption::new("edge", "edge"),
                    PrismSelectOption::new("random", "random"),
                    PrismSelectOption::new("randomized", "randomized"),
                ];
                let mut inner_tls: Vec<El> = vec![
                    col()
                        .w_full()
                        .px(14.0)
                        .pt(4.0)
                        .pb(10.0)
                        .gap(10.0)
                        .child(
                            row()
                                .w_full()
                                .gap(10.0)
                                .child(
                                    col()
                                        .grow(1.2)
                                        .shrink()
                                        .min_w(0.0)
                                        .child(labeled_text_input(
                                            theme,
                                            &TextFieldSpec::new("modal-node-sni", s.node_sni_label)
                                                .placeholder("example.com")
                                                .surface_card(true)
                                                .mono(),
                                            &state.modal_edits.node_sni,
                                            |st: &mut HacAppState| &mut st.modal_edits.node_sni,
                                        )),
                                )
                                .child(
                                    col()
                                        .grow(1.0)
                                        .shrink()
                                        .min_w(0.0)
                                        .child(labeled_text_input(
                                            theme,
                                            &TextFieldSpec::new("modal-node-alpn", "ALPN")
                                                .placeholder("h2, http/1.1")
                                                .surface_card(true)
                                                .mono(),
                                            &state.modal_edits.node_alpn,
                                            |st: &mut HacAppState| &mut st.modal_edits.node_alpn,
                                        )),
                                ),
                        )
                        .child(
                            row()
                                .w_full()
                                .center_y()
                                .justify_between()
                                .child(
                                    text(s.node_fingerprint)
                                        .font(theme.ty.caption_medium)
                                        .color(t.text_muted),
                                )
                                .child(prism_select_on_block(
                                    theme,
                                    "modal-node-fp-select",
                                    s.node_fingerprint,
                                    &fp_opts,
                                    &draft.utls_fingerprint,
                                    state.is_popover_open("modal-node-fp-select"),
                                    Placement::BottomEnd,
                                    |st: &mut HacAppState| {
                                        st.toggle_popover("modal-node-fp-select")
                                    },
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.utls_fingerprint = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                        ),
                    prism_switch_row(
                        theme,
                        "modal-node-insecure-toggle",
                        None,
                        s.node_allow_insecure,
                        None,
                        draft.allow_insecure,
                        false,
                        |st: &mut HacAppState| {
                            if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                d.allow_insecure = !d.allow_insecure;
                            }
                        },
                    ),
                ];

                if matches!(active_proto.as_str(), "VLESS" | "TROJAN" | "ANYTLS") {
                    inner_tls.push(prism_switch_row(
                        theme,
                        "modal-node-reality-toggle",
                        None,
                        s.node_enable_reality,
                        None,
                        draft.reality_enabled,
                        false,
                        |st: &mut HacAppState| {
                            if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                d.reality_enabled = !d.reality_enabled;
                            }
                        },
                    ));
                    if draft.reality_enabled {
                        inner_tls.push(
                            row()
                                .w_full()
                                .px(14.0)
                                .pb(10.0)
                                .gap(10.0)
                                .child(
                                    col()
                                        .grow(1.4)
                                        .shrink()
                                        .min_w(0.0)
                                        .child(labeled_text_input(
                                            theme,
                                            &TextFieldSpec::new(
                                                "modal-node-reality-pbk",
                                                s.node_reality_pbk,
                                            )
                                            .surface_card(true)
                                            .mono(),
                                            &state.modal_edits.node_reality_pbk,
                                            |st: &mut HacAppState| {
                                                &mut st.modal_edits.node_reality_pbk
                                            },
                                        )),
                                )
                                .child(
                                    col()
                                        .grow(1.0)
                                        .shrink()
                                        .min_w(0.0)
                                        .child(labeled_text_input(
                                            theme,
                                            &TextFieldSpec::new(
                                                "modal-node-reality-sid",
                                                s.node_reality_sid,
                                            )
                                            .surface_card(true)
                                            .mono(),
                                            &state.modal_edits.node_reality_sid,
                                            |st: &mut HacAppState| {
                                                &mut st.modal_edits.node_reality_sid
                                            },
                                        )),
                                ),
                        );
                    }
                }

                inner_tls.push(prism_switch_row(
                    theme,
                    "modal-node-ech-toggle",
                    None,
                    if is_en { "Enable ECH" } else { "启用 ECH" },
                    None,
                    draft.ech_enabled,
                    false,
                    |st: &mut HacAppState| {
                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                            d.ech_enabled = !d.ech_enabled;
                        }
                    },
                ));
                if draft.ech_enabled {
                    inner_tls.push(
                        col()
                            .w_full()
                            .px(14.0)
                            .pb(10.0)
                            .gap(8.0)
                            .child(labeled_text_input(
                                theme,
                                &TextFieldSpec::new("modal-node-ech-cfg", "ECH Config")
                                    .surface_card(true)
                                    .mono(),
                                &state.modal_edits.node_ech_config,
                                |st: &mut HacAppState| &mut st.modal_edits.node_ech_config,
                            ))
                            .child(labeled_text_input(
                                theme,
                                &TextFieldSpec::new("modal-node-ech-qsn", "Query Server Name")
                                    .surface_card(true)
                                    .mono(),
                                &state.modal_edits.node_ech_query_server,
                                |st: &mut HacAppState| &mut st.modal_edits.node_ech_query_server,
                            )),
                    );
                }

                tls_section = tls_section.child(col().w_full().pb(6.0).children(inner_tls));
            }
            option_rows.push(tls_section);
        }

        // Multiplex section (for TCP protocols)
        if matches!(
            active_proto.as_str(),
            "VLESS" | "VMESS" | "TROJAN" | "SHADOWSOCKS"
        ) {
            let mut mux_section = col().w_full().child(prism_switch_row(
                theme,
                "modal-node-mux-toggle",
                None,
                if is_en {
                    "Multiplex (Mux)"
                } else {
                    "多路复用 (Multiplex)"
                },
                None,
                draft.mux_enabled,
                false,
                |st: &mut HacAppState| {
                    if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                        d.mux_enabled = !d.mux_enabled;
                    }
                },
            ));
            if draft.mux_enabled {
                let mux_opts = [
                    PrismSelectOption::new("h2mux", "h2mux"),
                    PrismSelectOption::new("smux", "smux"),
                    PrismSelectOption::new("yamux", "yamux"),
                ];
                mux_section =
                    mux_section.child(
                        col()
                            .w_full()
                            .pb(6.0)
                            .child(prism_setting_row_static(
                                theme,
                                &PrismSettingRowSpec::new("modal-node-mux-proto-row", "Protocol")
                                    .show_chevron(false),
                                Some(prism_select_on_block(
                                    theme,
                                    "modal-node-mux-proto",
                                    "Mux Protocol",
                                    &mux_opts,
                                    &draft.mux_protocol,
                                    state.is_popover_open("modal-node-mux-proto"),
                                    Placement::BottomEnd,
                                    |st: &mut HacAppState| {
                                        st.toggle_popover("modal-node-mux-proto")
                                    },
                                    |st: &mut HacAppState, v: &str| {
                                        if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                            d.mux_protocol = v.to_string();
                                        }
                                    },
                                    |st: &mut HacAppState| st.close_popover(),
                                    layer,
                                )),
                            ))
                            .child(
                                row()
                                    .w_full()
                                    .px(14.0)
                                    .py(8.0)
                                    .gap(10.0)
                                    .child(
                                        col().grow(1.0).shrink().min_w(0.0).child(
                                            labeled_text_input(
                                                theme,
                                                &TextFieldSpec::new(
                                                    "modal-node-mux-conns",
                                                    "Max Connections",
                                                )
                                                .placeholder("4")
                                                .surface_card(true)
                                                .mono(),
                                                &state.modal_edits.node_mux_max_conns,
                                                |st: &mut HacAppState| {
                                                    &mut st.modal_edits.node_mux_max_conns
                                                },
                                            ),
                                        ),
                                    )
                                    .child(
                                        col().grow(1.0).shrink().min_w(0.0).child(
                                            labeled_text_input(
                                                theme,
                                                &TextFieldSpec::new(
                                                    "modal-node-mux-streams",
                                                    "Min Streams",
                                                )
                                                .placeholder("4")
                                                .surface_card(true)
                                                .mono(),
                                                &state.modal_edits.node_mux_min_streams,
                                                |st: &mut HacAppState| {
                                                    &mut st.modal_edits.node_mux_min_streams
                                                },
                                            ),
                                        ),
                                    ),
                            )
                            .child(prism_switch_row(
                                theme,
                                "modal-node-mux-padding",
                                None,
                                "Padding",
                                None,
                                draft.mux_padding,
                                false,
                                |st: &mut HacAppState| {
                                    if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                                        d.mux_padding = !d.mux_padding;
                                    }
                                },
                            )),
                    );
            }
            option_rows.push(mux_section);
        }

        // Upstream (`detourRef`) selector
        let mut detour_opts = vec![PrismSelectOption::new(
            "",
            if is_en {
                "Direct (None)"
            } else {
                "直连（无前置）"
            },
        )];
        if state.settings.policy_groups_enabled.unwrap_or(false) {
            for pg in &state.policy_groups {
                detour_opts.push(PrismSelectOption::new(
                    format!("group:{}", pg.tag),
                    format!("[{}] {}", s.pg_member_group, pg.tag),
                ));
            }
        }
        for p in state
            .profiles
            .iter()
            .filter(|p| p.id != draft.id && !p.protocol.eq_ignore_ascii_case("CHAIN"))
            .take(40)
        {
            detour_opts.push(PrismSelectOption::new(
                format!("node:{}", p.id),
                p.name.clone(),
            ));
        }
        option_rows.push(prism_setting_row_static(
            theme,
            &PrismSettingRowSpec::new(
                "modal-node-detour-row",
                if is_en {
                    "Upstream Proxy"
                } else {
                    "前置代理"
                },
            )
            .glyph(HacGlyph::Link)
            .show_chevron(false),
            Some(prism_select_on_block(
                theme,
                "modal-node-detour-select",
                "Upstream Proxy",
                &detour_opts,
                &draft.detour_ref,
                state.is_popover_open("modal-node-detour-select"),
                Placement::TopEnd,
                |st: &mut HacAppState| st.toggle_popover("modal-node-detour-select"),
                |st: &mut HacAppState, v: &str| {
                    if let ActiveModal::NodeEditor(ref mut d) = st.modal {
                        d.detour_ref = v.to_string();
                    }
                },
                |st: &mut HacAppState| st.close_popover(),
                layer,
            )),
        ));

        body.push(prism_modal_form_group(theme, option_rows));
    }

    let footer = vec![
        prism_pill_button(
            theme,
            "modal-node-cancel",
            s.cancel,
            None,
            PrismButtonVariant::Ghost,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| st.close_modal(),
        ),
        prism_pill_button(
            theme,
            "modal-node-save",
            s.save,
            Some(HacGlyph::Check),
            PrismButtonVariant::Primary,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| {
                let draft_snapshot = match &st.modal {
                    ActiveModal::NodeEditor(d) => d.clone(),
                    _ => return,
                };
                let proto = if draft_snapshot.protocol.trim().is_empty() {
                    "VLESS".to_string()
                } else {
                    draft_snapshot.protocol.to_ascii_uppercase()
                };
                let raw_json = st.modal_edits.node_raw_json.text.trim().to_string();
                let server = st.modal_edits.node_server.text.trim().to_string();
                let port = st
                    .modal_edits
                    .node_port
                    .text
                    .trim()
                    .parse::<u16>()
                    .unwrap_or(443);
                if proto != "CUSTOM" && server.is_empty() {
                    st.push_toast(ToastTone::Warning, st.strings().node_server_label);
                    return;
                }
                let name = {
                    let n = st.modal_edits.node_name.text.trim();
                    if n.is_empty() {
                        if proto == "CUSTOM" {
                            "Custom Node".to_string()
                        } else {
                            format!("{server}:{port}")
                        }
                    } else {
                        n.to_string()
                    }
                };
                let auth = st.modal_edits.node_auth.text.trim().to_string();
                let paired = matches!(proto.as_str(), "TUIC" | "JUICITY");
                let uses_uuid = matches!(proto.as_str(), "VLESS" | "VMESS" | "TUIC" | "JUICITY");
                let invalid = if proto == "WIREGUARD"
                    && !valid_optional_uint(&st.modal_edits.node_wg_mtu.text)
                {
                    Some("MTU")
                } else if draft_snapshot.transport.eq_ignore_ascii_case("ws")
                    && !valid_optional_uint(&st.modal_edits.node_ws_early_data.text)
                {
                    Some("Early Data")
                } else {
                    None
                };
                if let Some(label) = invalid {
                    let warning = format!("{label}: {}", st.strings().node_number_required);
                    st.push_toast(ToastTone::Warning, warning);
                    return;
                }
                let mut extra = draft_snapshot.extra.clone();
                set_extra_str(&mut extra, "flow", &draft_snapshot.flow);
                set_extra_str(
                    &mut extra,
                    "vlessEncryption",
                    &st.modal_edits.node_vless_enc.text,
                );
                set_extra_str(&mut extra, "security", &draft_snapshot.security);
                set_extra_i64(
                    &mut extra,
                    "alterId",
                    &st.modal_edits.node_vmess_alter_id.text,
                );
                set_extra_str(&mut extra, "plugin", &draft_snapshot.ss_plugin);
                set_extra_str(
                    &mut extra,
                    "pluginOpts",
                    &st.modal_edits.node_ss_plugin_opts.text,
                );
                set_extra_i64(
                    &mut extra,
                    "wsEarlyData",
                    &st.modal_edits.node_ws_early_data.text,
                );
                set_extra_str(
                    &mut extra,
                    "wsEarlyDataHeader",
                    &st.modal_edits.node_ws_early_header.text,
                );
                set_extra_str(
                    &mut extra,
                    "transportHost",
                    &st.modal_edits.node_ws_host.text,
                );
                set_extra_str(
                    &mut extra,
                    "transportPath",
                    &st.modal_edits.node_ws_path.text,
                );
                set_extra_str(
                    &mut extra,
                    "grpcServiceName",
                    &st.modal_edits.node_grpc_service.text,
                );
                set_extra_str(
                    &mut extra,
                    "utlsFingerprint",
                    &draft_snapshot.utls_fingerprint,
                );
                if draft_snapshot.ech_enabled {
                    extra.insert("echEnabled".into(), Value::Bool(true));
                    set_extra_str(
                        &mut extra,
                        "echConfig",
                        &st.modal_edits.node_ech_config.text,
                    );
                    set_extra_str(
                        &mut extra,
                        "echQueryServerName",
                        &st.modal_edits.node_ech_query_server.text,
                    );
                } else {
                    extra.remove("echEnabled");
                }
                set_extra_i64(&mut extra, "upMbps", &st.modal_edits.node_hy2_up.text);
                set_extra_i64(&mut extra, "downMbps", &st.modal_edits.node_hy2_down.text);
                set_extra_str(&mut extra, "obfsType", &draft_snapshot.obfs_type);
                set_extra_str(
                    &mut extra,
                    "obfsPassword",
                    &st.modal_edits.node_hy2_obfs_pass.text,
                );
                set_extra_list(
                    &mut extra,
                    "serverPorts",
                    &st.modal_edits.node_hy2_ports.text,
                );
                set_extra_str(&mut extra, "hopInterval", &st.modal_edits.node_hy2_hop.text);
                if proto == "TUIC" {
                    set_extra_str(
                        &mut extra,
                        "congestionControl",
                        &draft_snapshot.congestion_control,
                    );
                    set_extra_str(&mut extra, "udpRelayMode", &draft_snapshot.udp_relay_mode);
                    extra.insert(
                        "zeroRttHandshake".into(),
                        Value::Bool(draft_snapshot.zero_rtt_handshake),
                    );
                }
                if proto == "WIREGUARD" {
                    set_extra_str(
                        &mut extra,
                        "wgPrivateKey",
                        &st.modal_edits.node_wg_priv_key.text,
                    );
                    set_extra_str(
                        &mut extra,
                        "wgPeerPublicKey",
                        &st.modal_edits.node_wg_peer_pub.text,
                    );
                    set_extra_str(
                        &mut extra,
                        "wgPreSharedKey",
                        &st.modal_edits.node_wg_psk.text,
                    );
                    set_extra_list(
                        &mut extra,
                        "wgLocalAddresses",
                        &st.modal_edits.node_wg_addrs.text,
                    );
                    let reserved = split_values(&st.modal_edits.node_wg_reserved.text)
                        .map(str::parse::<u8>)
                        .collect::<Result<Vec<_>, _>>();
                    match reserved {
                        Ok(items) if items.is_empty() => {
                            extra.remove("wgReserved");
                        }
                        Ok(items) if items.len() == 3 => {
                            extra.insert("wgReserved".into(), serde_json::json!(items));
                        }
                        _ => {
                            st.push_toast(ToastTone::Warning, st.strings().node_wg_reserved_hint);
                            return;
                        }
                    }
                    set_extra_i64(&mut extra, "wgMtu", &st.modal_edits.node_wg_mtu.text);
                }
                if draft_snapshot.mux_enabled {
                    extra.insert("muxEnabled".into(), Value::Bool(true));
                    set_extra_str(&mut extra, "muxProtocol", &draft_snapshot.mux_protocol);
                    set_extra_i64(
                        &mut extra,
                        "muxMaxConnections",
                        &st.modal_edits.node_mux_max_conns.text,
                    );
                    set_extra_i64(
                        &mut extra,
                        "muxMinStreams",
                        &st.modal_edits.node_mux_min_streams.text,
                    );
                    extra.insert("muxPadding".into(), Value::Bool(draft_snapshot.mux_padding));
                } else {
                    extra.remove("muxEnabled");
                }

                let alpn_vec: Vec<String> = st
                    .modal_edits
                    .node_alpn
                    .text
                    .split(',')
                    .map(|p| p.trim().to_string())
                    .filter(|p| !p.is_empty())
                    .collect();
                let mut profile = if draft_snapshot.id > 0 {
                    let Some(existing) = st.profiles.iter().find(|p| p.id == draft_snapshot.id)
                    else {
                        st.push_toast(ToastTone::Warning, st.strings().traffic_deleted_node);
                        return;
                    };
                    existing.clone()
                } else {
                    ProxyProfile::default()
                };
                profile.id = draft_snapshot.id;
                profile.group_id = if draft_snapshot.group_id > 0 {
                    draft_snapshot.group_id
                } else {
                    st.effective_proxy_group_id().max(1)
                };
                profile.name = name;
                profile.protocol = proto.clone();
                profile.config = ProxyConfig {
                    protocol: proto,
                    server,
                    server_port: port,
                    uuid: (uses_uuid && !auth.is_empty()).then_some(auth.clone()),
                    password: if paired {
                        let pass = &st.modal_edits.node_password.text;
                        (!pass.is_empty()).then(|| pass.clone())
                    } else if uses_uuid {
                        None
                    } else {
                        (!auth.is_empty()).then_some(auth)
                    },
                    username: (!uses_uuid && !st.modal_edits.node_username.text.trim().is_empty())
                        .then(|| st.modal_edits.node_username.text.trim().to_string()),
                    method: (!st.modal_edits.node_method.text.trim().is_empty())
                        .then(|| st.modal_edits.node_method.text.trim().to_string()),
                    transport: (!st.modal_edits.node_transport.text.trim().is_empty())
                        .then(|| st.modal_edits.node_transport.text.trim().to_string()),
                    tls_enabled: Some(draft_snapshot.tls_enabled),
                    sni: (!st.modal_edits.node_sni.text.trim().is_empty())
                        .then(|| st.modal_edits.node_sni.text.trim().to_string()),
                    alpn: (!alpn_vec.is_empty()).then_some(alpn_vec),
                    allow_insecure: Some(draft_snapshot.allow_insecure),
                    reality_enabled: Some(draft_snapshot.reality_enabled),
                    reality_public_key: (!st.modal_edits.node_reality_pbk.text.trim().is_empty())
                        .then(|| st.modal_edits.node_reality_pbk.text.trim().to_string()),
                    reality_short_id: (!st.modal_edits.node_reality_sid.text.trim().is_empty())
                        .then(|| st.modal_edits.node_reality_sid.text.trim().to_string()),
                    detour_ref: (!draft_snapshot.detour_ref.trim().is_empty())
                        .then(|| draft_snapshot.detour_ref.clone()),
                    chain_hops: profile.config.chain_hops,
                    raw_sing_box_json: (!raw_json.is_empty()).then_some(raw_json),
                    extra,
                };
                st.dispatch(AppCommand::SaveNode(Box::new(profile)));
                st.push_toast(ToastTone::Success, st.strings().saved_node_msg);
                st.close_modal();
            },
        ),
    ];

    prism_modal_sheet(
        theme,
        "modal-node-editor",
        title,
        None,
        576.0,
        Some(680.0),
        body,
        footer,
        layer,
    );
}

fn resolve_hop_display(state: &HacAppState, hop: &str, s: &'static UiStrings) -> String {
    if hop.trim().is_empty() {
        return s.chain_pick_hop_title.to_string();
    }
    if let Some(id_str) = hop.strip_prefix("node:")
        && let Ok(pid) = id_str.parse::<i64>()
        && let Some(p) = state.profiles.iter().find(|p| p.id == pid)
    {
        return p.name.clone();
    }
    if let Some(tag) = hop.strip_prefix("group:") {
        return format!("[{}] {tag}", s.pg_member_group);
    }
    hop.to_string()
}

pub(super) fn view_chain_editor_modal(
    state: &HacAppState,
    draft: &ChainEditorDraft,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let t = &theme.tokens;
    let is_en = s.locale == ResolvedLocale::En;
    let policy_enabled = state.settings.policy_groups_enabled.unwrap_or(false);

    // Sub-view: Single-Tap Searchable Hop Picker
    if let Some(slot_idx) = draft.picking_hop_index {
        let q = state
            .modal_edits
            .chain_hop_search
            .text
            .trim()
            .to_lowercase();
        let scope = draft.hop_picker_scope;

        let mut scope_chips: Vec<El> = vec![filter_chip(
            theme,
            "chain-hop-scope-all",
            s.filter_all,
            None,
            scope == 0,
            |st: &mut HacAppState| {
                if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                    d.hop_picker_scope = 0;
                }
            },
        )];
        for g in &state.groups {
            let gid = g.id;
            scope_chips.push(filter_chip(
                theme,
                format!("chain-hop-scope-g-{gid}"),
                g.name.clone(),
                None,
                scope == gid,
                move |st: &mut HacAppState| {
                    if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                        d.hop_picker_scope = gid;
                    }
                },
            ));
        }
        if policy_enabled && !state.policy_groups.is_empty() {
            scope_chips.push(filter_chip(
                theme,
                "chain-hop-scope-pg",
                s.policy_groups_title,
                None,
                scope == -1,
                |st: &mut HacAppState| {
                    if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                        d.hop_picker_scope = -1;
                    }
                },
            ));
        }

        let mut list = col()
            .key("chain-hop-picker-list")
            .w_full()
            .max_h(340.0)
            .gap(4.0)
            .scroll(ScrollSpec::default());

        if policy_enabled && (scope == 0 || scope == -1) {
            for pg in &state.policy_groups {
                if !q.is_empty() && !pg.tag.to_lowercase().contains(&q) {
                    continue;
                }
                let val = format!("group:{}", pg.tag);
                let active = draft.hops.get(slot_idx).is_some_and(|h| h == &val);
                list = list.child(
                    row()
                        .key(format!("chain-pick-pg-{}", pg.id))
                        .role("button")
                        .label(pg.tag.clone())
                        .focusable(true)
                        .cursor(Cursor::Pointer)
                        .w_full()
                        .px(12.0)
                        .py(9.0)
                        .gap(10.0)
                        .center_y()
                        .justify_between()
                        .radius(12.0)
                        .continuous_corners()
                        .fill(if active {
                            rune_kit::over(t.primary.alpha(0.11), t.block)
                        } else {
                            t.block
                        })
                        .hover_fill(t.hover)
                        .on_press(move |st: &mut HacAppState| {
                            if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                                if slot_idx < d.hops.len() {
                                    d.hops[slot_idx] = val.clone();
                                }
                                d.picking_hop_index = None;
                                d.error = None;
                            }
                        })
                        .child(flag_text_inline(
                            theme,
                            &pg.tag,
                            theme.ty.body_medium,
                            if active { t.primary } else { t.text },
                            18.0,
                            12.0,
                        ))
                        .child(tiny_tag_pill(theme, s.pg_member_group, Some(t.primary))),
                );
            }
        }

        if scope != -1 {
            for p in &state.profiles {
                if p.id == draft.id || p.protocol.eq_ignore_ascii_case("CHAIN") {
                    continue;
                }
                if scope > 0 && p.group_id != scope {
                    continue;
                }
                if !q.is_empty()
                    && !p.name.to_lowercase().contains(&q)
                    && !p.protocol.to_lowercase().contains(&q)
                {
                    continue;
                }
                let val = format!("node:{}", p.id);
                let active = draft.hops.get(slot_idx).is_some_and(|h| h == &val);
                let (lat_fg, _) = latency_colors(t, p.latency_ms);
                list = list.child(
                    row()
                        .key(format!("chain-pick-node-{}", p.id))
                        .role("button")
                        .label(p.name.clone())
                        .focusable(true)
                        .cursor(Cursor::Pointer)
                        .w_full()
                        .px(12.0)
                        .py(9.0)
                        .gap(10.0)
                        .center_y()
                        .justify_between()
                        .radius(12.0)
                        .continuous_corners()
                        .fill(if active {
                            rune_kit::over(t.primary.alpha(0.11), t.block)
                        } else {
                            t.block
                        })
                        .hover_fill(t.hover)
                        .on_press(move |st: &mut HacAppState| {
                            if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                                if slot_idx < d.hops.len() {
                                    d.hops[slot_idx] = val.clone();
                                }
                                d.picking_hop_index = None;
                                d.error = None;
                            }
                        })
                        .child(
                            col()
                                .grow(1.0)
                                .shrink()
                                .min_w(0.0)
                                .gap(2.0)
                                .child(flag_text_inline(
                                    theme,
                                    &p.name,
                                    theme.ty.body_medium,
                                    if active { t.primary } else { t.text },
                                    18.0,
                                    12.0,
                                ))
                                .child(
                                    text(protocol_short_tag(&p.protocol))
                                        .font(theme.ty.micro)
                                        .color(t.text_muted),
                                ),
                        )
                        .child(
                            text(format_latency_ms(p.latency_ms, s.timeout))
                                .font(theme.ty.mono_sm)
                                .color(lat_fg),
                        ),
                );
            }
        }

        let body = vec![
            search_pill(
                theme,
                "chain-hop-search",
                s.search_placeholder,
                true,
                &state.modal_edits.chain_hop_search,
                |st: &mut HacAppState| &mut st.modal_edits.chain_hop_search,
            ),
            chip_row(scope_chips),
            list,
        ];
        let footer = vec![prism_pill_button(
            theme,
            "chain-hop-picker-back",
            s.back,
            Some(HacGlyph::Back),
            PrismButtonVariant::Ghost,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| {
                if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                    d.picking_hop_index = None;
                }
            },
        )];
        prism_modal_sheet(
            theme,
            "modal-chain-hop-picker",
            s.chain_pick_hop_title,
            None,
            468.0,
            Some(580.0),
            body,
            footer,
            layer,
        );
        return;
    }

    // Main Vertical Chain Track View
    let mut body: Vec<El> = vec![labeled_text_input(
        theme,
        &TextFieldSpec::new("modal-chain-name", s.node_remark_label)
            .placeholder(s.chain_name_placeholder),
        &state.modal_edits.chain_name,
        |st: &mut HacAppState| &mut st.modal_edits.chain_name,
    )];

    if let Some(err) = draft.error.as_deref().filter(|e| !e.trim().is_empty()) {
        body.push(inline_alert_banner(
            theme,
            AlertTone::Danger,
            None,
            err,
            None,
        ));
    }

    let stem = || {
        row()
            .w_full()
            .pl(24.0)
            .child(el().w(2.0).h(12.0).fill(t.divider))
    };

    let mut track = col().w_full().gap(0.0).child(
        row()
            .w_full()
            .px(16.0)
            .py(6.0)
            .center_y()
            .gap(10.0)
            .child(el().size(14.0, 14.0).radius(7.0).border(2.0, t.text_muted))
            .child(
                text(s.chain_local_label)
                    .font(theme.ty.caption_medium)
                    .color(t.text_muted),
            ),
    );

    let total = draft.hops.len();
    for (idx, hop) in draft.hops.iter().enumerate() {
        track = track.child(stem());

        // Insert centered `+ 添加中继` right before the Exit hop (last slot)
        if total >= 2 && idx + 1 == total {
            track = track
                .child(
                    row()
                        .w_full()
                        .justify_center()
                        .py(4.0)
                        .child(prism_pill_button(
                            theme,
                            "modal-chain-add-relay",
                            s.chain_add_relay,
                            Some(HacGlyph::Add),
                            PrismButtonVariant::Ghost,
                            PrismButtonSize::Sm,
                            false,
                            |st: &mut HacAppState| {
                                if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                                    let pos = d.hops.len().saturating_sub(1);
                                    d.hops.insert(pos, String::new());
                                }
                            },
                        )),
                )
                .child(stem());
        }

        let role_label = if idx == 0 {
            s.chain_entry_label
        } else if idx + 1 == total {
            s.chain_exit_label
        } else if is_en {
            "Relay"
        } else {
            "中继"
        };
        let display = resolve_hop_display(state, hop, s);
        let is_empty = hop.trim().is_empty();

        let hop_card = row()
            .key(format!("modal-chain-hop-{idx}"))
            .w_full()
            .px(12.0)
            .py(10.0)
            .gap(10.0)
            .center_y()
            .justify_between()
            .radius(18.0)
            .continuous_corners()
            .fill(t.block)
            .child(
                row()
                    .key(format!("modal-chain-hop-pick-{idx}"))
                    .role("button")
                    .label(display.clone())
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .grow(1.0)
                    .shrink()
                    .min_w(0.0)
                    .center_y()
                    .gap(10.0)
                    .radius(12.0)
                    .px(4.0)
                    .py(4.0)
                    .hover_fill(t.hover)
                    .on_press(move |st: &mut HacAppState| {
                        if let ActiveModal::ChainEditor(ref mut d) = st.modal {
                            d.picking_hop_index = Some(idx);
                            st.modal_edits.chain_hop_search.clear();
                        }
                    })
                    .child(
                        el().size(24.0, 24.0)
                            .radius(12.0)
                            .fill(if is_empty { t.inset } else { t.primary_soft })
                            .center()
                            .child(
                                text(format!("{}", idx + 1))
                                    .font(theme.ty.badge)
                                    .color(if is_empty { t.text_muted } else { t.primary }),
                            ),
                    )
                    .child(
                        col()
                            .grow(1.0)
                            .shrink()
                            .min_w(0.0)
                            .gap(2.0)
                            .child(text(role_label).font(theme.ty.micro).color(t.text_muted))
                            .child(flag_text_inline(
                                theme,
                                &display,
                                theme.ty.body_medium,
                                if is_empty { t.text_faint } else { t.text },
                                18.0,
                                12.0,
                            )),
                    ),
            )
            .child(
                row()
                    .center_y()
                    .gap(4.0)
                    .child(prism_top_icon_button(
                        theme,
                        format!("modal-chain-up-{idx}"),
                        HacGlyph::ArrowUp,
                        s.chain_move_up,
                        false,
                        idx == 0,
                        move |st: &mut HacAppState| {
                            if let ActiveModal::ChainEditor(ref mut d) = st.modal
                                && idx > 0
                                && idx < d.hops.len()
                            {
                                d.hops.swap(idx, idx - 1);
                            }
                        },
                    ))
                    .child(prism_top_icon_button(
                        theme,
                        format!("modal-chain-down-{idx}"),
                        HacGlyph::ArrowDown,
                        s.chain_move_down,
                        false,
                        idx + 1 >= total,
                        move |st: &mut HacAppState| {
                            if let ActiveModal::ChainEditor(ref mut d) = st.modal
                                && idx + 1 < d.hops.len()
                            {
                                d.hops.swap(idx, idx + 1);
                            }
                        },
                    ))
                    .child(prism_top_icon_button(
                        theme,
                        format!("modal-chain-del-{idx}"),
                        HacGlyph::Close,
                        s.chain_remove_hop,
                        false,
                        total <= 2,
                        move |st: &mut HacAppState| {
                            if let ActiveModal::ChainEditor(ref mut d) = st.modal
                                && d.hops.len() > 2
                                && idx < d.hops.len()
                            {
                                d.hops.remove(idx);
                            }
                        },
                    )),
            );
        track = track.child(hop_card);
    }

    track = track.child(stem()).child(
        row()
            .w_full()
            .px(16.0)
            .py(6.0)
            .center_y()
            .gap(10.0)
            .child(status_dot(t.primary, 12.0))
            .child(
                text(s.chain_target_label)
                    .font(theme.ty.caption_medium)
                    .color(t.primary),
            ),
    );
    body.push(track);

    let filled_hops: Vec<&String> = draft.hops.iter().filter(|h| !h.trim().is_empty()).collect();
    let footer = vec![
        prism_pill_button(
            theme,
            "modal-chain-cancel",
            s.cancel,
            None,
            PrismButtonVariant::Ghost,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| st.close_modal(),
        ),
        prism_pill_button(
            theme,
            "modal-chain-save",
            s.save,
            Some(HacGlyph::Check),
            PrismButtonVariant::Primary,
            PrismButtonSize::Md,
            filled_hops.len() < 2,
            |st: &mut HacAppState| {
                let d = match &st.modal {
                    ActiveModal::ChainEditor(d) => d.clone(),
                    _ => return,
                };
                let hops: Vec<String> = d
                    .hops
                    .iter()
                    .map(|h| h.trim().to_string())
                    .filter(|h| !h.is_empty())
                    .collect();
                if hops.len() < 2 {
                    let msg = st.strings().chain_empty_hint.to_string();
                    if let ActiveModal::ChainEditor(ref mut cur) = st.modal {
                        cur.error = Some(msg);
                    }
                    return;
                }
                let entry_name = resolve_hop_display(st, &hops[0], st.strings());
                let exit_name = resolve_hop_display(st, hops.last().unwrap(), st.strings());
                let name = {
                    let n = st.modal_edits.chain_name.text.trim();
                    if n.is_empty() {
                        format!("{entry_name} → {exit_name}")
                    } else {
                        n.to_string()
                    }
                };
                let mut profile = if d.id > 0 {
                    let Some(existing) = st.profiles.iter().find(|p| p.id == d.id) else {
                        st.push_toast(ToastTone::Warning, st.strings().traffic_deleted_node);
                        return;
                    };
                    existing.clone()
                } else {
                    ProxyProfile::default()
                };
                profile.group_id = if d.group_id > 0 {
                    d.group_id
                } else {
                    st.effective_proxy_group_id().max(1)
                };
                profile.name = name;
                profile.protocol = "CHAIN".into();
                profile.config.protocol = "CHAIN".into();
                profile.config.chain_hops = Some(hops);
                st.dispatch(AppCommand::SaveNode(Box::new(profile)));
                st.close_modal();
            },
        ),
    ];

    prism_modal_sheet(
        theme,
        "modal-chain-editor",
        s.chain_editor_title,
        None,
        468.0,
        Some(620.0),
        body,
        footer,
        layer,
    );
}

pub(super) fn view_import_modal(
    state: &HacAppState,
    draft: &ImportDraft,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let tab = state.modal_edits.import_tab.min(2);
    let cur_mode = if draft.import_mode.eq_ignore_ascii_case("full") {
        "full"
    } else {
        "nodes"
    };
    let cur_interval = state
        .modal_edits
        .import_sub_interval
        .text
        .trim()
        .parse::<i64>()
        .unwrap_or(24);

    let tabs = prism_segmented_control(
        theme,
        "modal-import-tabs",
        &[
            SegmentOption::new(s.add_subscription),
            SegmentOption::new(s.profile_import_paste_tab),
            SegmentOption::new(s.new_local_group),
        ],
        tab,
        true,
        |st: &mut HacAppState, idx| {
            st.modal_edits.import_tab = idx;
        },
    );

    let mut body = vec![tabs];
    match tab {
        0 => {
            body.push(labeled_text_input(
                theme,
                &TextFieldSpec::new("modal-import-sub-url", s.sub_url_label)
                    .placeholder("https://example.com/sub")
                    .mono(),
                &state.modal_edits.import_sub_url,
                |st: &mut HacAppState| &mut st.modal_edits.import_sub_url,
            ));
            body.push(labeled_text_input(
                theme,
                &TextFieldSpec::new("modal-import-sub-name", s.group_name_label)
                    .placeholder(s.import_sub_name_placeholder),
                &state.modal_edits.import_sub_name,
                |st: &mut HacAppState| &mut st.modal_edits.import_sub_name,
            ));
            let mut sub_opts: Vec<El> = vec![prism_setting_row_static(
                theme,
                &PrismSettingRowSpec::new("modal-import-mode-row", s.profile_import_mode_label)
                    .show_chevron(false),
                Some(prism_segmented_control_inset(
                    theme,
                    "modal-import-mode-seg",
                    &[
                        SegmentOption::new(s.profile_import_mode_nodes),
                        SegmentOption::new(s.profile_import_mode_full),
                    ],
                    usize::from(cur_mode == "full"),
                    false,
                    |st: &mut HacAppState, idx| {
                        if let ActiveModal::ImportDialog(ref mut d) = st.modal {
                            d.import_mode = if idx == 1 {
                                "full".to_string()
                            } else {
                                "nodes".to_string()
                            };
                        }
                    },
                )),
            )];
            let mut auto_sec = col().w_full().child(prism_switch_row(
                theme,
                "modal-import-auto-upd",
                None,
                s.auto_update_label,
                None,
                draft.auto_update,
                false,
                |st: &mut HacAppState| {
                    if let ActiveModal::ImportDialog(ref mut d) = st.modal {
                        d.auto_update = !d.auto_update;
                    }
                },
            ));
            if draft.auto_update {
                let presets = chip_row(
                    INTERVAL_PRESETS
                        .iter()
                        .map(|&(hrs, lbl)| {
                            filter_chip(
                                theme,
                                format!("modal-import-iv-{hrs}"),
                                lbl,
                                None,
                                cur_interval == hrs,
                                move |st: &mut HacAppState| {
                                    st.modal_edits
                                        .import_sub_interval
                                        .replace_text(hrs.to_string());
                                    if let ActiveModal::ImportDialog(ref mut d) = st.modal {
                                        d.auto_update_interval_hr = hrs;
                                    }
                                },
                            )
                        })
                        .collect(),
                );
                auto_sec = auto_sec.child(
                    col()
                        .w_full()
                        .px(14.0)
                        .pb(12.0)
                        .gap(8.0)
                        .child(presets)
                        .child(labeled_text_input(
                            theme,
                            &TextFieldSpec::new(
                                "modal-import-sub-interval",
                                s.auto_update_interval_label,
                            )
                            .placeholder("24")
                            .surface_card(true)
                            .mono(),
                            &state.modal_edits.import_sub_interval,
                            |st: &mut HacAppState| &mut st.modal_edits.import_sub_interval,
                        )),
                );
            }
            sub_opts.push(auto_sec);
            body.push(prism_modal_form_group(theme, sub_opts));
        }
        1 => {
            body.push(labeled_textarea(
                theme,
                "modal-import-links",
                s.profile_import_paste_tab,
                s.import_links_placeholder,
                None,
                7,
                &state.modal_edits.import_links,
                |st: &mut HacAppState| &mut st.modal_edits.import_links,
            ));
            body.push(labeled_text_input(
                theme,
                &TextFieldSpec::new("modal-import-group-name", s.group_name_label)
                    .placeholder(s.import_group_name_optional_placeholder),
                &state.modal_edits.import_group_name,
                |st: &mut HacAppState| &mut st.modal_edits.import_group_name,
            ));
            if draft.group_id <= 0 {
                body.push(prism_modal_form_group(
                    theme,
                    vec![prism_setting_row_static(
                        theme,
                        &PrismSettingRowSpec::new(
                            "modal-import-paste-mode-row",
                            s.profile_import_mode_label,
                        )
                        .show_chevron(false),
                        Some(prism_segmented_control_inset(
                            theme,
                            "modal-import-paste-mode-seg",
                            &[
                                SegmentOption::new(s.profile_import_mode_nodes),
                                SegmentOption::new(s.profile_import_mode_full),
                            ],
                            usize::from(cur_mode == "full"),
                            false,
                            |st: &mut HacAppState, idx| {
                                if let ActiveModal::ImportDialog(ref mut d) = st.modal {
                                    d.import_mode = if idx == 1 {
                                        "full".to_string()
                                    } else {
                                        "nodes".to_string()
                                    };
                                }
                            },
                        )),
                    )],
                ));
            }
        }
        _ => {
            body.push(labeled_text_input(
                theme,
                &TextFieldSpec::new("modal-import-local-name", s.group_name_label)
                    .placeholder(s.import_local_group_placeholder),
                &state.modal_edits.import_group_name,
                |st: &mut HacAppState| &mut st.modal_edits.import_group_name,
            ));
        }
    }

    let footer = vec![
        prism_pill_button(
            theme,
            "modal-import-cancel",
            s.cancel,
            None,
            PrismButtonVariant::Ghost,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| st.close_modal(),
        ),
        prism_pill_button(
            theme,
            "modal-import-submit",
            s.confirm,
            Some(HacGlyph::Check),
            PrismButtonVariant::Primary,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| {
                let (d_gid, d_mode, d_auto) = match &st.modal {
                    ActiveModal::ImportDialog(d) => {
                        let m = if d.import_mode.eq_ignore_ascii_case("full") {
                            "FULL_CONFIG".to_string()
                        } else {
                            "NODES_ONLY".to_string()
                        };
                        (d.group_id, m, d.auto_update)
                    }
                    _ => return,
                };
                match st.modal_edits.import_tab {
                    0 => {
                        let url = st.modal_edits.import_sub_url.text.trim().to_string();
                        if url.is_empty() {
                            return;
                        }
                        let name = st.modal_edits.import_sub_name.text.trim().to_string();
                        let ua = st.modal_edits.import_sub_ua.text.trim().to_string();
                        let iv = st
                            .modal_edits
                            .import_sub_interval
                            .text
                            .trim()
                            .parse::<i64>()
                            .unwrap_or(24)
                            .clamp(1, 720);
                        st.dispatch(AppCommand::AddSubscription {
                            url,
                            name,
                            import_mode: d_mode,
                            user_agent: ua,
                            auto_update: d_auto,
                            interval_hr: iv,
                        });
                        st.close_modal();
                    }
                    1 => {
                        let raw = st.modal_edits.import_links.text.trim().to_string();
                        if raw.is_empty() {
                            return;
                        }
                        let gname = st.modal_edits.import_group_name.text.trim().to_string();
                        // Detect raw Clash YAML / sing-box JSON subscription content vs URI links
                        let looks_raw_sub = raw.starts_with('{')
                            || raw.contains("\nproxies:")
                            || raw.starts_with("proxies:");
                        if looks_raw_sub && d_gid <= 0 {
                            st.dispatch(AppCommand::ImportRawSubscription {
                                name: if gname.is_empty() {
                                    "Imported".to_string()
                                } else {
                                    gname
                                },
                                content: raw,
                                import_mode: d_mode,
                            });
                        } else {
                            st.dispatch(AppCommand::ImportLinks {
                                text: raw,
                                group_id: d_gid,
                                group_name: gname,
                            });
                        }
                        st.close_modal();
                    }
                    _ => {
                        let gname = st.modal_edits.import_group_name.text.trim().to_string();
                        if gname.is_empty() {
                            return;
                        }
                        st.dispatch(AppCommand::SaveGroup(Box::new(ProxyGroup {
                            id: 0,
                            name: gname,
                            group_type: "MANUAL".to_string(),
                            ..Default::default()
                        })));
                        st.close_modal();
                    }
                }
            },
        ),
    ];

    prism_modal_sheet(
        theme,
        "modal-import-dialog",
        s.import_dialog_title,
        None,
        512.0,
        Some(600.0),
        body,
        footer,
        layer,
    );
}

pub(super) fn view_group_editor_modal(
    state: &HacAppState,
    draft: &GroupEditorDraft,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let is_sub = draft.group_type.eq_ignore_ascii_case("SUBSCRIPTION")
        || !draft.subscription_url.trim().is_empty();
    let cur_iv = state
        .modal_edits
        .group_edit_interval
        .text
        .trim()
        .parse::<i64>()
        .unwrap_or(24);

    let mut id_items = vec![labeled_text_input(
        theme,
        &TextFieldSpec::new("modal-group-name", s.group_name_label),
        &state.modal_edits.group_edit_name,
        |st: &mut HacAppState| &mut st.modal_edits.group_edit_name,
    )];
    if is_sub {
        id_items.push(labeled_text_input(
            theme,
            &TextFieldSpec::new("modal-group-url", s.sub_url_label).mono(),
            &state.modal_edits.group_edit_url,
            |st: &mut HacAppState| &mut st.modal_edits.group_edit_url,
        ));
    }

    // Bound Routing Profile PrismSelect
    let mut rp_opts = vec![PrismSelectOption::new("", s.routing_profile_default)];
    for rp in &state.routing_profiles {
        rp_opts.push(PrismSelectOption::new(rp.id.clone(), rp.name.clone()));
    }

    let mut settings_rows: Vec<El> = vec![prism_setting_row_static(
        theme,
        &PrismSettingRowSpec::new("modal-group-rp-row", s.routing_profile_label)
            .glyph(HacGlyph::Route)
            .show_chevron(false),
        Some(prism_select_on_block(
            theme,
            "modal-group-rp-select",
            s.routing_profile_label,
            &rp_opts,
            &draft.routing_profile_id,
            state.is_popover_open("modal-group-rp-select"),
            Placement::BottomEnd,
            |st: &mut HacAppState| st.toggle_popover("modal-group-rp-select"),
            |st: &mut HacAppState, v: &str| {
                if let ActiveModal::GroupEditor(ref mut d) = st.modal {
                    d.routing_profile_id = v.to_string();
                }
            },
            |st: &mut HacAppState| st.close_popover(),
            layer,
        )),
    )];

    if is_sub {
        settings_rows.push(prism_setting_row_static(
            theme,
            &PrismSettingRowSpec::new("modal-group-mode-row", s.profile_import_mode_label)
                .show_chevron(false),
            Some(prism_segmented_control_inset(
                theme,
                "modal-group-mode-seg",
                &[
                    SegmentOption::new(s.profile_import_mode_nodes),
                    SegmentOption::new(s.profile_import_mode_full),
                ],
                usize::from(draft.import_mode.eq_ignore_ascii_case("full")),
                false,
                |st: &mut HacAppState, idx| {
                    if let ActiveModal::GroupEditor(ref mut d) = st.modal {
                        d.import_mode = if idx == 1 {
                            "full".to_string()
                        } else {
                            "nodes".to_string()
                        };
                    }
                },
            )),
        ));

        let mut auto_sec = col().w_full().child(prism_switch_row(
            theme,
            "modal-group-auto-upd",
            None,
            s.auto_update_label,
            None,
            draft.auto_update,
            false,
            |st: &mut HacAppState| {
                if let ActiveModal::GroupEditor(ref mut d) = st.modal {
                    d.auto_update = !d.auto_update;
                }
            },
        ));
        if draft.auto_update {
            let presets = chip_row(
                INTERVAL_PRESETS
                    .iter()
                    .map(|&(hrs, lbl)| {
                        filter_chip(
                            theme,
                            format!("modal-group-iv-{hrs}"),
                            lbl,
                            None,
                            cur_iv == hrs,
                            move |st: &mut HacAppState| {
                                st.modal_edits
                                    .group_edit_interval
                                    .replace_text(hrs.to_string());
                                if let ActiveModal::GroupEditor(ref mut d) = st.modal {
                                    d.auto_update_interval_hr = hrs;
                                }
                            },
                        )
                    })
                    .collect(),
            );
            auto_sec = auto_sec.child(
                col()
                    .w_full()
                    .px(14.0)
                    .pb(12.0)
                    .gap(8.0)
                    .child(presets)
                    .child(labeled_text_input(
                        theme,
                        &TextFieldSpec::new("modal-group-interval", s.auto_update_interval_label)
                            .surface_card(true)
                            .mono(),
                        &state.modal_edits.group_edit_interval,
                        |st: &mut HacAppState| &mut st.modal_edits.group_edit_interval,
                    )),
            );
        }
        settings_rows.push(auto_sec);

        let ua_opts = [
            PrismSelectOption::new("default", s.profile_ua_default),
            PrismSelectOption::new("clash-verge", "clash-verge"),
            PrismSelectOption::new("sing-box", "sing-box"),
            PrismSelectOption::new("v2rayN", "v2rayN"),
            PrismSelectOption::new("custom", s.profile_ua_custom),
        ];
        let mut ua_sec = col().w_full().child(prism_setting_row_static(
            theme,
            &PrismSettingRowSpec::new("modal-group-ua-row", s.custom_ua_label).show_chevron(false),
            Some(prism_select_on_block(
                theme,
                "modal-group-ua-select",
                s.custom_ua_label,
                &ua_opts,
                &draft.user_agent_preset,
                state.is_popover_open("modal-group-ua-select"),
                Placement::TopEnd,
                |st: &mut HacAppState| st.toggle_popover("modal-group-ua-select"),
                |st: &mut HacAppState, v: &str| {
                    let mapped = match v {
                        "default" => "",
                        "clash-verge" => "clash-verge/v2.0.0",
                        "sing-box" => "sing-box",
                        "v2rayN" => "v2rayN/7.0",
                        _ => st.modal_edits.group_edit_ua.text.as_str(),
                    }
                    .to_string();
                    st.modal_edits.group_edit_ua.replace_text(mapped.clone());
                    if let ActiveModal::GroupEditor(ref mut d) = st.modal {
                        d.user_agent_preset = v.to_string();
                        d.user_agent = mapped;
                    }
                },
                |st: &mut HacAppState| st.close_popover(),
                layer,
            )),
        ));
        if draft.user_agent_preset == "custom" {
            ua_sec = ua_sec.child(
                el().w_full().px(14.0).pb(12.0).child(labeled_text_input(
                    theme,
                    &TextFieldSpec::new("modal-group-ua-custom", s.custom_ua_label)
                        .surface_card(true)
                        .mono(),
                    &state.modal_edits.group_edit_ua,
                    |st: &mut HacAppState| &mut st.modal_edits.group_edit_ua,
                )),
            );
        }
        settings_rows.push(ua_sec);
    }

    let body = vec![
        col().w_full().gap(10.0).children(id_items),
        prism_modal_form_group(theme, settings_rows),
    ];

    let footer = vec![
        prism_pill_button(
            theme,
            "modal-group-cancel",
            s.cancel,
            None,
            PrismButtonVariant::Ghost,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| st.close_modal(),
        ),
        prism_pill_button(
            theme,
            "modal-group-save",
            s.save,
            Some(HacGlyph::Check),
            PrismButtonVariant::Primary,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| {
                let d = match &st.modal {
                    ActiveModal::GroupEditor(d) => d.clone(),
                    _ => return,
                };
                let name = st.modal_edits.group_edit_name.text.trim().to_string();
                if name.is_empty() {
                    return;
                }
                let mut group =
                    st.groups
                        .iter()
                        .find(|g| g.id == d.id)
                        .cloned()
                        .unwrap_or(ProxyGroup {
                            id: d.id,
                            group_type: d.group_type.clone(),
                            ..Default::default()
                        });
                group.name = name;
                let url = st.modal_edits.group_edit_url.text.trim().to_string();
                if !url.is_empty() {
                    group.subscription_url = Some(url);
                }
                let ua = st.modal_edits.group_edit_ua.text.trim().to_string();
                group.user_agent = (!ua.is_empty()).then_some(ua);
                group.import_mode = Some(if d.import_mode.eq_ignore_ascii_case("full") {
                    "FULL_CONFIG".to_string()
                } else {
                    "NODES_ONLY".to_string()
                });
                group.auto_update = d.auto_update;
                group.auto_update_interval_hr = st
                    .modal_edits
                    .group_edit_interval
                    .text
                    .trim()
                    .parse::<i64>()
                    .unwrap_or(24)
                    .clamp(1, 720);
                group.routing_profile_id =
                    (!d.routing_profile_id.trim().is_empty()).then(|| d.routing_profile_id.clone());
                st.dispatch(AppCommand::SaveGroup(Box::new(group)));
                st.close_modal();
            },
        ),
    ];

    prism_modal_sheet(
        theme,
        "modal-group-editor",
        s.profile_edit_title,
        None,
        512.0,
        Some(620.0),
        body,
        footer,
        layer,
    );
}

pub(super) fn view_smart_settings(
    state: &HacAppState,
    draft: &crate::app_state::SmartSettingsDraft,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let target_gid = draft.target_group_id;
    let target_group_name = state
        .groups
        .iter()
        .find(|g| g.id == target_gid)
        .map(|g| g.name.as_str())
        .unwrap_or("");
    let mut body = vec![
        text(s.smart_note)
            .font(theme.ty.caption)
            .color(theme.tokens.text_muted)
            .wrap()
            .w_full(),
    ];
    if draft.enabled && !target_group_name.is_empty() {
        body.push(
            row()
                .key("smart-scope-row")
                .w_full()
                .justify_between()
                .center_y()
                .px(12.)
                .py(8.)
                .radius(12.)
                .fill(theme.tokens.block)
                .child(
                    text(s.smart_subscription_scope)
                        .font(theme.ty.caption)
                        .color(theme.tokens.text_muted),
                )
                .child(
                    text(target_group_name)
                        .font(theme.ty.body_medium)
                        .color(theme.tokens.text)
                        .single_line(),
                ),
        );
    }
    let mut cfg = draft.group.clone();
    let draft_enabled = draft.enabled;
    let mut invalid = None;
    for (key, label, checked) in [
        ("smart-enable", s.smart_mode_title, draft_enabled),
        ("smart-sticky", s.smart_sticky, draft.group.sticky_session),
        ("smart-fast", s.smart_fast, draft.group.fast_failover),
        (
            "smart-exclude",
            s.smart_exclude,
            draft.group.exclude_info_nodes,
        ),
    ] {
        if !draft_enabled && key != "smart-enable" {
            continue;
        }
        body.push(prism_switch_row(
            theme,
            key,
            None,
            label,
            None,
            checked,
            false,
            move |st: &mut HacAppState| {
                if let ActiveModal::SmartSettings(d) = &mut st.modal {
                    match key {
                        "smart-enable" => d.enabled = !d.enabled,
                        "smart-sticky" => d.group.sticky_session = !d.group.sticky_session,
                        "smart-fast" => d.group.fast_failover = !d.group.fast_failover,
                        _ => d.group.exclude_info_nodes = !d.group.exclude_info_nodes,
                    }
                }
            },
        ));
    }
    if draft_enabled {
        let choices = [
            ("balanced", s.smart_balanced),
            ("low_latency", s.smart_latency),
            ("stability", s.smart_stability),
            ("throughput", s.smart_throughput),
            ("custom", s.smart_custom),
        ]
        .map(|(id, label)| PrismSelectOption::new(id, label));
        body.push(prism_select(
            theme,
            "smart-strategy",
            s.smart_strategy,
            &choices,
            &draft.group.strategy,
            state.is_popover_open("smart-strategy"),
            false,
            Placement::BottomStart,
            |st: &mut HacAppState| st.toggle_popover("smart-strategy"),
            |st: &mut HacAppState, value: &str| {
                if let ActiveModal::SmartSettings(d) = &mut st.modal {
                    d.group.strategy = value.to_owned()
                }
            },
            |st: &mut HacAppState| st.close_popover(),
            layer,
        ));
        let labels = [
            s.smart_latency_weight,
            s.smart_stability_weight,
            s.smart_throughput_weight,
            s.smart_ttl,
            s.smart_tolerance,
            s.smart_interval,
            s.smart_include_regex,
            s.smart_exclude_regex,
            s.smart_priority,
        ];
        for (i, label) in labels.into_iter().enumerate() {
            if (i < 3 && draft.group.strategy != "custom")
                || (i == 3 && !draft.group.sticky_session)
            {
                continue;
            }
            let edit = &state.modal_edits.smart[i];
            let raw = edit.text.trim();
            match i {
                6 => cfg.include_regex = raw.to_owned(),
                7 => cfg.exclude_regex = raw.to_owned(),
                8 => cfg.priority_rules = raw.to_owned(),
                _ => {
                    let minimum = match i {
                        3 => 1,
                        5 => 60,
                        _ => 0,
                    };
                    if let Ok(n) = raw.parse::<i32>()
                        && n >= minimum
                    {
                        match i {
                            0 => cfg.latency_weight = n,
                            1 => cfg.stability_weight = n,
                            2 => cfg.throughput_weight = n,
                            3 => cfg.sticky_ttl_sec = n,
                            4 => cfg.tolerance_ms = n,
                            _ => cfg.probe_interval_sec = n,
                        }
                    } else {
                        invalid = Some(format!("{label} ≥ {minimum}"));
                    }
                }
            }
            let key = format!("smart-field-{i}");
            let mut spec = TextFieldSpec::new(&key, label);
            if i == 8 {
                spec = spec
                    .placeholder("HK-IPLC:2;HK:1.2;JP:0.8")
                    .hint(s.smart_priority_hint)
                    .mono();
            }
            body.push(labeled_text_input(
                theme,
                &spec,
                edit,
                move |st: &mut HacAppState| &mut st.modal_edits.smart[i],
            ));
        }

        // Manual node exclusion checklist scoped to the target subscription.
        let excluded_set: std::collections::BTreeSet<&str> = draft
            .group
            .excluded_node_names
            .iter()
            .map(|n| n.trim())
            .filter(|n| !n.is_empty())
            .collect();
        let group_nodes: Vec<&hacbox_core_client::ProxyProfile> = state
            .profiles
            .iter()
            .filter(|p| p.group_id == target_gid)
            .collect();
        let mut header_row = row()
            .key("smart-manual-exclude-hdr")
            .w_full()
            .justify_between()
            .center_y()
            .child(
                text(if excluded_set.is_empty() {
                    s.smart_manual_exclude.to_string()
                } else {
                    format!("{} ({})", s.smart_manual_exclude, excluded_set.len())
                })
                .font(theme.ty.caption_medium)
                .color(theme.tokens.text_muted),
            );
        if !excluded_set.is_empty() {
            header_row = header_row.child(
                el().key("smart-manual-exclude-clear")
                    .role("button")
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .px(8.)
                    .py(3.)
                    .radius(8.)
                    .hover_fill(theme.tokens.hover)
                    .on_press(|st: &mut HacAppState| {
                        if let ActiveModal::SmartSettings(d) = &mut st.modal {
                            d.group.excluded_node_names.clear();
                        }
                    })
                    .child(
                        text(s.smart_manual_exclude_clear)
                            .font(theme.ty.caption)
                            .color(theme.tokens.primary),
                    ),
            );
        }
        body.push(header_row);
        if group_nodes.is_empty() {
            body.push(
                text(s.smart_manual_exclude_empty)
                    .font(theme.ty.caption)
                    .color(theme.tokens.text_muted),
            );
        } else {
            let mut list_col = col()
                .key("smart-manual-exclude-list")
                .w_full()
                .gap(4.)
                .px(8.)
                .py(8.)
                .radius(12.)
                .fill(theme.tokens.block);
            for p in group_nodes {
                let trimmed = p.name.trim().to_string();
                let is_excluded = excluded_set.contains(trimmed.as_str());
                let row_key = format!("smart-ex-node-{}", p.id);
                let toggle_name = trimmed.clone();
                let badge = el()
                    .size(18., 18.)
                    .radius(9.)
                    .center()
                    .fill(if is_excluded {
                        theme.tokens.primary
                    } else {
                        theme.tokens.card
                    })
                    .border(
                        1.2,
                        if is_excluded {
                            theme.tokens.primary
                        } else {
                            theme.tokens.card_border
                        },
                    )
                    .child(if is_excluded {
                        hac_icon(HacGlyph::Check, 11., theme.tokens.on_primary, false)
                    } else {
                        el().size(0., 0.)
                    });
                list_col = list_col.child(
                    row()
                        .key(row_key)
                        .role("checkbox")
                        .focusable(true)
                        .cursor(Cursor::Pointer)
                        .w_full()
                        .justify_between()
                        .center_y()
                        .gap(8.)
                        .px(8.)
                        .py(6.)
                        .radius(8.)
                        .hover_fill(theme.tokens.hover)
                        .on_press(move |st: &mut HacAppState| {
                            if let ActiveModal::SmartSettings(d) = &mut st.modal {
                                if let Some(pos) = d
                                    .group
                                    .excluded_node_names
                                    .iter()
                                    .position(|x| x.trim() == toggle_name)
                                {
                                    d.group.excluded_node_names.remove(pos);
                                } else {
                                    d.group.excluded_node_names.push(toggle_name.clone());
                                }
                            }
                        })
                        .child(
                            text(&p.name)
                                .font(theme.ty.body)
                                .color(if is_excluded {
                                    theme.tokens.text_muted
                                } else {
                                    theme.tokens.text
                                })
                                .single_line()
                                .grow(1.),
                        )
                        .child(badge),
                );
            }
            body.push(list_col);
        }
    }
    if draft_enabled
        && cfg.strategy == "custom"
        && cfg.latency_weight == 0
        && cfg.stability_weight == 0
        && cfg.throughput_weight == 0
    {
        invalid = Some(format!(
            "{} + {} + {} > 0",
            s.smart_latency_weight, s.smart_stability_weight, s.smart_throughput_weight
        ));
    }
    if let Some(warn) = &invalid {
        body.push(inline_alert_banner(
            theme,
            AlertTone::Danger,
            None,
            warn,
            None,
        ));
    }
    let footer = vec![
        prism_pill_button(
            theme,
            "smart-cancel",
            s.cancel,
            None,
            PrismButtonVariant::Ghost,
            PrismButtonSize::Md,
            false,
            |st: &mut HacAppState| st.close_modal(),
        ),
        prism_pill_button(
            theme,
            "smart-save",
            s.save,
            Some(HacGlyph::Check),
            PrismButtonVariant::Primary,
            PrismButtonSize::Md,
            invalid.is_some(),
            move |st: &mut HacAppState| {
                let mut settings = st.settings.clone();
                let was_active = settings.smart_mode.active;
                let active_group = settings.smart_mode.active_group_id;
                settings.smart_mode =
                    settings
                        .smart_mode
                        .with_group_config(target_gid, cfg.clone(), draft_enabled);
                settings.smart_mode.active = draft_enabled && was_active;
                settings.smart_mode.active_group_id = if settings.smart_mode.active {
                    active_group
                } else {
                    0
                };
                st.dispatch(AppCommand::SaveSettings {
                    settings: Box::new(settings),
                    fields: vec!["smartMode".into()],
                    // The core compares the active subscription's effective settings.
                    reload_if_running: false,
                });
                st.close_modal();
            },
        ),
    ];
    prism_modal_sheet(
        theme,
        "smart-modal",
        s.smart_mode_title,
        None,
        510.,
        Some(680.),
        body,
        footer,
        layer,
    );
}

#[cfg(test)]
mod v01_v08_tests {
    use super::*;
    use crate::app_state::LaunchOptions;
    use crate::commands::CommandBus;
    use hacbox_ui::{PaletteId, ResolvedAppearance, ResolvedLocale, strings_for};
    use rune::{Cx, Env, Runtime};
    use std::sync::mpsc;

    fn render_active_proxy_modal(st: &HacAppState, _cx: &mut Cx<HacAppState>) -> El {
        let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
        let s = st.strings();
        let mut layer = Vec::new();
        match &st.modal {
            ActiveModal::ImportDialog(d) => view_import_modal(st, d, &theme, s, &mut layer),
            ActiveModal::GroupEditor(d) => view_group_editor_modal(st, d, &theme, s, &mut layer),
            _ => {}
        }
        rune_kit::root(col().key("pm-test-root").w_full().h_full(), layer)
    }

    #[test]
    fn v01_import_and_group_editor_always_expose_import_mode_even_when_policy_groups_disabled() {
        let (tx, rx) = mpsc::channel();
        let mut st = HacAppState::new(
            CommandBus::new(tx),
            LaunchOptions::default(),
            "0.3.2".into(),
            String::new(),
        );
        st.settings.language = "zh-CN".into();
        st.settings.policy_groups_enabled = Some(false);
        st.open_import_dialog(ImportDraft {
            subscription_url: "https://sub.example/clash.yaml".into(),
            ..Default::default()
        });

        let mut rt = Runtime::new(
            st,
            render_active_proxy_modal,
            (840.0, 720.0),
            Env::new(false, 1.0),
        );
        rt.frame(0.0);
        // Tab 0 shows Full Config toggle even when policy_groups_enabled == false.
        let (fx, fy) = rt
            .find("modal-import-mode-seg-1")
            .expect("Tab 0 must expose Full Config toggle without policy_groups_enabled");
        rt.pointer_down(fx, fy);
        rt.pointer_up(fx, fy);
        rt.frame(0.05);

        // Submit must NOT clamp import_mode back to NODES_ONLY.
        let (sx, sy) = rt
            .find("modal-import-submit")
            .expect("missing import submit");
        rt.pointer_down(sx, sy);
        rt.pointer_up(sx, sy);
        rt.frame(0.05);
        match rx.try_recv().expect("expected AddSubscription") {
            AppCommand::AddSubscription { import_mode, .. } => {
                assert_eq!(import_mode, "FULL_CONFIG");
            }
            other => panic!("unexpected command: {other:?}"),
        }

        // Tab 1 (raw paste for new group, group_id == 0) exposes mode toggle and preserves FULL_CONFIG.
        rt.update(|s, _| {
            s.open_import_dialog(ImportDraft {
                text: "proxies:\n  - name: demo".into(),
                initial_tab: Some(1),
                ..Default::default()
            });
        });
        rt.frame(0.05);
        let (px, py) = rt
            .find("modal-import-paste-mode-seg-1")
            .expect("Tab 1 (d_gid <= 0) must expose Full Config toggle");
        rt.pointer_down(px, py);
        rt.pointer_up(px, py);
        rt.frame(0.05);
        let (sx, sy) = rt
            .find("modal-import-submit")
            .expect("missing import submit");
        rt.pointer_down(sx, sy);
        rt.pointer_up(sx, sy);
        rt.frame(0.05);
        match rx.try_recv().expect("expected ImportRawSubscription") {
            AppCommand::ImportRawSubscription { import_mode, .. } => {
                assert_eq!(import_mode, "FULL_CONFIG");
            }
            other => panic!("unexpected command: {other:?}"),
        }

        // GroupEditor for SUBSCRIPTION also exposes mode toggle when policy_groups_enabled == false.
        rt.update(|s, _| {
            s.open_group_editor(GroupEditorDraft {
                id: 1,
                name: "Sub".into(),
                group_type: "SUBSCRIPTION".into(),
                subscription_url: "https://sub.example/a".into(),
                import_mode: "nodes".into(),
                ..Default::default()
            });
        });
        rt.frame(0.05);
        assert!(rt.find("modal-group-mode-seg-1").is_some());

        // V-08 localized placeholders across ZH-CN / ZH-TW / EN.
        for locale in [
            ResolvedLocale::ZhCn,
            ResolvedLocale::ZhTw,
            ResolvedLocale::En,
        ] {
            let s = strings_for(locale);
            assert!(!s.import_sub_name_placeholder.is_empty());
            assert!(!s.import_group_name_optional_placeholder.is_empty());
            assert!(!s.import_local_group_placeholder.is_empty());
        }
    }
}
