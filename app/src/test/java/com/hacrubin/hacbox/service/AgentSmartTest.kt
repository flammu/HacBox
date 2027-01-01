package com.hacrubin.hacbox.service

import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.OutboundMode
import com.hacrubin.hacbox.data.model.SmartModeSettings
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class AgentSmartTest {
    private val patch = AgentParams(scope = "control")
    private val base = AppSettings(selectedGroupId = 1, selectedProfileId = 5, policyGroupsEnabled = false,
        outboundMode = OutboundMode.RULE, smartMode = SmartModeSettings(enabled = true))

    @Test fun patchAndUndoPreserveExplicitValues() {
        val defaults = base.smartMode.agentPatch(patch.copy(strategy = "stability", excludedNodeNames = listOf("old")))
        val custom = defaults.agentPatch(patch.copy(groupId = 2, toleranceMs = 0, stickySession = false,
            excludedNodeNames = emptyList(), includeRegex = "^test"))
        val effective = custom.effectiveForGroup(2)
        assertEquals("stability", effective.strategy)
        assertFalse(effective.stickySession)
        assertEquals(0, effective.toleranceMs)
        assertEquals(emptyList<String>(), effective.excludedNodeNames)
        assertEquals(listOf("old"), custom.excludedNodeNames)
        assertTrue(custom.agentPatch(patch.copy(groupId = 2, includeRegex = "")).effectiveForGroup(2).includeRegex.isEmpty())
        val selected = base.copy(smartMode = custom).withSmartSelection(2, listOf(8, 9))
        val snap = base.agentBackup(setOf("selection"))
        assertEquals(base, selected.restoreAgentBackup(snap))
        assertEquals(selected, base.restoreAgentBackup(selected.agentBackup(setOf("selection"))))
        assertTrue(runCatching { defaults.agentPatch(patch) }.isFailure)
        assertTrue(runCatching { defaults.agentPatch(patch.copy(strategy = "custom",
            latencyWeight = 0, stabilityWeight = 0, throughputWeight = 0)) }.isFailure)
    }

    @Test fun activePoolAndReloadScope() {
        val selected = base.withSmartSelection(1, listOf(6, 5))
        assertEquals(5L, selected.selectedProfileId)
        assertEquals(6L, selected.withSmartSelection(1, listOf(6)).selectedProfileId)
        assertTrue(base.smartRuntimeChanged(selected))
        val group = selected.copy(smartMode = selected.smartMode.agentPatch(patch.copy(groupId = 1, stickySession = false)))
        assertTrue(selected.smartRuntimeChanged(group))
        for (id in listOf(0L, 2L)) {
            assertFalse(group.smartRuntimeChanged(group.copy(smartMode = group.smartMode.agentPatch(patch.copy(groupId = id, toleranceMs = 4)))))
        }
        assertFalse(group.smartMode.agentPatch(patch.copy(enabled = false)).active)
        val policy = selected.patchAgentSettings(buildJsonObject { put("policyGroupsEnabled", true) })
        assertFalse(policy.smartMode.active)
        assertEquals(selected.smartMode, policy.restoreAgentBackup(selected.agentBackup(setOf("policyGroupsEnabled"))).smartMode)
        for (state in listOf(policy, base.copy(outboundMode = OutboundMode.DIRECT), base.copy(smartMode = SmartModeSettings()))) {
            assertTrue(runCatching { state.withSmartSelection(1, listOf(1)) }.isFailure)
        }
        assertTrue(runCatching { base.withSmartSelection(1, emptyList()) }.isFailure)
    }

    @Test fun effectiveViewIsCompleteAndSafe() {
        val secret = "https://example.invalid/credential"
        val result = base.smartMode.copy(excludedNodeNames = listOf(secret, "safe"), priorityRules = secret,
            includeRegex = secret, excludeRegex = secret).agentEffective().jsonObject
        assertFalse(result.toString().contains("credential"))
        assertTrue("fastFailover" in result && "latencyWeight" in result)
        assertEquals("safe", result.getValue("excludedNodeNames").jsonArray[1].jsonPrimitive.content)
        assertFalse("groupOverrides" in result)

        val re2 = base.smartMode.copy(
            includeRegex = """(?i)HK|JP""",
            excludeRegex = """\[info\]|\d+GB""",
            priorityRules = """(?i)HK-IPLC:2;JP-\d+:0.8""",
        ).agentEffective().jsonObject
        assertEquals("""(?i)HK|JP""", re2.getValue("includeRegex").jsonPrimitive.content)
        assertEquals("""\[info\]|\d+GB""", re2.getValue("excludeRegex").jsonPrimitive.content)
        assertEquals("""(?i)HK-IPLC:2;JP-\d+:0.8""", re2.getValue("priorityRules").jsonPrimitive.content)

        for (unsafe in listOf(
            "^/home/fixture/local$", "^C:/fixture/location", """^C:\Users\fixture""", "(?i)^/var/run",
            "foo?token=secret",
            """C:\Users\alice\key""",
            """\\server\share""",
            "/etc/passwd",
            "password=12345",
            "bearer abcdef",
            "550e8400-e29b-41d4-a716-446655440000",
        )) {
            assertEquals("[redacted]", agentRegexLabel(unsafe))
        }
    }

    @Test fun undoMergesOnlyChangedSmartFields() {
        fun AppSettings.edit(group: Long, tolerance: Int) = copy(
            smartMode = smartMode.agentPatch(patch.copy(groupId = group, toleranceMs = tolerance)),
        )
        val a = base.edit(1, 38)
        val b = a.edit(2, 229).withSmartSelection(2, listOf(7))
        val restored = base.smartUndo(a, 1).restore(b)
        assertEquals(base.edit(2, 229).withSmartSelection(2, listOf(7)), restored)
        assertEquals(b, b.smartUndo(restored, 1).restore(restored))
        val edited = b.edit(2, 50)
        val undo = b.smartUndo(edited, 2)
        val later = edited.copy(smartMode = edited.smartMode.agentPatch(patch.copy(groupId = 2, stickySession = false)))
        assertEquals(later.edit(2, 229), undo.restore(later))
        assertTrue(runCatching { undo.restore(edited.edit(2, 75)) }.isFailure)
    }

    @Test fun legacyProbeIntervalsAreUpgradedAcrossSubscriptions() {
        val old = base.smartMode.copy(probeIntervalSec = 30)
        val mode = old.withGroupConfig(2, old.toGroupConfig().copy(probeIntervalSec = 15, toleranceMs = 19))
            .withGroupConfig(3, old.toGroupConfig().copy(probeIntervalSec = 120))
            .normalizeProbeIntervals()
        assertEquals(60, mode.probeIntervalSec)
        assertEquals(60, mode.effectiveGroupConfig(2).probeIntervalSec)
        assertEquals(19, mode.effectiveGroupConfig(2).toleranceMs)
        assertEquals(120, mode.effectiveGroupConfig(3).probeIntervalSec)
    }
}
