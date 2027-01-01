package com.hacrubin.hacbox.data.repo

import androidx.sqlite.db.SupportSQLiteDatabase
import com.hacrubin.hacbox.data.db.HacBoxDatabase
import com.hacrubin.hacbox.data.db.NodeTrafficDailyEntity
import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.db.planNodeTrafficReconciliation
import com.hacrubin.hacbox.data.model.AppTrafficDelta
import com.hacrubin.hacbox.ui.screens.rankNodeTraffic
import com.hacrubin.hacbox.ui.screens.resolveNodeTrafficDisplay
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.lang.reflect.Proxy

class NodeTrafficStatsTest {

    @Test
    fun migration8To9AddsNonNullDefaultSnapshotColumnsNonDestructively() {
        val migration = HacBoxDatabase.MIGRATION_8_9
        assertEquals(8, migration.startVersion)
        assertEquals(9, migration.endVersion)

        val executedSql = mutableListOf<String>()
        val fakeDb = Proxy.newProxyInstance(
            SupportSQLiteDatabase::class.java.classLoader,
            arrayOf(SupportSQLiteDatabase::class.java),
        ) { _, method, args ->
            if (method.name == "execSQL" && args != null && args.isNotEmpty()) {
                executedSql += args[0].toString()
                return@newProxyInstance null
            }
            throw UnsupportedOperationException("Unexpected call: ${method.name}")
        } as SupportSQLiteDatabase

        migration.migrate(fakeDb)

        assertEquals(2, executedSql.size)
        assertTrue(executedSql.none { it.contains("DROP", ignoreCase = true) || it.contains("DELETE", ignoreCase = true) })
        assertTrue(executedSql[0].contains("ALTER TABLE `node_traffic_daily` ADD COLUMN `profileName` TEXT NOT NULL DEFAULT ''"))
        assertTrue(executedSql[1].contains("ALTER TABLE `node_traffic_daily` ADD COLUMN `protocol` TEXT NOT NULL DEFAULT ''"))
    }

    @Test
    fun cloudSyncPullRemapsSwappedIdsAndArchivesDeletedAndCollidingIdsToTombstones() {
        val existingRows = listOf(
            // HK-A (old 10 -> new 20, swapped with JP-B!) across two days
            NodeTrafficDailyEntity("2026-12-28", 10L, 100L, 200L, "HK-A", "VLESS"),
            NodeTrafficDailyEntity("2026-12-29", 10L, 50L, 60L, "HK-A", "VLESS"),
            // JP-B (old 20 -> new 10, swapped with HK-A!)
            NodeTrafficDailyEntity("2026-12-29", 20L, 300L, 400L, "JP-B", "TROJAN"),
            // US-Deleted (old 30, deleted by pull, AND remote reuses ID 30 for brand-new SG-New!)
            NodeTrafficDailyEntity("2026-12-28", 30L, 700L, 800L, "", ""),
            NodeTrafficDailyEntity("2026-12-29", 30L, 100L, 150L, "US-Deleted", "VMESS"),
            // Legacy pre-fix orphan 497 with empty snapshot colliding with newly synced ID 497
            NodeTrafficDailyEntity("2026-12-27", 497L, 900L, 1000L, "", ""),
            // Non-colliding legacy orphan 500 with empty snapshot
            NodeTrafficDailyEntity("2026-12-27", 500L, 120L, 130L, "", ""),
        )

        val plan = planNodeTrafficReconciliation(
            positiveRows = existingRows,
            minExistingProfileId = -2L, // Existing tombstones -1 and -2 already present
            remap = mapOf(10L to 20L, 20L to 10L),
            deletedProfileIds = setOf(30L),
            confirmedKeepingIds = emptySet(),
            reservedNewIds = setOf(10L, 20L, 30L, 497L),
            metadataByOldId = mapOf(
                10L to ("HK-A" to "VLESS"),
                20L to ("JP-B" to "TROJAN"),
                30L to ("US-Deleted" to "VMESS"),
            ),
        )

        // IDs 10, 20, 30, 497 must be rewritten; non-colliding legacy 500 stays intact.
        assertEquals(setOf(10L, 20L, 30L, 497L), plan.deleteProfileIds)

        // HK-A moved to 20 across both days.
        val hkRows = plan.rewrittenRows.filter { it.profileId == 20L }
        assertEquals(2, hkRows.size)
        assertEquals(150L, hkRows.sumOf { it.uplinkBytes })
        assertEquals(260L, hkRows.sumOf { it.downlinkBytes })

        // JP-B moved to 10 cleanly despite swap.
        val jpRows = plan.rewrittenRows.filter { it.profileId == 10L }
        assertEquals(1, jpRows.size)
        assertEquals(300L, jpRows.first().uplinkBytes)

        // US-Deleted archived consistently onto one unique negative tombstone (< -2) across ALL days,
        // and its older day with empty snapshot backfilled from metadataByOldId!
        val deletedTombstoneId = plan.redirects.getValue(30L)
        assertTrue(deletedTombstoneId <= -3L)
        val deletedRows = plan.rewrittenRows.filter { it.profileId == deletedTombstoneId }
        assertEquals(2, deletedRows.size)
        assertEquals(800L, deletedRows.sumOf { it.uplinkBytes })
        assertEquals(950L, deletedRows.sumOf { it.downlinkBytes })
        assertTrue(deletedRows.all { it.profileName == "US-Deleted" && it.protocol == "VMESS" })

        // Colliding legacy 497 archived onto a distinct negative tombstone so new synced ID 497 starts at 0 bytes.
        val collidingTombstoneId = plan.redirects.getValue(497L)
        assertTrue(collidingTombstoneId <= -3L && collidingTombstoneId != deletedTombstoneId)
        assertTrue(plan.rewrittenRows.none { it.profileId == 30L || it.profileId == 497L })

        // NodeTrafficIds routes late in-flight deltas for deleted 30 straight onto its tombstone.
        val ids = NodeTrafficIds()
        ids.remap(plan.redirects)
        assertEquals(20L, ids.resolve(10L))
        assertEquals(10L, ids.resolve(20L))
        assertEquals(deletedTombstoneId, ids.resolve(30L))
    }

