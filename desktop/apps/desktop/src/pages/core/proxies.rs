//! Proxies screen: 1:1 Electron `ProxiesPage.tsx` rebuild matching Images 1 & 3 pixel-for-pixel:
//! - Mode strictly controlled by Settings (`policy_groups_enabled`): Node Mode OR Policy Group Mode
//!   (no mixed switcher pills on ProxiesPage)
//! - Clean group pill strip showing ONLY real subscription/local groups (no `"全部"` tab, no counts;
//!   tiny primary dot `•` on the inactive group holding the active outbound node)
//! - Right toolbar: pure capsule `search_pill` + pill `prism_select` sort dropdown
//! - O(visible) 4-column `El::virtual_grid` of quiet 2-row cards:
//!   Row 1: optional selected blue dot + muted 2-letter region code + node name + `•••` popover menu
//!   Row 2: plain muted gray protocol label on left + plain semantic latency readout on right
//!   (no colorful flags, no hostname clutter except 1-col list/CHAIN, no colored borders or pills).

use std::borrow::Cow;
use std::cmp::Ordering;
use std::collections::HashMap;
use std::hash::{Hash, Hasher};
use std::rc::Rc;

use hacbox_core_client::ProxyProfile;
use hacbox_ui::{
    HacGlyph, HacTheme, Placement, PrismButtonSize, PrismButtonVariant, PrismMenuItem,
    PrismSelectOption, ResolvedLocale, UiStrings, empty_state, flag_text_inline, hac_icon,
    latency_colors, prism_pill_button, prism_popover_menu, prism_ring_spinner_paced, prism_select,
    prism_toolbar, prism_top_scroll_fade_for, protocol_short_tag, search_pill, status_dot,
};
use rune::{Color, Cursor, Cx, El, ScrollSpec, col, el, memo, row, text};

use crate::app_state::{ChainEditorDraft, ConfirmDialogState, HacAppState, NodeEditorDraft};
use crate::commands::AppCommand;

pub(crate) fn locate_current_node(st: &mut HacAppState, policy: bool) {
    if st
        .settings
        .outbound_mode
        .trim()
        .eq_ignore_ascii_case("DIRECT")
    {
        return;
    }
    st.close_popover();
    if policy {
        if !super::policy_groups::expand_observed_group(st) {
            return;
        }
    } else {
        let id = st.active_profile().map(|p| p.id);
        if id.is_none() && !st.smart_active() {
            return;
        }
        st.proxy_group_filter = st.active_outbound_group_id();
        let hidden = if st.smart_active() {
            !smart_visible(st, st.proxy_group_filter)
        } else {
            !compute_visible_nodes(st, st.proxy_group_filter)
                .iter()
                .any(|v| Some(v.0) == id)
        };
        if !effective_search_query(st).is_empty() && hidden {
            st.proxy_search.clear();
            st.proxy_search_edit.replace_text(String::new());
        }
    }
    st.locate_pending = true;
}

pub(super) fn flashing(st: &HacAppState) -> Option<&str> {
    st.locate_flash
        .as_ref()
        .filter(|(_, until)| *until > std::time::Instant::now())
        .map(|(key, _)| key.as_str())
}

// Virtual cells outside the viewport have no layout key yet. Jump to the row
// first, then let Rune center the target once the cell is mounted.
pub(super) fn locate_row(page: El, viewport: &'static str, target: Option<(String, f32)>) -> El {
    page.on_mount(move |st: &mut HacAppState, tx| {
        if !st.locate_pending {
            return;
        }
        st.locate_pending = false;
        if let Some((key, y)) = &target {
            tx.scroll_to_y(viewport, (*y - 48.).max(0.));
            let duration = std::time::Duration::from_millis(1250);
            st.locate_flash = Some((key.clone(), std::time::Instant::now() + duration));
            tx.wake_after(duration);
        }
    })
}

fn effective_sort_mode(state: &HacAppState) -> &str {
    let raw = state
        .proxy_sort_local
        .as_deref()
        .unwrap_or(state.settings.proxy_sort_mode.as_str())
        .trim();
    if raw.eq_ignore_ascii_case("latency") || raw.eq_ignore_ascii_case("LATENCY_ASC") {
        "latency"
    } else if raw.eq_ignore_ascii_case("name") || raw.eq_ignore_ascii_case("NAME_ASC") {
        "name"
    } else {
        "default"
    }
}

fn effective_search_query(state: &HacAppState) -> &str {
    let from_edit = state.proxy_search_edit.text.trim();
    if !from_edit.is_empty() {
        from_edit
    } else {
        state.proxy_search.trim()
    }
}

fn latency_sort_rank(ms: i64) -> (u8, i64) {
    if ms > 0 {
        (0, ms)
    } else if ms < 0 {
        (1, i64::MAX)
    } else {
        (2, i64::MAX)
    }
}

fn effective_active_profile_id(state: &HacAppState) -> i64 {
    if state.status.active_profile_id > 0 {
        state.status.active_profile_id
    } else {
        state.settings.selected_profile_id
    }
}

pub(super) fn disable_hide_timeout_nodes(st: &mut HacAppState) {
    st.settings.hide_timeout_nodes = Some(false);
    st.settings.extra.remove("hideTimeoutNodes");
    st.dispatch(AppCommand::SaveSettings {
        settings: Box::new(st.settings.clone()),
        fields: vec!["hideTimeoutNodes".into()],
        reload_if_running: false,
    });
}

