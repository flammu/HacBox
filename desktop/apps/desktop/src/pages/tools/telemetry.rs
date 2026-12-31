//! Telemetry & diagnostics screens (1:1 Electron `TrafficStatsPage`, `ConnectionsPage`, `LogsPage`):
//! - TrafficStats: `•••` filter popover (Proxy/Direct toggles + Minimum threshold modal + Reset),
//!   stacked capsule bar chart (`traffic_stacked_bar_chart`), 3-tab (`应用/域名/节点`) ranked rows
//!   with dual split bars and click-to-expand 2×2 breakdown drawers.
//! - Connections: single-row filter + search toolbar, 2-line rich `PrismGroupedCard` rows with
//!   `[分流]` Quick-Route modal trigger, `[+ 透明代理 / + TUN 分应用]` quick-add pill, and red `×`.
//! - Logs: non-destructive Pause (`frozen_logs`), single-row level + search toolbar, newest-first
//!   clean `PrismCard` without redundant badges or nested scroll frames.

use std::time::{SystemTime, UNIX_EPOCH};

use hacbox_core_client::{
    ActiveConnection, AppTrafficRankItem, CoreLogEntry, PerAppEntry, ProxyProfile,
    normalize_core_log_level,
};
use hacbox_ui::{
    HacGlyph, HacTheme, Placement, PrismButtonSize, PrismButtonVariant, PrismMenuItem,
    ResolvedLocale, SegmentOption, StatusTone, ToastTone, TrafficStackedBarChartSpec,
    TrafficStackedBarEntry, UiStrings, app_icon_tile, empty_state, flag_text_inline, format_bytes,
    format_duration_ms, format_speed, format_timestamp_hms, hac_icon, hairline_divider,
    hairline_divider_inset, prism_card, prism_embedded_header, prism_group_label,
    prism_grouped_card, prism_modal_form_group, prism_pill_button, prism_popover_menu,
    prism_segmented_control, prism_sticky_page_for, prism_toolbar, prism_top_icon_button,
    search_pill, status_badge, status_dot, tiny_tag_pill, traffic_split_bar_minimal,
    traffic_stacked_bar_chart,
};
use rune::{Color, Cursor, Cx, El, Tx, col, el, row, text};

use crate::app_state::{
    ConfirmDialogState, ConnectionDetailState, HacAppState, QuickRouteDraft, current_unix_ms,
};
use crate::commands::AppCommand;
use crate::pages::tool_pages::show_embedded_detail_header;

fn quick_route_host(domain: &str) -> String {
    let host = domain.trim().trim_end_matches('.');
    if host.contains([':', ',', ';', '\n', '\r']) || host.parse::<std::net::IpAddr>().is_ok() {
        return String::new();
    }
    host.to_ascii_lowercase()
}

fn connection_is_direct(c: &ActiveConnection) -> bool {
    c.is_direct
        || (!c.labels_resolved
            && (c.outbound_type.trim().is_empty()
                || c.outbound_type.trim().eq_ignore_ascii_case("direct"))
            && c.outbound.trim().eq_ignore_ascii_case("direct"))
}

fn resolve_connection_hop(
    conn: &ActiveConnection,
    profiles: &[ProxyProfile],
    raw: &str,
    missing_label: &str,
) -> String {
    let trimmed = raw.trim();
    // Resolved labels can themselves look like a node tag.
    if conn.labels_resolved {
        return trimmed.to_string();
    }
    if trimmed.is_empty() {
        return String::new();
    }
    if let Some(pid) = crate::pages::node_reference_id(trimmed) {
        if let Some(p) = profiles.iter().find(|p| p.id == pid)
            && !p.name.trim().is_empty()
        {
            return p.name.trim().to_string();
        }
        return if missing_label.is_empty() {
            trimmed.to_string()
        } else {
            missing_label.to_string()
        };
    }
    trimmed.to_string()
}

fn connection_matches_with_profiles(
    c: &ActiveConnection,
    profiles: &[ProxyProfile],
    missing_label: &str,
    filter: usize,
    query: &str,
) -> bool {
    let direct = connection_is_direct(c);
    if (filter == 1 && direct) || (filter == 2 && !direct) {
        return false;
    }
    if query.is_empty() {
        return true;
    }
    let resolved_outbound = resolve_connection_hop(c, profiles, &c.outbound, missing_label);
    [
        c.domain.as_str(),
        c.destination.as_str(),
        c.origin_destination.as_str(),
        c.source.as_str(),
        c.process_name.as_str(),
        c.process.as_str(),
        resolved_outbound.as_str(),
        c.inbound.as_str(),
        c.rule.as_str(),
    ]
    .iter()
    .any(|value| value.to_lowercase().contains(query))
        || c.chains.iter().any(|hop| {
            resolve_connection_hop(c, profiles, hop, missing_label)
                .to_lowercase()
                .contains(query)
        })
}

#[cfg(test)]
fn connection_matches(c: &ActiveConnection, filter: usize, query: &str) -> bool {
    connection_matches_with_profiles(c, &[], "", filter, query)
}

fn format_connection_chains(
    conn: &ActiveConnection,
    profiles: &[ProxyProfile],
    s: &'static UiStrings,
) -> String {
    let direct = connection_is_direct(conn);
    let base = if !conn.chains.is_empty() {
        conn.chains
            .iter()
            .map(|h| resolve_connection_hop(conn, profiles, h, s.traffic_deleted_node))
            .filter(|h| !h.is_empty())
            .collect::<Vec<_>>()
            .join(" → ")
    } else if !conn.outbound.trim().is_empty() {
        resolve_connection_hop(conn, profiles, &conn.outbound, s.traffic_deleted_node)
    } else if direct {
        s.outbound_direct.to_string()
    } else {
        "--".to_string()
    };
    let ob_type = conn.outbound_type.trim();
    if ob_type.is_empty() || base == "--" {
        return base;
    }
    let leaf = conn
        .chains
        .last()
        .map(String::as_str)
        .unwrap_or(conn.outbound.as_str())
        .trim();
    let leaf_resolved = resolve_connection_hop(conn, profiles, leaf, s.traffic_deleted_node);
    if !leaf_resolved.is_empty() && leaf_resolved.eq_ignore_ascii_case(ob_type) {
        base
    } else {
        format!("{base} [{}]", ob_type.to_ascii_uppercase())
    }
}

fn format_connection_net_proto(conn: &ActiveConnection) -> String {
    let net = conn.network.trim().to_ascii_uppercase();
    let proto = conn.protocol.trim().to_ascii_uppercase();
    match (net.is_empty(), proto.is_empty()) {
        (false, false) => format!("{net} / {proto}"),
        (false, true) => net,
        (true, false) => proto,
        (true, true) => "--".to_string(),
    }
}

fn format_connection_summary(
    detail: &ConnectionDetailState,
    profiles: &[ProxyProfile],
    s: &'static UiStrings,
    now_ms: i64,
) -> String {
    let conn = &detail.snapshot;
    let chains = format_connection_chains(conn, profiles, s);
    let net_proto = format_connection_net_proto(conn);
    let started = if conn.start_time_ms > 0 {
        format_timestamp_hms(conn.start_time_ms)
    } else {
        "--".to_string()
    };
    let duration = if conn.start_time_ms > 0 {
        let end = detail.closed_at_ms.unwrap_or(now_ms);
        format_duration_ms(end.saturating_sub(conn.start_time_ms).max(0) as u64)
    } else {
        "--".to_string()
    };
    let mut lines = vec![
        format!("{}: {chains}", s.conn_field_chains),
        format!(
            "{}: {}",
            s.conn_field_rule,
            if conn.rule.trim().is_empty() {
                "--"
            } else {
                conn.rule.trim()
            }
        ),
        format!(
            "{}: {}",
            s.conn_field_inbound,
            if conn.inbound.trim().is_empty() {
                "--"
            } else {
                conn.inbound.trim()
            }
        ),
        format!("{}: {net_proto}", s.conn_field_net_proto),
        format!(
            "{}: {}",
            s.conn_field_host,
            if conn.domain.trim().is_empty() {
                "--"
            } else {
                conn.domain.trim()
            }
        ),
        format!(
            "{}: {}",
            s.conn_field_destination,
            if conn.destination.trim().is_empty() {
                "--"
            } else {
                conn.destination.trim()
            }
        ),
    ];
    if !conn.origin_destination.trim().is_empty() {
        lines.push(format!(
            "{}: {}",
            s.conn_field_origin_dest,
            conn.origin_destination.trim()
        ));
    }
    lines.push(format!(
        "{}: {}",
        s.conn_field_source,
        if conn.source.trim().is_empty() {
            "--"
        } else {
            conn.source.trim()
        }
    ));
    let proc_name = if conn.process_name.trim().is_empty() {
        s.unknown_process
    } else {
        conn.process_name.trim()
    };
    lines.push(format!("{}: {proc_name}", s.conn_col_process));
    if !conn.process.trim().is_empty() {
        lines.push(format!("{}: {}", s.conn_field_path, conn.process.trim()));
    }
    if conn.pid > 0 {
        lines.push(format!("PID: {}", conn.pid));
    }
    if conn.uid >= 0 {
        lines.push(format!("UID: {}", conn.uid));
    }
    lines.push(format!("{}: {started}", s.conn_field_started));
    lines.push(format!("{}: {duration}", s.conn_col_duration));
    lines.push(format!(
        "{}: {}",
        s.traffic_download_label,
        format_bytes(conn.download.max(0) as u64)
    ));
    lines.push(format!(
        "{}: {}",
        s.traffic_upload_label,
        format_bytes(conn.upload.max(0) as u64)
    ));
    lines.join("\n")
}

