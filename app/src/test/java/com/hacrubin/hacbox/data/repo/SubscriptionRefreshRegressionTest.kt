package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.OutboundMode
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.ProxyConfig
import com.hacrubin.hacbox.data.model.ProxyProtocol
import com.hacrubin.hacbox.data.parser.ParsedProxy
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SubscriptionRefreshRegressionTest {
    private val json = Json { ignoreUnknownKeys = true; encodeDefaults = true }

    private fun decode(entity: ProxyProfileEntity): ProxyConfig? =
        runCatching { json.decodeFromString<ProxyConfig>(entity.configJson) }.getOrNull()

    private fun entity(
        id: Long,
        groupId: Long = 1L,
        name: String,
        cfg: ProxyConfig,
        latencyMs: Int = 42,
    ): ProxyProfileEntity = ProxyProfileEntity(
        id = id,
        groupId = groupId,
        name = name,
        protocol = cfg.protocol.name,
        server = cfg.server,
        serverPort = cfg.serverPort,
        configJson = json.encodeToString(cfg),
        latencyMs = latencyMs,
        uplinkBytes = 1024L,
        downlinkBytes = 2048L,
    )

    @Test
    fun unchangedNodesOnlyRefreshSkipsReplacementAndReload() {
        val cfgA = ProxyConfig(protocol = ProxyProtocol.VLESS, server = "hk.example.com", serverPort = 443, uuid = "u-1")
        val cfgB = ProxyConfig(protocol = ProxyProtocol.TROJAN, server = "jp.example.com", serverPort = 8443, password = "p-2")
        val existing = listOf(
            entity(id = 5692L, name = "HK-01", cfg = cfgA, latencyMs = 35),
            entity(id = 5680L, name = "JP-01", cfg = cfgB.copy(detourRef = "node:5692"), latencyMs = 58),
        )
        val incomingSame = listOf(
            ParsedProxy(name = "HK-01", config = cfgA),
            ParsedProxy(name = "JP-01", config = cfgB, dialerProxyName = "HK-01", dialerProxyIndex = 0),
        )

        assertTrue(HacBoxRepository.importedNodesEqual(existing, incomingSame, ::decode))

        // Unchanged refresh preserves existing IDs and never triggers a core reload.
        val settings = AppSettings(
            selectedProfileId = 5692L,
            selectedGroupId = 1L,
            policyGroupsEnabled = true,
            outboundMode = OutboundMode.RULE,
        )
        val reload = HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
            settings = settings,
            refreshedGroupId = 1L,
            activeGroupId = 1L,
            nodesReplaced = false,
            fullConfigArtifactsChanged = false,
            activeChainOrDetourAffected = false,
            prevSelectedWasInThisGroup = true,
            prevSelectedEntity = existing[0],
            matchedSelected = existing[0],
            oldGroupIdSet = emptySet(),
            activePolicyGroups = listOf(PolicyGroupDto(tag = "主选择", includeAllNodes = true)),
        )
        assertFalse(reload)

        // Mutating server, name, order, or detour breaks equality so replacement runs.
        assertFalse(
            HacBoxRepository.importedNodesEqual(
                existing,
                listOf(
                    ParsedProxy(name = "HK-01", config = cfgA.copy(serverPort = 8443)),
                    ParsedProxy(name = "JP-01", config = cfgB, dialerProxyName = "HK-01", dialerProxyIndex = 0),
                ),
                ::decode,
            ),
        )
        assertFalse(
            HacBoxRepository.importedNodesEqual(
                existing,
                listOf(
                    ParsedProxy(name = "HK-01-Renamed", config = cfgA),
                    ParsedProxy(name = "JP-01", config = cfgB, dialerProxyName = "HK-01", dialerProxyIndex = 0),
                ),
                ::decode,
            ),
        )
        assertFalse(
            HacBoxRepository.importedNodesEqual(
                existing,
                listOf(ParsedProxy(name = "HK-01", config = cfgA)),
                ::decode,
            ),
        )
    }

    @Test
    fun fullConfigArtifactsEqualDetectsPolicyRuleHostAndFinalChanges() {
        val pg = PolicyGroupDto(
            id = 10L,
            tag = "Proxy",
            type = "selector",
            selected = "node:5692",
            memberRefs = listOf("node:5692", "direct"),
            sourceGroupIds = listOf(1L),
            includeAllNodes = true,
            originGroupId = 1L,
        )
        val rule = RoutingRuleEntity(
            id = 99L,
            name = "CN",
            orderIndex = 0,
            domainSuffixes = "cn",
            outbound = "direct",
            originGroupId = 1L,
            profileId = "default",
        )

        // Ignores local id / selected / orderIndex / profileId differences.
        assertTrue(
            HacBoxRepository.fullConfigArtifactsEqual(
                existingPGs = listOf(pg),
                incomingPGs = listOf(pg.copy(id = 0L, selected = "", orderIndex = 5)),
                existingRules = listOf(rule),
                incomingRules = listOf(rule.copy(id = 0L, orderIndex = 7, profileId = "")),
                existingHosts = """{"a.test":["1.1.1.1"]}""",
                incomingHosts = """{"a.test":["1.1.1.1"]}""",
                existingFinal = "pg:Proxy",
                incomingFinal = "pg:Proxy",
            ),
        )

        // Detects rule change.
        assertFalse(
            HacBoxRepository.fullConfigArtifactsEqual(
                existingPGs = listOf(pg),
                incomingPGs = listOf(pg.copy(id = 0L, selected = "")),
                existingRules = listOf(rule),
                incomingRules = listOf(rule.copy(id = 0L, outbound = "block")),
                existingHosts = "",
                incomingHosts = "",
                existingFinal = "pg:Proxy",
                incomingFinal = "pg:Proxy",
            ),
        )

        // Detects finalOutbound change.
        assertFalse(
            HacBoxRepository.fullConfigArtifactsEqual(
                existingPGs = listOf(pg),
                incomingPGs = listOf(pg.copy(id = 0L, selected = "")),
                existingRules = listOf(rule),
                incomingRules = listOf(rule.copy(id = 0L)),
                existingHosts = "",
                incomingHosts = "",
                existingFinal = "pg:Proxy",
                incomingFinal = "direct",
            ),
        )
    }

    @Test
    fun changedRefreshInPolicyGroupModeAlwaysReloadsActiveScope() {
        val cfg = ProxyConfig(protocol = ProxyProtocol.VLESS, server = "own.example.com", serverPort = 443, uuid = "u-own")
        val oldSelected = entity(id = 5692L, groupId = 1L, name = "own-1", cfg = cfg)
        val newSelected = entity(id = 5701L, groupId = 1L, name = "own-1", cfg = cfg) // identical configJson, new Room ID
        val settings = AppSettings(
            selectedProfileId = 5692L,
            selectedGroupId = 1L,
            policyGroupsEnabled = true,
            outboundMode = OutboundMode.RULE,
        )

        // 1. Active group refreshed with ID churn even though selected node's configJson didn't change.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings,
                refreshedGroupId = 1L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = true,
                prevSelectedEntity = oldSelected,
                matchedSelected = newSelected,
                oldGroupIdSet = setOf(5692L, 5680L, 5688L),
                activePolicyGroups = listOf(PolicyGroupDto(tag = "主选择", includeAllNodes = true, sourceGroupIds = listOf(-1L))),
            ),
        )

        // 2. Non-selected subscription (group 2) referenced by a global includeAllNodes policy group.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings,
                refreshedGroupId = 2L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = oldSelected,
                matchedSelected = null,
                oldGroupIdSet = setOf(8001L, 8002L),
                activePolicyGroups = listOf(PolicyGroupDto(tag = "GlobalAll", includeAllNodes = true, sourceGroupIds = emptyList())),
            ),
        )

        // 3. Non-selected subscription referenced explicitly by sourceGroupIds.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings,
                refreshedGroupId = 2L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = oldSelected,
                matchedSelected = null,
                oldGroupIdSet = setOf(8001L),
                activePolicyGroups = listOf(PolicyGroupDto(tag = "Sub2Only", includeAllNodes = true, sourceGroupIds = listOf(2L))),
            ),
        )

        // 4. Non-selected subscription referenced via explicit memberRefs.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings,
                refreshedGroupId = 2L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = oldSelected,
                matchedSelected = null,
                oldGroupIdSet = setOf(8001L),
                activePolicyGroups = listOf(PolicyGroupDto(tag = "Custom", memberRefs = listOf("node:8001"))),
            ),
        )

        // 5. Non-selected subscription referenced via enabled overrideJson.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings.copy(
                    overrideJson = """{"enabled":true,"appendNodeGroups":[{"targetGroupTag":"*","memberRefs":["node:8001"]}]}""",
                ),
                refreshedGroupId = 2L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = oldSelected,
                matchedSelected = null,
                oldGroupIdSet = setOf(8001L),
                activePolicyGroups = listOf(PolicyGroupDto(tag = "ActiveOnly", includeAllNodes = true, sourceGroupIds = listOf(-1L))),
            ),
        )

        // 6. Completely unrelated subscription outside active policy scope does NOT reload.
        assertFalse(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings,
                refreshedGroupId = 9L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = oldSelected,
                matchedSelected = null,
                oldGroupIdSet = setOf(9001L),
                activePolicyGroups = listOf(PolicyGroupDto(tag = "ActiveOnly", includeAllNodes = true, sourceGroupIds = listOf(-1L))),
            ),
        )
    }

    @Test
    fun nodeModeReloadsWhenSelectedProfileIdChurns() {
        val cfg = ProxyConfig(protocol = ProxyProtocol.VMESS, server = "n.example.com", serverPort = 443, uuid = "u-1")
        val oldSelected = entity(id = 100L, groupId = 1L, name = "Node-A", cfg = cfg)
        val newSelected = entity(id = 200L, groupId = 1L, name = "Node-A", cfg = cfg)
        val settings = AppSettings(
            selectedProfileId = 100L,
            selectedGroupId = 1L,
            policyGroupsEnabled = false,
            outboundMode = OutboundMode.RULE,
        )

        // Even with identical configJson, profile ID churn in Node Mode must trigger reload so
        // live activeProfileId and probeRun identities never point at the deleted old ID.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings,
                refreshedGroupId = 1L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = true,
                prevSelectedEntity = oldSelected,
                matchedSelected = newSelected,
                oldGroupIdSet = setOf(100L),
                activePolicyGroups = emptyList(),
            ),
        )

        // DIRECT mode never triggers a reload.
        assertFalse(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = settings.copy(outboundMode = OutboundMode.DIRECT),
                refreshedGroupId = 1L,
                activeGroupId = 1L,
                nodesReplaced = true,
                fullConfigArtifactsChanged = true,
                activeChainOrDetourAffected = true,
                prevSelectedWasInThisGroup = true,
                prevSelectedEntity = oldSelected,
                matchedSelected = newSelected,
                oldGroupIdSet = setOf(100L),
                activePolicyGroups = emptyList(),
            ),
        )
    }

    @Test
    fun preRemapSnapshotTriggersReloadAfterRoomRowsAreRewrittenToNewIds() = kotlinx.coroutines.runBlocking {
        // Active subscription A (group 1, selected node 101); non-active subscription B (group 2)
        // refreshes old IDs {201, 202} -> new IDs {301, 302}, and remapNodeReferencesLocked +
        // repairDanglingNodePolicySelections rewrite Room rows BEFORE reload evaluation runs.
        val activeSelected = entity(
            id = 101L,
            groupId = 1L,
            name = "SubA-Node",
            cfg = ProxyConfig(protocol = ProxyProtocol.VLESS, server = "a.example.com", serverPort = 443, uuid = "u-a"),
        )
        val oldGroupBIds = setOf(201L, 202L)

        // Case 1: Policy group mode with explicit memberRefs & selected pointing to node:201 in Sub B.
        var roomPolicyGroups = listOf(
            PolicyGroupDto(
                id = 10L,
                tag = "PinnedSubB",
                type = "selector",
                selected = "node:201",
                memberRefs = listOf("node:201", "direct"),
                includeAllNodes = false,
                originGroupId = 0L,
            ),
        )
        val policySettings = AppSettings(
            selectedProfileId = activeSelected.id,
            selectedGroupId = activeSelected.groupId,
            policyGroupsEnabled = true,
            outboundMode = OutboundMode.RULE,
        )
        val (policyPreRemapScope, _) = HacBoxRepository.withPreRemapRefreshScope(
            settings = policySettings,
            activeGroupId = activeSelected.groupId,
            readPolicyGroups = { roomPolicyGroups },
            readRouting = { emptyList<RoutingRuleEntity>() to "proxy" },
        ) {
            // Simulate remapNodeReferencesLocked rewriting Room rows from node:201 -> node:301.
            roomPolicyGroups = roomPolicyGroups.map { pg ->
                pg.copy(
                    selected = "node:301",
                    memberRefs = pg.memberRefs.map { if (it == "node:201") "node:301" else it },
                )
            }
        }
        // Regression proof: querying post-remap Room rows would silently return false (skipping reload!).
        assertFalse(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = policySettings,
                refreshedGroupId = 2L,
                activeGroupId = activeSelected.groupId,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = activeSelected,
                matchedSelected = null,
                oldGroupIdSet = oldGroupBIds,
                activePolicyGroups = roomPolicyGroups,
                activeRoutingRules = emptyList(),
                activeFinalOutbound = "proxy",
            ),
        )
        // With the pre-remap snapshot, reload MUST be triggered.
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = policySettings,
                refreshedGroupId = 2L,
                activeGroupId = policyPreRemapScope.activeGroupId,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = activeSelected,
                matchedSelected = null,
                oldGroupIdSet = oldGroupBIds,
                activePolicyGroups = policyPreRemapScope.activePolicyGroups,
                activeRoutingRules = policyPreRemapScope.activeRoutingRules,
                activeFinalOutbound = policyPreRemapScope.activeFinalOutbound,
            ),
        )

        // Case 2: RULE mode routing rule outbound & finalOutbound referencing node:201 in Sub B.
        var roomRules = listOf(
            RoutingRuleEntity(
                id = 50L,
                name = "PinToSubB",
                enabled = true,
                domains = "pinned.example.com",
                outbound = "node:201",
                originGroupId = 0L,
            ),
        )
        var roomFinalOutbound = "node:202"
        val ruleSettings = AppSettings(
            selectedProfileId = activeSelected.id,
            selectedGroupId = activeSelected.groupId,
            policyGroupsEnabled = false,
            outboundMode = OutboundMode.RULE,
        )
        val (rulePreRemapScope, _) = HacBoxRepository.withPreRemapRefreshScope(
            settings = ruleSettings,
            activeGroupId = activeSelected.groupId,
            readPolicyGroups = { emptyList() },
            readRouting = { roomRules to roomFinalOutbound },
        ) {
            // Simulate remapNodeReferencesLocked rewriting routing_rules.outbound & finalOutbound.
            roomRules = roomRules.map { it.copy(outbound = "node:301") }
            roomFinalOutbound = "node:302"
        }
        // Post-remap rows would miss oldGroupBIds.
        assertFalse(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = ruleSettings,
                refreshedGroupId = 2L,
                activeGroupId = activeSelected.groupId,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = activeSelected,
                matchedSelected = null,
                oldGroupIdSet = oldGroupBIds,
                activePolicyGroups = emptyList(),
                activeRoutingRules = roomRules,
                activeFinalOutbound = roomFinalOutbound,
            ),
        )
        // Pre-remap snapshot catches both rule outbound AND finalOutbound references!
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = ruleSettings,
                refreshedGroupId = 2L,
                activeGroupId = rulePreRemapScope.activeGroupId,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = activeSelected,
                matchedSelected = null,
                oldGroupIdSet = oldGroupBIds,
                activePolicyGroups = rulePreRemapScope.activePolicyGroups,
                activeRoutingRules = rulePreRemapScope.activeRoutingRules,
                activeFinalOutbound = "proxy",
            ),
        )
        assertTrue(
            HacBoxRepository.shouldReloadAfterSubscriptionRefresh(
                settings = ruleSettings,
                refreshedGroupId = 2L,
                activeGroupId = rulePreRemapScope.activeGroupId,
                nodesReplaced = true,
                fullConfigArtifactsChanged = false,
                activeChainOrDetourAffected = false,
                prevSelectedWasInThisGroup = false,
                prevSelectedEntity = activeSelected,
                matchedSelected = null,
                oldGroupIdSet = oldGroupBIds,
                activePolicyGroups = rulePreRemapScope.activePolicyGroups,
                activeRoutingRules = emptyList(),
                activeFinalOutbound = rulePreRemapScope.activeFinalOutbound,
            ),
        )
    }
}