/// Compact subtle unhide banner shared by Node Mode and Policy Group Mode (zero middle dots).
pub(super) fn hidden_timeout_banner(
    theme: &HacTheme,
    s: &'static UiStrings,
    banner_key: &'static str,
    btn_key: &'static str,
    hidden_count: usize,
) -> El {
    let t = &theme.tokens;
    row()
        .key(banner_key)
        .w_full()
        .px(14.0)
        .py(6.0)
        .radius(t.radii.block)
        .continuous_corners()
        .fill(t.block)
        .border(1.0, t.card_border)
        .center_y()
        .justify_between()
        .gap(12.0)
        .child(
            row()
                .grow(1.0)
                .shrink()
                .min_w(0.0)
                .center_y()
                .gap(8.0)
                .child(hac_icon(HacGlyph::EyeOff, 14.0, t.text_muted, false))
                .child(
                    text(s.hidden_timed_out_count(hidden_count))
                        .font(theme.ty.caption)
                        .color(t.text_muted)
                        .truncate(),
                ),
        )
        .child(
            row()
                .key(btn_key)
                .role("button")
                .label(s.show_nodes_action)
                .focusable(true)
                .cursor(Cursor::Pointer)
                .h(26.0)
                .px(12.0)
                .center()
                .radius(t.radii.pill)
                .fill(t.card)
                .border(1.0, t.card_border)
                .hover_fill(t.hover)
                .press_fill(t.pressed)
                .on_press(disable_hide_timeout_nodes)
                .child(
                    text(s.show_nodes_action)
                        .font(theme.ty.caption_medium)
                        .color(t.primary)
                        .single_line(),
                ),
        )
}

/// Computes filtered & sorted `(profile_id, original_index)` pairs alongside the count of
/// timed-out nodes hidden by `settings.hide_timeout_nodes`, without cloning `ProxyProfile`s.
fn compute_visible_nodes_with_hidden(
    state: &HacAppState,
    group_filter: i64,
) -> (Vec<(i64, usize)>, usize) {
    let query = effective_search_query(state).to_lowercase();
    let sort_mode = effective_sort_mode(state);
    let hide_timeout = state.settings.hide_timeout_nodes.unwrap_or(false);
    let active_id = effective_active_profile_id(state);

    let group_names: HashMap<i64, String> = if query.is_empty() {
        HashMap::new()
    } else {
        state
            .groups
            .iter()
            .map(|g| (g.id, g.name.to_lowercase()))
            .collect()
    };

    let mut hidden_timeout_count = 0usize;
    let mut matched: Vec<(i64, usize)> = Vec::new();
    for (idx, p) in state.profiles.iter().enumerate() {
        if group_filter > 0 && p.group_id != group_filter {
            continue;
        }
        if !query.is_empty()
            && !(p.name.to_lowercase().contains(&query)
                || p.protocol.to_lowercase().contains(&query)
                || p.config.server.to_lowercase().contains(&query)
                || group_names
                    .get(&p.group_id)
                    .is_some_and(|gn| gn.contains(&query)))
        {
            continue;
        }
        if hide_timeout
            && p.latency_ms == 0
            && p.id != active_id
            && !state.testing_profile_ids.contains(&p.id)
        {
            hidden_timeout_count += 1;
            continue;
        }
        matched.push((p.id, idx));
    }

    match sort_mode {
        "latency" => {
            matched.sort_by(|&(_, a), &(_, b)| {
                let pa = &state.profiles[a];
                let pb = &state.profiles[b];
                latency_sort_rank(pa.latency_ms)
                    .cmp(&latency_sort_rank(pb.latency_ms))
                    .then_with(|| pa.order_index.cmp(&pb.order_index))
                    .then_with(|| pa.id.cmp(&pb.id))
            });
        }
        "name" => {
            matched.sort_by(|&(_, a), &(_, b)| {
                let pa = &state.profiles[a];
                let pb = &state.profiles[b];
                pa.name
                    .to_lowercase()
                    .cmp(&pb.name.to_lowercase())
                    .then_with(|| pa.id.cmp(&pb.id))
            });
        }
        _ => {
            matched.sort_by(|&(_, a), &(_, b)| {
                let pa = &state.profiles[a];
                let pb = &state.profiles[b];
                pa.order_index
                    .cmp(&pb.order_index)
                    .then_with(|| pa.id.cmp(&pb.id))
                    .then_with(|| Ordering::Equal)
            });
        }
    }

    (matched, hidden_timeout_count)
}

fn compute_visible_nodes(state: &HacAppState, group_filter: i64) -> Vec<(i64, usize)> {
    compute_visible_nodes_with_hidden(state, group_filter).0
}

fn find_profile(state: &HacAppState, id: i64, hint_idx: usize) -> Option<&ProxyProfile> {
    state
        .profiles
        .get(hint_idx)
        .filter(|p| p.id == id)
        .or_else(|| state.profiles.iter().find(|p| p.id == id))
}

fn group_filter_pill<M>(
    theme: &HacTheme,
    key: impl Into<String>,
    label: impl Into<String>,
    active: bool,
    live_dot: bool,
    on_press: impl rune::IntoPressHandler<M>,
) -> El {
    let t = &theme.tokens;
    let label_str = label.into();
    let bg = if active { t.primary } else { t.card };
    let fg = if active { t.on_primary } else { t.text_muted };

    let mut pill = row()
        .key(key.into())
        .role("tab")
        .label(label_str.clone())
        .a11y_selected(active)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .h(34.0)
        .px(14.0)
        .gap(6.0)
        .center_y()
        .radius(t.radii.pill)
        .fill(bg)
        .on_press(on_press);

    if active {
        pill = pill.hover_brightness(0.92);
    } else {
        pill = pill
            .border(1.0, t.divider)
            .hover_fill(t.hover)
            .press_fill(t.pressed);
    }

    if live_dot && !active {
        pill = pill.child(status_dot(t.primary, 6.0));
    }
    pill.child(flag_text_inline(
        theme,
        &label_str,
        if active {
            theme.ty.caption_medium
        } else {
            theme.ty.caption
        },
        fg,
        15.0,
        10.0,
    ))
}