    @Test
    fun multiDayAggregationPicksLatestNonEmptyMetadataAndDisplayFallbackHidesNegativeIds() {
        val rows = listOf(
            // Live node with rename across days -> live profile wins
            NodeTrafficDailyEntity("2026-12-25", 1L, 100L, 200L, "Old-HK", "VLESS"),
            NodeTrafficDailyEntity("2026-12-29", 1L, 300L, 400L, "Mid-HK", "VLESS"),
            // Deleted tombstone with empty earlier day and populated later day -> later snapshot wins
            NodeTrafficDailyEntity("2026-12-24", -1L, 500L, 500L, "", ""),
            NodeTrafficDailyEntity("2026-12-28", -1L, 600L, 700L, "Archived-US", "SHADOWSOCKS"),
            // Legacy colliding tombstone with no snapshot anywhere -> shows localized deleted label WITHOUT #-2
            NodeTrafficDailyEntity("2026-12-27", -2L, 400L, 300L, "", ""),
            // Legacy pre-fix positive orphan -> shows localized Deleted #497
            NodeTrafficDailyEntity("2026-12-26", 497L, 200L, 100L, "", ""),
        )

        val ranked = rankNodeTraffic(
            rows = rows,
            startKey = "2026-12-01",
            endKey = "2026-12-29",
            includeProxy = true,
            minBytes = 1L,
        )
        assertEquals(4, ranked.size)

        // Highest total is tombstone -1 (2300 bytes)
        val archived = ranked[0]
        assertEquals(-1L, archived.profileId)
        assertEquals(1100L, archived.uplinkBytes)
        assertEquals(1200L, archived.downlinkBytes)
        assertEquals("Archived-US", archived.profileName)
        assertEquals("SHADOWSOCKS", archived.protocol)

        val liveProfile = ProxyProfileEntity(id = 1L, groupId = 1L, name = "Live-HK", protocol = "TROJAN")
        val liveTotal = ranked.first { it.profileId == 1L }
        assertEquals("Live-HK" to "Trojan", resolveNodeTrafficDisplay(liveTotal, liveProfile, "Deleted node") { "Deleted #$it" })

        // Archived tombstone shows saved snapshot & shortTag
        assertEquals("Archived-US" to "SS", resolveNodeTrafficDisplay(archived, null, "Deleted node") { "Deleted #$it" })

        // Empty-snapshot tombstone shows "Deleted node" and NEVER "#-2"
        val emptyTomb = ranked.first { it.profileId == -2L }
        val (tombName, tombProto) = resolveNodeTrafficDisplay(emptyTomb, null, "Deleted node") { "Deleted #$it" }
        assertEquals("Deleted node", tombName)
        assertFalse(tombName.contains("-2"))
        assertEquals("", tombProto)

        // Positive legacy orphan shows "Deleted #497"
        val legacy = ranked.first { it.profileId == 497L }
        assertEquals("Deleted #497" to "", resolveNodeTrafficDisplay(legacy, null, "Deleted node") { "Deleted #$it" })
    }