fn conn_add_app_label(state: &HacAppState, s: &'static UiStrings) -> Option<&'static str> {
    let use_winbridge = state.bridge_supported()
        && state.settings.win_bridge_enabled
        && !state.settings.tun_enabled;
    let use_tun_per_app = state.settings.tun_enabled && state.settings.per_app_enabled;
    if use_winbridge {
        Some(s.conn_add_winbridge)
    } else if use_tun_per_app {
        Some(if state.settings.per_app_bypass_mode {
            s.conn_add_bypass
        } else {
            s.conn_add_app_proxy
        })
    } else {
        None
    }
}

fn detail_copy_row(
    theme: &HacTheme,
    key: impl Into<String>,
    label: &str,
    value: String,
    mono: bool,
    copy_payload: Option<String>,
    trailing_badge: Option<El>,
) -> El {
    let t = &theme.tokens;
    let key_str = key.into();
    let can_copy = copy_payload
        .as_deref()
        .is_some_and(|v| !v.trim().is_empty() && v.trim() != "--");

    let mut value_el = row()
        .grow(1.0)
        .shrink()
        .min_w(0.0)
        .justify_end()
        .center_y()
        .gap(6.0)
        .child(
            text(value.clone())
                .font(if mono {
                    theme.ty.mono_sm
                } else {
                    theme.ty.caption_medium
                })
                .color(if value == "--" { t.text_faint } else { t.text })
                .wrap()
                .shrink(),
        );
    if let Some(badge) = trailing_badge {
        value_el = value_el.child(badge);
    }

    let base = row()
        .key(key_str)
        .w_full()
        .px(14.0)
        .py(10.0)
        .gap(12.0)
        .items_start()
        .justify_between()
        .child(
            text(label.to_owned())
                .font(theme.ty.caption)
                .color(t.text_muted)
                .single_line()
                .shrink_by(0.0),
        )
        .child(value_el);

    if can_copy && let Some(payload) = copy_payload {
        base.role("button")
            .label(format!("{label} {value}"))
            .focusable(true)
            .cursor(Cursor::Pointer)
            .hover_fill(t.hover)
            .press_fill(t.pressed)
            .on_press(move |st: &mut HacAppState, tx: &mut Tx| {
                st.copy_text_with_toast(tx, payload.clone());
            })
    } else {
        base
    }
}

pub(super) fn view_connection_detail_modal(
    state: &HacAppState,
    detail: &ConnectionDetailState,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let t = &theme.tokens;
    let conn = &detail.snapshot;
    let now_ms = current_unix_ms();
    let target = if !conn.domain.trim().is_empty() {
        conn.domain.as_str()
    } else if !conn.destination.trim().is_empty() {
        conn.destination.as_str()
    } else {
        conn.id.as_str()
    };

    let status_pill = if detail.closed {
        status_badge(theme, s.conn_status_closed, StatusTone::Neutral)
            .key("conn-detail-status-closed")
    } else {
        status_badge(theme, s.conn_status_active, StatusTone::Success)
            .key("conn-detail-status-active")
    };

    let header_strip = row()
        .key("conn-detail-header-strip")
        .w_full()
        .px(4.0)
        .center_y()
        .justify_between()
        .gap(10.0)
        .child(
            text(target.to_owned())
                .font(theme.ty.mono_sm)
                .color(t.text)
                .truncate()
                .grow(1.0)
                .shrink(),
        )
        .child(status_pill);

    // 1. Route section
    let chains_val = format_connection_chains(conn, &state.profiles, s);
    let rule_val = if conn.rule.trim().is_empty() {
        "--".to_string()
    } else {
        conn.rule.trim().to_string()
    };
    let inbound_val = if conn.inbound.trim().is_empty() {
        "--".to_string()
    } else {
        conn.inbound.trim().to_string()
    };
    let net_proto_val = format_connection_net_proto(conn);
    let fake_ip_badge = conn
        .fake_ip
        .then(|| tiny_tag_pill(theme, "FakeIP", Some(t.amber)).key("conn-detail-fakeip-badge"));
    let route_section = col()
        .key("conn-detail-sec-route")
        .w_full()
        .gap(2.0)
        .child(prism_group_label(theme, s.conn_sec_route))
        .child(prism_modal_form_group(
            theme,
            vec![
                detail_copy_row(
                    theme,
                    "conn-detail-chains",
                    s.conn_field_chains,
                    chains_val.clone(),
                    false,
                    Some(chains_val),
                    None,
                ),
                detail_copy_row(
                    theme,
                    "conn-detail-rule",
                    s.conn_field_rule,
                    rule_val.clone(),
                    true,
                    Some(rule_val),
                    None,
                ),
                detail_copy_row(
                    theme,
                    "conn-detail-inbound",
                    s.conn_field_inbound,
                    inbound_val.clone(),
                    true,
                    Some(inbound_val),
                    None,
                ),
                detail_copy_row(
                    theme,
                    "conn-detail-net-proto",
                    s.conn_field_net_proto,
                    net_proto_val.clone(),
                    true,
                    Some(net_proto_val),
                    fake_ip_badge,
                ),
            ],
        ));

    // 2. Endpoints section
    let host_val = if conn.domain.trim().is_empty() {
        "--".to_string()
    } else {
        conn.domain.trim().to_string()
    };
    let dest_val = if conn.destination.trim().is_empty() {
        "--".to_string()
    } else {
        conn.destination.trim().to_string()
    };
    let src_val = if conn.source.trim().is_empty() {
        "--".to_string()
    } else {
        conn.source.trim().to_string()
    };
    let mut endpoint_rows = vec![
        detail_copy_row(
            theme,
            "conn-detail-host",
            s.conn_field_host,
            host_val.clone(),
            true,
            Some(host_val),
            None,
        ),
        detail_copy_row(
            theme,
            "conn-detail-dest",
            s.conn_field_destination,
            dest_val.clone(),
            true,
            Some(dest_val),
            None,
        ),
    ];
    if !conn.origin_destination.trim().is_empty() {
        let orig = conn.origin_destination.trim().to_string();
        endpoint_rows.push(detail_copy_row(
            theme,
            "conn-detail-origin-dest",
            s.conn_field_origin_dest,
            orig.clone(),
            true,
            Some(orig),
            None,
        ));
    }
    endpoint_rows.push(detail_copy_row(
        theme,
        "conn-detail-source",
        s.conn_field_source,
        src_val.clone(),
        true,
        Some(src_val),
        None,
    ));
    let endpoints_section = col()
        .key("conn-detail-sec-endpoints")
        .w_full()
        .gap(2.0)
        .child(prism_group_label(theme, s.conn_sec_endpoints))
        .child(prism_modal_form_group(theme, endpoint_rows));

    // 3. Process section
    let proc_display = if conn.process_name.trim().is_empty() {
        s.unknown_process.to_string()
    } else {
        conn.process_name.trim().to_string()
    };
    let proc_copy =
        (!conn.process_name.trim().is_empty()).then(|| conn.process_name.trim().to_string());
    let path_val = if conn.process.trim().is_empty() {
        "--".to_string()
    } else {
        conn.process.trim().to_string()
    };
    let mut proc_rows = vec![
        detail_copy_row(
            theme,
            "conn-detail-proc",
            s.conn_col_process,
            proc_display,
            false,
            proc_copy,
            None,
        ),
        detail_copy_row(
            theme,
            "conn-detail-path",
            s.conn_field_path,
            path_val.clone(),
            true,
            Some(path_val),
            None,
        ),
    ];
    if conn.pid > 0 {
        let pid_str = conn.pid.to_string();
        proc_rows.push(detail_copy_row(
            theme,
            "conn-detail-pid",
            "PID",
            pid_str.clone(),
            true,
            Some(pid_str),
            None,
        ));
    }
    if conn.uid >= 0 {
        let uid_str = conn.uid.to_string();
        proc_rows.push(detail_copy_row(
            theme,
            "conn-detail-uid",
            "UID",
            uid_str.clone(),
            true,
            Some(uid_str),
            None,
        ));
    }
    let process_section = col()
        .key("conn-detail-sec-process")
        .w_full()
        .gap(2.0)
        .child(prism_group_label(theme, s.conn_sec_process))
        .child(prism_modal_form_group(theme, proc_rows));

    // 4. Traffic & Timing section
    let started_val = if conn.start_time_ms > 0 {
        format_timestamp_hms(conn.start_time_ms)
    } else {
        "--".to_string()
    };
    let duration_val = if conn.start_time_ms > 0 {
        let end = detail.closed_at_ms.unwrap_or(now_ms);
        format_duration_ms(end.saturating_sub(conn.start_time_ms).max(0) as u64)
    } else {
        "--".to_string()
    };
    let down_bytes = format_bytes(conn.download.max(0) as u64);
    let up_bytes = format_bytes(conn.upload.max(0) as u64);
    let down_val = if detail.closed {
        down_bytes
    } else {
        format!("{down_bytes}  ↓ {}", format_speed(detail.down_rate))
    };
    let up_val = if detail.closed {
        up_bytes
    } else {
        format!("{up_bytes}  ↑ {}", format_speed(detail.up_rate))
    };
    let traffic_section = col()
        .key("conn-detail-sec-traffic")
        .w_full()
        .gap(2.0)
        .child(prism_group_label(theme, s.conn_sec_traffic))
        .child(prism_modal_form_group(
            theme,
            vec![
                detail_copy_row(
                    theme,
                    "conn-detail-started",
                    s.conn_field_started,
                    started_val,
                    true,
                    None,
                    None,
                ),
                detail_copy_row(
                    theme,
                    "conn-detail-duration",
                    s.conn_col_duration,
                    duration_val,
                    true,
                    None,
                    None,
                ),
                detail_copy_row(
                    theme,
                    "conn-detail-download",
                    s.traffic_download_label,
                    down_val,
                    true,
                    None,
                    None,
                ),
                detail_copy_row(
                    theme,
                    "conn-detail-upload",
                    s.traffic_upload_label,
                    up_val,
                    true,
                    None,
                    None,
                ),
            ],
        ));

    let body = vec![
        header_strip,
        route_section,
        endpoints_section,
        process_section,
        traffic_section,
    ];

    // Footer actions
    let mut footer_btns: Vec<El> = Vec::new();
    let is_direct = connection_is_direct(conn);
    let host = quick_route_host(&conn.domain);
    let proc_for_route = conn.process_name.trim();
    let proc_for_route = if proc_for_route.contains([',', ';', '\r', '\n']) {
        ""
    } else {
        proc_for_route
    };
    if state.settings.outbound_mode.eq_ignore_ascii_case("RULE")
        && (!host.is_empty() || !proc_for_route.is_empty())
    {
        let domain = host.clone();
        let p_name = proc_for_route.to_owned();
        let group_id = state.active_outbound_group_id();
        footer_btns.push(prism_pill_button(
            theme,
            "conn-detail-quick-route",
            s.conn_route_via_btn,
            Some(HacGlyph::Route),
            PrismButtonVariant::Secondary,
            PrismButtonSize::Sm,
            false,
            move |st: &mut HacAppState| {
                let mode_by_domain = !domain.is_empty();
                st.open_quick_route(QuickRouteDraft {
                    process_name: p_name.clone(),
                    domain: domain.clone(),
                    mode_by_domain,
                    outbound: if is_direct { "proxy" } else { "direct" }.to_string(),
                    group_id,
                    saving: false,
                });
            },
        ));
    }

    if let Some(label) = conn_add_app_label(state, s)
        && (!conn.process.trim().is_empty() || !conn.process_name.trim().is_empty())
    {
        let conn_clone = conn.clone();
        footer_btns.push(prism_pill_button(
            theme,
            "conn-detail-add-app",
            label,
            Some(HacGlyph::Add),
            PrismButtonVariant::Secondary,
            PrismButtonSize::Sm,
            false,
            move |st: &mut HacAppState| quick_add_connection_app(st, &conn_clone),
        ));
    }

    let summary = format_connection_summary(detail, &state.profiles, s, now_ms);
    footer_btns.push(prism_pill_button(
        theme,
        "conn-detail-copy-summary",
        s.conn_copy_summary,
        Some(HacGlyph::Copy),
        PrismButtonVariant::Secondary,
        PrismButtonSize::Sm,
        false,
        move |st: &mut HacAppState, tx: &mut Tx| {
            st.copy_text_with_toast(tx, summary.clone());
        },
    ));

    let conn_id = detail.id.clone();
    footer_btns.push(prism_pill_button(
        theme,
        "conn-detail-close-conn",
        s.conn_close_tip,
        Some(HacGlyph::Close),
        PrismButtonVariant::Danger,
        PrismButtonSize::Sm,
        detail.closed,
        move |st: &mut HacAppState| {
            st.dispatch(AppCommand::CloseConnection(conn_id.clone()));
        },
    ));

    let footer = vec![
        row()
            .key("conn-detail-footer-wrap")
            .w_full()
            .flex_wrap()
            .justify_end()
            .center_y()
            .gap(8.0)
            .children(footer_btns),
    ];

    super::modals::prism_modal_sheet(
        theme,
        "modal-connection-detail",
        s.conn_detail_title,
        None,
        560.0,
        Some(640.0),
        body,
        footer,
        layer,
    );
}

fn quick_add_connection_app(st: &mut HacAppState, conn: &ActiveConnection) {
    let use_winbridge =
        st.bridge_supported() && st.settings.win_bridge_enabled && !st.settings.tun_enabled;
    let use_tun_per_app = st.settings.tun_enabled && st.settings.per_app_enabled;
    if !use_winbridge && !use_tun_per_app {
        return;
    }
    let proc_path = conn.process.trim();
    let proc_name = conn.process_name.trim();
    let (match_mode, pattern, display_name) = if !proc_path.is_empty() {
        let name = if !proc_name.is_empty() {
            proc_name.to_string()
        } else {
            proc_path
                .rsplit(['\\', '/'])
                .next()
                .unwrap_or(proc_path)
                .to_string()
        };
        ("exact_path".to_string(), proc_path.to_string(), name)
    } else if !proc_name.is_empty() {
        (
            "process_name".to_string(),
            proc_name.to_string(),
            proc_name.to_string(),
        )
    } else {
        return;
    };

    let now_id = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis())
        .unwrap_or(0);
    let new_entry = PerAppEntry {
        id: format!("conn-{now_id}-{display_name}"),
        name: display_name.clone(),
        exec_path: proc_path.to_string(),
        match_mode: match_mode.clone(),
        pattern: pattern.clone(),
        icon_path: None,
        enabled: true,
    };

    if use_winbridge {
        let mut entries = st.settings.win_bridge_entries.clone();
        if !entries
            .iter()
            .any(|e| e.pattern.eq_ignore_ascii_case(&pattern))
        {
            entries.push(new_entry);
            st.dispatch_app_edit(AppCommand::SaveWinBridge {
                enabled: true,
                entries,
                bundles: st.settings.win_bridge_bundles.clone(),
            });
            st.push_toast(
                ToastTone::Success,
                format!("{}: {display_name}", st.strings().conn_add_winbridge),
            );
        }
    } else {
        let mut entries = st.active_tun_entries().to_vec();
        if !entries
            .iter()
            .any(|e| e.pattern.eq_ignore_ascii_case(&pattern))
        {
            entries.push(new_entry);
            let bundles = st.active_tun_bundles().to_vec();
            let bypass_mode = st.settings.per_app_bypass_mode;
            st.settings.per_app_enabled = true;
            st.dispatch_app_edit(AppCommand::SaveAppProxy {
                enabled: true,
                bypass_mode,
                entries,
                bundles,
            });
            st.push_toast(
                ToastTone::Success,
                format!(
                    "{}: {display_name}",
                    if bypass_mode {
                        st.strings().conn_add_bypass
                    } else {
                        st.strings().conn_add_app_proxy
                    }
                ),
            );
        }
    }
}