fn node_latency_display(
    theme: &HacTheme,
    latency_ms: i64,
    testing: bool,
    timeout_label: &str,
) -> (String, Color) {
    let t = &theme.tokens;
    if testing {
        return ("…".to_string(), t.text_faint);
    }
    if latency_ms > 0 {
        let (fg, _) = hacbox_ui::latency_colors(t, latency_ms);
        (hacbox_ui::format_latency_ms(latency_ms, timeout_label), fg)
    } else if latency_ms == 0 {
        (timeout_label.to_string(), t.text_faint)
    } else {
        ("--".to_string(), t.text_faint)
    }
}

#[allow(clippy::too_many_arguments)]
fn build_node_card(
    state: &HacAppState,
    profile: &ProxyProfile,
    active_id: i64,
    cols: usize,
    theme: &HacTheme,
    s: &'static UiStrings,
    cell_w: f32,
    cell_h: f32,
    is_gpu: bool,
) -> El {
    let t = &theme.tokens;
    let pid = profile.id;
    let is_direct = state
        .settings
        .outbound_mode
        .trim()
        .eq_ignore_ascii_case("DIRECT");
    let selected = !is_direct && !state.smart_active() && pid == active_id;
    let testing = state.testing_profile_ids.contains(&pid);
    let is_chain = profile.protocol.trim().eq_ignore_ascii_case("CHAIN");
    let display_name = {
        let trimmed = profile.name.trim();
        if trimmed.is_empty() {
            profile.name.clone()
        } else {
            trimmed.to_string()
        }
    };

    let locating = selected && flashing(state) == Some(format!("node-select-{pid}").as_str());
    let fill = if locating {
        rune_kit::over(t.primary.alpha(0.27), t.card)
    } else if selected {
        rune_kit::over(t.primary.alpha(0.11), t.card)
    } else {
        t.card
    };

    // Row 1: optional selected dot + verbatim node name | `•••` popover button (1:1 Electron)
    let mut title_left = row().grow(1.0).shrink().min_w(0.0).center_y().gap(6.0);

    if selected {
        title_left = title_left.child(status_dot(t.primary, 6.0));
    }
    title_left = title_left.child(
        flag_text_inline(
            theme,
            &display_name,
            if selected {
                theme.ty.row_title_medium
            } else {
                theme.ty.row_title
            },
            if selected { t.primary } else { t.text },
            18.0,
            12.0,
        )
        .grow(1.0),
    );

    let more_key = format!("node-more-{pid}");
    let more_open = state.is_popover_open(&more_key);
    let more_btn = el()
        .key(more_key.clone())
        .role("button")
        .label(s.edit)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .size(24.0, 24.0)
        .radius(12.0)
        .fill(if more_open {
            t.hover
        } else {
            Color::TRANSPARENT
        })
        .hover_fill(t.hover)
        .press_fill(t.pressed)
        .center()
        .on_press(move |st: &mut HacAppState| {
            st.toggle_popover(more_key.clone());
        })
        .child(hac_icon(HacGlyph::More, 14.0, t.text_muted, false));

    let row_top = row()
        .key("top")
        .w_full()
        .center_y()
        .justify_between()
        .gap(6.0)
        .child(title_left)
        .child(more_btn);

    // Optional detail line ONLY in 1-column list view or CHAIN nodes (1:1 Electron `ProxiesPage.tsx`)
    let detail_line = if cols == 1 || is_chain {
        let subtitle = if is_chain {
            let hops = profile
                .config
                .chain_hops
                .as_ref()
                .map(|h| h.len())
                .unwrap_or(0);
            match s.locale {
                ResolvedLocale::En => format!("{hops} hops"),
                _ => format!("{hops} 跳"),
            }
        } else if profile.config.server.trim().is_empty() {
            "--".to_string()
        } else {
            format!("{}:{}", profile.config.server, profile.config.server_port)
        };
        Some(
            text(subtitle)
                .key("detail")
                .font(theme.ty.mono_sm)
                .color(t.text_muted)
                .truncate(),
        )
    } else {
        None
    };

    // Row 2: plain muted gray protocol label on left | GPU-paced ring spinner or semantic latency
    let (lat_text, lat_color) = node_latency_display(theme, profile.latency_ms, testing, s.timeout);
    let latency_content = if testing {
        prism_ring_spinner_paced(theme, format!("node-spin-{pid}"), 15.0, is_gpu)
    } else {
        text(lat_text.clone())
            .font(theme.ty.mono_sm)
            .color(lat_color)
            .single_line()
    };
    let latency_btn = el()
        .key(format!("node-ping-{pid}"))
        .role("button")
        .label(if testing {
            s.testing.to_string()
        } else {
            lat_text
        })
        .focusable(true)
        .cursor(Cursor::Pointer)
        .px(4.0)
        .py(2.0)
        .radius(6.0)
        .hover_fill(t.hover)
        .on_press(move |st: &mut HacAppState| {
            st.testing_profile_ids.insert(pid);
            st.dispatch(AppCommand::TestNode(pid));
        })
        .child(latency_content);

    let row_bottom = row()
        .key("bottom")
        .w_full()
        .center_y()
        .justify_between()
        .gap(8.0)
        .child(
            text(protocol_short_tag(&profile.protocol))
                .font(theme.ty.caption)
                .color(t.text_muted)
                .truncate(),
        )
        .child(latency_btn);

    // Full-card clickable interior (`node-select-{pid}` preserved under `virtual_grid` wrapper).
    // Child `more_btn` (`•••`) and `latency_btn` declare their own `on_press` and stop propagation.
    let mut card_hit = col()
        .key(format!("node-select-{pid}"))
        .role("button")
        .label(profile.name.clone())
        .a11y_selected(selected)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .w_full()
        .h_full()
        .px(16.0)
        .py(12.0)
        .justify_between()
        .radius(t.radii.node)
        .continuous_corners()
        .hover_fill(if selected { fill } else { t.hover })
        .press_fill(if selected { fill } else { t.pressed })
        .on_press(move |st: &mut HacAppState| {
            st.close_popover();
            st.dispatch(AppCommand::SelectNode(pid));
        })
        .child(row_top);

    if let Some(detail) = detail_line {
        card_hit = card_hit.child(detail);
    }
    card_hit = card_hit.child(row_bottom);

    let mut card = el()
        .w(cell_w)
        .h(cell_h)
        .radius(t.radii.node)
        .continuous_corners()
        .fill(fill)
        .border(1.0, t.card_border)
        .child(card_hit);

    if is_direct {
        card = card.opacity(0.68);
    }
    if locating {
        card = card.on_mount(move |_st: &mut HacAppState, tx| {
            tx.scroll_center_in("proxies-virtual-viewport", format!("node-select-{pid}"))
        });
    }
    card
}

