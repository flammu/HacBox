package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.RoutingProfileEntity
import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.TopologyCompileResultDto
import com.hacrubin.hacbox.data.parser.SingBoxConfigBuilder
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PolicyRuleScopeTest {
    @Test
    fun subscriptionBindingTakesPrecedenceAndDoesNotLeakAcrossProfiles() {
        val profiles = listOf(
            RoutingProfileEntity(RoutingProfileEntity.DEFAULT_ID, "Default"),
            RoutingProfileEntity("work", "Work"),
            RoutingProfileEntity("home", "Home"),
        )
        val active = resolveRoutingProfileId(profiles, "work", "home")
        assertEquals("work", active)
        assertEquals("home", resolveRoutingProfileId(profiles, "missing", "home"))
        assertEquals(RoutingProfileEntity.DEFAULT_ID, resolveRoutingProfileId(profiles, null, "missing"))

        val rule = RoutingRuleEntity(name = "App", profileId = "work")
        assertTrue(rule.belongsToPolicyScope(0, active))
        assertFalse(rule.copy(profileId = "home").belongsToPolicyScope(0, active))
        assertTrue(rule.copy(profileId = "").belongsToPolicyScope(0, RoutingProfileEntity.DEFAULT_ID))
        val imported = rule.copy(originGroupId = 7)
        assertFalse(imported.belongsToPolicyScope(0, active))
        assertFalse(imported.belongsToPolicyScope(8, active))
        assertTrue(imported.belongsToPolicyScope(7, active))
    }

    @Test
    fun packageOnlyRulesCanTargetDifferentGroups() {
        val compiled = TopologyCompileResultDto(
            primaryTag = "Main",
            finalOutbound = "Main",
            multiGroupMode = true,
            ruleOutboundMap = mapOf("pg:Work" to "Work", "pg:Media" to "Media"),
        )
        val raw = SingBoxConfigBuilder.buildRuntimeConfigFromTopology(
            compiled = compiled,
            settings = AppSettings(policyGroupsEnabled = true),
            rules = listOf(
                RoutingRuleEntity(name = "Work", packages = "org.example.work", outbound = "pg:Work"),
                RoutingRuleEntity(name = "Media", packages = "org.example.media", outbound = "pg:Media"),
            ),
        )
        val route = Json.parseToJsonElement(raw).jsonObject.getValue("route").jsonObject
        val targets = route.getValue("rules").jsonArray.mapNotNull { item ->
            val rule = item.jsonObject
            val pkg = rule["package_name"]?.jsonArray?.singleOrNull() ?: return@mapNotNull null
            pkg.jsonPrimitive.content to rule.getValue("outbound").jsonPrimitive.content
        }
        assertEquals(listOf("org.example.work" to "Work", "org.example.media" to "Media"), targets)
    }

    @Test
    fun newFirstPrimaryPolicyGroupNeverUnbindsExistingProxyRulesToDirect() {
        val rule = RoutingRuleEntity(id = 1, name = "default", outbound = "proxy")
        assertEquals(emptyMap<Long, PolicyRuleEdit>(), policyRuleEdits(listOf(rule), "", false, emptySet()))
        val bind = policyRuleEdits(listOf(rule), "", false, setOf(1L)).getValue(1L)
        assertEquals("proxy", bind.resolve("proxy", null, "Main", true))
        assertEquals("pg:Main", bind.resolve("proxy", null, "Main", false))
        val direct = rule.copy(outbound = "direct")
        val attach = policyRuleEdits(listOf(direct), "", false, setOf(1L)).getValue(1L)
        assertEquals("pg:Main", attach.resolve("direct", null, "Main", true))
        val remove = policyRuleEdits(listOf(rule), "Main", true, emptySet()).getValue(1L)
        assertEquals("direct", remove.resolve("proxy", "Main", "Main", true))
        val secondary = rule.copy(outbound = "pg:AI")
        val detach = policyRuleEdits(listOf(secondary), "AI", false, emptySet()).getValue(1L)
        assertEquals("proxy", detach.resolve("pg:AI", "AI", "AI", false))
    }

    @Test
    fun policyEditsOnlyTouchExplicitChangesAndRejectStaleBindings() {
        val rules = listOf("node:42", "proxy", "pg:Pool", "block").mapIndexed { i, ob ->
            RoutingRuleEntity(id = i + 1L, name = "test", outbound = ob)
        }
        val edits = policyRuleEdits(rules, "Pool", true, setOf(2L, 3L, 4L))
        assertEquals(setOf(4L), edits.keys)
        val edit = edits.getValue(4L)
        assertEquals("pg:PROXY", edit.resolve("block", "Pool", "PROXY", true))
        assertEquals(true, runCatching { edit.resolve("proxy", "Pool", "New", true) }.isFailure)
        assertEquals(true, runCatching { edit.resolve("block", "Changed", "New", true) }.isFailure)
        assertEquals(true, runCatching { edit.resolve("block", "Pool", "New", false) }.isFailure)
        assertEquals(null, edits[5L]) // Concurrent insertion was never in the editor.
        for (tag in listOf("node:42", "pg:Pool", "tailscale", "node_42", "BLOCK")) {
            assertEquals(true, reservedPolicyTag(tag))
            assertEquals(tag, renamePolicyRef(tag, tag, "New"))
        }
        assertEquals("PROXY", renamePolicyRef("PROXY", "PROXY", "New"))
        assertEquals("pg:New", renamePolicyRef("pg:PROXY", "PROXY", "New"))
        assertEquals(
            listOf("direct", "block", "pg:PROXY"),
            canonicalPolicyMembers(listOf("", "   ", "DIRECT", "direct", "Reject", "BLOCK", "pg:PROXY")),
        )
    }

    @Test
    fun nodeRemovalAffectsActiveRuntimeSkipsDirectUnrelatedAndNonActiveNodes() {
        val chainCfg = com.hacrubin.hacbox.data.model.ProxyConfig(
            protocol = com.hacrubin.hacbox.data.model.ProxyProtocol.CHAIN,
            chainHops = listOf("node:2", "node:3"),
        )
        val detourCfg = com.hacrubin.hacbox.data.model.ProxyConfig(
            protocol = com.hacrubin.hacbox.data.model.ProxyProtocol.VLESS,
            detourRef = "node:4",
        )
        val configs = mapOf(
            1L to chainCfg,
            2L to detourCfg,
            3L to com.hacrubin.hacbox.data.model.ProxyConfig(),
            4L to com.hacrubin.hacbox.data.model.ProxyConfig(),
            5L to com.hacrubin.hacbox.data.model.ProxyConfig(),
            6L to com.hacrubin.hacbox.data.model.ProxyConfig(),
        )
        val baseSettings = AppSettings(
            outboundMode = com.hacrubin.hacbox.data.model.OutboundMode.RULE,
            selectedProfileId = 1L,
            policyGroupsEnabled = false,
        )
        val disabledRule = RoutingRuleEntity(id = 1, name = "disabled", enabled = false, outbound = "node:5")
        val enabledRule = RoutingRuleEntity(id = 2, name = "enabled", enabled = true, outbound = "node:6")

        // Deleting unrelated node 5 (referenced only by a disabled rule) does NOT require reload even when active is CHAIN.
        assertFalse(
            nodeRemovalAffectsActiveRuntime(
                removedIds = setOf(5L),
                settings = baseSettings,
                activeConfig = chainCfg,
                effectiveRules = listOf(disabledRule, enabledRule),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )
        // Deleting transitive detour node 4 (used by hop node 2 of active chain 1) DOES require reload.
        assertTrue(
            nodeRemovalAffectsActiveRuntime(
                removedIds = setOf(4L),
                settings = baseSettings,
                activeConfig = chainCfg,
                effectiveRules = listOf(disabledRule, enabledRule),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )
        // Deleting node 6 referenced by enabled rule requires reload in RULE mode, but NOT in GLOBAL or DIRECT modes.
        assertTrue(
            nodeRemovalAffectsActiveRuntime(
                removedIds = setOf(6L),
                settings = baseSettings,
                activeConfig = chainCfg,
                effectiveRules = listOf(disabledRule, enabledRule),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )
        assertFalse(
            nodeRemovalAffectsActiveRuntime(
                removedIds = setOf(6L),
                settings = baseSettings.copy(outboundMode = com.hacrubin.hacbox.data.model.OutboundMode.GLOBAL),
                activeConfig = chainCfg,
                effectiveRules = listOf(disabledRule, enabledRule),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )
        assertFalse(
            nodeRemovalAffectsActiveRuntime(
                removedIds = setOf(1L, 2L, 3L, 4L, 6L),
                settings = baseSettings.copy(outboundMode = com.hacrubin.hacbox.data.model.OutboundMode.DIRECT),
                activeConfig = chainCfg,
                effectiveRules = listOf(disabledRule, enabledRule),
                defaultFinalOutbound = "proxy",
                configById = { configs[it] },
            ),
        )
    }

    @Test
    fun effectiveRuntimeFingerprintSkipsNoOpReloadsAndDetectsRealDiffs() {
        val dir1 = java.nio.file.Files.createTempDirectory("rs-fp-1").toFile()
        val dir2 = java.nio.file.Files.createTempDirectory("rs-fp-2").toFile()
        try {
            val srs1 = java.io.File(dir1, "geosite-cn.srs").apply { writeBytes(byteArrayOf(1, 2, 3, 4)) }
            val srs2 = java.io.File(dir2, "geosite-cn.srs").apply { writeBytes(byteArrayOf(1, 2, 3, 4)) }
            val json1 = """{"route":{"rule_set":[{"tag":"geosite-cn","path":"${srs1.absolutePath.replace("\\", "\\\\")}"}]}}"""
            val json2 = """{"route":{"rule_set":[{"tag":"geosite-cn","path":"${srs2.absolutePath.replace("\\", "\\\\")}"}]}}"""

            val baseSettings = AppSettings(
                serviceMode = com.hacrubin.hacbox.data.model.ServiceMode.PROXY_ONLY,
                tunMtu = 9000,
                bypassLan = false,
                bypassLanCidrs = "10.0.0.0/8",
            )
            val ctrl1 = com.hacrubin.hacbox.data.model.ExternalControllerSettings(
                enabled = false,
                port = 9090,
                panelUrl = "https://a.example",
            )
            val ctrl2 = com.hacrubin.hacbox.data.model.ExternalControllerSettings(
                enabled = false,
                port = 9095,
                panelUrl = "https://b.example",
            )

            val fp1 = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json1,
                ruleSetSnapshotDir = dir1,
                ruleSetPaths = mapOf("geosite-cn" to srs1.absolutePath),
                effectiveSettings = baseSettings,
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1,
                assetsReady = false,
                profileNames = mapOf("proxy" to "OldName"),
                desiredSelections = mapOf("Select" to "node_1"),
                activeProfileId = 1L,
            )
            // Different random .runtime-<uuid> dir, disabled controller port/panelUrl edit,
            // and TUN MTU edit while in PROXY_ONLY mode produce IDENTICAL fingerprint!
            val fp2 = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json2,
                ruleSetSnapshotDir = dir2,
                ruleSetPaths = mapOf("geosite-cn" to srs2.absolutePath),
                effectiveSettings = baseSettings.copy(tunMtu = 1500, bypassLanCidrs = "192.168.0.0/16"),
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl2,
                assetsReady = false,
                profileNames = mapOf("proxy" to "NewName"),
                desiredSelections = mapOf("Select" to "node_1"),
                activeProfileId = 1L,
            )
            assertEquals(fp1, fp2)

            // Changing rule-set file bytes MUST change the fingerprint!
            srs2.writeBytes(byteArrayOf(9, 9, 9, 9))
            val fp3 = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json2,
                ruleSetSnapshotDir = dir2,
                ruleSetPaths = mapOf("geosite-cn" to srs2.absolutePath),
                effectiveSettings = baseSettings,
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1,
                assetsReady = false,
                profileNames = mapOf("proxy" to "OldName"),
                desiredSelections = mapOf("Select" to "node_1"),
                activeProfileId = 1L,
            )
            assertFalse(fp1 == fp3)

            // Switching to VPN mode or changing TUN MTU while in VPN mode MUST change the fingerprint!
            val vpnFp1 = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json1,
                ruleSetSnapshotDir = dir1,
                ruleSetPaths = mapOf("geosite-cn" to srs1.absolutePath),
                effectiveSettings = baseSettings.copy(serviceMode = com.hacrubin.hacbox.data.model.ServiceMode.VPN, tunMtu = 9000),
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1,
                assetsReady = false,
                profileNames = emptyMap(),
                desiredSelections = emptyMap(),
                activeProfileId = 1L,
            )
            val vpnFp2 = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json1,
                ruleSetSnapshotDir = dir1,
                ruleSetPaths = mapOf("geosite-cn" to srs1.absolutePath),
                effectiveSettings = baseSettings.copy(serviceMode = com.hacrubin.hacbox.data.model.ServiceMode.VPN, tunMtu = 1500),
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1,
                assetsReady = false,
                profileNames = emptyMap(),
                desiredSelections = emptyMap(),
                activeProfileId = 1L,
            )
            assertFalse(vpnFp1 == vpnFp2)

            // Enabled Clash API: same-origin panel path edit keeps identical fingerprint; cross-origin edit reloads CORS.
            val enabledSameA = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json1,
                ruleSetSnapshotDir = dir1,
                ruleSetPaths = mapOf("geosite-cn" to srs1.absolutePath),
                effectiveSettings = baseSettings,
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1.copy(enabled = true, panelUrl = "https://panel.example/a"),
                assetsReady = false,
                profileNames = emptyMap(),
                desiredSelections = emptyMap(),
                activeProfileId = 1L,
            )
            val enabledSameB = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json1,
                ruleSetSnapshotDir = dir1,
                ruleSetPaths = mapOf("geosite-cn" to srs1.absolutePath),
                effectiveSettings = baseSettings,
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1.copy(enabled = true, panelUrl = "https://panel.example/b"),
                assetsReady = false,
                profileNames = emptyMap(),
                desiredSelections = emptyMap(),
                activeProfileId = 1L,
            )
            val enabledDiffOrigin = com.hacrubin.hacbox.service.computeEffectiveRuntimeFingerprint(
                singBoxJson = json1,
                ruleSetSnapshotDir = dir1,
                ruleSetPaths = mapOf("geosite-cn" to srs1.absolutePath),
                effectiveSettings = baseSettings,
                tunIpv6Enabled = true,
                directIpv6 = true,
                validAllowedPackages = emptyList(),
                controller = ctrl1.copy(enabled = true, panelUrl = "https://other.example/a"),
                assetsReady = false,
                profileNames = emptyMap(),
                desiredSelections = emptyMap(),
                activeProfileId = 1L,
            )
            assertEquals(enabledSameA, enabledSameB)
            assertFalse(enabledSameA == enabledDiffOrigin)
        } finally {
            dir1.deleteRecursively()
            dir2.deleteRecursively()
        }
    }

    @Test
    fun policyGroupReorderPlanEnforcesScopeIsolationPreservesHiddenAndTracksPrimaryChange() {
        // Rejects foreign IDs (cross-origin scope leak) and duplicates.
        assertEquals(null, computePolicyGroupReorderPlan(listOf(1L, 2L, 3L), listOf(1L, 99L)))
        assertEquals(null, computePolicyGroupReorderPlan(listOf(1L, 2L, 3L), listOf(1L, 1L)))
        // Identical order is a no-op.
        assertEquals(null, computePolicyGroupReorderPlan(listOf(1L, 2L, 3L), listOf(1L, 2L)))

        // Reordering secondary groups keeps primaryChanged = false and preserves hidden tail group 4.
        val secondaryPlan = computePolicyGroupReorderPlan(listOf(1L, 2L, 3L, 4L), listOf(1L, 3L, 2L))!!
        assertEquals(listOf(1L, 3L, 2L, 4L), secondaryPlan.first)
        assertFalse(secondaryPlan.second)

        // Promoting a new primary group sets primaryChanged = true and preserves hidden tail group 4.
        val primaryPlan = computePolicyGroupReorderPlan(listOf(1L, 2L, 3L, 4L), listOf(3L, 1L, 2L))!!
        assertEquals(listOf(3L, 1L, 2L, 4L), primaryPlan.first)
        assertTrue(primaryPlan.second)
    }
}