struct RankRowData<'a> {
    key: String,
    label: String,
    glyph: HacGlyph,
    app: Option<&'a AppTrafficRankItem>,
    protocol_badge: Option<String>,
    proxy_up: u64,
    proxy_down: u64,
    direct_up: u64,
    direct_down: u64,
    is_node_tab: bool,
}

impl RankRowData<'_> {
    fn filtered_total(&self, show_proxy: bool, show_direct: bool) -> u64 {
        let p = if show_proxy {
            self.proxy_up.saturating_add(self.proxy_down)
        } else {
            0
        };
        let d = if show_direct {
            self.direct_up.saturating_add(self.direct_down)
        } else {
            0
        };
        p.saturating_add(d)
    }

    fn proxy_total(&self) -> u64 {
        self.proxy_up.saturating_add(self.proxy_down)
    }

    fn direct_total(&self) -> u64 {
        self.direct_up.saturating_add(self.direct_down)
    }

    fn total_down(&self, show_proxy: bool, show_direct: bool) -> u64 {
        (if show_proxy { self.proxy_down } else { 0 }).saturating_add(if show_direct {
            self.direct_down
        } else {
            0
        })
    }

    fn total_up(&self, show_proxy: bool, show_direct: bool) -> u64 {
        (if show_proxy { self.proxy_up } else { 0 }).saturating_add(if show_direct {
            self.direct_up
        } else {
            0
        })
    }
}

fn resolve_node_traffic_display(
    state: &HacAppState,
    s: &'static UiStrings,
    pid_str: &str,
    totals: &hacbox_core_client::NodeTrafficTotals,
) -> (String, Option<String>) {
    let parsed_pid = pid_str.parse::<i64>().ok();
    let matched = parsed_pid
        .filter(|&pid| pid > 0)
        .and_then(|pid| state.traffic_profile(pid));
    let name = matched
        .map(|p| p.name.trim())
        .filter(|n| !n.is_empty())
        .map(str::to_owned)
        .or_else(|| {
            let snap = totals.profile_name.trim();
            (!snap.is_empty()).then(|| snap.to_owned())
        })
        .unwrap_or_else(|| s.traffic_deleted_node_label(parsed_pid));
    let protocol_badge = matched
        .map(|p| p.protocol.trim().to_ascii_uppercase())
        .filter(|proto| !proto.is_empty())
        .or_else(|| {
            let snap = totals.protocol.trim().to_ascii_uppercase();
            (!snap.is_empty()).then_some(snap)
        });
    (name, protocol_badge)
}

