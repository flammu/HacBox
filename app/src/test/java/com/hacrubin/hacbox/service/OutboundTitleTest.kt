package com.hacrubin.hacbox.service

import com.hacrubin.hacbox.data.model.*
import com.hacrubin.hacbox.ui.screens.matchesSmart
import org.junit.Assert.*
import org.junit.Test

class OutboundTitleTest {
    @Test fun tracksSelectionRenameAndDirect() {
        val first = OutboundGroupSnapshot(tag = "A", resolved = "node_2")
        val second = OutboundGroupSnapshot(tag = "B", resolved = "node_3")
        fun title(snap: OutboundGroupSnapshot) = outboundTitle(1, "old", true, listOf(first, snap), "B", "Direct")
        assertEquals(3L, title(second).id)
        assertEquals("renamed", title(second).display("renamed"))
        assertEquals(4L, title(second.copy(resolved = "node_4")).id)
        assertEquals("Direct", title(second.copy(resolved = "direct")).display(null))
        for (tag in listOf("reject", "block")) {
            val blocked = outboundTitle(1, "old", true, listOf(first.copy(resolved = tag)), "A", "直连", "拦截")
            assertEquals("拦截", blocked.display(null))
        }
        assertEquals("Direct", outboundTitle(-1, "old", true, listOf(first), null, "Direct").display(null))
        assertEquals("real", outboundTitle(1, "old", false, listOf(second), null, "Direct").display("real"))
    }

    @Test fun smartIsLocalToOneGroupAndDoesNotChangeTheFallbackId() {
        val before = AppSettings(selectedProfileId = 7, selectedGroupId = 3)
        val smart = SmartModeSettings(enabled = true, active = true, activeGroupId = 3)
        val attempted = before.copy(smartMode = smart)
        assertNull(smart.forGroup(4, false))
        assertNull(smart.forGroup(3, true))
        assertNotNull(smart.forGroup(3, false))
        assertFalse(smart.deselect().active)
        assertEquals(7L, attempted.selectedProfileId)
        val group = OutboundGroupSnapshot(tag = "proxy", type = "smart", resolved = "node_8")
        val title = outboundTitle(7, "old", false, listOf(group), null, "Direct")
        assertEquals("Smart", title.display(null))
        assertEquals("Smart New", title.display("New"))
        val restored = rollbackRuntimeSelection(attempted, attempted, before, mapOf(7L to 3L), setOf(3L))
        assertEquals(before, restored)
        assertEquals("old", outboundTitle(restored.selectedProfileId, "old", false, emptyList(), null, "Direct").display(null))
        val newer = attempted.copy(smartMode = smart.copy(strategy = "throughput"))
        assertEquals(newer, rollbackRuntimeSelection(newer, attempted, before, mapOf(7L to 3L), setOf(3L)))
        assertTrue(matchesSmart("SMART") && matchesSmart("智能") && matchesSmart("智慧"))
        assertFalse(matchesSmart("real node"))
    }
}