/// Mounts the open node card `•••` popover menu into `layer` (`O(1)` lookup outside `virtual_grid`).
fn mount_open_node_menu(
    state: &HacAppState,
    theme: &HacTheme,
    s: &'static UiStrings,
    layer: &mut Vec<El>,
) {
    let Some(open_key) = state.active_popover.as_deref() else {
        return;
    };
    let Some(pid_str) = open_key.strip_prefix("node-more-") else {
        return;
    };
    let Ok(pid) = pid_str.parse::<i64>() else {
        return;
    };
    let Some(profile) = state.profiles.iter().find(|p| p.id == pid) else {
        return;
    };

    let test_label = match s.locale {
        ResolvedLocale::En => "Test Latency",
        ResolvedLocale::ZhTw => "測試延遲",
        ResolvedLocale::ZhCn => "测试延迟",
    };

    let profile_for_edit = profile.clone();
    let delete_name = profile.name.clone();
    let items = vec![
        PrismMenuItem::new(
            format!("node-menu-test-{pid}"),
            test_label,
            move |st: &mut HacAppState| {
                st.testing_profile_ids.insert(pid);
                st.dispatch(AppCommand::TestNode(pid));
            },
        )
        .glyph(HacGlyph::Bolt),
        PrismMenuItem::new(
            format!("node-edit-{pid}"),
            s.edit,
            move |st: &mut HacAppState| {
                if profile_for_edit
                    .protocol
                    .trim()
                    .eq_ignore_ascii_case("CHAIN")
                {
                    st.open_chain_editor(ChainEditorDraft {
                        id: profile_for_edit.id,
                        group_id: profile_for_edit.group_id,
                        name: profile_for_edit.name.clone(),
                        hops: profile_for_edit
                            .config
                            .chain_hops
                            .clone()
                            .unwrap_or_default(),
                        ..Default::default()
                    });
                } else {
                    st.open_node_editor(NodeEditorDraft::from_profile(&profile_for_edit));
                }
            },
        )
        .glyph(HacGlyph::Edit),
        PrismMenuItem::new(
            format!("node-share-{pid}"),
            s.copy_share_link,
            move |st: &mut HacAppState| {
                st.dispatch(AppCommand::ExportSingleNode(pid));
            },
        )
        .glyph(HacGlyph::Copy),
        PrismMenuItem::new(
            format!("node-del-{pid}"),
            s.delete,
            move |st: &mut HacAppState| {
                st.open_confirm(ConfirmDialogState {
                    title: s.delete.to_string(),
                    description: delete_name.clone(),
                    confirm_label: s.delete.to_string(),
                    destructive: true,
                    on_confirm: AppCommand::DeleteNode(pid),
                });
            },
        )
        .glyph(HacGlyph::Delete)
        .danger(true)
        .divider_before(true),
    ];

    prism_popover_menu(
        theme,
        open_key,
        true,
        Placement::BottomEnd,
        items,
        |st: &mut HacAppState| st.close_popover(),
        layer,
    );
}

fn smart_visible(st: &HacAppState, gid: i64) -> bool {
    let q = effective_search_query(st).to_lowercase();
    st.settings.smart_mode.enabled
        && !st.settings.policy_groups_enabled.unwrap_or(false)
        && ("smart".contains(&q) || "智能".contains(&q) || "智慧".contains(&q))
        && st.profiles.iter().any(|p| {
            p.group_id == gid
                && !p.protocol.eq_ignore_ascii_case("CUSTOM")
                && !p.protocol.eq_ignore_ascii_case("SHADOWTLS")
        })
}