pub fn view_traffic_stats(
    state: &HacAppState,
    theme: &HacTheme,
    s: &'static UiStrings,
    cx: &mut Cx<HacAppState>,
    layer: &mut Vec<El>,
) -> El {
    let stage_w = state.stage_width(cx.window_width());
    let show_embed_hdr = show_embedded_detail_header(state, stage_w);
    let t = &theme.tokens;
    let ts = &state.traffic_stats;
    let show_proxy = state.tools.traffic_show_proxy;
    let show_direct = state.tools.traffic_show_direct;
    let min_bytes = state.tools.traffic_min_bytes;

    let proxy_up = ts.proxy_up.max(0) as u64;
    let proxy_down = ts.proxy_down.max(0) as u64;
    let direct_up = ts.direct_up.max(0) as u64;
    let direct_down = ts.direct_down.max(0) as u64;

    let proxy_total = proxy_up.saturating_add(proxy_down);
    let direct_total = direct_up.saturating_add(direct_down);
    let visible_total = (if show_proxy { proxy_total } else { 0 }).saturating_add(if show_direct {
        direct_total
    } else {
        0
    });
    let visible_down = (if show_proxy { proxy_down } else { 0 }).saturating_add(if show_direct {
        direct_down
    } else {
        0
    });
    let visible_up = (if show_proxy { proxy_up } else { 0 }).saturating_add(if show_direct {
        direct_up
    } else {
        0
    });
    let has_any_history = ts.total_bytes > 0 || !ts.apps.is_empty() || !ts.buckets.is_empty();

    // Header `•••` filter popover menu
    let more_key = "traffic-more-btn";
    let more_open = state.is_popover_open(more_key);
    let more_btn = prism_top_icon_button(
        theme,
        more_key,
        HacGlyph::More,
        s.traffic_filter_min_label,
        more_open,
        false,
        move |st: &mut HacAppState| st.toggle_popover(more_key),
    );
    if more_open {
        let min_label = if min_bytes > 0 {
            format!(
                "{} (≥ {})",
                s.traffic_filter_min_label,
                format_bytes(min_bytes)
            )
        } else {
            s.traffic_filter_min_label.to_string()
        };
        let mut items = vec![
            PrismMenuItem::new(
                "traffic-more-proxy",
                s.proxy_traffic,
                |st: &mut HacAppState| {
                    if st.tools.traffic_show_direct {
                        st.tools.traffic_show_proxy = !st.tools.traffic_show_proxy;
                    }
                },
            )
            .selected(show_proxy)
            .disabled(show_proxy && !show_direct),
            PrismMenuItem::new(
                "traffic-more-direct",
                s.direct_traffic,
                |st: &mut HacAppState| {
                    if st.tools.traffic_show_proxy {
                        st.tools.traffic_show_direct = !st.tools.traffic_show_direct;
                    }
                },
            )
            .selected(show_direct)
            .disabled(show_direct && !show_proxy),
            PrismMenuItem::new(
                "traffic-more-threshold",
                min_label,
                |st: &mut HacAppState| {
                    st.open_traffic_filter();
                },
            )
            .glyph(HacGlyph::Filter)
            .divider_before(true),
        ];
        if has_any_history {
            items.push(
                PrismMenuItem::new(
                    "traffic-more-reset",
                    s.traffic_reset_history_btn,
                    move |st: &mut HacAppState| {
                        st.open_confirm(ConfirmDialogState {
                            title: s.traffic_reset_history_btn.to_string(),
                            description: s.traffic_stats_title.to_string(),
                            confirm_label: s.confirm.to_string(),
                            destructive: true,
                            on_confirm: AppCommand::ResetTrafficStats {
                                include_profiles: true,
                            },
                        });
                    },
                )
                .glyph(HacGlyph::Delete)
                .danger(true)
                .divider_before(true),
            );
        }
        prism_popover_menu(
            theme,
            more_key,
            true,
            Placement::BottomEnd,
            items,
            |st: &mut HacAppState| st.close_popover(),
            layer,
        );
    }

    // Range segmented control (Today | Week | Month)
    let range_idx = match state.traffic_range.as_str() {
        "week" => 1,
        "month" => 2,
        _ => 0,
    };
    let range_bar = prism_segmented_control(
        theme,
        "traffic-range-seg",
        &[
            SegmentOption::new(s.traffic_range_day),
            SegmentOption::new(s.traffic_range_week),
            SegmentOption::new(s.traffic_range_month),
        ],
        range_idx,
        true,
        |st: &mut HacAppState, idx| {
            let next = match idx {
                1 => "week",
                2 => "month",
                _ => "day",
            };
            st.traffic_range = next.to_string();
            st.tools.traffic_hovered = None;
            st.dispatch(AppCommand::RefreshTrafficStats {
                range: next.to_string(),
            });
        },
    );

    // Card 1: Total + Legend + Stacked Capsule Bar Chart + Download/Upload Footer
    let total_buckets = ts.buckets.len();
    let chart_entries: Vec<TrafficStackedBarEntry> = ts
        .buckets
        .iter()
        .enumerate()
        .map(|(i, b)| {
            let show_label = match state.traffic_range.as_str() {
                "week" => true,
                "month" => i == 0 || i == 7 || i == 14 || i == 21 || i + 1 == total_buckets,
                _ => {
                    total_buckets <= 8
                        || i == 0
                        || i == 6
                        || i == 12
                        || i == 18
                        || i + 1 == total_buckets
                }
            };
            TrafficStackedBarEntry::new(
                b.label.clone(),
                b.proxy_bytes.max(0) as u64,
                b.direct_bytes.max(0) as u64,
                show_label,
            )
        })
        .collect();

    let selected_pill = state
        .tools
        .traffic_hovered
        .and_then(|idx| chart_entries.get(idx))
        .map(|e| {
            let bytes = (if show_proxy { e.proxy_bytes } else { 0 })
                .saturating_add(if show_direct { e.direct_bytes } else { 0 });
            status_badge(
                theme,
                format!("{}  {}", e.label, format_bytes(bytes)),
                StatusTone::Accent,
            )
        });

    let mut legend = row().center_y().gap(14.0).flex_wrap();
    if show_proxy {
        legend = legend.child(
            row()
                .center_y()
                .gap(5.0)
                .child(status_dot(t.primary, 7.0))
                .child(
                    text(format!("{} {}", s.proxy_traffic, format_bytes(proxy_total)))
                        .font(theme.ty.caption)
                        .color(t.text_muted),
                ),
        );
    }
    if show_direct {
        legend = legend.child(
            row()
                .center_y()
                .gap(5.0)
                .child(status_dot(t.chart_direct, 7.0))
                .child(
                    text(format!(
                        "{} {}",
                        s.direct_traffic,
                        format_bytes(direct_total)
                    ))
                    .font(theme.ty.caption)
                    .color(t.text_muted),
                ),
        );
    }

    let mut summary_top = row().w_full().center_y().justify_between().gap(12.0).child(
        col()
            .gap(6.0)
            .child(
                text(format_bytes(visible_total))
                    .font(theme.ty.hero_title)
                    .color(t.text),
            )
            .child(legend),
    );
    if let Some(pill) = selected_pill {
        summary_top = summary_top.child(pill);
    }

    let chart_el = if chart_entries.is_empty() {
        empty_state(theme, s.traffic_empty, "", None)
    } else {
        traffic_stacked_bar_chart(
            theme,
            &TrafficStackedBarChartSpec {
                key: "traffic-stacked-chart",
                entries: &chart_entries,
                show_proxy,
                show_direct,
                selected: state.tools.traffic_hovered,
                height: 118.0,
            },
            |st: &mut HacAppState, next| {
                st.tools.traffic_hovered = next;
            },
        )
    };

    let footer_row = row()
        .w_full()
        .center_y()
        .justify_between()
        .child(
            row()
                .center_y()
                .gap(6.0)
                .child(hac_icon(HacGlyph::ArrowDown, 13.0, t.primary, false))
                .child(
                    text(format!(
                        "{} {}",
                        s.traffic_download_label,
                        format_bytes(visible_down)
                    ))
                    .font(theme.ty.mono_sm)
                    .color(t.text_muted),
                ),
        )
        .child(
            row()
                .center_y()
                .gap(6.0)
                .child(hac_icon(HacGlyph::ArrowUp, 13.0, t.text_muted, false))
                .child(
                    text(format!(
                        "{} {}",
                        s.traffic_upload_label,
                        format_bytes(visible_up)
                    ))
                    .font(theme.ty.mono_sm)
                    .color(t.text_muted),
                ),
        );

    let overview_card = prism_card(
        theme,
        vec![summary_top, chart_el, hairline_divider(theme), footer_row],
    );

    // Card 2: 3-Tab Traffic Ranking (Apps | Domains | Nodes) w/ click-to-expand 2×2 breakdown
    let rank_tab = state.tools.traffic_tab.min(2);
    let mut rank_header = row()
        .w_full()
        .center_y()
        .justify_between()
        .gap(8.0)
        .child(prism_group_label(theme, s.traffic_ranking_title));
    let mut rank_badges = row().center_y().gap(6.0);
    if rank_tab == 2 {
        rank_badges = rank_badges.child(tiny_tag_pill(theme, s.traffic_node_scope_hint, None));
    }
    if min_bytes > 0 {
        rank_badges = rank_badges.child(prism_pill_button(
            theme,
            "traffic-min-badge",
            format!("≥ {}", format_bytes(min_bytes)),
            Some(HacGlyph::Filter),
            PrismButtonVariant::Secondary,
            PrismButtonSize::Sm,
            false,
            |st: &mut HacAppState| st.open_traffic_filter(),
        ));
    }
    rank_header = rank_header.child(rank_badges);

    let rank_tabs = prism_segmented_control(
        theme,
        "traffic-rank-seg",
        &[
            SegmentOption::new(s.traffic_tab_apps),
            SegmentOption::new(s.traffic_tab_domains),
            SegmentOption::new(s.traffic_tab_nodes),
        ],
        rank_tab,
        true,
        |st: &mut HacAppState, idx| {
            st.tools.traffic_tab = idx;
            st.tools.traffic_expanded_key = None;
        },
    );

    let mut rows_data: Vec<RankRowData<'_>> = match rank_tab {
        0 => ts
            .apps
            .iter()
            .map(|a| {
                let display_label = if a.label.trim().is_empty() {
                    a.app_id.clone()
                } else {
                    a.label.clone()
                };
                RankRowData {
                    key: format!("app:{}", a.app_id),
                    label: display_label,
                    glyph: HacGlyph::Apps,
                    app: Some(a),
                    protocol_badge: None,
                    proxy_up: a.proxy_up.max(0) as u64,
                    proxy_down: a.proxy_down.max(0) as u64,
                    direct_up: a.direct_up.max(0) as u64,
                    direct_down: a.direct_down.max(0) as u64,
                    is_node_tab: false,
                }
            })
            .collect(),
        1 => ts
            .domains
            .as_deref()
            .unwrap_or(&[])
            .iter()
            .map(|d| RankRowData {
                key: format!("dom:{}", d.domain),
                label: d.domain.clone(),
                glyph: HacGlyph::Proxies,
                app: None,
                protocol_badge: None,
                proxy_up: d.proxy_up.max(0) as u64,
                proxy_down: d.proxy_down.max(0) as u64,
                direct_up: d.direct_up.max(0) as u64,
                direct_down: d.direct_down.max(0) as u64,
                is_node_tab: false,
            })
            .collect(),
        _ => ts
            .nodes
            .as_ref()
            .map(|map| {
                map.iter()
                    .map(|(pid_str, totals)| {
                        let (name, protocol_badge) =
                            resolve_node_traffic_display(state, s, pid_str, totals);
                        RankRowData {
                            key: format!("node:{pid_str}"),
                            label: name,
                            glyph: HacGlyph::Proxies,
                            app: None,
                            protocol_badge,
                            proxy_up: totals.tx_bytes.max(0) as u64,
                            proxy_down: totals.rx_bytes.max(0) as u64,
                            direct_up: 0,
                            direct_down: 0,
                            is_node_tab: true,
                        }
                    })
                    .collect()
            })
            .unwrap_or_default(),
    };

    rows_data.retain(|r| {
        let tot = r.filtered_total(show_proxy, show_direct);
        tot > 0 && tot >= min_bytes
    });
    rows_data.sort_by(|a, b| {
        b.filtered_total(show_proxy, show_direct)
            .cmp(&a.filtered_total(show_proxy, show_direct))
    });

    let max_row_total = rows_data
        .first()
        .map(|r| r.filtered_total(show_proxy, show_direct))
        .unwrap_or(1)
        .max(1);

    let mut rank_list = col().w_full().gap(0.0);
    if rows_data.is_empty() {
        rank_list = rank_list.child(empty_state(theme, s.traffic_empty, "", None));
    } else {
        for (idx, item) in rows_data.iter().take(60).enumerate() {
            if idx > 0 {
                rank_list = rank_list.child(hairline_divider_inset(
                    theme,
                    if rank_tab == 2 { 16.0 } else { 64.0 },
                    16.0,
                ));
            }
            let expanded = state.tools.traffic_expanded_key.as_deref() == Some(item.key.as_str());
            let row_key = item.key.clone();
            let tot = item.filtered_total(show_proxy, show_direct);
            let p_part = if show_proxy { item.proxy_total() } else { 0 };
            let d_part = if show_direct { item.direct_total() } else { 0 };
            let total_ratio = (tot as f32 / max_row_total as f32).clamp(0.03, 1.0);
            let parts_sum = (p_part + d_part).max(1) as f32;
            let proxy_ratio = total_ratio * (p_part as f32 / parts_sum);
            let direct_ratio = total_ratio * (d_part as f32 / parts_sum);

            let mut title_left = row()
                .grow(1.0)
                .shrink()
                .min_w(0.0)
                .center_y()
                .gap(6.0)
                .child(flag_text_inline(
                    theme,
                    &item.label,
                    theme.ty.body_medium,
                    t.text,
                    16.0,
                    11.0,
                ));
            if let Some(ref proto) = item.protocol_badge {
                title_left = title_left.child(tiny_tag_pill(theme, proto, None));
            }

            let mut top_row = row()
                .key(format!("traffic-rank-row-{idx}"))
                .role("button")
                .label(item.label.clone())
                .focusable(true)
                .cursor(Cursor::Pointer)
                .w_full()
                .px(10.0)
                .py(11.0)
                .gap(12.0)
                .center_y()
                .radius(14.0)
                .continuous_corners()
                .hover_fill(t.hover)
                .press_fill(t.pressed)
                .on_press(move |st: &mut HacAppState| {
                    if st.tools.traffic_expanded_key.as_deref() == Some(row_key.as_str()) {
                        st.tools.traffic_expanded_key = None;
                    } else {
                        st.tools.traffic_expanded_key = Some(row_key.clone());
                    }
                });

            if !item.is_node_tab {
                let icon = item.app.and_then(|app| {
                    state.installed_app_icon(app.process_path.as_deref(), &app.app_id, &item.label)
                });
                top_row = top_row.child(app_icon_tile(theme, icon, item.glyph, 36.0, 10.0, 17.0));
            }

            top_row = top_row.child(
                col()
                    .grow(1.0)
                    .shrink()
                    .min_w(0.0)
                    .gap(8.0)
                    .child(
                        row()
                            .w_full()
                            .center_y()
                            .justify_between()
                            .gap(8.0)
                            .child(title_left)
                            .child(
                                text(format_bytes(tot))
                                    .font(theme.ty.mono_sm)
                                    .color(t.text)
                                    .single_line(),
                            ),
                    )
                    .child(traffic_split_bar_minimal(theme, proxy_ratio, direct_ratio)),
            );

            let mut wrap = col().w_full().gap(4.0).child(top_row);
            if expanded {
                let cell = |label: &str, val: u64, accent: Color| {
                    row()
                        .grow(1.0)
                        .shrink()
                        .min_w(0.0)
                        .justify_between()
                        .center_y()
                        .child(
                            text(label.to_owned())
                                .font(theme.ty.caption)
                                .color(t.text_muted)
                                .single_line(),
                        )
                        .child(
                            text(format_bytes(val))
                                .font(theme.ty.mono_sm)
                                .color(accent)
                                .single_line(),
                        )
                };
                let mut drawer = col()
                    .w_full()
                    .px(12.0)
                    .py(8.0)
                    .gap(8.0)
                    .radius(12.0)
                    .continuous_corners()
                    .fill(t.block);
                if !item.is_node_tab {
                    drawer = drawer.child(
                        row()
                            .w_full()
                            .gap(16.0)
                            .child(cell(s.proxy_traffic, item.proxy_total(), t.primary))
                            .child(cell(s.direct_traffic, item.direct_total(), t.chart_direct)),
                    );
                }
                drawer = drawer.child(
                    row()
                        .w_full()
                        .gap(16.0)
                        .child(cell(
                            s.traffic_download_label,
                            item.total_down(show_proxy, show_direct),
                            t.text,
                        ))
                        .child(cell(
                            s.traffic_upload_label,
                            item.total_up(show_proxy, show_direct),
                            t.text,
                        )),
                );
                let indent_l = if item.is_node_tab { 10.0 } else { 58.0 };
                wrap = wrap.child(el().w_full().pl(indent_l).pr(10.0).pb(8.0).child(drawer));
            }
            rank_list = rank_list.child(wrap);
        }
    }

    let rank_card = prism_card(theme, vec![rank_tabs, rank_list]);

    let hdr = if show_embed_hdr {
        prism_embedded_header(theme, s.traffic_stats_title, None, vec![more_btn])
    } else {
        row().w_full().justify_end().child(more_btn)
    };
    let scroll_body = col()
        .w_full()
        .gap(16.0)
        .child(overview_card)
        .child(col().w_full().gap(4.0).child(rank_header).child(rank_card));

    col()
        .key("page-traffic-stats")
        .w_full()
        .max_w(920.0)
        .h_full()
        .min_h(0.0)
        .child(prism_sticky_page_for(
            Some(hdr),
            Some(range_bar),
            "traffic-stats-scroll",
            scroll_body,
            cx.renderer_kind().is_gpu(),
        ))
}

