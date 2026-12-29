use hacbox_core_client::StateSnapshot;

/// Only forward explicit daemon exceptions. Routing rules must reach mixed-in.
pub fn extract_direct_bypass_arg(snap: &StateSnapshot) -> String {
    let mode = if snap.settings.outbound_mode.trim().is_empty() {
        "RULE"
    } else {
        snap.settings.outbound_mode.trim()
    };
    if !mode.eq_ignore_ascii_case("RULE") {
        return String::new();
    }
    if let Some(effective) = snap.effective_sys_proxy_bypass.as_ref() {
        return effective
            .iter()
            .map(|s| s.trim())
            .filter(|s| !s.is_empty())
            .collect::<Vec<_>>()
            .join(";");
    }

    String::new()
}

#[cfg(test)]
mod tests {
    use super::*;
    use hacbox_core_client::RoutingRule;

    #[test]
    fn prefers_effective_sysproxy_bypass_in_rule_mode() {
        let mut snap = StateSnapshot::default();
        snap.settings.outbound_mode = "RULE".into();
        snap.effective_sys_proxy_bypass =
            Some(vec![" local.example ".into(), "intranet.corp".into()]);
        assert_eq!(
            extract_direct_bypass_arg(&snap),
            "local.example;intranet.corp"
        );

        snap.settings.outbound_mode = "GLOBAL".into();
        assert_eq!(extract_direct_bypass_arg(&snap), "");
    }

    #[test]
    fn no_fallback_to_manual_rules_on_older_snapshots() {
        let mut snap = StateSnapshot::default();
        snap.settings.outbound_mode = "RULE".into();
        snap.rules.push(RoutingRule {
            enabled: true,
            domains: "office.example".into(),
            domain_suffixes: "campus.example".into(),
            outbound: "direct".into(),
            ..Default::default()
        });
        assert_eq!(extract_direct_bypass_arg(&snap), "");
        snap.effective_sys_proxy_bypass = Some(vec![]);
        assert_eq!(extract_direct_bypass_arg(&snap), "");
    }
}
