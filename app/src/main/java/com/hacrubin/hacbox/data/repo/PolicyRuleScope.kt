package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.db.RoutingProfileEntity
import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.OutboundGroupSnapshot
import com.hacrubin.hacbox.data.model.OutboundMode
import com.hacrubin.hacbox.data.model.ParsedFullRuleDto
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.ProxyConfig
import com.hacrubin.hacbox.data.model.ProxyProtocol
import com.hacrubin.hacbox.data.model.SmartModeSettings
import com.hacrubin.hacbox.data.parser.MissingRuleSetsException
import kotlinx.serialization.json.*

internal fun resolveRoutingProfileId(
    profiles: List<RoutingProfileEntity>,
    boundId: String?,
    globalId: String,
): String {
    val candidates = listOf(boundId.orEmpty().trim(), globalId.trim(), RoutingProfileEntity.DEFAULT_ID)
    return candidates.firstOrNull { id -> id.isNotEmpty() && profiles.any { it.id == id } }
        ?: profiles.firstOrNull()?.id
        ?: RoutingProfileEntity.DEFAULT_ID
}

// Imported rules belong to their subscription. Global groups share a tag across
// routing profiles, but each profile owns its own set of rule bindings.
internal fun RoutingRuleEntity.belongsToPolicyScope(originId: Long, profileId: String): Boolean =
    originGroupId == originId &&
        (originId > 0L || this.profileId.ifBlank { RoutingProfileEntity.DEFAULT_ID } == profileId)

/**
 * Validates that an enabled routing rule's `pg:<tag>` or `node:<id>` outbound target exists
 * within the rule's own scope (mirrors Go `rpc/server.go` `rule/save` V-04 validation).
 * Returns null when valid, or a user-facing error message when invalid.
 */
internal fun validateRuleOutboundScope(
    rule: RoutingRuleEntity,
    policyGroups: List<PolicyGroupDto>,
    profileIds: Set<Long>,
    strings: com.hacrubin.hacbox.ui.i18n.HacBoxStrings? = null,
): String? {
    if (!rule.enabled) return null
    val outbound = com.hacrubin.hacbox.data.parser.SingBoxConfigBuilder.canonicalTarget(rule.outbound)
    if (outbound.startsWith("pg:")) {
        val tag = outbound.removePrefix("pg:").trim()
        if (tag.isEmpty() || policyGroups.none { it.originGroupId == rule.originGroupId && it.tag == tag }) {
            return strings?.ruleScopeMissingPolicyGroup?.invoke(tag)
                ?: "Policy group \"$tag\" does not exist in this scope"
        }
    } else if (outbound.startsWith("node:")) {
        val id = outbound.removePrefix("node:").trim().toLongOrNull()
        if (id == null || id <= 0L) {
            return strings?.ruleScopeInvalidNodeTarget?.invoke(outbound)
                ?: "Invalid outbound node target \"$outbound\""
        }
        if (id !in profileIds) {
            return strings?.ruleScopeMissingNodeTarget?.invoke(outbound)
                ?: "Outbound node \"$outbound\" not found"
        }
    }
    return null
}

internal fun List<RoutingRuleEntity>.nextRuleOrder(origin: Long, profile: String): Int =
    (filter { it.belongsToPolicyScope(origin, profile) }.minOfOrNull { it.orderIndex } ?: 1) - 1

internal fun String.isTopologyTarget(): Boolean =
    trim().startsWith("pg:", ignoreCase = true) || trim().startsWith("node:", ignoreCase = true) ||
        trim().startsWith("chain:", ignoreCase = true)

// Preview and runtime must compile the final target even in a MATCH-only document.
internal fun routingTargets(
    rules: List<RoutingRuleEntity>,
    finalOutbound: String,
    mode: OutboundMode,
    overrideJson: String = "",
): List<String> = buildList {
    rules.forEach { add(com.hacrubin.hacbox.data.parser.SingBoxConfigBuilder.canonicalTarget(it.outbound)) }
    if (mode == OutboundMode.RULE && finalOutbound.isTopologyTarget()) add(finalOutbound)
    if (mode == OutboundMode.RULE && overrideJson.isNotBlank()) {
        val root = overrideObject(overrideJson)
        if ((root?.get("enabled") as? JsonPrimitive)?.booleanOrNull == true) {
            rewriteOverrideTargets(root) { id -> add("node:$id"); null }
        }
    }
}

internal fun overrideObject(raw: String): JsonObject? =
    runCatching { Json.parseToJsonElement(raw) as? JsonObject }.getOrNull()