pub fn view_connections(
    state: &HacAppState,
    theme: &HacTheme,
    s: &'static UiStrings,
    cx: &mut Cx<HacAppState>,
    _layer: &mut Vec<El>,
) -> El {
    let stage_w = state.stage_width(cx.window_width());
    let show_embed_hdr = show_embedded_detail_header(state, stage_w);
    let t = &theme.tokens;
    let query = state.tools.conn_search_edit.text.trim().to_lowercase();
    let filter_idx = state.tools.conn_outbound_filter.min(2);

    let filtered: Vec<&ActiveConnection> = state
        .connections
        .iter()
        .filter(|c| {
            connection_matches_with_profiles(
                c,
                &state.profiles,
                s.traffic_deleted_node,
                filter_idx,
                &query,
            )
        })
        .collect();

    let close_all_btn = prism_pill_button(
        theme,
        "conn-close-all",
        s.close_all,
        Some(HacGlyph::Close),
        PrismButtonVariant::Danger,
        PrismButtonSize::Sm,
        state.connections.is_empty(),
        |st: &mut HacAppState| st.dispatch(AppCommand::CloseAllConnections),
    );

    let all_label = format!("{} ({})", s.filter_all, state.connections.len());
    let toolbar = prism_toolbar(
        vec![prism_segmented_control(
            theme,
            "conn-filter-seg",
            &[
                SegmentOption::new(&all_label),
                SegmentOption::new(s.filter_proxy),
                SegmentOption::new(s.filter_direct),
            ],
            filter_idx,
            false,
            |st: &mut HacAppState, idx| {
                st.tools.conn_outbound_filter = idx;
            },
        )],
        vec![el().w(240.0).child(search_pill(
            theme,
            "conn-search",
            s.search_placeholder,
            false,
            &state.tools.conn_search_edit,
            |st: &mut HacAppState| &mut st.tools.conn_search_edit,
        ))],
    );

    let add_app_label = conn_add_app_label(state, s);

    let list_el = if filtered.is_empty() {
        prism_card(
            theme,
            vec![empty_state(theme, s.no_active_connections, "", None)],
        )
    } else {
        let mut rows: Vec<El> = Vec::with_capacity(filtered.len() * 2);
        for (idx, conn) in filtered.iter().take(state.tools.conn_limit).enumerate() {
            if idx > 0 {
                rows.push(hairline_divider_inset(theme, 18.0, 18.0));
            }
            let target = if !conn.domain.trim().is_empty() {
                conn.domain.as_str()
            } else {
                conn.destination.as_str()
            };
            let key = &conn.id;
            let is_direct = connection_is_direct(conn);
            let outbound_display = resolve_connection_hop(
                conn,
                &state.profiles,
                &conn.outbound,
                s.traffic_deleted_node,
            );
            let out_accent = if is_direct {
                Some(t.green)
            } else if conn.outbound_type.trim().eq_ignore_ascii_case("block")
                || (conn.outbound_type.trim().is_empty()
                    && conn.outbound.trim().eq_ignore_ascii_case("BLOCK"))
            {
                Some(t.red)
            } else {
                Some(t.primary)
            };
            let proc_display = if !conn.process_name.trim().is_empty() {
                conn.process_name.as_str()
            } else {
                s.unknown_process
            };

            let mut line1 = row()
                .w_full()
                .center_y()
                .gap(8.0)
                .child(
                    text(target.to_owned())
                        .font(theme.ty.mono_sm)
                        .color(t.text)
                        .truncate()
                        .shrink(),
                )
                .child(tiny_tag_pill(
                    theme,
                    if is_direct {
                        s.outbound_direct
                    } else {
                        outbound_display.as_str()
                    },
                    out_accent,
                ));
            if is_direct
                && !outbound_display.is_empty()
                && !outbound_display.eq_ignore_ascii_case("direct")
            {
                line1 = line1.child(tiny_tag_pill(theme, &outbound_display, None));
            }
            if !conn.network.trim().is_empty() {
                line1 = line1.child(tiny_tag_pill(
                    theme,
                    conn.network.to_ascii_uppercase(),
                    None,
                ));
            }

            let mut meta_parts = vec![proc_display.to_string()];
            if !conn.rule.trim().is_empty() {
                meta_parts.push(format!("{}{}", s.rule_prefix, conn.rule));
            }
            let rate = state
                .connection_rates
                .get(&conn.id)
                .copied()
                .unwrap_or_default();
            if rate.down_rate > 0 || rate.up_rate > 0 {
                meta_parts.push(format!(
                    "↓ {} ({})  ↑ {} ({})",
                    format_bytes(conn.download.max(0) as u64),
                    format_speed(rate.down_rate),
                    format_bytes(conn.upload.max(0) as u64),
                    format_speed(rate.up_rate)
                ));
            } else {
                meta_parts.push(format!(
                    "↓ {}  ↑ {}",
                    format_bytes(conn.download.max(0) as u64),
                    format_bytes(conn.upload.max(0) as u64)
                ));
            }
            let line2 = text(meta_parts.join("  "))
                .font(theme.ty.caption)
                .color(t.text_muted)
                .truncate()
                .w_full();

            let mut action_row = row().center_y().gap(6.0);

            // 1. `[Route 分流]` Quick-Route Dialog button
            let host = quick_route_host(&conn.domain);
            let proc_for_route = conn.process_name.trim();
            let proc_for_route = if proc_for_route.contains([',', ';', '\r', '\n']) {
                ""
            } else {
                proc_for_route
            };
            if state.settings.outbound_mode.eq_ignore_ascii_case("RULE")
                && (!host.is_empty() || !proc_for_route.is_empty())
            {
                let domain = host.clone();
                let p_name = proc_for_route.to_owned();
                let group_id = state.active_outbound_group_id();
                action_row = action_row.child(prism_pill_button(
                    theme,
                    format!("conn-route-{key}"),
                    s.conn_route_via_btn,
                    Some(HacGlyph::Route),
                    PrismButtonVariant::Ghost,
                    PrismButtonSize::Sm,
                    false,
                    move |st: &mut HacAppState| {
                        let mode_by_domain = !domain.is_empty();
                        st.open_quick_route(QuickRouteDraft {
                            process_name: p_name.clone(),
                            domain: domain.clone(),
                            mode_by_domain,
                            outbound: if is_direct { "proxy" } else { "direct" }.to_string(),
                            group_id,
                            saving: false,
                        });
                    },
                ));
            }

            // 2. `[+ 加入透明代理 / + 加入分应用]` quick-add pill — only when the
            // corresponding app-level intake mode is actually enabled.
            if let Some(label) = add_app_label
                && (!conn.process.trim().is_empty() || !conn.process_name.trim().is_empty())
            {
                let conn_clone = (*conn).clone();
                let tip = if !conn.process.trim().is_empty() {
                    conn.process.clone()
                } else {
                    conn.process_name.clone()
                };
                action_row = action_row.child(
                    prism_pill_button(
                        theme,
                        format!("conn-add-app-{key}"),
                        label,
                        Some(HacGlyph::Add),
                        PrismButtonVariant::Ghost,
                        PrismButtonSize::Sm,
                        false,
                        move |st: &mut HacAppState| quick_add_connection_app(st, &conn_clone),
                    )
                    .help(tip),
                );
            }

            // 3. Circular soft-red close button
            let conn_id = conn.id.clone();
            let close_btn = el()
                .key(format!("conn-close-{key}"))
                .role("button")
                .label(s.conn_close_tip)
                .help(s.conn_close_tip)
                .focusable(true)
                .cursor(Cursor::Pointer)
                .size(28.0, 28.0)
                .radius(14.0)
                .fill(t.red.alpha(0.12))
                .hover_fill(t.red.alpha(0.20))
                .press_fill(t.red.alpha(0.28))
                .center()
                .on_press(move |st: &mut HacAppState| {
                    st.dispatch(AppCommand::CloseConnection(conn_id.clone()));
                })
                .child(hac_icon(HacGlyph::Close, 13.0, t.red, false));
            action_row = action_row.child(close_btn);

            let conn_for_detail = (*conn).clone();
            let detail_trigger = col()
                .key(format!("conn-row-{key}"))
                .role("button")
                .label(target.to_owned())
                .focusable(true)
                .cursor(Cursor::Pointer)
                .grow(1.0)
                .shrink()
                .min_w(0.0)
                .px(16.0)
                .py(13.0)
                .gap(4.0)
                .hover_fill(t.hover)
                .press_fill(t.pressed)
                .on_press(move |st: &mut HacAppState| {
                    st.open_connection_detail(&conn_for_detail);
                })
                .child(line1)
                .child(line2);

            rows.push(
                row()
                    .w_full()
                    .pr(16.0)
                    .gap(8.0)
                    .center_y()
                    .justify_between()
                    .child(detail_trigger)
                    .child(action_row),
            );
        }
        if filtered.len() > state.tools.conn_limit {
            rows.push(prism_pill_button(
                theme,
                "conn-more",
                format!("+ {}", (filtered.len() - state.tools.conn_limit).min(120)),
                None,
                PrismButtonVariant::Ghost,
                PrismButtonSize::Sm,
                false,
                |st: &mut HacAppState| st.tools.conn_limit += 120,
            ));
        }
        prism_grouped_card(theme, false, rows)
    };

    let sub_str = format!("{}", filtered.len());
    let hdr = if show_embed_hdr {
        prism_embedded_header(
            theme,
            s.nav_connections,
            Some(sub_str.as_str()),
            vec![close_all_btn],
        )
    } else {
        row().w_full().justify_end().child(close_all_btn)
    };
    col()
        .key("page-connections")
        .w_full()
        .h_full()
        .min_h(0.0)
        .child(prism_sticky_page_for(
            Some(hdr),
            Some(toolbar),
            "connections-scroll",
            list_el,
            cx.renderer_kind().is_gpu(),
        ))
}

