package com.hacrubin.hacbox.data.repo

import org.junit.Assert.assertEquals
import org.junit.Test

class NodeTrafficIdsTest {
    @Test
    fun lateDeltasFollowSuccessiveRefreshesUntilNextSession() {
        val ids = NodeTrafficIds()
        val epochBeforeRefreshes = ids.currentEpoch()
        ids.remap(mapOf(1L to 4L, 2L to 5L))
        ids.remap(mapOf(4L to 9L))
        assertEquals(9L, ids.resolve(1L))
        assertEquals(9L, ids.resolve(4L))
        assertEquals(5L, ids.resolve(2L))
        assertEquals(3L, ids.resolve(3L))
        assertEquals(0L, ids.resolve(0L))

        // Session compiled BEFORE those refreshes preserves post-epoch redirects for its live IDs.
        ids.beginSession(epochBeforeRefreshes, 2L, listOf(4L))
        assertEquals(1L, ids.resolve(1L))
        assertEquals(5L, ids.resolve(2L))
        assertEquals(9L, ids.resolve(4L))

        // Session compiled AFTER those refreshes clears all redirects at <= currentEpoch.
        val epochAfterRefreshes = ids.currentEpoch()
        ids.beginSession(epochAfterRefreshes, 5L, listOf(9L))
        assertEquals(4L, ids.resolve(4L))
        assertEquals(2L, ids.resolve(2L))
    }
}
