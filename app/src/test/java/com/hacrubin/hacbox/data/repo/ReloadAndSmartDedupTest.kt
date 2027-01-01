package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.ExternalControllerSettings
import com.hacrubin.hacbox.data.model.OutboundGroupSnapshot
import com.hacrubin.hacbox.data.model.OutboundMode
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.ProxyConfig
import com.hacrubin.hacbox.data.model.ProxyProtocol
import com.hacrubin.hacbox.data.model.SmartModeSettings
import com.hacrubin.hacbox.service.CoreBridge
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ReloadAndSmartDedupTest {
    private fun profile(
        id: Long,
        groupId: Long = 1L,
        name: String = "Node-$id",
        protocol: ProxyProtocol = ProxyProtocol.VLESS,
        latencyMs: Int = 50,
    ): ProxyProfileEntity = ProxyProfileEntity(
        id = id,
        groupId = groupId,
        name = name,
        protocol = protocol.name,
        server = "example.com",
        serverPort = 443,
        latencyMs = latencyMs,
    )

    @Test
    fun ruleModeSmartModeReloadsWhenDeletingRuleNodeOrChainHopAndHotPrunesIdle() {
        val smart = SmartModeSettings(enabled = true, active = true, activeGroupId = 1L)
        val settings = AppSettings(
            outboundMode = OutboundMode.RULE,
            selectedProfileId = 1L,
            selectedGroupId = 1L,
            policyGroupsEnabled = false,
            smartMode = smart,
        )
        val profiles = listOf(
            profile(1L, 1L, "HK-1"),
            profile(2L, 1L, "HK-2"),
            profile(3L, 1L, "HK-3"),
            profile(10L, 2L, "ChainRule", ProxyProtocol.CHAIN),
            profile(11L, 2L, "Hop1"),
            profile(12L, 2L, "DetourOfHop1"),
            profile(13L, 2L, "DirectRuleNode"),
            profile(14L, 2L, "FinalChain", ProxyProtocol.CHAIN),
            profile(15L, 2L, "FinalHop"),
        )
        val byId = profiles.associateBy { it.id }
        val configs = mapOf(
            1L to ProxyConfig(),
            2L to ProxyConfig(),
            3L to ProxyConfig(),
            10L to ProxyConfig(protocol = ProxyProtocol.CHAIN, chainHops = listOf("node:11")),
            11L to ProxyConfig(detourRef = "node:12"),
            12L to ProxyConfig(),
            13L to ProxyConfig(),
            14L to ProxyConfig(protocol = ProxyProtocol.CHAIN, chainHops = listOf("node:15")),
            15L to ProxyConfig(),
        )
        val liveSmart = listOf(
            OutboundGroupSnapshot(
                tag = "proxy",
                type = "smart",
                selected = "node_1",
                resolved = "node_1",
                all = listOf("node_1", "node_2", "node_3"),
            ),
        )
        val rules = listOf(
            RoutingRuleEntity(id = 1, name = "chain-rule", enabled = true, outbound = "node:10"),
            RoutingRuleEntity(id = 2, name = "direct-node-rule", enabled = true, outbound = "node:13"),
            RoutingRuleEntity(id = 3, name = "disabled-smart-node", enabled = false, outbound = "node:2"),
            RoutingRuleEntity(id = 4, name = "legacy-pg-rule", enabled = true, outbound = "pg:AI"),
        )

        // Deleting transitive detour hop 12 of rule-targeted chain 10 MUST reload in Smart Mode.
        val hopDecision = evaluateNodeRemovalReload(
            removedIds = setOf(12L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveSmart,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = emptyList(),
            allPolicyGroups = emptyList(),
            effectiveRules = rules,
            defaultFinalOutbound = "proxy",
        )
        assertTrue(hopDecision.needsReload)

        // Deleting node 13 targeted directly by an enabled RULE rule MUST reload in Smart Mode.
        val directRuleDecision = evaluateNodeRemovalReload(
            removedIds = setOf(13L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveSmart,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = emptyList(),
            allPolicyGroups = emptyList(),
            effectiveRules = rules,
            defaultFinalOutbound = "proxy",
        )
        assertTrue(directRuleDecision.needsReload)

        // Deleting hop 15 of defaultFinalOutbound chain 14 MUST reload in Smart Mode.
        val finalHopDecision = evaluateNodeRemovalReload(
            removedIds = setOf(15L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveSmart,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = emptyList(),
            allPolicyGroups = emptyList(),
            effectiveRules = emptyList(),
            defaultFinalOutbound = "node:14",
        )
        assertTrue(finalHopDecision.needsReload)

        // Deleting idle Smart node 2 (referenced only by a disabled rule; plus leftover pg:AI rule)
        // MUST skip reload and hot-prune node_2.
        val idleSmartDecision = evaluateNodeRemovalReload(
            removedIds = setOf(2L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveSmart,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = emptyList(),
            allPolicyGroups = emptyList(),
            effectiveRules = rules,
            defaultFinalOutbound = "proxy",
        )
        assertFalse(idleSmartDecision.needsReload)
        assertEquals(listOf("node_2"), idleSmartDecision.smartPruneTags)

        // When Clash External Controller is enabled, deleting a live Smart candidate forces reload
        // while deleting an unrelated non-Smart node still skips reload.
        val smartClashSettings = settings.copy(externalController = ExternalControllerSettings(enabled = true))
        val smartClashHit = evaluateNodeRemovalReload(
            removedIds = setOf(2L),
            cur = smartClashSettings,
            nextSettings = smartClashSettings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveSmart,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = emptyList(),
            allPolicyGroups = emptyList(),
            effectiveRules = emptyList(),
            defaultFinalOutbound = "proxy",
        )
        assertTrue(smartClashHit.needsReload)
        assertTrue(smartClashHit.smartPruneTags.isEmpty())

        val smartClashUnrelated = evaluateNodeRemovalReload(
            removedIds = setOf(13L),
            cur = smartClashSettings,
            nextSettings = smartClashSettings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveSmart,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = emptyList(),
            allPolicyGroups = emptyList(),
            effectiveRules = emptyList(),
            defaultFinalOutbound = "proxy",
        )
        assertFalse(smartClashUnrelated.needsReload)
    }

    @Test
    fun ruleModePolicyGroupModeReloadsForRuleNodeChainHopAndExternalController() {
        val settings = AppSettings(
            outboundMode = OutboundMode.RULE,
            selectedProfileId = 1L,
            selectedGroupId = 1L,
            policyGroupsEnabled = true,
            externalController = ExternalControllerSettings(enabled = false),
        )
        val profiles = listOf(
            profile(1L, 1L, "Selected", latencyMs = 30),
            profile(2L, 1L, "TimedOutIdle", latencyMs = 0),
            profile(10L, 2L, "RuleChain", ProxyProtocol.CHAIN, latencyMs = 40),
            profile(11L, 2L, "TimedOutRuleHop", latencyMs = 0),
            profile(20L, 3L, "UnrelatedTimedOut", latencyMs = 0),
        )
        val byId = profiles.associateBy { it.id }
        val configs = mapOf(
            1L to ProxyConfig(),
            2L to ProxyConfig(),
            10L to ProxyConfig(protocol = ProxyProtocol.CHAIN, chainHops = listOf("node:11")),
            11L to ProxyConfig(),
            20L to ProxyConfig(),
        )
        val mainPolicy = PolicyGroupDto(
            tag = "Main",
            type = "selector",
            selected = "node:1",
            sourceGroupIds = listOf(1L),
            includeAllNodes = true,
        )
        val liveGroups = listOf(
            OutboundGroupSnapshot(
                tag = "Main",
                type = "selector",
                selected = "node_1",
                resolved = "node_1",
                all = listOf("node_1", "node_2"),
            ),
        )
        val rules = listOf(
            RoutingRuleEntity(id = 1, name = "chain-rule", enabled = true, outbound = "node:10"),
        )

        // Deleting timed-out hop 11 of RULE-targeted chain 10 MUST reload even with allRemovedTimedOut=true!
        val ruleHopDecision = evaluateNodeRemovalReload(
            removedIds = setOf(11L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveGroups,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = listOf(mainPolicy),
            allPolicyGroups = listOf(mainPolicy),
            effectiveRules = rules,
            defaultFinalOutbound = "pg:Main",
        )
        assertTrue(ruleHopDecision.needsReload)

        // Deleting timed-out defaultFinalOutbound target 11 MUST reload even with allRemovedTimedOut=true!
        val finalTargetDecision = evaluateNodeRemovalReload(
            removedIds = setOf(11L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveGroups,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = listOf(mainPolicy),
            allPolicyGroups = listOf(mainPolicy),
            effectiveRules = emptyList(),
            defaultFinalOutbound = "node:11",
        )
        assertTrue(finalTargetDecision.needsReload)

        // Deleting timed-out idle member 2 when Clash External Controller is DISABLED skips reload.
        val idleNoClash = evaluateNodeRemovalReload(
            removedIds = setOf(2L),
            cur = settings,
            nextSettings = settings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveGroups,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = listOf(mainPolicy),
            allPolicyGroups = listOf(mainPolicy),
            effectiveRules = rules,
            defaultFinalOutbound = "pg:Main",
        )
        assertFalse(idleNoClash.needsReload)

        // Deleting timed-out idle member 2 when Clash External Controller is ENABLED MUST reload (P2-4).
        val clashSettings = settings.copy(externalController = ExternalControllerSettings(enabled = true))
        val idleWithClash = evaluateNodeRemovalReload(
            removedIds = setOf(2L),
            cur = clashSettings,
            nextSettings = clashSettings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveGroups,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = listOf(mainPolicy),
            allPolicyGroups = listOf(mainPolicy),
            effectiveRules = rules,
            defaultFinalOutbound = "pg:Main",
        )
        assertTrue(idleWithClash.needsReload)

        // Deleting timed-out node 20 in an unrelated non-compiled group still skips reload even with Clash API enabled.
        val unrelatedWithClash = evaluateNodeRemovalReload(
            removedIds = setOf(20L),
            cur = clashSettings,
            nextSettings = clashSettings,
            activeBefore = byId[1L],
            beforeById = byId,
            beforeConfigs = configs,
            activeGroupBefore = 1L,
            liveGroups = liveGroups,
            repairedActivePolicyOrigin = false,
            activePolicyGroups = listOf(mainPolicy),
            allPolicyGroups = listOf(mainPolicy),
            effectiveRules = rules,
            defaultFinalOutbound = "pg:Main",
        )
        assertFalse(unrelatedWithClash.needsReload)
    }

    @Test
    fun profileSaveAffectsActiveRuntimeCoversRuleChainHopsCrossGroupRelaysAndPgHops() {
        val profiles = listOf(
            profile(1L, 1L, "ActiveNode"),
            profile(2L, 1L, "Group1Leaf"),
            profile(10L, 2L, "RuleChain", ProxyProtocol.CHAIN),
            profile(11L, 2L, "RuleChainHop"),
            profile(12L, 2L, "RuleHopDetour"),
            profile(20L, 2L, "CrossGroupRelay"),
            profile(30L, 3L, "PgHopMember"),
            profile(31L, 4L, "PgHopMemberDetour"),
            profile(99L, 5L, "Unrelated"),
        )
        val configs = mapOf(
            1L to ProxyConfig(detourRef = "pg:RelayPG"),
            2L to ProxyConfig(detourRef = "node:20"),
            10L to ProxyConfig(protocol = ProxyProtocol.CHAIN, chainHops = listOf("node:11")),
            11L to ProxyConfig(detourRef = "node:12"),
            12L to ProxyConfig(),
            20L to ProxyConfig(),
            30L to ProxyConfig(detourRef = "node:31"),
            31L to ProxyConfig(),
            99L to ProxyConfig(),
        )
        val relayPg = PolicyGroupDto(
            tag = "RelayPG",
            type = "selector",
            selected = "node:30",
            sourceGroupIds = listOf(3L),
            includeAllNodes = true,
            includeRegex = "PgHop",
        )
        val mainPg = PolicyGroupDto(
            tag = "Main",
            type = "selector",
            selected = "node:1",
            sourceGroupIds = listOf(1L),
            includeAllNodes = true,
        )
        val ruleTargetingChain = listOf(
            RoutingRuleEntity(id = 1, name = "rule-chain", enabled = true, outbound = "node:10"),
        )

        // 1. Node Mode + RULE: editing transitive detour 12 of rule-targeted chain 10 reloads.
        val nodeRuleSettings = AppSettings(
            outboundMode = OutboundMode.RULE,
            selectedProfileId = 1L,
            selectedGroupId = 1L,
            policyGroupsEnabled = false,
        )
        assertTrue(
            profileSaveAffectsActiveRuntime(
                savedId = 12L,
                targetGroupId = 2L,
                configChanged = true,
                nameChanged = false,
                settings = nodeRuleSettings,
                activeGroupId = 1L,
                allProfiles = profiles,
                activePolicyGroups = emptyList(),
                allPolicyGroups = listOf(relayPg, mainPg),
                effectiveRules = ruleTargetingChain,
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )

        // 2. Node Mode + RULE: editing transitive hop 12 of defaultFinalOutbound chain 10 reloads.
        assertTrue(
            profileSaveAffectsActiveRuntime(
                savedId = 12L,
                targetGroupId = 2L,
                configChanged = true,
                nameChanged = false,
                settings = nodeRuleSettings,
                activeGroupId = 1L,
                allProfiles = profiles,
                activePolicyGroups = emptyList(),
                allPolicyGroups = listOf(relayPg, mainPg),
                effectiveRules = emptyList(),
                defaultFinalOutbound = "node:10",
                configById = { configs[it] },
            ),
        )

        // 3. Node Mode: pg:<tag> hop in collectTransitiveNodeRefs(...).second is NOT discarded
        // (editing member 30 or its transitive detour 31, or name-only edit under regex, reloads!).
        assertTrue(
            profileSaveAffectsActiveRuntime(
                savedId = 31L,
                targetGroupId = 4L,
                configChanged = true,
                nameChanged = false,
                settings = nodeRuleSettings.copy(outboundMode = OutboundMode.GLOBAL),
                activeGroupId = 1L,
                allProfiles = profiles,
                activePolicyGroups = emptyList(),
                allPolicyGroups = listOf(relayPg, mainPg),
                effectiveRules = emptyList(),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )
        assertTrue(
            profileSaveAffectsActiveRuntime(
                savedId = 30L,
                targetGroupId = 3L,
                configChanged = false,
                nameChanged = true,
                settings = nodeRuleSettings.copy(outboundMode = OutboundMode.GLOBAL),
                activeGroupId = 1L,
                allProfiles = profiles,
                activePolicyGroups = emptyList(),
                allPolicyGroups = listOf(relayPg, mainPg),
                effectiveRules = emptyList(),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )

        // 4. Policy Group Mode: editing cross-group relay 20 (group 2) used by Group 1 member 2 reloads!
        val policySettings = nodeRuleSettings.copy(policyGroupsEnabled = true)
        assertTrue(
            profileSaveAffectsActiveRuntime(
                savedId = 20L,
                targetGroupId = 2L,
                configChanged = true,
                nameChanged = false,
                settings = policySettings,
                activeGroupId = 1L,
                allProfiles = profiles,
                activePolicyGroups = listOf(mainPg),
                allPolicyGroups = listOf(mainPg, relayPg),
                effectiveRules = emptyList(),
                defaultFinalOutbound = "pg:Main",
                configById = { configs[it] },
            ),
        )

        // 5. Smart Mode: editing cross-group relay 20 (group 2) used by active Smart Group 1 leaf 2 reloads!
        val smartSettings = nodeRuleSettings.copy(
            smartMode = SmartModeSettings(enabled = true, active = true, activeGroupId = 1L),
        )
        assertTrue(
            profileSaveAffectsActiveRuntime(
                savedId = 20L,
                targetGroupId = 2L,
                configChanged = true,
                nameChanged = false,
                settings = smartSettings,
                activeGroupId = 1L,
                allProfiles = profiles,
                activePolicyGroups = emptyList(),
                allPolicyGroups = listOf(mainPg, relayPg),
                effectiveRules = emptyList(),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )

        // 6. Unrelated node 99 in Group 5 does NOT trigger reload in Policy Group / Smart / Node modes.
        for (st in listOf(nodeRuleSettings, policySettings, smartSettings)) {
            assertFalse(
                profileSaveAffectsActiveRuntime(
                    savedId = 99L,
                    targetGroupId = 5L,
                    configChanged = true,
                    nameChanged = true,
                    settings = st,
                    activeGroupId = 1L,
                    allProfiles = profiles,
                    activePolicyGroups = if (st.policyGroupsEnabled) listOf(mainPg) else emptyList(),
                    allPolicyGroups = listOf(mainPg, relayPg),
                    effectiveRules = ruleTargetingChain,
                    defaultFinalOutbound = "proxy",
                    configById = { configs[it] },
                ),
            )
        }
    }

    @Test
    fun smartModeDedupSignaturesSeparateEligibleFromExcludedAndPostDedupDeselectsEmptyPool() {
        val smart = SmartModeSettings(
            enabled = true,
            active = true,
            activeGroupId = 1L,
            excludeInfoNodes = true,
            includeRegex = "HK|JP",
            excludeRegex = "VIP",
            priorityRules = "IPLC:2.0",
        )
        val eligibleHk = profile(1L, 1L, "HK-01")
        val eligibleHk2 = profile(2L, 1L, "HK-02")
        val eligibleIplc = profile(3L, 1L, "HK-IPLC")
        val infoNode = profile(4L, 1L, "HK 剩余流量 100GB")
        val excludedVip = profile(5L, 1L, "HK-VIP-01")
        val unmatchedUs = profile(6L, 1L, "US-01")
        val all = listOf(eligibleHk, eligibleHk2, eligibleIplc, infoNode, excludedVip, unmatchedUs)

        val sigs = smartModeDedupSignatures(smart, all)
        // Two plain Smart-eligible nodes share the exact same signature and can deduplicate.
        assertEquals(sigs[1L], sigs[2L])
        // Info node, excludeRegex match, and non-includeRegex match MUST NOT merge with Smart-eligible node.
        assertNotEquals(sigs[1L], sigs[4L])
        assertNotEquals(sigs[1L], sigs[5L])
        assertNotEquals(sigs[1L], sigs[6L])
        // Priority-boosted node stays separate from unboosted duplicate.
        assertNotEquals(sigs[1L], sigs[3L])

        // Invalid Smart regex must conservatively prevent merging distinct names.
        val invalidSigs = smartModeDedupSignatures(smart.copy(includeRegex = "[broken"), listOf(eligibleHk, eligibleHk2))
        assertNotEquals(invalidSigs[1L], invalidSigs[2L])

        // Post-dedup Smart pool check: if only excluded/info nodes survive in activeGroupId, deselect Smart cleanly!
        val deselected = resolvePostDedupSmartMode(
            curSmartMode = smart,
            nextGroupId = 1L,
            nextSelectedId = 4L,
            remainingProfiles = listOf(infoNode, excludedVip),
        )
        assertFalse(deselected.active)
        assertEquals(0L, deselected.activeGroupId)

        // If at least one Smart-eligible node survives in activeGroupId, keep Smart active.
        val kept = resolvePostDedupSmartMode(
            curSmartMode = smart,
            nextGroupId = 1L,
            nextSelectedId = 1L,
            remainingProfiles = listOf(eligibleHk, infoNode),
        )
        assertTrue(kept.active)
        assertEquals(1L, kept.activeGroupId)
    }

    @Test
    fun coreBridgeRemoveSmartCandidatesFailsSafelyWithoutNativeInitOrInvalidArgs() {
        assertFalse(CoreBridge.removeSmartCandidates(0L, listOf("node_1")))
        assertFalse(CoreBridge.removeSmartCandidates(-5L, listOf("node_1")))
        assertFalse(CoreBridge.removeSmartCandidates(1L, emptyList()))
        assertFalse(CoreBridge.removeSmartCandidates(1L, listOf("node_1")))
    }
}