fn log_level_meta(level: i32, theme: &HacTheme) -> (&'static str, Option<Color>) {
    let t = &theme.tokens;
    match level {
        0..=2 => ("ERROR", Some(t.red)),
        3 => ("WARN", Some(t.amber)),
        4 => ("INFO", Some(t.primary)),
        _ => ("DEBUG", None),
    }
}

pub fn view_logs(
    state: &HacAppState,
    theme: &HacTheme,
    s: &'static UiStrings,
    cx: &mut Cx<HacAppState>,
    _layer: &mut Vec<El>,
) -> El {
    let stage_w = state.stage_width(cx.window_width());
    let show_embed_hdr = show_embedded_detail_header(state, stage_w);
    let t = &theme.tokens;
    let query = state.tools.log_search_edit.text.trim().to_lowercase();
    let source: &[CoreLogEntry] = if state.tools.log_paused {
        &state.tools.frozen_logs
    } else {
        state.logs.entries()
    };

    let level_seg_idx = match state.log_level_filter {
        Some(4) => 1,
        Some(3) => 2,
        Some(2) => 3,
        _ => 0,
    };

    let filtered: Vec<&CoreLogEntry> = source
        .iter()
        .rev()
        .filter(|entry| {
            let pass_lvl = match state.log_level_filter {
                Some(2) => entry.level <= 2,
                Some(3) => entry.level == 3,
                Some(4) => entry.level == 4,
                _ => true,
            };
            if !pass_lvl {
                return false;
            }
            query.is_empty() || entry.message.to_lowercase().contains(&query)
        })
        .take(500)
        .collect();

    let copy_payload: String = filtered
        .iter()
        .map(|e| {
            let (lvl, _) = log_level_meta(e.level, theme);
            format!(
                "[{}] [{}] {}",
                format_timestamp_hms(e.timestamp_ms),
                lvl,
                e.message
            )
        })
        .collect::<Vec<_>>()
        .join("\n");

    let actions = vec![
        prism_pill_button(
            theme,
            "logs-pause-toggle",
            if state.tools.log_paused {
                s.resume_logs
            } else {
                s.pause_logs
            },
            Some(if state.tools.log_paused {
                HacGlyph::Play
            } else {
                HacGlyph::Pause
            }),
            if state.tools.log_paused {
                PrismButtonVariant::Secondary
            } else {
                PrismButtonVariant::Ghost
            },
            PrismButtonSize::Sm,
            false,
            |st: &mut HacAppState| {
                let next = !st.tools.log_paused;
                st.tools.log_paused = next;
                if next {
                    st.tools.frozen_logs = st.logs.entries().to_vec();
                    st.tools.log_paused_at_seq = st.logs.total_pushed();
                } else {
                    st.tools.frozen_logs.clear();
                    st.tools.log_paused_at_seq = 0;
                }
            },
        ),
        prism_pill_button(
            theme,
            "logs-copy",
            s.copy_logs,
            Some(HacGlyph::Copy),
            PrismButtonVariant::Ghost,
            PrismButtonSize::Sm,
            copy_payload.is_empty(),
            move |st: &mut HacAppState, tx: &mut Tx| {
                st.copy_text_with_toast(tx, copy_payload.clone());
            },
        ),
        prism_pill_button(
            theme,
            "logs-clear",
            s.clear_logs,
            Some(HacGlyph::Delete),
            PrismButtonVariant::Danger,
            PrismButtonSize::Sm,
            false,
            |st: &mut HacAppState| {
                st.logs.clear();
                st.tools.frozen_logs.clear();
                if st.tools.log_paused {
                    st.tools.log_paused_at_seq = st.logs.total_pushed();
                }
                st.dispatch(AppCommand::ClearLogs);
            },
        ),
    ];

    let toolbar = prism_toolbar(
        vec![prism_segmented_control(
            theme,
            "logs-level-seg",
            &[
                SegmentOption::new(s.level_all),
                SegmentOption::new("INFO"),
                SegmentOption::new("WARN"),
                SegmentOption::new("ERROR"),
            ],
            level_seg_idx,
            false,
            |st: &mut HacAppState, idx| {
                st.log_level_filter = match idx {
                    1 => Some(4),
                    2 => Some(3),
                    3 => Some(2),
                    _ => None,
                };
            },
        )],
        vec![el().w(240.0).child(search_pill(
            theme,
            "logs-search",
            s.search_placeholder,
            false,
            &state.tools.log_search_edit,
            |st: &mut HacAppState| &mut st.tools.log_search_edit,
        ))],
    );

    let core_log_disabled =
        normalize_core_log_level(state.settings.core_log_level.as_deref()) == "disabled";

    let list_card = if core_log_disabled {
        prism_card(
            theme,
            vec![empty_state(
                theme,
                s.logs_disabled_title,
                "",
                Some(prism_pill_button(
                    theme,
                    "logs-enable-logging-btn",
                    s.logs_enable_btn,
                    Some(HacGlyph::Play),
                    PrismButtonVariant::Primary,
                    PrismButtonSize::Md,
                    false,
                    |st: &mut HacAppState| {
                        st.settings.core_log_level = Some("info".to_string());
                        st.dispatch(AppCommand::SaveSettings {
                            settings: Box::new(st.settings.clone()),
                            fields: vec!["coreLogLevel".into()],
                            reload_if_running: true,
                        });
                    },
                )),
            )],
        )
    } else if filtered.is_empty() {
        prism_card(theme, vec![empty_state(theme, s.no_log_output, "", None)])
    } else {
        let mut rows = Vec::with_capacity(filtered.len());
        for entry in filtered {
            let (lvl, accent) = log_level_meta(entry.level, theme);
            rows.push(
                row()
                    .w_full()
                    .px(8.0)
                    .py(5.0)
                    .gap(10.0)
                    .items_start()
                    .radius(10.0)
                    .continuous_corners()
                    .hover_fill(t.hover)
                    .child(
                        text(format_timestamp_hms(entry.timestamp_ms))
                            .font(theme.ty.mono_sm)
                            .color(t.text_faint)
                            .single_line(),
                    )
                    .child(tiny_tag_pill(theme, lvl, accent))
                    .child(
                        text(entry.message.clone())
                            .font(theme.ty.mono_sm)
                            .color(t.text)
                            .wrap()
                            .grow(1.0)
                            .shrink(),
                    ),
            );
        }
        prism_card(theme, rows)
    };

    let count_sub = if state.tools.log_paused {
        let frozen_len = state.tools.frozen_logs.len();
        let delta = state
            .logs
            .total_pushed()
            .saturating_sub(state.tools.log_paused_at_seq);
        if delta > 0 {
            match s.locale {
                ResolvedLocale::En => format!("{frozen_len} (Paused, +{delta} buffered)"),
                ResolvedLocale::ZhTw => format!("{frozen_len}（已暫停，+{delta} 條新日誌）"),
                ResolvedLocale::ZhCn => format!("{frozen_len}（已暂停，+{delta} 条新日志）"),
            }
        } else {
            match s.locale {
                ResolvedLocale::En => format!("{frozen_len} (Paused)"),
                ResolvedLocale::ZhTw => format!("{frozen_len}（已暫停）"),
                ResolvedLocale::ZhCn => format!("{frozen_len}（已暂停）"),
            }
        }
    } else {
        format!("{}", source.len())
    };
    let hdr = if show_embed_hdr {
        prism_embedded_header(theme, s.nav_logs, Some(count_sub.as_str()), actions)
    } else {
        row()
            .w_full()
            .justify_end()
            .center_y()
            .gap(8.0)
            .children(actions)
    };
    col()
        .key("page-logs")
        .w_full()
        .h_full()
        .min_h(0.0)
        .child(prism_sticky_page_for(
            Some(hdr),
            Some(toolbar),
            "logs-scroll",
            list_card,
            cx.renderer_kind().is_gpu(),
        ))
}