    @Test
    fun liveReloadAfterCloudSyncDeletesAndReusesIdClearsStaleTombstoneRedirect() {
        val ids = NodeTrafficIds()
        // Session 1 runs with profile 10. CloudSync deletes old 10 -> -1 and reuses ID 10 for a new node.
        ids.remap(
            ids = mapOf(10L to -1L),
            tombstoneMetadata = mapOf(-1L to ("Old-HK" to "VLESS")),
        )
        // Session 1 final flush before stop still routes old 10 to tombstone -1 with preserved metadata.
        assertEquals(-1L, ids.resolve(10L))
        assertEquals("Old-HK" to "VLESS", ids.tombstoneMetadata(-1L))

        // Session 2 captures epoch BEFORE reading Room, compiles new profile 10, then starts.
        val epochBeforeRead = ids.currentEpoch()
        ids.beginSession(epochBeforeRead, activeId = 10L, compiledIds = listOf(10L))

        // Brand-new live node 10 must NOT stay redirected to -1.
        assertEquals(10L, ids.resolve(10L))
        assertNull(ids.tombstoneMetadata(-1L))

        // If another remap commits AFTER epochBeforeRead and BEFORE beginSession, Session 1 keeps
        // its old redirect while Session 2 receives ONLY the post-read remap for its new node 10.
        val idsConcurrent = NodeTrafficIds()
        idsConcurrent.remap(
            ids = mapOf(10L to -1L),
            tombstoneMetadata = mapOf(-1L to ("Old-HK" to "VLESS")),
        )
        val session2Epoch = idsConcurrent.currentEpoch()
        // Concurrent refresh commits after Session 2 read Room (new node 10 moved to 100).
        idsConcurrent.remap(mapOf(10L to 100L))
        // Before Session 2 starts, Session 1's draining old 10 still lands on -1.
        assertEquals(-1L, idsConcurrent.resolve(10L))
        // Once Session 2 starts, Session 2's new 10 resolves to 100 (post-read remap preserved!).
        idsConcurrent.beginSession(session2Epoch, activeId = 10L, compiledIds = listOf(10L))
        assertEquals(100L, idsConcurrent.resolve(10L))
        assertNull(idsConcurrent.tombstoneMetadata(-1L))
    }

    @Test
    fun liveReloadAfterCloudSyncSwapClearsStaleSwapRedirects() {
        val ids = NodeTrafficIds()
        ids.remap(mapOf(10L to 20L, 20L to 10L))
        // Pre-reload draining deltas from Session 1 follow the swap.
        assertEquals(20L, ids.resolve(10L))
        assertEquals(10L, ids.resolve(20L))

        // Session 2 compiles against the post-swap DB.
        val epoch = ids.currentEpoch()
        ids.beginSession(epoch, activeId = 10L, compiledIds = listOf(10L, 20L))

        // Post-reload Session 2 IDs are already canonical; swap redirects must be gone.
        assertEquals(10L, ids.resolve(10L))
        assertEquals(20L, ids.resolve(20L))
    }

    @Test
    fun consecutiveSyncsAndDoubleSwapsWithoutRestartPreserveOriginalSessionMappings() {
        // Case 1: Sync 1 deletes 10 -> -1 and moves 20 -> 10; Sync 2 moves 10 -> 30.
        val ids = NodeTrafficIds()
        ids.remap(
            ids = mapOf(10L to -1L, 20L to 10L),
            tombstoneMetadata = mapOf(-1L to ("Deleted-10" to "TROJAN")),
        )
        ids.remap(mapOf(10L to 30L))
        assertEquals(-1L, ids.resolve(10L))
        assertEquals("Deleted-10" to "TROJAN", ids.tombstoneMetadata(-1L))
        assertEquals(30L, ids.resolve(20L))

        // Case 2: Double swap 10 <-> 11 twice returns to identity, and a third sync still composes cleanly.
        val swapIds = NodeTrafficIds()
        swapIds.remap(mapOf(10L to 11L, 11L to 10L))
        assertEquals(11L, swapIds.resolve(10L))
        assertEquals(10L, swapIds.resolve(11L))

        swapIds.remap(mapOf(10L to 11L, 11L to 10L))
        assertEquals(10L, swapIds.resolve(10L))
        assertEquals(11L, swapIds.resolve(11L))

        swapIds.remap(mapOf(10L to 30L))
        assertEquals(30L, swapIds.resolve(10L))
        assertEquals(11L, swapIds.resolve(11L))
    }

