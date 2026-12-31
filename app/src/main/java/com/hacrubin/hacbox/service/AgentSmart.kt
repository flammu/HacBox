package com.hacrubin.hacbox.service

import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.OutboundMode
import com.hacrubin.hacbox.data.model.SmartGroupConfig
import com.hacrubin.hacbox.data.model.SmartModeSettings
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.*

// The MCP catalog checks wire types, ranges and priority rules in Go. Validate
// the merged weights here, since omitted fields inherit the current values.
internal fun SmartModeSettings.agentPatch(p: AgentParams): SmartModeSettings {
    require(p.groupId >= 0 && listOfNotNull(
        p.enabled, p.strategy, p.latencyWeight, p.stabilityWeight, p.throughputWeight,
        p.stickySession, p.stickyTtlSec, p.toleranceMs, p.fastFailover, p.probeIntervalSec,
        p.excludeInfoNodes, p.includeRegex, p.excludeRegex, p.excludedNodeNames, p.priorityRules,
    ).isNotEmpty())
    val old = effectiveGroupConfig(p.groupId)
    val merged = old.copy(
        strategy = p.strategy ?: old.strategy,
        latencyWeight = p.latencyWeight ?: old.latencyWeight,
        stabilityWeight = p.stabilityWeight ?: old.stabilityWeight,
        throughputWeight = p.throughputWeight ?: old.throughputWeight,
        stickySession = p.stickySession ?: old.stickySession,
        stickyTtlSec = p.stickyTtlSec ?: old.stickyTtlSec,
        toleranceMs = p.toleranceMs ?: old.toleranceMs,
        fastFailover = p.fastFailover ?: old.fastFailover,
        probeIntervalSec = p.probeIntervalSec ?: old.probeIntervalSec,
        excludeInfoNodes = p.excludeInfoNodes ?: old.excludeInfoNodes,
        includeRegex = p.includeRegex ?: old.includeRegex,
        excludeRegex = p.excludeRegex ?: old.excludeRegex,
        excludedNodeNames = p.excludedNodeNames ?: old.excludedNodeNames,
        priorityRules = p.priorityRules ?: old.priorityRules,
    )
    require(merged.strategy != "custom" || merged.latencyWeight + merged.stabilityWeight + merged.throughputWeight > 0)
    val next = withGroupConfig(p.groupId, merged, p.enabled ?: enabled)
    return if (next.enabled) next else next.deselect()
}

internal fun AppSettings.smartRuntimeChanged(next: AppSettings): Boolean =
    next.outboundMode != OutboundMode.DIRECT && !next.policyGroupsEnabled && smartSelectionOrPoolChanged(next)

internal fun AppSettings.smartSelectionOrPoolChanged(next: AppSettings): Boolean {
    val a = smartMode
    val b = next.smartMode
    return selectedProfileId != next.selectedProfileId || selectedGroupId != next.selectedGroupId ||
        a.active != b.active || a.activeGroupId != b.activeGroupId ||
        b.active && a.effectiveGroupConfig(a.activeGroupId) != b.effectiveGroupConfig(b.activeGroupId)
}

internal fun AppSettings.withSmartSelection(group: Long, candidates: List<Long>): AppSettings {
    require(group > 0 && smartMode.enabled && !policyGroupsEnabled && outboundMode != OutboundMode.DIRECT)
    val id = selectedProfileId.takeIf { it in candidates }
        ?: lastProfileByGroup[group]?.takeIf { it in candidates }
        ?: candidates.firstOrNull()
        ?: throw AgentFailure(AgentError.CONFIG_REJECTED)
    return copy(
        selectedProfileId = id, selectedGroupId = group,
        smartMode = smartMode.copy(active = true, activeGroupId = group),
    )
}

private val smartJson = Json { encodeDefaults = true }

internal fun SmartModeSettings.agentEffective(): JsonElement {
    val config = toGroupConfig().let {
        it.copy(
            strategy = agentLabel(it.strategy),
            includeRegex = agentRegexLabel(it.includeRegex),
            excludeRegex = agentRegexLabel(it.excludeRegex),
            excludedNodeNames = it.excludedNodeNames.map(::agentLabel),
            priorityRules = agentRegexLabel(it.priorityRules),
        )
    }
    return smartJson.encodeToJsonElement(config)
}

// A Smart write owns only the fields it changed in one subscription. Keep
// selection together so a rollback cannot mix a node and an unrelated group.
private fun AppSettings.smartFields(groupId: Long): JsonObject = buildJsonObject {
    val mode = smartMode
    val config = if (groupId == 0L) mode.toGroupConfig() else mode.groupOverrides[groupId.toString()]
    if (config != null) {
        smartJson.encodeToJsonElement(config).jsonObject.forEach { (key, value) -> put(key, value) }
    }
    put("enabled", mode.enabled)
    putJsonObject("selection") {
        put("node", selectedProfileId)
        put("group", selectedGroupId)
        put("active", mode.active)
        put("activeGroup", mode.activeGroupId)
    }
}

internal fun AppSettings.smartUndo(next: AppSettings, groupId: Long): AgentSmartUndo {
    val old = smartFields(groupId)
    val new = next.smartFields(groupId)
    return AgentSmartUndo(
        groupId,
        JsonObject(old.filter { (key, value) -> new[key] != value }),
        JsonObject(new.filter { (key, value) -> old[key] != value }),
    )
}

@Serializable
internal data class AgentSmartUndo(
    val groupId: Long,
    val before: JsonObject,
    val after: JsonObject,
) {
    fun restore(current: AppSettings): AppSettings {
        val fields = current.smartFields(groupId).toMutableMap()
        if ((before.keys + after.keys).any { fields[it] != after[it] }) {
            throw AgentFailure(AgentError.CONFIG_REJECTED)
        }
        fields.keys.removeAll(after.keys)
        fields.putAll(before)
        val selection = fields.getValue("selection").jsonObject
        val enabled = fields.getValue("enabled").jsonPrimitive.boolean
        fields.remove("selection")
        fields.remove("enabled")
        val node = selection.getValue("node").jsonPrimitive.long
        val group = selection.getValue("group").jsonPrimitive.long
        val mode = current.smartMode.copy(
            enabled = enabled,
            active = selection.getValue("active").jsonPrimitive.boolean,
            activeGroupId = selection.getValue("activeGroup").jsonPrimitive.long,
        )
        val restored = if (groupId > 0 && fields.isEmpty()) {
            mode.withoutGroup(groupId)
        } else {
            val cfg = smartJson.decodeFromJsonElement<SmartGroupConfig>(JsonObject(fields))
            if (cfg.strategy == "custom" && cfg.latencyWeight + cfg.stabilityWeight + cfg.throughputWeight <= 0) {
                throw AgentFailure(AgentError.CONFIG_REJECTED)
            }
            mode.withGroupConfig(groupId, cfg)
        }
        if (restored.active && restored.forGroup(group, current.policyGroupsEnabled) == null) {
            throw AgentFailure(AgentError.CONFIG_REJECTED)
        }
        return current.copy(smartMode = restored, selectedGroupId = group, selectedProfileId = node)
    }
}