// Match ParseMihomoRuleLine's positional grammar, preserving comments, whitespace,
// no-resolve, regexes and unknown JSON fields. A null result leaves a target alone.
internal fun rewriteOverrideTargets(root: JsonObject, replace: (Long) -> String?): JsonObject {
    var result = root
    for (field in listOf("prependRules", "appendRules")) {
        val lines = root[field] as? JsonArray ?: continue
        val next = lines.map { item ->
            val line = (item as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return@map item
            val trimmed = line.trimStart()
            if (trimmed.startsWith("#") || trimmed.startsWith("{")) return@map item
            val fields = line.split(',').toMutableList()
            val kind = fields.first().trim().uppercase()
            val pos = when {
                kind == "MATCH" || kind == "FINAL" -> 1
                kind.endsWith("-REGEX") -> fields.indexOfLast { !it.trim().equals("no-resolve", true) }.coerceAtLeast(2)
                else -> 2
            }
            val target = fields.getOrNull(pos)?.trim() ?: return@map item
            if (!target.startsWith("node:", true)) return@map item
            val id = target.substring(5).trim().toLongOrNull()?.takeIf { it > 0 } ?: return@map item
            val mapped = replace(id) ?: return@map item
            fields[pos] = fields[pos].replaceFirst(target, mapped)
            JsonPrimitive(fields.joinToString(","))
        }
        if (next != lines) result = JsonObject(result + (field to JsonArray(next)))
    }
    return result
}

internal sealed class NodeRemovalBlocked(message: String) : IllegalStateException(message) {
    class Referenced(val id: Long) : NodeRemovalBlocked("Node #$id is referenced by the configuration override")
    class Changed : NodeRemovalBlocked("The node list has changed")
    class Active : NodeRemovalBlocked("Stop the proxy before removing the last node")
    class Retesting : NodeRemovalBlocked("A timed-out node is being retested")
}

internal fun checkOverrideNodeRemoval(raw: String, removed: Set<Long>) {
    if (removed.isEmpty()) return
    forEachOverrideNode(raw) { id ->
        if (id in removed) throw NodeRemovalBlocked.Referenced(id)
    }
}

internal fun forEachOverrideNode(raw: String, checkId: (Long) -> Unit) {
    if (raw.isBlank()) return
    val root = overrideObject(raw) ?: error("Invalid configuration override")
    if ((root["enabled"] as? JsonPrimitive)?.booleanOrNull != true) return
    rewriteOverrideTargets(root) { id -> checkId(id); null }
    for (entry in root["appendNodeGroups"] as? JsonArray ?: return) {
        val group = entry as? JsonObject ?: continue
        for (item in group["memberRefs"] as? JsonArray ?: continue) {
            val ref = (item as? JsonPrimitive)?.content?.trim() ?: continue
            if (ref.startsWith("node:", true)) ref.drop(5).trim().toLongOrNull()?.let(checkId)
        }
    }
}

internal fun checkOverrideRuleSets(required: Collection<String>, available: Collection<String>) {
    if (required.isEmpty()) return
    val ready = available.mapTo(HashSet()) { it.trim().lowercase() }
    val missing = required.filterNot { it.trim().lowercase() in ready }
    if (missing.isNotEmpty()) throw MissingRuleSetsException("Missing required override rule-set(s): ${missing.joinToString()}")
}

internal fun validRoutingReorder(
    current: List<RoutingRuleEntity>,
    expected: List<RoutingRuleEntity>,
    order: List<Long>,
): Boolean = current == expected && current.size == order.size &&
    order.toSet().size == order.size && order.toSet() == current.map { it.id }.toSet()

internal fun computePolicyGroupReorderPlan(
    currentIds: List<Long>,
    orderedIds: List<Long>,
): Pair<List<Long>, Boolean>? {
    if (currentIds.size < 2 || orderedIds.isEmpty()) return null
    val currentSet = currentIds.toHashSet()
    val distinctInput = orderedIds.distinct()
    if (distinctInput.size != orderedIds.size || distinctInput.any { it !in currentSet }) {
        return null
    }
    val remaining = currentIds.filterNot { it in distinctInput }
    val finalOrder = distinctInput + remaining
    if (finalOrder == currentIds) return null
    return finalOrder to (currentIds.firstOrNull() != finalOrder.firstOrNull())
}

internal fun List<OutboundGroupSnapshot>.smartTagsToRemove(deleted: Set<Long>): List<String> =
    firstOrNull { it.type == "smart" }?.all.orEmpty().filter { parseNodeRefId(it) in deleted }

internal fun parseNodeRefId(raw: String): Long? {
    val ref = raw.trim()
    return when {
        ref.startsWith("node:", ignoreCase = true) -> ref.substring(5).trim().toLongOrNull()
        ref.startsWith("node_", ignoreCase = true) -> ref.substring(5).trim().toLongOrNull()
        ref.startsWith("chain:", ignoreCase = true) -> ref.substring(6).trim().toLongOrNull()
        else -> null
    }?.takeIf { it > 0L }
}

internal fun collectTransitiveNodeRefs(
    rootIds: Collection<Long>,
    configById: (Long) -> ProxyConfig?,
): Pair<Set<Long>, Set<String>> {
    val visitedNodes = LinkedHashSet<Long>()
    val referencedPolicies = LinkedHashSet<String>()
    val queue = ArrayDeque<Long>()
    for (id in rootIds) {
        if (id > 0L && visitedNodes.add(id)) queue.addLast(id)
    }
    fun visitRef(raw: String) {
        val ref = raw.trim()
        if (ref.isEmpty()) return
        if (ref.startsWith("pg:", ignoreCase = true)) {
            val tag = ref.substring(3).trim()
            if (tag.isNotEmpty()) referencedPolicies.add(tag)
            return
        }
        val id = parseNodeRefId(ref) ?: return
        if (visitedNodes.add(id)) queue.addLast(id)
    }
    while (queue.isNotEmpty()) {
        val cur = queue.removeFirst()
        val cfg = configById(cur) ?: continue
        if (cfg.detourRef.isNotBlank()) visitRef(cfg.detourRef)
        for (hop in cfg.chainHops) visitRef(hop)
    }
    return visitedNodes to referencedPolicies
}

internal fun nodeRemovalAffectsActiveRuntime(
    removedIds: Set<Long>,
    settings: AppSettings,
    activeConfig: ProxyConfig?,
    effectiveRules: List<RoutingRuleEntity>,
    defaultFinalOutbound: String,
    configById: ((Long) -> ProxyConfig?)? = null,
    policyGroupAffected: (String) -> Boolean = { true },
    hasChainedOutbound: (Long) -> Boolean = { false },
): Boolean {
    if (removedIds.isEmpty() || settings.outboundMode == OutboundMode.DIRECT) return false
    if (settings.selectedProfileId in removedIds) return true
    if (settings.policyGroupsEnabled && policyGroupAffected("*")) return true

    fun nodeOrClosureAffected(rootId: Long, knownConfig: ProxyConfig? = null): Boolean {
        if (rootId in removedIds) return true
        if (configById != null) {
            val (nodes, pgTags) = collectTransitiveNodeRefs(listOf(rootId)) { id ->
                if (id == rootId && knownConfig != null) knownConfig else configById(id)
            }
            if (nodes.any { it in removedIds }) return true
            if (pgTags.any(policyGroupAffected)) return true
            return false
        }
        if (knownConfig != null && (knownConfig.protocol == ProxyProtocol.CHAIN || knownConfig.detourRef.isNotBlank())) {
            val refs = buildList {
                if (knownConfig.detourRef.isNotBlank()) add(knownConfig.detourRef)
                addAll(knownConfig.chainHops)
            }
            if (refs.any { ref ->
                    val trimmed = ref.trim()
                    if (trimmed.startsWith("pg:", ignoreCase = true)) {
                        policyGroupAffected(trimmed.substring(3).trim())
                    } else {
                        parseNodeRefId(trimmed)?.let { it in removedIds || hasChainedOutbound(it) } == true
                    }
                }
            ) {
                return true
            }
            return refs.isEmpty()
        }
        return hasChainedOutbound(rootId)
    }

    if (activeConfig != null && (activeConfig.protocol == ProxyProtocol.CHAIN || activeConfig.detourRef.isNotBlank())) {
        if (nodeOrClosureAffected(settings.selectedProfileId, activeConfig)) return true
    }

    fun refAffected(raw: String): Boolean {
        val ref = raw.trim()
        if (ref.startsWith("pg:", ignoreCase = true)) {
            return settings.policyGroupsEnabled && policyGroupAffected(ref.substring(3).trim())
        }
        val id = parseNodeRefId(ref) ?: return false
        return nodeOrClosureAffected(id)
    }
    if (settings.outboundMode == OutboundMode.RULE) {
        if (refAffected(defaultFinalOutbound)) return true
        if (effectiveRules.any { it.enabled && refAffected(it.outbound) }) return true
    }
    return false
}

private fun PolicyGroupDto.directlyIncludesProfile(
    profileId: Long,
    groupId: Long,
    activeGroupId: Long,
): Boolean {
    val scopeGroupId = if (originGroupId > 0L) originGroupId else activeGroupId
    if (includeAllNodes && sourceGroupIds.isEmpty()) return true
    if (groupId > 0L && (groupId in sourceGroupIds || (-1L in sourceGroupIds && groupId == scopeGroupId))) {
        return true
    }
    if (profileId > 0L) {
        if (parseNodeRefId(selected) == profileId) return true
        if (memberRefs.any { parseNodeRefId(it) == profileId }) return true
    }
    return false
}

private fun extractPolicyRefTag(raw: String, knownTags: Set<String>): String? {
    val ref = raw.trim()
    if (ref.isEmpty()) return null
    if (ref.startsWith("pg:", ignoreCase = true)) {
        return ref.substring(3).trim().takeIf { it.isNotEmpty() }
    }
    if (ref.equals("direct", ignoreCase = true) ||
        ref.equals("block", ignoreCase = true) ||
        ref.equals("reject", ignoreCase = true) ||
        ref.equals("proxy", ignoreCase = true) ||
        parseNodeRefId(ref) != null
    ) {
        return null
    }
    return ref.takeIf { it in knownTags }
}

private fun expandRuntimeClosure(
    seedNodeIds: Collection<Long>,
    seedPolicies: Collection<PolicyGroupDto>,
    seedPgTags: Collection<String>,
    activeGroupId: Long,
    profilesById: Map<Long, ProxyProfileEntity>,
    allPolicyGroups: List<PolicyGroupDto>,
    configById: (Long) -> ProxyConfig?,
): Pair<Set<Long>, Set<PolicyGroupDto>> {
    val knownTags = allPolicyGroups.mapTo(HashSet(allPolicyGroups.size)) { it.tag }
    val policiesByTag = allPolicyGroups.groupBy { it.tag }
    val visitedNodes = LinkedHashSet<Long>()
    val pendingNodes = ArrayDeque<Long>()
    val visitedPolicyKeys = HashSet<Pair<Long, String>>()
    val visitedPolicies = LinkedHashSet<PolicyGroupDto>()
    val pendingPolicies = ArrayDeque<PolicyGroupDto>()

    fun enqueueNode(id: Long) {
        if (id > 0L && visitedNodes.add(id)) pendingNodes.addLast(id)
    }

    fun enqueuePolicy(pg: PolicyGroupDto) {
        val key = pg.originGroupId to pg.tag
        if (visitedPolicyKeys.add(key)) {
            visitedPolicies.add(pg)
            pendingPolicies.addLast(pg)
        }
    }

    fun enqueuePolicyTag(tag: String) {
        policiesByTag[tag]?.forEach(::enqueuePolicy)
    }

    seedNodeIds.forEach(::enqueueNode)
    seedPolicies.forEach(::enqueuePolicy)
    seedPgTags.forEach(::enqueuePolicyTag)

    while (pendingNodes.isNotEmpty() || pendingPolicies.isNotEmpty()) {
        if (pendingNodes.isNotEmpty()) {
            val batch = ArrayList<Long>(pendingNodes.size)
            while (pendingNodes.isNotEmpty()) batch.add(pendingNodes.removeFirst())
            val (nodes, pgTags) = collectTransitiveNodeRefs(batch, configById)
            for (nid in nodes) visitedNodes.add(nid)
            for (tag in pgTags) enqueuePolicyTag(tag)
        }
        while (pendingPolicies.isNotEmpty()) {
            val pg = pendingPolicies.removeFirst()
            parseNodeRefId(pg.selected)?.let(::enqueueNode)
            extractPolicyRefTag(pg.selected, knownTags)?.let(::enqueuePolicyTag)
            for (ref in pg.memberRefs) {
                parseNodeRefId(ref)?.let(::enqueueNode)
                extractPolicyRefTag(ref, knownTags)?.let(::enqueuePolicyTag)
            }
            if (pg.includeAllNodes || pg.sourceGroupIds.isNotEmpty()) {
                val scopeGroupId = if (pg.originGroupId > 0L) pg.originGroupId else activeGroupId
                val allGroups = pg.includeAllNodes && pg.sourceGroupIds.isEmpty()
                for ((pid, prof) in profilesById) {
                    if (allGroups ||
                        prof.groupId in pg.sourceGroupIds ||
                        (-1L in pg.sourceGroupIds && scopeGroupId > 0L && prof.groupId == scopeGroupId)
                    ) {
                        enqueueNode(pid)
                    }
                }
            }
        }
    }
    return visitedNodes to visitedPolicies
}

internal data class NodeRemovalReloadDecision(
    val needsReload: Boolean,
    val smartPruneTags: List<String> = emptyList(),
)

internal fun evaluateNodeRemovalReload(
    removedIds: Set<Long>,
    cur: AppSettings,
    nextSettings: AppSettings,
    activeBefore: ProxyProfileEntity?,
    beforeById: Map<Long, ProxyProfileEntity>,
    beforeConfigs: Map<Long, ProxyConfig?>,
    activeGroupBefore: Long,
    liveGroups: List<OutboundGroupSnapshot>,
    repairedActivePolicyOrigin: Boolean,
    activePolicyGroups: List<PolicyGroupDto>,
    allPolicyGroups: List<PolicyGroupDto>,
    effectiveRules: List<RoutingRuleEntity>,
    defaultFinalOutbound: String,
): NodeRemovalReloadDecision {
    if (removedIds.isEmpty() || cur.outboundMode == OutboundMode.DIRECT) {
        return NodeRemovalReloadDecision(needsReload = false)
    }
    if (
        cur.selectedProfileId in removedIds ||
        nextSettings.selectedProfileId != cur.selectedProfileId ||
        nextSettings.smartMode != cur.smartMode
    ) {
        return NodeRemovalReloadDecision(needsReload = true)
    }

    val liveActiveNodeIds = buildSet<Long> {
        for (g in liveGroups) {
            parseNodeRefId(g.selected)?.let(::add)
            parseNodeRefId(g.resolved)?.let(::add)
            g.chain.forEach { tag -> parseNodeRefId(tag)?.let(::add) }
            // Automatic groups can select an idle member without a UI action.
            if (g.type == "urltest" || g.type == "fallback") {
                g.all.mapNotNullTo(this, ::parseNodeRefId)
            } else if (g.type == "smart") {
                // Prune deleted leaves, but reload if a surviving leaf lost its detour.
                g.all.mapNotNull(::parseNodeRefId).filterTo(this) { it !in removedIds }
            }
        }
    }
    val (liveClosureIds, liveClosurePgTags) = if (liveActiveNodeIds.isNotEmpty()) {
        collectTransitiveNodeRefs(liveActiveNodeIds) { beforeConfigs[it] }
    } else {
        emptySet<Long>() to emptySet()
    }
    if (removedIds.any { it in liveClosureIds }) {
        return NodeRemovalReloadDecision(needsReload = true)
    }

    val allRemovedTimedOut = removedIds.all { beforeById[it]?.latencyMs == 0 }
    val liveByTag = liveGroups.associateBy { it.tag }

    fun isPolicyGroupAffectedByRemoval(pgTag: String): Boolean {
        val live = liveByTag[pgTag]
        if (live != null) {
            val activeIds = buildSet<Long> {
                parseNodeRefId(live.selected)?.let(::add)
                parseNodeRefId(live.resolved)?.let(::add)
                live.chain.forEach { parseNodeRefId(it)?.let(::add) }
                if (live.type == "urltest" || live.type == "fallback") {
                    live.all.mapNotNullTo(this, ::parseNodeRefId)
                }
            }
            val (closure, _) = collectTransitiveNodeRefs(activeIds) { beforeConfigs[it] }
            return removedIds.any { it in closure }
        }
        if (cur.policyGroupsEnabled) return false
        if (allPolicyGroups.isEmpty()) return !allRemovedTimedOut
        val (pgNodes, _) = expandRuntimeClosure(
            seedNodeIds = emptyList(),
            seedPolicies = emptyList(),
            seedPgTags = listOf(pgTag),
            activeGroupId = activeGroupBefore,
            profilesById = beforeById,
            allPolicyGroups = allPolicyGroups,
            configById = { beforeConfigs[it] },
        )
        return removedIds.any { it in pgNodes }
    }

    if (liveClosurePgTags.any(::isPolicyGroupAffectedByRemoval)) {
        return NodeRemovalReloadDecision(needsReload = true)
    }

    // Check RULE-mode routing rules & defaultFinalOutbound (and Node Mode active chain closure)
    // BEFORE Policy Group / Smart Mode branching so explicit node:<id> rule targets and their
    // transitive detour/chain hops always trigger reload across all outbound selector modes.
    val activeRuleOrNodeAffected = nodeRemovalAffectsActiveRuntime(
        removedIds = removedIds,
        settings = cur,
        activeConfig = if (!cur.policyGroupsEnabled && !cur.smartMode.active) {
            activeBefore?.let { beforeConfigs[it.id] }
        } else {
            null
        },
        effectiveRules = effectiveRules,
        defaultFinalOutbound = defaultFinalOutbound,
        configById = { beforeConfigs[it] },
        policyGroupAffected = { pgTag ->
            if (pgTag == "*") false else isPolicyGroupAffectedByRemoval(pgTag)
        },
    )
    if (activeRuleOrNodeAffected) {
        return NodeRemovalReloadDecision(needsReload = true)
    }

    if (cur.policyGroupsEnabled) {
        if (repairedActivePolicyOrigin) {
            return NodeRemovalReloadDecision(needsReload = true)
        }
        if (allRemovedTimedOut && !cur.externalController.enabled) {
            // A stale manual selector click is checked against Room before selection.
            return NodeRemovalReloadDecision(needsReload = false)
        }
        // Non-timed-out deletion (or Clash External Controller enabled): reload if a removed node
        // belonged to active policy scope, live runtime groups, or their transitive detour/chain closure.
        val liveAllIds = buildSet<Long> {
            for (g in liveGroups) {
                g.all.mapNotNullTo(this, ::parseNodeRefId)
            }
        }
        val (scopeNodes, scopePolicies) = expandRuntimeClosure(
            seedNodeIds = liveAllIds,
            seedPolicies = activePolicyGroups,
            seedPgTags = emptyList(),
            activeGroupId = activeGroupBefore,
            profilesById = beforeById,
            allPolicyGroups = allPolicyGroups.ifEmpty { activePolicyGroups },
            configById = { beforeConfigs[it] },
        )
        val affectsPolicyScope = removedIds.any { id ->
            id in scopeNodes || scopePolicies.any { pg ->
                pg.directlyIncludesProfile(id, beforeById[id]?.groupId ?: -1L, activeGroupBefore)
            }
        }
        return NodeRemovalReloadDecision(needsReload = affectsPolicyScope)
    }

    if (cur.smartMode.active) {
        val prune = liveGroups.smartTagsToRemove(removedIds)
        return if (cur.externalController.enabled && prune.isNotEmpty()) {
            NodeRemovalReloadDecision(needsReload = true)
        } else {
            NodeRemovalReloadDecision(needsReload = false, smartPruneTags = prune)
        }
    }

    return NodeRemovalReloadDecision(needsReload = false)
}

internal fun profileSaveAffectsActiveRuntime(
    savedId: Long,
    targetGroupId: Long,
    configChanged: Boolean,
    nameChanged: Boolean,
    settings: AppSettings,
    activeGroupId: Long,
    allProfiles: List<ProxyProfileEntity>,
    activePolicyGroups: List<PolicyGroupDto>,
    allPolicyGroups: List<PolicyGroupDto>,
    effectiveRules: List<RoutingRuleEntity>,
    defaultFinalOutbound: String,
    configById: (Long) -> ProxyConfig?,
): Boolean {
    if (settings.outboundMode == OutboundMode.DIRECT || (!configChanged && !nameChanged)) {
        return false
    }
    val profilesById = allProfiles.associateBy { it.id }
    val seedNodeIds = LinkedHashSet<Long>()
    val seedPolicies = LinkedHashSet<PolicyGroupDto>()
    val seedPgTags = LinkedHashSet<String>()

    val smartGroupId = settings.smartMode.activeGroupId.takeIf {
        settings.smartMode.forGroup(it, settings.policyGroupsEnabled) != null
    } ?: -1L

    if (settings.policyGroupsEnabled) {
        seedPolicies.addAll(activePolicyGroups)
        if (activePolicyGroups.isEmpty() && settings.selectedProfileId > 0L) {
            seedNodeIds.add(settings.selectedProfileId)
        }
        if (settings.overrideJson.isNotBlank()) {
            runCatching {
                forEachOverrideNode(settings.overrideJson) { seedNodeIds.add(it) }
            }
        }
    } else if (smartGroupId > 0L) {
        for (p in allProfiles) {
            if (p.groupId == smartGroupId) seedNodeIds.add(p.id)
        }
    } else if (settings.selectedProfileId > 0L) {
        seedNodeIds.add(settings.selectedProfileId)
    }

    if (settings.outboundMode == OutboundMode.RULE) {
        fun addRuleTarget(raw: String) {
            val ref = raw.trim()
            if (ref.isEmpty()) return
            parseNodeRefId(ref)?.let { seedNodeIds.add(it); return }
            if (settings.policyGroupsEnabled && ref.startsWith("pg:", ignoreCase = true)) {
                ref.substring(3).trim().takeIf { it.isNotEmpty() }?.let(seedPgTags::add)
            }
        }
        addRuleTarget(defaultFinalOutbound)
        for (r in effectiveRules) {
            if (r.enabled) addRuleTarget(r.outbound)
        }
    }

    val (visitedNodes, visitedPolicies) = expandRuntimeClosure(
        seedNodeIds = seedNodeIds,
        seedPolicies = seedPolicies,
        seedPgTags = seedPgTags,
        activeGroupId = activeGroupId,
        profilesById = profilesById,
        allPolicyGroups = allPolicyGroups.ifEmpty { activePolicyGroups },
        configById = configById,
    )

    val matchingPolicies = visitedPolicies.filter { pg ->
        pg.directlyIncludesProfile(savedId, targetGroupId, activeGroupId)
    }
    val inActiveSmart = settings.smartMode.forGroup(targetGroupId, settings.policyGroupsEnabled) != null
    val inActiveClosure = (savedId > 0L && savedId in visitedNodes) || matchingPolicies.isNotEmpty() || inActiveSmart
    if (configChanged) {
        return inActiveClosure
    }
    val policyUsesNameRegex = matchingPolicies.any {
        it.includeRegex.isNotBlank() || it.excludeRegex.isNotBlank()
    }
    val smartUsesNameFilter = inActiveSmart && (
        settings.smartMode.excludeInfoNodes ||
            settings.smartMode.includeRegex.isNotBlank() ||
            settings.smartMode.excludeRegex.isNotBlank() ||
            settings.smartMode.priorityRules.isNotBlank()
        )
    return (settings.externalController.enabled && inActiveClosure) || policyUsesNameRegex || smartUsesNameFilter
}

private val SMART_INFO_EXCLUDE_REGEX =
    Regex("(?i)剩余|流量|到期|过期|重置|官网|网址|订阅|通知|公告|客服|群组|expire|traffic|reset")

internal fun compileSmartFilterRegexForJvm(pattern: String): Regex? {
    if (pattern.isEmpty()) return null
    val (re, _) = HacBoxRepository.compileGoRe2ForJvm(pattern)
    if (re != null) return re
    if (("(?=" in pattern || "(?!" in pattern) && "(?<=" !in pattern && "(?<!" !in pattern) {
        return runCatching { Regex(pattern) }.getOrNull()
    }
    return null
}

internal fun evaluateSmartCandidatesOrNull(
    mode: SmartModeSettings,
    profiles: List<ProxyProfileEntity>,
    nativeEvaluator: (SmartModeSettings, List<ProxyProfileEntity>) -> List<ProxyProfileEntity> =
        com.hacrubin.hacbox.service.CoreBridge::smartCandidates,
): List<ProxyProfileEntity>? {
    if (profiles.isEmpty()) return emptyList()
    return try {
        nativeEvaluator(mode, profiles)
    } catch (_: LinkageError) {
        val includeRe = if (mode.includeRegex.isEmpty()) null else compileSmartFilterRegexForJvm(mode.includeRegex) ?: return null
        val excludeRe = if (mode.excludeRegex.isEmpty()) null else compileSmartFilterRegexForJvm(mode.excludeRegex) ?: return null
        val manualExcludes = mode.excludedNodeNames.mapNotNullTo(HashSet()) { it.trim().takeIf(String::isNotEmpty) }
        profiles.filter { p ->
            !p.protocol.equals("CUSTOM", ignoreCase = true) &&
                !p.protocol.equals("SHADOWTLS", ignoreCase = true) &&
                (!mode.excludeInfoNodes || !SMART_INFO_EXCLUDE_REGEX.containsMatchIn(p.name)) &&
                p.name.trim() !in manualExcludes &&
                (includeRe == null || includeRe.containsMatchIn(p.name)) &&
                (excludeRe == null || !excludeRe.containsMatchIn(p.name))
        }
    } catch (_: Throwable) {
        null
    }
}

private fun compileSmartPriorityMatchers(rules: String): List<Regex> {
    if (rules.isBlank()) return emptyList()
    return buildList {
        for (raw in rules.split(';')) {
            val k = raw.lastIndexOf(':')
            if (k < 1) continue
            val pattern = raw.substring(0, k).trim()
            val mult = raw.substring(k + 1).trim().toDoubleOrNull() ?: continue
            if (pattern.isEmpty() || !mult.isFinite()) continue
            val re = compileSmartFilterRegexForJvm("(?i)$pattern") ?: continue
            add(re)
        }
    }
}

internal fun smartModeDedupSignatures(
    mode: SmartModeSettings,
    profiles: List<ProxyProfileEntity>,
    nativeEvaluator: (SmartModeSettings, List<ProxyProfileEntity>) -> List<ProxyProfileEntity> =
        com.hacrubin.hacbox.service.CoreBridge::smartCandidates,
): Map<Long, String> {
    if ((!mode.enabled && !mode.active) || profiles.isEmpty()) return emptyMap()
    val out = LinkedHashMap<Long, String>(profiles.size)
    for ((gid, groupProfiles) in profiles.groupBy { it.groupId }) {
        val eff = mode.effectiveForGroup(gid)
        val eligible = evaluateSmartCandidatesOrNull(eff, groupProfiles, nativeEvaluator)
        if (eligible == null) {
            groupProfiles.forEach { out[it.id] = "|smart:raw=${it.name}" }
            continue
        }
        val eligibleIds = eligible.mapTo(HashSet(eligible.size)) { it.id }
        val priorityMatchers = compileSmartPriorityMatchers(eff.priorityRules)
        for (p in groupProfiles) {
            val eligPart = if (p.id in eligibleIds) "|smart:1" else "|smart:0"
            val priPart = if (priorityMatchers.isEmpty()) {
                ""
            } else {
                val matchedIdx = priorityMatchers.indexOfFirst { it.containsMatchIn(p.name) }
                "|smart_pri:$matchedIdx"
            }
            out[p.id] = "$eligPart$priPart"
        }
    }
    return out
}

internal fun resolvePostDedupSmartMode(
    curSmartMode: SmartModeSettings,
    nextGroupId: Long,
    nextSelectedId: Long,
    remainingProfiles: List<ProxyProfileEntity>,
    nativeEvaluator: (SmartModeSettings, List<ProxyProfileEntity>) -> List<ProxyProfileEntity> =
        com.hacrubin.hacbox.service.CoreBridge::smartCandidates,
): SmartModeSettings {
    if (!curSmartMode.active) return curSmartMode
    if (nextGroupId != curSmartMode.activeGroupId || nextSelectedId <= 0L) {
        return curSmartMode.deselect()
    }
    val inActiveGroup = remainingProfiles.filter { it.groupId == curSmartMode.activeGroupId }
    val eff = curSmartMode.effectiveForGroup(curSmartMode.activeGroupId)
    val surviving = evaluateSmartCandidatesOrNull(eff, inActiveGroup, nativeEvaluator)
    return if (surviving.isNullOrEmpty()) curSmartMode.deselect() else curSmartMode
}

internal fun injectedNodeIds(raw: String, tag: String, type: String): Set<Long> {
    val root = overrideObject(raw) ?: return emptySet()
    if ((root["enabled"] as? JsonPrimitive)?.booleanOrNull != true) return emptySet()
    val groups = root["appendNodeGroups"] as? JsonArray ?: return emptySet()
    return buildSet {
        for (entry in groups) {
            val group = entry as? JsonObject ?: continue
            val target = (group["targetGroupTag"] as? JsonPrimitive)?.content?.trim()
            if (target != tag && !(target == "*" && type.equals("selector", true))) continue
            for (item in group["memberRefs"] as? JsonArray ?: continue) {
                val ref = (item as? JsonPrimitive)?.content?.trim() ?: continue
                if (ref.startsWith("node:")) ref.substring(5).toLongOrNull()?.takeIf { it > 0 }?.let(::add)
            }
        }
    }
}

internal fun ParsedFullRuleDto.toImportedRule(groupId: Long, idx: Int, target: String): RoutingRuleEntity =
    RoutingRuleEntity(
        name = this.name.ifBlank { "Rule ${idx + 1}" },
        enabled = this.enabled,
        orderIndex = idx,
        domains = this.domains,
        domainSuffixes = this.domainSuffixes,
        domainKeywords = this.domainKeywords,
        domainRegexes = this.domainRegexes,
        sourceIpCidrs = this.sourceIpCidrs,
        protocols = this.protocols,
        invert = this.invert,
        processNames = this.processNames.takeUnless { it == this.packages }.orEmpty(),
        processPaths = this.processPaths,
        processPathRegexes = this.processPathRegexes,
        ipCidrs = this.ipCidrs,
        ports = this.ports,
        packages = this.packages,
        network = this.network,
        outbound = target,
        ruleSets = this.ruleSets,
        originGroupId = groupId,
        profileId = RoutingProfileEntity.DEFAULT_ID,
    )

// Match subscription rules by semantic content and occurrence, not database ID.
// Reinsert local rules at their previous anchors, never blindly promote to the top.
internal fun mergeSubscriptionRules(
    old: List<RoutingRuleEntity>,
    incoming: List<RoutingRuleEntity>,
): List<RoutingRuleEntity> {
    fun key(rule: RoutingRuleEntity) = rule.copy(
        id = 0, name = "", enabled = false, orderIndex = 0, profileId = "", originGroupId = 0,
    )
    val positions = mutableMapOf<RoutingRuleEntity, ArrayDeque<Int>>()
    incoming.forEachIndexed { i, rule -> positions.getOrPut(key(rule)) { ArrayDeque() }.addLast(i + 1) }
    val slots = mutableMapOf<Int, MutableList<RoutingRuleEntity>>()
    var anchor = 0
    var sawImported = false
    for (rule in old.sortedWith(compareBy({ it.orderIndex }, { it.id }))) {
        if (rule.profileId == RoutingRuleEntity.USER_SUB_OVERRIDE_PROFILE_ID) {
            val pos = if (anchor == 0 && sawImported) incoming.size else anchor
            slots.getOrPut(pos) { mutableListOf() }.add(rule)
        } else {
            sawImported = true
            positions[key(rule)]?.removeFirstOrNull()?.let { anchor = it }
        }
    }
    return buildList {
        addAll(slots[0].orEmpty())
        incoming.forEachIndexed { i, rule ->
            add(rule)
            addAll(slots[i + 1].orEmpty())
        }
    }.mapIndexed { i, rule -> rule.copy(orderIndex = i) }
}

internal fun reservedPolicyTag(tag: String): Boolean {
    val key = tag.trim().lowercase()
    return key in setOf("", "direct", "block", "reject", "tailscale") ||
        key.startsWith("node:") || key.startsWith("pg:") ||
        (key.startsWith("node_") && (key.drop(5).toLongOrNull() ?: 0L) > 0L)
}

internal fun canonicalPolicyMembers(refs: List<String>): List<String> =
    refs.mapNotNull { raw ->
        val ref = raw.trim()
        if (ref.isEmpty()) return@mapNotNull null
        when (ref.lowercase()) {
            "direct" -> "direct"
            "reject", "block" -> "block"
            else -> ref
        }
    }.distinct()

internal fun String.referencesPolicy(tag: String): Boolean {
    val ref = trim()
    return tag.isNotBlank() && (ref == "pg:$tag" ||
        (ref == tag && !ref.equals("proxy", true) && !reservedPolicyTag(ref)))
}

internal fun String.boundToPolicy(tag: String, primary: Boolean): Boolean =
    tag.isNotBlank() && (referencesPolicy(tag) || (primary && trim().equals("proxy", true)))

data class PolicyRuleEdit(
    val expectedOutbound: String,
    val bind: Boolean,
    val wasPrimary: Boolean,
    val oldTag: String,
)

internal fun policyRuleEdits(
    rules: List<RoutingRuleEntity>,
    oldTag: String,
    primary: Boolean,
    selectedIds: Set<Long>,
): Map<Long, PolicyRuleEdit> = buildMap {
    for (rule in rules) {
        val bind = rule.id in selectedIds
        if (bind != rule.outbound.boundToPolicy(oldTag, primary)) {
            put(rule.id, PolicyRuleEdit(rule.outbound, bind, primary, oldTag))
        }
    }
}

internal fun PolicyRuleEdit.resolve(current: String, previousTag: String?, tag: String, primary: Boolean): String {
    require(current == expectedOutbound && oldTag == previousTag.orEmpty() &&
        (previousTag == null || wasPrimary == primary) && current.boundToPolicy(oldTag, primary) != bind
    ) { "Rule binding changed. Reopen the policy editor." }
    return when {
        !bind -> if (primary) "direct" else "proxy"
        primary && current.trim().equals("proxy", true) -> current
        else -> "pg:$tag"
    }
}