    @Test
    fun rowlessDeletedProfileRoutesLateFinalFlushOntoNegativeTombstoneWithPreservedMetadata() {
        // Node 497 was used briefly (<60s / <1 MiB), so node_traffic_daily has NO persisted row yet.
        // CloudSync / refresh deletes 497 and even reuses ID 497 for a brand-new profile.
        val plan1 = planNodeTrafficReconciliation(
            positiveRows = emptyList(),
            minExistingProfileId = 0L,
            remap = emptyMap(),
            deletedProfileIds = setOf(497L),
            confirmedKeepingIds = emptySet(),
            reservedNewIds = setOf(497L),
            metadataByOldId = mapOf(497L to ("JP-ShortLived" to "VLESS")),
        )

        // No 0-byte DB rows are written, yet a negative tombstone redirect + metadata ARE allocated.
        assertTrue(plan1.deleteProfileIds.isEmpty())
        assertTrue(plan1.rewrittenRows.isEmpty())
        val tomb497 = plan1.redirects.getValue(497L)
        assertTrue(tomb497 < 0L)
        assertEquals("JP-ShortLived" to "VLESS", plan1.tombstoneMetadata[tomb497])

        val ids = NodeTrafficIds()
        ids.remap(plan1.redirects, plan1.tombstoneMetadata)

        // A second rowless deletion before the first tombstone flushes to DB gets a DISTINCT tombstone ID.
        val plan2 = planNodeTrafficReconciliation(
            positiveRows = emptyList(),
            minExistingProfileId = minOf(0L, ids.minTombstoneId()),
            remap = emptyMap(),
            deletedProfileIds = setOf(498L),
            confirmedKeepingIds = emptySet(),
            reservedNewIds = setOf(497L, 498L),
            metadataByOldId = mapOf(498L to ("US-ShortLived" to "TROJAN")),
        )
        val tomb498 = plan2.redirects.getValue(498L)
        assertTrue(tomb498 < 0L && tomb498 != tomb497)
        assertEquals("US-ShortLived" to "TROJAN", plan2.tombstoneMetadata[tomb498])
        ids.remap(plan2.redirects, plan2.tombstoneMetadata)

        // Old core drains its final batch for 497 -> resolves to tomb497 with real metadata,
        // never inserting positive +497 (Deleted #497) and never crediting reused ID 497.
        val (resolvedDeltas, batchMeta) = HacBoxRepository.resolveTrafficDeltasForBatch(
            deltas = listOf(
                AppTrafficDelta(
                    app = "com.example.browser",
                    proxyUp = 4096L,
                    proxyDown = 16384L,
                    profileId = 497L,
                ),
            ),
            nodeTrafficIds = ids,
        )
        assertEquals(1, resolvedDeltas.size)
        assertEquals(tomb497, resolvedDeltas[0].profileId)
        assertEquals("JP-ShortLived" to "VLESS", batchMeta[tomb497])

        // Verify the flushed row renders the real node name & protocol (never "Deleted #497").
        val (metaName, metaProto) = batchMeta.getValue(tomb497)
        val flushedRow = NodeTrafficDailyEntity(
            dayKey = "2026-12-29",
            profileId = resolvedDeltas[0].profileId,
            uplinkBytes = resolvedDeltas[0].proxyUp,
            downlinkBytes = resolvedDeltas[0].proxyDown,
            profileName = metaName,
            protocol = metaProto,
        )
        val ranked = rankNodeTraffic(listOf(flushedRow), "2026-12-01", "2026-12-29", includeProxy = true, minBytes = 1L)
        assertEquals(1, ranked.size)
        val (displayName, displayProto) = resolveNodeTrafficDisplay(ranked[0], null, "Deleted node") { "Deleted #$it" }
        assertEquals("JP-ShortLived", displayName)
        assertEquals("VLESS", displayProto)
        assertFalse(displayName.contains("497"))
    }
}