#[test]
fn selector_leaf_and_full_path_are_searchable_beyond_the_first_page() {
    let mut connections = vec![ActiveConnection::default(); 120];
    connections.push(ActiveConnection {
        is_direct: true,
        outbound: "Pool".into(),
        process: "Apps/Custom/Browser.exe".into(),
        ..Default::default()
    });
    assert_eq!(
        connections
            .iter()
            .filter(|c| connection_matches(c, 2, "apps/custom"))
            .count(),
        1
    );
    assert!(!connection_matches(&connections[120], 1, ""));
    assert_eq!(quick_route_host("User.Pages.Dev."), "user.pages.dev");
    assert_eq!(quick_route_host("127.0.0.1"), "");
}

#[test]
fn node_traffic_display_fallback_handles_live_snapshot_legacy_and_tombstone() {
    use hacbox_core_client::{NodeTrafficTotals, ProxyProfile};
    use hacbox_ui::{ResolvedLocale, strings_for};
    use std::sync::mpsc;

    let (tx, _rx) = mpsc::channel();
    let mut state = HacAppState::new(
        crate::commands::CommandBus::new(tx),
        crate::app_state::LaunchOptions::default(),
        "0.3.0".to_string(),
        "C:/Temp/hacbox".to_string(),
    );
    state.profiles = vec![ProxyProfile {
        id: 10,
        name: "Live Tokyo".into(),
        protocol: "vless".into(),
        ..Default::default()
    }];

    let cn = strings_for(ResolvedLocale::ZhCn);
    let tw = strings_for(ResolvedLocale::ZhTw);
    let en = strings_for(ResolvedLocale::En);

    // 1. Live profile overrides stale snapshot.
    let (name, proto) = resolve_node_traffic_display(
        &state,
        cn,
        "10",
        &NodeTrafficTotals {
            tx_bytes: 100,
            rx_bytes: 200,
            profile_name: "Old Snapshot".into(),
            protocol: "TROJAN".into(),
        },
    );
    assert_eq!(name, "Live Tokyo");
    assert_eq!(proto.as_deref(), Some("VLESS"));

    // 2. Deleted negative tombstone with snapshot preserves name + protocol and never shows "#-1".
    let (name, proto) = resolve_node_traffic_display(
        &state,
        cn,
        "-1",
        &NodeTrafficTotals {
            tx_bytes: 300,
            rx_bytes: 400,
            profile_name: "Retired HK".into(),
            protocol: "hysteria2".into(),
        },
    );
    assert_eq!(name, "Retired HK");
    assert_eq!(proto.as_deref(), Some("HYSTERIA2"));

    // 3. Legacy positive ID without snapshot shows localized Deleted #497 (zero middle dots).
    assert_eq!(
        resolve_node_traffic_display(&state, cn, "497", &NodeTrafficTotals::default()),
        ("已删除节点 #497".into(), None)
    );
    assert_eq!(
        resolve_node_traffic_display(&state, tw, "497", &NodeTrafficTotals::default()),
        ("已刪除節點 #497".into(), None)
    );
    assert_eq!(
        resolve_node_traffic_display(&state, en, "497", &NodeTrafficTotals::default()),
        ("Deleted #497".into(), None)
    );

    // 4. Negative tombstone with empty snapshot shows localized deleted node WITHOUT "#-1" or "·".
    for (loc, expected) in [(cn, "已删除节点"), (tw, "已刪除節點"), (en, "Deleted node")]
    {
        let (label, proto) =
            resolve_node_traffic_display(&state, loc, "-1", &NodeTrafficTotals::default());
        assert_eq!(label, expected);
        assert!(!label.contains("#-1"));
        assert!(!label.contains('·'));
        assert!(proto.is_none());
    }
}