fn smart_card(
    st: &HacAppState,
    gid: i64,
    theme: &HacTheme,
    s: &'static UiStrings,
    w: f32,
    h: f32,
) -> El {
    let t = &theme.tokens;
    let cfg = &st.settings.smart_mode;
    let is_direct = st
        .settings
        .outbound_mode
        .trim()
        .eq_ignore_ascii_case("DIRECT");
    let selected = st.smart_active() && cfg.active_group_id == gid;
    let tint = if selected { t.primary } else { t.text };
    let bg = if selected {
        rune_kit::over(
            t.primary.alpha(if flashing(st) == Some("smart-select") {
                0.27
            } else {
                0.11
            }),
            t.card,
        )
    } else {
        t.card
    };
    let eff_group = cfg.effective_group_config(gid);
    let summary = if selected && let Some((p, _)) = st.smart_target() {
        p.name.clone()
    } else {
        match eff_group.strategy.as_str() {
            "low_latency" => s.smart_latency,
            "throughput" => s.smart_throughput,
            "stability" => s.smart_stability,
            "custom" => s.smart_custom,
            _ => s.smart_balanced,
        }
        .to_owned()
    };
    let delay_ms = if selected {
        st.smart_target().map(|(_, ms)| ms).filter(|&ms| ms > 0)
    } else {
        None
    };
    let more = el()
        .key("smart-more")
        .role("button")
        .label(s.smart_adjust)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .size(24., 24.)
        .radius(12.)
        .hover_fill(t.hover)
        .center()
        .on_press(|st: &mut HacAppState| st.toggle_popover("smart-more"))
        .child(hac_icon(HacGlyph::More, 14., t.text_muted, false));
    let mut sub_row = row()
        .key("smart-sub-row")
        .w_full()
        .min_h(20.0)
        .center_y()
        .justify_between()
        .gap(8.)
        .child(
            flag_text_inline(theme, &summary, theme.ty.caption, t.text_muted, 15.0, 10.0).grow(1.),
        );
    if let Some(ms) = delay_ms {
        let color = latency_colors(t, ms).0;
        sub_row = sub_row.child(
            el().key("smart-latency").py(2.0).child(
                text(format!("{ms}ms"))
                    .font(theme.ty.mono_sm)
                    .color(color)
                    .single_line(),
            ),
        );
    }
    let hit = col()
        .key("smart-select")
        .role("button")
        .label(s.smart_mode_title)
        .a11y_selected(selected)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .w_full()
        .h_full()
        .px(16.)
        .py(12.)
        .justify_between()
        .radius(t.radii.node)
        .continuous_corners()
        .hover_fill(if selected { bg } else { t.hover })
        .press_fill(if selected { bg } else { t.pressed })
        .on_press(move |st: &mut HacAppState| {
            st.close_popover();
            if !st
                .settings
                .outbound_mode
                .trim()
                .eq_ignore_ascii_case("DIRECT")
                && !selected
            {
                st.dispatch(AppCommand::SelectSmart(gid));
            }
        })
        .child(
            row()
                .key("smart-top-row")
                .w_full()
                .min_h(24.0)
                .center_y()
                .gap(8.)
                .child(hac_icon(HacGlyph::Bolt, 16., t.primary, false))
                .child(
                    text("Smart")
                        .font(theme.ty.row_title_medium)
                        .color(tint)
                        .grow(1.),
                )
                .child(more),
        )
        .child(sub_row);
    let mut card = el()
        .size(w, h)
        .radius(t.radii.node)
        .continuous_corners()
        .fill(bg)
        .border(1., t.card_border)
        .child(hit);
    if is_direct {
        card = card.opacity(0.68);
    }
    card
}

