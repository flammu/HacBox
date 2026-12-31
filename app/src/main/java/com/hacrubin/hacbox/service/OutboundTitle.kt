package com.hacrubin.hacbox.service

import com.hacrubin.hacbox.data.model.OutboundGroupSnapshot
import com.hacrubin.hacbox.ui.components.neutralizeRegionFlagsForDisplay

internal data class OutboundTitle(val id: Long?, val fallback: String, val smart: Boolean = false) {
    fun display(name: String?): String {
        val label = name?.takeIf { it.isNotBlank() } ?: fallback
        return neutralizeRegionFlagsForDisplay(when {
            !smart -> label
            label.isBlank() -> "Smart"
            else -> "Smart $label"
        })
    }
}

// Use the applied session, not a setting which may still be awaiting validation or rollback.
internal fun outboundTitle(
    profileId: Long,
    sessionName: String,
    policyMode: Boolean,
    groups: List<OutboundGroupSnapshot>,
    observed: String?,
    directLabel: String,
    blockLabel: String = "Block",
    smartLeafOverride: String = "",
): OutboundTitle {
    if (profileId <= 0) return OutboundTitle(null, directLabel)
    val smart = groups.firstOrNull { it.type == "smart" && it.tag == "proxy" }
    val smartLeaf = smartLeafOverride.trim().ifBlank { smart?.resolved.orEmpty() }
    if (!policyMode && (smart != null || smartLeaf.isNotBlank())) {
        if (smartLeaf.equals("direct", true)) return OutboundTitle(null, directLabel)
        if (smartLeaf.equals("block", true) || smartLeaf.equals("reject", true)) return OutboundTitle(null, blockLabel)
        val id = smartLeaf.removePrefix("node_").removePrefix("node:").toLongOrNull()
        return OutboundTitle(id, "", smart = true)
    }
    val group = if (policyMode) groups.firstOrNull { it.tag == observed } ?: groups.firstOrNull() else null
    if (group == null) return OutboundTitle(profileId, sessionName)
    val leaf = group.resolved.ifBlank { group.chain.lastOrNull().orEmpty().ifBlank { group.selected } }
    if (leaf.equals("direct", true)) return OutboundTitle(null, directLabel)
    if (leaf.equals("block", true) || leaf.equals("reject", true)) return OutboundTitle(null, blockLabel)
    val id = leaf.removePrefix("node_").removePrefix("node:").toLongOrNull()
    return OutboundTitle(id, if (id != null) group.tag else leaf.ifBlank { group.tag }, smart = false)
}