#[test]
fn connection_rates_and_detail_modal_live_update_and_freeze_on_close() {
    use crate::app_state::{ActiveModal, LaunchOptions};
    use crate::commands::CommandBus;
    use hacbox_ui::{PaletteId, ResolvedAppearance, ResolvedLocale, strings_for};
    use rune::{Env, Runtime};
    use std::sync::mpsc;

    let (tx, _rx) = mpsc::channel();
    let mut state = HacAppState::new(
        CommandBus::new(tx),
        LaunchOptions::default(),
        "0.3.2".into(),
        String::new(),
    );
    state.settings.language = "en".into();
    state.settings.outbound_mode = "RULE".into();

    let c1 = ActiveConnection {
        labels_resolved: false,
        id: "c-42".into(),
        network: "tcp".into(),
        source: "192.0.2.5:51234".into(),
        destination: "198.51.100.8:443".into(),
        domain: "api.example".into(),
        protocol: "tls".into(),
        outbound: "HK-01".into(),
        rule: "domain_suffix=example".into(),
        process: "C:\\Apps\\Browser.exe".into(),
        process_name: "Browser.exe".into(),
        start_time_ms: 1_000_000,
        upload: 1000,
        download: 4000,
        inbound: "tun/tun-in".into(),
        chains: vec!["Proxy".into(), "HK-01".into()],
        outbound_type: "vless".into(),
        origin_destination: "198.18.0.2:443".into(),
        fake_ip: true,
        uid: 1000,
        pid: 4321,
        is_direct: false,
    };

    state.apply_connections(vec![c1.clone()], 1_005_000);
    state.open_connection_detail(&c1);
    assert!(matches!(state.modal, ActiveModal::ConnectionDetail(_)));

    // 1 second later, bytes increase -> per-connection rate computed and modal updates live.
    let mut c1_next = c1.clone();
    c1_next.upload = 3000;
    c1_next.download = 14000;
    state.apply_connections(vec![c1_next], 1_006_000);
    let rate = state.connection_rates.get("c-42").copied().unwrap();
    assert_eq!(rate.up_rate, 2000);
    assert_eq!(rate.down_rate, 10000);
    match &state.modal {
        ActiveModal::ConnectionDetail(d) => {
            assert!(!d.closed);
            assert_eq!(d.up_rate, 2000);
            assert_eq!(d.down_rate, 10000);
            assert_eq!(d.snapshot.download, 14000);
        }
        other => panic!("expected ConnectionDetail, got {other:?}"),
    }

    // Connection disappears from snapshot -> modal stays open, frozen with Closed badge.
    state.apply_connections(vec![], 1_007_500);
    match &state.modal {
        ActiveModal::ConnectionDetail(d) => {
            assert!(d.closed);
            assert_eq!(d.closed_at_ms, Some(1_007_500));
            assert_eq!(d.up_rate, 0);
            assert_eq!(d.down_rate, 0);
            assert_eq!(d.snapshot.download, 14000);
        }
        other => panic!("expected frozen ConnectionDetail, got {other:?}"),
    }

    fn render_detail(st: &HacAppState, _cx: &mut Cx<HacAppState>) -> El {
        let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
        let s = strings_for(ResolvedLocale::En);
        let mut layer = Vec::new();
        if let ActiveModal::ConnectionDetail(ref d) = st.modal {
            view_connection_detail_modal(st, d, &theme, s, &mut layer);
        }
        rune_kit::root(col().key("conn-detail-test-root").w_full().h_full(), layer)
    }

    let mut rt = Runtime::new(state, render_detail, (900.0, 760.0), Env::new(false, 1.0));
    rt.enable_key_warnings();
    rt.frame(0.0);
    assert!(rt.key_warnings().unwrap().is_empty());
    let texts: Vec<String> = rt.elements().into_iter().filter_map(|e| e.text).collect();
    assert!(texts.iter().any(|t| t == "Proxy → HK-01 [VLESS]"));
    assert!(texts.iter().any(|t| t == "FakeIP"));
    assert!(texts.iter().any(|t| t == "198.18.0.2:443"));
    assert!(texts.iter().any(|t| t == "4321"));
    assert!(texts.iter().any(|t| t == "1000"));
    assert!(texts.iter().any(|t| t == "Closed"));
    assert!(
        !texts
            .iter()
            .any(|t| t.contains('·') || t.contains('•') || t.contains('・')),
        "connection detail must contain zero middle dots: {texts:?}"
    );
}

#[test]
fn logs_view_renders_disabled_empty_state_with_one_click_enable() {
    use crate::app_state::LaunchOptions;
    use crate::commands::CommandBus;
    use hacbox_ui::{PaletteId, ResolvedAppearance, ResolvedLocale, strings_for};
    use rune::{Env, Runtime};
    use std::sync::mpsc;

    let (tx, rx) = mpsc::channel();
    let mut state = HacAppState::new(
        CommandBus::new(tx),
        LaunchOptions::default(),
        "0.3.2".into(),
        String::new(),
    );
    state.settings.language = "en".into();
    state.settings.core_log_level = Some("disabled".into());

    fn render_logs(st: &HacAppState, cx: &mut Cx<HacAppState>) -> El {
        let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
        let s = strings_for(ResolvedLocale::En);
        let mut layer = Vec::new();
        let body = view_logs(st, &theme, s, cx, &mut layer);
        rune_kit::root(
            col().key("logs-test-root").w_full().h_full().child(body),
            layer,
        )
    }

    let mut rt = Runtime::new(state, render_logs, (840.0, 520.0), Env::new(false, 1.0));
    rt.frame(0.0);
    let (x, y) = rt
        .find("logs-enable-logging-btn")
        .expect("disabled logs must render Enable Logging CTA");
    rt.pointer_down(x, y);
    rt.pointer_up(x, y);
    rt.frame(0.05);
    assert_eq!(rt.state.settings.core_log_level.as_deref(), Some("info"));
    match rx.try_recv().expect("must dispatch SaveSettings") {
        AppCommand::SaveSettings {
            settings,
            fields,
            reload_if_running,
        } => {
            assert_eq!(settings.core_log_level.as_deref(), Some("info"));
            assert_eq!(fields, vec!["coreLogLevel".to_string()]);
            assert!(reload_if_running);
        }
        other => panic!("unexpected command: {other:?}"),
    }
}

#[test]
fn connection_helpers_resolve_node_tags_and_preserve_direct_semantics() {
    use hacbox_ui::{ResolvedLocale, strings_for};

    let s = strings_for(ResolvedLocale::En);
    let profiles = vec![
        ProxyProfile {
            id: 5700,
            name: "HK-01".into(),
            ..Default::default()
        },
        ProxyProfile {
            id: 77,
            name: "direct".into(),
            ..Default::default()
        },
    ];
    let conn = ActiveConnection {
        id: "c1".into(),
        outbound: "node_5700".into(),
        outbound_type: "shadowsocks".into(),
        is_direct: false,
        chains: vec!["Main".into(), "Auto".into(), "node_5700".into()],
        ..Default::default()
    };
    assert_eq!(
        format_connection_chains(&conn, &profiles, s),
        "Main → Auto → HK-01 [SHADOWSOCKS]"
    );
    assert!(connection_matches_with_profiles(
        &conn,
        &profiles,
        s.traffic_deleted_node,
        1,
        "hk-01"
    ));
    assert!(!connection_matches_with_profiles(
        &conn,
        &profiles,
        s.traffic_deleted_node,
        1,
        "node_5700"
    ));

    let missing = ActiveConnection {
        id: "c2".into(),
        outbound: "node_9999".into(),
        outbound_type: "vless".into(),
        is_direct: false,
        chains: vec!["Main".into(), "node_9999".into()],
        ..Default::default()
    };
    assert_eq!(
        format_connection_chains(&missing, &profiles, s),
        "Main → Deleted node [VLESS]"
    );

    // Proxy node literally named "direct" must not be misclassified as direct.
    let named_direct = ActiveConnection {
        id: "c3".into(),
        outbound: "direct".into(),
        outbound_type: "vless".into(),
        is_direct: false,
        ..Default::default()
    };
    assert!(!connection_is_direct(&named_direct));
    let resolved = ActiveConnection {
        labels_resolved: true,
        outbound_type: String::new(),
        chains: vec!["node_77".into()],
        ..named_direct
    };
    assert!(!connection_is_direct(&resolved));
    assert_eq!(format_connection_chains(&resolved, &profiles, s), "node_77");
}