pub fn view_proxies(
    state: &HacAppState,
    theme: &HacTheme,
    s: &'static UiStrings,
    cx: &mut Cx<HacAppState>,
    layer: &mut Vec<El>,
) -> El {
    // Mode split strictly controlled by Settings (`policy_groups_enabled`):
    // NEVER mix a Node | Policy switcher bar into ProxiesPage.
    if state.settings.policy_groups_enabled.unwrap_or(false) {
        return super::policy_groups::view_policy_groups(state, theme, s, cx, layer);
    }

    let filter_gid = state.effective_proxy_group_id();
    let smart = smart_visible(state, filter_gid);
    let offset = usize::from(smart);
    if smart && state.is_popover_open("smart-more") {
        let mut items = vec![
            PrismMenuItem::new("smart-settings", s.smart_adjust, |st: &mut HacAppState| {
                st.open_smart_settings()
            })
            .glyph(HacGlyph::Tune),
        ];
        if state.smart_active()
            && state.is_running()
            && state.settings.smart_mode.active_group_id == filter_gid
        {
            items.push(
                PrismMenuItem::new("smart-probe", s.smart_probe, |st: &mut HacAppState| {
                    st.dispatch(AppCommand::SmartAction { reset: false })
                })
                .glyph(HacGlyph::Bolt),
            );
            items.push(
                PrismMenuItem::new("smart-reset", s.smart_reset, |st: &mut HacAppState| {
                    st.dispatch(AppCommand::SmartAction { reset: true })
                })
                .glyph(HacGlyph::Reset),
            );
        }
        prism_popover_menu(
            theme,
            "smart-more",
            true,
            Placement::BottomEnd,
            items,
            |st: &mut HacAppState| st.close_popover(),
            layer,
        );
    }
    let active_outbound_gid = state.active_outbound_group_id();

    // Left toolbar: ONLY real subscription/local group pills (NO "全部" tab, NO numeric counts!)
    let mut sorted_groups: Vec<_> = state.groups.iter().collect();
    sorted_groups.sort_by_key(|g| (g.order_index, g.id));
    let show_live_dot = sorted_groups.len() > 1;

    let mut group_pills = Vec::with_capacity(sorted_groups.len());
    for g in sorted_groups {
        let gid = g.id;
        let is_live = show_live_dot && gid == active_outbound_gid;
        group_pills.push(group_filter_pill(
            theme,
            format!("proxies-group-{gid}"),
            g.name.clone(),
            filter_gid == gid,
            is_live,
            move |st: &mut HacAppState| {
                st.proxy_group_filter = gid;
            },
        ));
    }

    // Right toolbar: smooth white capsule search bar + unified pill `prism_select` sort dropdown
    let sort_options = [
        PrismSelectOption::new("default", s.sort_default),
        PrismSelectOption::new("latency", s.sort_latency),
        PrismSelectOption::new("name", s.sort_name),
    ];
    let current_sort = effective_sort_mode(state);
    let sort_select = prism_select(
        theme,
        "proxies-sort-select",
        s.sort_default,
        &sort_options,
        current_sort,
        state.is_popover_open("proxies-sort-select"),
        true,
        Placement::BottomEnd,
        |st: &mut HacAppState| st.toggle_popover("proxies-sort-select"),
        |st: &mut HacAppState, id: &str| {
            st.proxy_sort_local = Some(id.to_string());
            st.settings.proxy_sort_mode = id.to_string();
            let next = st.settings.clone();
            st.dispatch(AppCommand::SaveSettings {
                settings: Box::new(next),
                fields: vec!["proxySortMode".to_string()],
                reload_if_running: false,
            });
        },
        |st: &mut HacAppState| st.close_popover(),
        layer,
    );

    let search = el().w(220.0).child(search_pill(
        theme,
        "proxies-search-bar",
        s.search_placeholder,
        false,
        &state.proxy_search_edit,
        |st: &mut HacAppState| &mut st.proxy_search_edit,
    ));

    let toolbar = prism_toolbar(group_pills, vec![search, sort_select]);

    // Mount open node card `•••` popover menu if active
    mount_open_node_menu(state, theme, s, layer);

    // 1:1 Electron 4-column fluid grid (`minItemWidth: 205`, default 4 cols at 1280px)
    let win_w = cx.window_width();
    let stage_w = state.stage_width(win_w);
    let avail_w = (stage_w - 56.0).max(240.0);
    let gap = 12.0_f32;
    let cols = state.actual_proxy_grid_columns(stage_w);
    let cell_w = ((avail_w - gap * (cols.saturating_sub(1) as f32)) / cols as f32)
        .floor()
        .max(200.0);
    let cell_h: f32 = if cols == 1 { 98.0 } else { 82.0 };
    let active_id = effective_active_profile_id(state);
    let hide_timeout = state.settings.hide_timeout_nodes.unwrap_or(false);
    let is_direct = state
        .settings
        .outbound_mode
        .trim()
        .eq_ignore_ascii_case("DIRECT");
    let is_gpu = cx.renderer_kind().is_gpu();
    let search_raw = effective_search_query(state);

    // Memoize node filtering/sorting + virtual grid construction so 1s stats ticks and
    // unrelated shell updates never re-sort `state.profiles` or rebuild virtual closures.
    let body_version = {
        let mut h = std::collections::hash_map::DefaultHasher::new();
        filter_gid.hash(&mut h);
        current_sort.hash(&mut h);
        search_raw.hash(&mut h);
        hide_timeout.hash(&mut h);
        cols.hash(&mut h);
        cell_w.to_bits().hash(&mut h);
        cell_h.to_bits().hash(&mut h);
        active_id.hash(&mut h);
        state.settings.smart_mode.hash(&mut h);
        state.smart_active().hash(&mut h);
        smart.hash(&mut h);
        let smart_key = state.smart_target().map(|(p, ms)| (p.id, ms));
        smart_key.hash(&mut h);
        flashing(state).hash(&mut h);
        is_direct.hash(&mut h);
        is_gpu.hash(&mut h);
        theme.appearance.hash(&mut h);
        theme.palette.hash(&mut h);
        s.locale.hash(&mut h);
        state
            .active_popover
            .as_deref()
            .filter(|k| k.starts_with("node-more-"))
            .hash(&mut h);
        state.testing_profile_ids.len().hash(&mut h);
        let mut testing_mix = 0u64;
        for &pid in &state.testing_profile_ids {
            let mut ph = std::collections::hash_map::DefaultHasher::new();
            pid.hash(&mut ph);
            testing_mix = testing_mix.wrapping_add(ph.finish());
        }
        testing_mix.hash(&mut h);
        if !search_raw.is_empty() {
            state.groups.len().hash(&mut h);
            for g in &state.groups {
                g.id.hash(&mut h);
                g.name.hash(&mut h);
            }
        }
        state.profiles.len().hash(&mut h);
        for p in &state.profiles {
            p.id.hash(&mut h);
            p.group_id.hash(&mut h);
            p.order_index.hash(&mut h);
            p.latency_ms.hash(&mut h);
            p.name.hash(&mut h);
            p.protocol.hash(&mut h);
            p.config.server.hash(&mut h);
            p.config.server_port.hash(&mut h);
            p.config
                .chain_hops
                .as_ref()
                .map_or(0, Vec::len)
                .hash(&mut h);
        }
        h.finish()
    };

    let body = memo("proxies-virtual-body", body_version, || {
        let (visible, hidden_timeout_count) = compute_visible_nodes_with_hidden(state, filter_gid);
        let visible_count = visible.len() + offset;

        if visible_count == 0 && hidden_timeout_count > 0 {
            col().w_full().grow(1.0).child(
                empty_state(
                    theme,
                    s.hidden_timed_out_count(hidden_timeout_count),
                    "",
                    Some(prism_pill_button(
                        theme,
                        "proxies-empty-show-all",
                        s.show_all_nodes,
                        Some(HacGlyph::Eye),
                        PrismButtonVariant::Primary,
                        PrismButtonSize::Md,
                        false,
                        disable_hide_timeout_nodes,
                    )),
                )
                .key("proxies-empty-hidden"),
            )
        } else if visible_count == 0 {
            col().w_full().grow(1.0).child(
                empty_state(
                    theme,
                    s.no_nodes_yet,
                    s.no_nodes_hint,
                    Some(prism_pill_button(
                        theme,
                        "proxies-empty-add",
                        s.add_import,
                        Some(HacGlyph::Add),
                        PrismButtonVariant::Primary,
                        PrismButtonSize::Md,
                        false,
                        |st: &mut HacAppState| st.toggle_popover("titlebar-proxies-add-menu"),
                    )),
                )
                .key("proxies-empty"),
            )
        } else {
            let mut key_hasher = std::collections::hash_map::DefaultHasher::new();
            filter_gid.hash(&mut key_hasher);
            current_sort.hash(&mut key_hasher);
            hide_timeout.hash(&mut key_hasher);
            cols.hash(&mut key_hasher);

            visible_count.hash(&mut key_hasher);
            offset.hash(&mut key_hasher);
            for &(id, _) in &visible {
                id.hash(&mut key_hasher);
            }
            let keys_version = key_hasher.finish();

            let visible_rc = Rc::new(visible);
            let keys_rc = Rc::clone(&visible_rc);
            let build_rc = Rc::clone(&visible_rc);
            let theme_owned = theme.clone();

            let viewport = col()
                .key("proxies-virtual-viewport")
                .w_full()
                .h(0.0)
                .grow(1.0)
                .shrink()
                .min_h(0.0)
                .scroll(ScrollSpec {
                    stick_bottom: false,
                })
                .scroll_fade(prism_top_scroll_fade_for(is_gpu))
                .child(
                    col()
                        .key("proxies-virtual-grid")
                        .w_full()
                        .pt(4.0)
                        .pb(24.0)
                        .gap(gap)
                        .virtual_grid_cols(cols)
                        .virtual_grid(
                            visible_count,
                            (cell_w, cell_h),
                            move |_st: &HacAppState, i: usize| {
                                if i < offset {
                                    return Cow::Borrowed("smart-card");
                                }
                                let Some(&(id, _)) = keys_rc.get(i - offset) else {
                                    return Cow::Owned(format!("missing-node-{i}"));
                                };
                                Cow::Owned(format!("node-card-{id}"))
                            },
                            move |st: &HacAppState, i: usize| {
                                if i < offset {
                                    return smart_card(
                                        st,
                                        filter_gid,
                                        &theme_owned,
                                        s,
                                        cell_w,
                                        cell_h,
                                    );
                                }
                                let Some(&(pid, hint_idx)) = build_rc.get(i - offset) else {
                                    return el().size(cell_w, cell_h);
                                };
                                let Some(profile) = find_profile(st, pid, hint_idx) else {
                                    return el().size(cell_w, cell_h);
                                };
                                build_node_card(
                                    st,
                                    profile,
                                    active_id,
                                    cols,
                                    &theme_owned,
                                    s,
                                    cell_w,
                                    cell_h,
                                    is_gpu,
                                )
                            },
                        )
                        .virtual_rows_version(keys_version),
                );

            let mut container = col().w_full().h(0.0).grow(1.0).shrink().min_h(0.0).gap(8.0);
            if hidden_timeout_count > 0 {
                container = container.child(
                    el().key("proxies-hidden-timeout-slot")
                        .w_full()
                        .shrink_by(0.0)
                        .child(hidden_timeout_banner(
                            theme,
                            s,
                            "proxies-hidden-timeout-banner",
                            "proxies-unhide-timeout",
                            hidden_timeout_count,
                        )),
                );
            }
            container.child(viewport)
        }
    });

    let page = col()
        .key("page-proxies")
        .w_full()
        .h_full()
        .min_h(0.0)
        .gap(10.0)
        .child(el().w_full().shrink_by(0.0).child(toolbar))
        .child(body);
    if !state.locate_pending {
        return page;
    }
    let target = if state.smart_active() && smart {
        Some(("smart-select".to_owned(), 0.))
    } else {
        compute_visible_nodes(state, filter_gid)
            .iter()
            .position(|v| v.0 == active_id)
            .map(|index| {
                (
                    format!("node-select-{active_id}"),
                    ((index + offset) / cols) as f32 * (cell_h + gap),
                )
            })
    };
    locate_row(
        page.key("page-proxies-locate"),
        "proxies-virtual-viewport",
        target,
    )
}

#[cfg(test)]
mod tests {
    use std::sync::mpsc;

    use super::*;
    use crate::app_state::LaunchOptions;
    use crate::commands::CommandBus;
    use crate::pages::core_pages::view_policy_groups;
    use hacbox_core_client::{OutboundGroupSnapshot, PolicyGroup};
    use hacbox_platform::PlatformKind;
    use hacbox_ui::{PaletteId, ResolvedAppearance};
    use rune::{Env, Runtime};

    #[test]
    fn proxies_and_policy_groups_ring_spinners_pass_cpu_first_only_zero_needs_gpu() {
        let (tx, _rx) = mpsc::channel();
        let mut st = HacAppState::new(
            CommandBus::new(tx),
            LaunchOptions::default(),
            "0.3.0".to_string(),
            "/tmp/hacbox".to_string(),
        );
        st.platform = PlatformKind::Windows;
        st.profiles = vec![
            ProxyProfile {
                id: 101,
                name: "[US] Node 01".to_string(),
                protocol: "hysteria2".to_string(),
                latency_ms: -1,
                ..Default::default()
            },
            ProxyProfile {
                id: 102,
                name: "[东京] VLESS".to_string(),
                protocol: "vless".to_string(),
                latency_ms: 58,
                ..Default::default()
            },
        ];
        st.testing_profile_ids.insert(101);
        st.policy_groups = vec![PolicyGroup {
            tag: "Proxy".to_string(),
            group_type: "selector".to_string(),
            member_refs: vec!["node:101".to_string(), "node:102".to_string()],
            ..Default::default()
        }];
        st.set_runtime_groups(vec![OutboundGroupSnapshot {
            tag: "Proxy".to_string(),
            group_type: "selector".to_string(),
            selected: "[US] Node 01".to_string(),
            resolved: "[US] Node 01".to_string(),
            selectable: true,
            all: vec!["node:101".to_string(), "node:102".to_string()],
            ..Default::default()
        }]);

        fn proxies_view(s: &HacAppState, cx: &mut Cx<HacAppState>) -> El {
            let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
            let mut layer = Vec::new();
            let ui = view_proxies(s, &theme, s.strings(), cx, &mut layer);
            rune_kit::root(
                col()
                    .key("proxies-spin-root")
                    .w_full()
                    .h_full()
                    .padding(16.0)
                    .fill(theme.tokens.page)
                    .child(ui),
                layer,
            )
        }

        let mut rt = Runtime::new(st, proxies_view, (1120.0, 720.0), Env::new(false, 1.0));
        rt.frame(0.0);
        rt.frame(0.20);
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some("node-spin-101")),
            "testing node must render prism_ring_spinner"
        );
        let p_png = rt
            .capture_subtree_pixels("proxies-spin-root")
            .expect("proxies view with active ring spinner must pass CpuFirst::Only (0 NeedsGpu)")
            .to_png()
            .expect("PNG encode");
        assert!(p_png.starts_with(b"\x89PNG\r\n\x1a\n"));

        fn pg_view(s: &HacAppState, cx: &mut Cx<HacAppState>) -> El {
            let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
            let mut layer = Vec::new();
            let ui = view_policy_groups(s, &theme, s.strings(), cx, &mut layer);
            rune_kit::root(
                col()
                    .key("pg-spin-root")
                    .w_full()
                    .h_full()
                    .padding(16.0)
                    .fill(theme.tokens.page)
                    .child(ui),
                layer,
            )
        }

        let st2 = rt.state;
        let mut rt2 = Runtime::new(st2, pg_view, (1120.0, 720.0), Env::new(false, 1.0));
        rt2.frame(0.0);
        rt2.frame(0.20);
        assert!(
            rt2.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some("pg-spin-Proxy-101")),
            "testing policy group candidate must render prism_ring_spinner"
        );
        let pg_png = rt2
            .capture_subtree_pixels("pg-spin-root")
            .expect(
                "policy groups view with active ring spinner must pass CpuFirst::Only (0 NeedsGpu)",
            )
            .to_png()
            .expect("PNG encode");
        assert!(pg_png.starts_with(b"\x89PNG\r\n\x1a\n"));
    }

    #[test]
    fn smart_card_uses_unified_latency_palette_flags_alignment_and_direct_dimming() {
        use hacbox_core_client::{CoreState, ProxyGroup};

        let (tx, _rx) = mpsc::channel();
        let mut st = HacAppState::new(
            CommandBus::new(tx),
            LaunchOptions::default(),
            "0.3.2".to_string(),
            "/tmp/hacbox".to_string(),
        );
        st.platform = PlatformKind::Windows;
        st.status.state = CoreState::Running;
        st.settings.outbound_mode = "RULE".to_string();
        st.settings.policy_groups_enabled = Some(false);
        st.settings.selected_group_id = 1;
        st.settings.smart_mode.enabled = true;
        st.settings.smart_mode.active = true;
        st.settings.smart_mode.active_group_id = 1;
        st.proxy_group_filter = 1;
        st.groups = vec![ProxyGroup {
            id: 1,
            name: "Alpha".to_string(),
            ..Default::default()
        }];
        st.profiles = vec![ProxyProfile {
            id: 101,
            group_id: 1,
            name: "🇭🇰 HK-VLESS-01".to_string(),
            protocol: "VLESS".to_string(),
            latency_ms: 200,
            ..Default::default()
        }];
        st.set_runtime_groups(vec![OutboundGroupSnapshot {
            tag: "proxy".to_string(),
            group_type: "smart".to_string(),
            selected: "node_101".to_string(),
            resolved: "node_101".to_string(),
            delay_ms: 200,
            ..Default::default()
        }]);

        fn render(s: &HacAppState, cx: &mut Cx<HacAppState>) -> El {
            let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
            let mut layer = Vec::new();
            let ui = view_proxies(s, &theme, s.strings(), cx, &mut layer);
            rune_kit::root(
                col()
                    .key("smart-card-test-root")
                    .w_full()
                    .h_full()
                    .padding(16.0)
                    .fill(theme.tokens.page)
                    .child(ui),
                layer,
            )
        }

        let mut rt = Runtime::new(st, render, (1120.0, 720.0), Env::new(false, 1.0));
        rt.frame(0.0);

        // Resolved node name rendered via `flag_text_inline` strips raw emoji into SVG + clean text.
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.text.as_deref() == Some("HK-VLESS-01")),
            "smart_card should split leading flag via flag_text_inline"
        );
        assert!(
            !rt.elements()
                .iter()
                .any(|e| e.text.as_deref() == Some("🇭🇰 HK-VLESS-01")),
            "smart_card must not render raw flag emoji string"
        );

        // 200ms uses unified latency_colors (<350 = green), matching sibling node card.
        let theme = HacTheme::from_resolved(ResolvedAppearance::Light, PaletteId::Blue);
        assert_eq!(latency_colors(&theme.tokens, 200).0, theme.tokens.green);
        let smart_sub = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("smart-sub-row"))
            .expect("smart-sub-row mounted");
        let sibling_bottom = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("bottom"))
            .expect("sibling node bottom row mounted");
        assert!(
            (smart_sub.rect[1] + smart_sub.rect[3]
                - (sibling_bottom.rect[1] + sibling_bottom.rect[3]))
                .abs()
                <= 1.5,
            "smart_card sub_row bottom ({:?}) should align with sibling node card ({:?})",
            smart_sub.rect,
            sibling_bottom.rect
        );

        // Open smart-more popover -> all 3 items mounted cleanly.
        let (mx, my) = rt.find("smart-more").expect("smart-more trigger");
        rt.pointer_down(mx, my);
        rt.pointer_up(mx, my);
        rt.frame(0.05);
        assert!(rt.find("smart-settings").is_some());
        assert!(rt.find("smart-probe").is_some());
        assert!(rt.find("smart-reset").is_some());

        // DIRECT mode dims smart_card cleanly without breaking pure-CPU rendering.
        rt.update(|s, _| {
            s.close_popover();
            s.settings.outbound_mode = "DIRECT".to_string();
        });
        rt.frame(0.05);
        assert!(rt.find("smart-select").is_some());
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some("smart-card"))
        );
        let png = rt
            .capture_subtree_pixels("smart-card-test-root")
            .expect("DIRECT smart_card passes CpuFirst::Only")
            .to_png()
            .expect("PNG encode");
        assert!(png.starts_with(b"\x89PNG\r\n\x1a\n"));
    }
}
