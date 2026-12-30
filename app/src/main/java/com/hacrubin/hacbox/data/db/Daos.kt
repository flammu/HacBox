package com.hacrubin.hacbox.data.db

import androidx.room.Dao
import androidx.room.Delete
import androidx.room.Insert
import androidx.room.OnConflictStrategy
import androidx.room.Query
import androidx.room.Transaction
import androidx.room.Update
import kotlinx.coroutines.flow.Flow

@Dao
interface ProxyGroupDao {
    @Query("SELECT * FROM proxy_groups ORDER BY orderIndex ASC, id ASC")
    fun observeAll(): Flow<List<ProxyGroupEntity>>

    @Query("SELECT * FROM proxy_groups ORDER BY orderIndex ASC, id ASC")
    suspend fun getAll(): List<ProxyGroupEntity>

    @Query("SELECT * FROM proxy_groups WHERE id = :id")
    suspend fun getById(id: Long): ProxyGroupEntity?

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insert(group: ProxyGroupEntity): Long

    @Update
    suspend fun update(group: ProxyGroupEntity)

    @Delete
    suspend fun delete(group: ProxyGroupEntity)

    @Query("UPDATE proxy_groups SET orderIndex = :orderIndex WHERE id = :id")
    suspend fun updateOrder(id: Long, orderIndex: Int)

    @Query("SELECT COUNT(*) FROM proxy_groups")
    suspend fun count(): Int

    @Query("DELETE FROM proxy_groups")
    suspend fun deleteAll()
}

@Dao
interface ProxyProfileDao {
    @Query("SELECT * FROM proxy_profiles ORDER BY groupId ASC, orderIndex ASC, id ASC")
    fun observeAll(): Flow<List<ProxyProfileEntity>>

    @Query("SELECT * FROM proxy_profiles ORDER BY groupId ASC, orderIndex ASC, id ASC")
    suspend fun getAll(): List<ProxyProfileEntity>

    @Query("SELECT * FROM proxy_profiles WHERE groupId = :groupId ORDER BY orderIndex ASC, id ASC")
    fun observeByGroup(groupId: Long): Flow<List<ProxyProfileEntity>>

    @Query("SELECT * FROM proxy_profiles WHERE groupId = :groupId ORDER BY orderIndex ASC, id ASC")
    suspend fun getByGroup(groupId: Long): List<ProxyProfileEntity>

    @Query("SELECT COALESCE(MAX(orderIndex) + 1, 0) FROM proxy_profiles WHERE groupId = :groupId")
    suspend fun nextOrderIndex(groupId: Long): Int

    @Query("SELECT * FROM proxy_profiles WHERE id = :id")
    suspend fun getById(id: Long): ProxyProfileEntity?

    @Query("SELECT * FROM proxy_profiles WHERE id = :id")
    fun observeById(id: Long): Flow<ProxyProfileEntity?>

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insert(profile: ProxyProfileEntity): Long

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insertAll(profiles: List<ProxyProfileEntity>): List<Long>

    @Update
    suspend fun update(profile: ProxyProfileEntity)

    @Delete
    suspend fun delete(profile: ProxyProfileEntity)

    @Query("DELETE FROM proxy_profiles WHERE groupId = :groupId")
    suspend fun deleteByGroup(groupId: Long)

    @Query("""UPDATE proxy_profiles SET latencyMs = :latencyMs
        WHERE id = :id AND groupId = :groupId AND protocol = :protocol
        AND server = :server AND serverPort = :port AND configJson = :config
        AND (:latencyMs != -1 OR latencyMs = 0)""")
    suspend fun updateProbeLatency(
        id: Long, groupId: Long, protocol: String, server: String, port: Int, config: String, latencyMs: Int,
    ): Int

    @Transaction
    suspend fun updateProbeLatencies(updates: List<Pair<ProxyProfileEntity, Int>>) {
        for ((profile, latencyMs) in updates) {
            updateProbeLatency(
                profile.id,
                profile.groupId,
                profile.protocol,
                profile.server,
                profile.serverPort,
                profile.configJson,
                latencyMs,
            )
        }
    }

    @Query("UPDATE proxy_profiles SET latencyMs = -1 WHERE groupId = :groupId")
    suspend fun clearLatencyByGroup(groupId: Long)

    @Query("DELETE FROM proxy_profiles WHERE groupId = :groupId AND latencyMs = 0 AND id != :keepId")
    suspend fun deleteFailedInGroup(groupId: Long, keepId: Long = -1L)

    @Query("UPDATE proxy_profiles SET uplinkBytes = uplinkBytes + :up, downlinkBytes = downlinkBytes + :down WHERE id = :id")
    suspend fun addTraffic(id: Long, up: Long, down: Long)

    @Query("UPDATE proxy_profiles SET uplinkBytes = 0, downlinkBytes = 0")
    suspend fun resetAllTraffic()
}

@Dao
interface RoutingRuleDao {
    @Query("SELECT * FROM routing_rules ORDER BY orderIndex ASC, id ASC")
    fun observeAll(): Flow<List<RoutingRuleEntity>>

    @Query("SELECT * FROM routing_rules ORDER BY orderIndex ASC, id ASC")
    suspend fun getAll(): List<RoutingRuleEntity>

    @Query("SELECT * FROM routing_rules WHERE enabled = 1 ORDER BY orderIndex ASC, id ASC")
    suspend fun getEnabled(): List<RoutingRuleEntity>

    @Query("SELECT * FROM routing_rules WHERE originGroupId = :originGroupId ORDER BY orderIndex ASC, id ASC")
    suspend fun getByOriginGroup(originGroupId: Long): List<RoutingRuleEntity>

    @Query("SELECT * FROM routing_rules WHERE profileId = :profileId AND originGroupId = 0 ORDER BY orderIndex ASC, id ASC")
    suspend fun getByProfileId(profileId: String): List<RoutingRuleEntity>

    @Query("DELETE FROM routing_rules WHERE profileId = :profileId AND originGroupId = 0")
    suspend fun deleteByProfileId(profileId: String)

    @Query("DELETE FROM routing_rules WHERE originGroupId = :originGroupId")
    suspend fun deleteByOriginGroup(originGroupId: Long)

    @Query("DELETE FROM routing_rules WHERE originGroupId = :originGroupId AND profileId != '__user__'")
    suspend fun deleteImportedByOriginGroup(originGroupId: Long)

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insert(rule: RoutingRuleEntity): Long

    @Update
    suspend fun update(rule: RoutingRuleEntity)

    @Delete
    suspend fun delete(rule: RoutingRuleEntity)

    @Query("UPDATE routing_rules SET enabled = :enabled WHERE id = :id")
    suspend fun setEnabled(id: Long, enabled: Boolean)

    @Query("UPDATE routing_rules SET orderIndex = :orderIndex WHERE id = :id")
    suspend fun updateOrder(id: Long, orderIndex: Int)

    @Query("DELETE FROM routing_rules")
    suspend fun deleteAll()

    @Query("SELECT COUNT(*) FROM routing_rules")
    suspend fun count(): Int
}

@Dao
interface PolicyGroupDao {
    @Query("SELECT * FROM policy_groups ORDER BY orderIndex ASC, id ASC")
    fun observeAll(): Flow<List<PolicyGroupEntity>>

    @Query("SELECT * FROM policy_groups ORDER BY orderIndex ASC, id ASC")
    suspend fun getAll(): List<PolicyGroupEntity>

    @Query("SELECT * FROM policy_groups WHERE id = :id")
    suspend fun getById(id: Long): PolicyGroupEntity?

    @Query("SELECT * FROM policy_groups WHERE tag = :tag LIMIT 1")
    suspend fun getByTag(tag: String): PolicyGroupEntity?

    @Query("SELECT * FROM policy_groups WHERE originGroupId = :originGroupId ORDER BY orderIndex ASC, id ASC")
    suspend fun getByOriginGroup(originGroupId: Long): List<PolicyGroupEntity>

    @Query("SELECT * FROM policy_groups WHERE tag = :tag AND originGroupId = :originGroupId LIMIT 1")
    suspend fun getByTagAndOrigin(tag: String, originGroupId: Long): PolicyGroupEntity?

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insert(group: PolicyGroupEntity): Long

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insertAll(groups: List<PolicyGroupEntity>): List<Long>

    @Update
    suspend fun update(group: PolicyGroupEntity)

    @Delete
    suspend fun delete(group: PolicyGroupEntity)

    @Query("DELETE FROM policy_groups WHERE id = :id")
    suspend fun deleteById(id: Long)

    @Query("UPDATE policy_groups SET selected = :selected WHERE tag = :tag")
    suspend fun updateSelected(tag: String, selected: String)

    @Query("UPDATE policy_groups SET selected = :selected WHERE tag = :tag AND originGroupId = :originGroupId")
    suspend fun updateSelectedForOrigin(tag: String, selected: String, originGroupId: Long)

    @Query("DELETE FROM policy_groups WHERE originGroupId = :originGroupId")
    suspend fun deleteByOriginGroup(originGroupId: Long)

    @Query("SELECT COUNT(*) FROM policy_groups WHERE originGroupId = :originGroupId")
    suspend fun countByOriginGroup(originGroupId: Long): Int

    @Query("UPDATE policy_groups SET orderIndex = :orderIndex WHERE id = :id")
    suspend fun updateOrder(id: Long, orderIndex: Int)

    @Query("DELETE FROM policy_groups")
    suspend fun deleteAll()

    @Query("SELECT COUNT(*) FROM policy_groups")
    suspend fun count(): Int
}

data class NodeProfileMetadataRow(
    val id: Long,
    val name: String,
    val protocol: String,
)

internal data class NodeTrafficReconcilePlan(
    val deleteProfileIds: Set<Long>,
    val rewrittenRows: List<NodeTrafficDailyEntity>,
    val redirects: Map<Long, Long>,
    val tombstoneMetadata: Map<Long, Pair<String, String>> = emptyMap(),
)

data class NodeTrafficReconcileResult(
    val redirects: Map<Long, Long> = emptyMap(),
    val tombstoneMetadata: Map<Long, Pair<String, String>> = emptyMap(),
) {
    val isNotEmpty: Boolean
        get() = redirects.isNotEmpty() || tombstoneMetadata.isNotEmpty()
}

internal fun planNodeTrafficReconciliation(
    positiveRows: List<NodeTrafficDailyEntity>,
    minExistingProfileId: Long,
    remap: Map<Long, Long>,
    deletedProfileIds: Set<Long>,
    confirmedKeepingIds: Set<Long>,
    reservedNewIds: Set<Long>,
    metadataByOldId: Map<Long, Pair<String, String>> = emptyMap(),
): NodeTrafficReconcilePlan {
    val cleanRemap = remap.filter { (old, new) -> old > 0L && new > 0L && old != new }
    val occupiedTargets = HashSet<Long>(reservedNewIds.size + cleanRemap.size).apply {
        addAll(reservedNewIds)
        addAll(cleanRemap.values)
    }
    var nextTombstone = minOf(0L, minExistingProfileId) - 1L
    val tombstoneByOldId = LinkedHashMap<Long, Long>()
    val positiveIdsPresent = positiveRows.asSequence()
        .map { it.profileId }
        .filter { it > 0L }
        .distinct()
        .sorted()
        .toList()

    val targetByOldId = LinkedHashMap<Long, Long>()
    for (pid in positiveIdsPresent) {
        when {
            pid in cleanRemap -> targetByOldId[pid] = cleanRemap.getValue(pid)
            pid in confirmedKeepingIds -> Unit
            pid in deletedProfileIds -> {
                val tomb = tombstoneByOldId.getOrPut(pid) { nextTombstone-- }
                targetByOldId[pid] = tomb
            }
            pid in occupiedTargets -> {
                // Legacy pre-fix orphan whose positive ID collides with a newly synced or remapped ID.
                val tomb = tombstoneByOldId.getOrPut(pid) { nextTombstone-- }
                targetByOldId[pid] = tomb
            }
        }
    }

    // Allocate negative tombstone redirects for ALL deleted profiles even when no persisted
    // node_traffic_daily row exists yet (<60s / <1 MiB), so late final-flush deltas land on
    // a dedicated negative tombstone with preserved metadata without writing 0-byte rows.
    for (pid in deletedProfileIds.asSequence().filter { it > 0L }.sorted()) {
        if (pid !in cleanRemap && pid !in confirmedKeepingIds && pid !in tombstoneByOldId) {
            tombstoneByOldId[pid] = nextTombstone--
        }
    }

    val rowMetaByOldId = HashMap<Long, Pair<String, String>>()
    if (tombstoneByOldId.isNotEmpty() && positiveRows.isNotEmpty()) {
        for (row in positiveRows.sortedBy { it.dayKey }) {
            if (row.profileId !in tombstoneByOldId) continue
            val prev = rowMetaByOldId[row.profileId]
            val name = row.profileName.ifBlank { prev?.first.orEmpty() }
            val proto = row.protocol.ifBlank { prev?.second.orEmpty() }
            if (name.isNotBlank() || proto.isNotBlank()) {
                rowMetaByOldId[row.profileId] = name to proto
            }
        }
    }

    val tombstoneMetadata = LinkedHashMap<Long, Pair<String, String>>(tombstoneByOldId.size)
    for ((oldId, tombId) in tombstoneByOldId) {
        val primary = metadataByOldId[oldId]
        val fromRows = rowMetaByOldId[oldId]
        val resolvedName = primary?.first.orEmpty().ifBlank { fromRows?.first.orEmpty() }
        val resolvedProtocol = primary?.second.orEmpty().ifBlank { fromRows?.second.orEmpty() }
        if (resolvedName.isNotBlank() || resolvedProtocol.isNotBlank()) {
            tombstoneMetadata[tombId] = resolvedName to resolvedProtocol
        }
    }

    val redirects = LinkedHashMap<Long, Long>(cleanRemap.size + tombstoneByOldId.size).apply {
        putAll(cleanRemap)
        putAll(tombstoneByOldId)
    }

    if (targetByOldId.isEmpty()) {
        return NodeTrafficReconcilePlan(
            deleteProfileIds = emptySet(),
            rewrittenRows = emptyList(),
            redirects = redirects,
            tombstoneMetadata = tombstoneMetadata,
        )
    }

    val rewritten = ArrayList<NodeTrafficDailyEntity>(positiveRows.size)
    for (row in positiveRows) {
        val targetId = targetByOldId[row.profileId] ?: continue
        val fallbackMeta = metadataByOldId[row.profileId]
        val resolvedName = row.profileName.ifBlank { fallbackMeta?.first.orEmpty() }
        val resolvedProtocol = row.protocol.ifBlank { fallbackMeta?.second.orEmpty() }
        rewritten += NodeTrafficDailyEntity(
            dayKey = row.dayKey,
            profileId = targetId,
            uplinkBytes = row.uplinkBytes,
            downlinkBytes = row.downlinkBytes,
            profileName = resolvedName,
            protocol = resolvedProtocol,
        )
    }

    return NodeTrafficReconcilePlan(
        deleteProfileIds = targetByOldId.keys,
        rewrittenRows = rewritten,
        redirects = redirects,
        tombstoneMetadata = tombstoneMetadata,
    )
}

@Dao
interface TrafficStatsDao {
    @Query("SELECT * FROM node_traffic_daily WHERE dayKey >= :sinceDayKey ORDER BY dayKey ASC")
    fun observeNodesSince(sinceDayKey: String): Flow<List<NodeTrafficDailyEntity>>

    @Query("SELECT id, name, protocol FROM proxy_profiles WHERE id IN (:ids)")
    suspend fun getProfileMetadataByIds(ids: List<Long>): List<NodeProfileMetadataRow>

    @Query("SELECT * FROM node_traffic_daily WHERE profileId > 0")
    suspend fun getAllPositiveNodeHistory(): List<NodeTrafficDailyEntity>

    @Query("SELECT COALESCE(MIN(profileId), 0) FROM node_traffic_daily")
    suspend fun getMinNodeProfileId(): Long

    @Query(
        "UPDATE node_traffic_daily SET " +
            "profileName = COALESCE(NULLIF((SELECT p.name FROM proxy_profiles p WHERE p.id = node_traffic_daily.profileId), ''), profileName), " +
            "protocol = COALESCE(NULLIF((SELECT p.protocol FROM proxy_profiles p WHERE p.id = node_traffic_daily.profileId), ''), protocol) " +
            "WHERE profileId > 0 AND EXISTS (SELECT 1 FROM proxy_profiles p WHERE p.id = node_traffic_daily.profileId)",
    )
    suspend fun backfillNodeMetadataFromProfiles()

    @Query(
        "UPDATE node_traffic_daily SET " +
            "uplinkBytes = uplinkBytes + :up, " +
            "downlinkBytes = downlinkBytes + :down, " +
            "profileName = CASE WHEN :profileName != '' THEN :profileName ELSE profileName END, " +
            "protocol = CASE WHEN :protocol != '' THEN :protocol ELSE protocol END " +
            "WHERE dayKey = :dayKey AND profileId = :profileId",
    )
    suspend fun addNodeIfExists(
        dayKey: String,
        profileId: Long,
        up: Long,
        down: Long,
        profileName: String = "",
        protocol: String = "",
    ): Int

    @Query(
        "UPDATE node_traffic_daily SET " +
            "uplinkBytes = uplinkBytes + :up, " +
            "downlinkBytes = downlinkBytes + :down, " +
            "profileName = CASE WHEN profileName = '' AND :profileName != '' THEN :profileName ELSE profileName END, " +
            "protocol = CASE WHEN protocol = '' AND :protocol != '' THEN :protocol ELSE protocol END " +
            "WHERE dayKey = :dayKey AND profileId = :profileId",
    )
    suspend fun mergeNodeIfExists(
        dayKey: String,
        profileId: Long,
        up: Long,
        down: Long,
        profileName: String = "",
        protocol: String = "",
    ): Int

    @Insert(onConflict = OnConflictStrategy.IGNORE)
    suspend fun insertNodeIgnore(entity: NodeTrafficDailyEntity): Long

    @Query("SELECT * FROM node_traffic_daily WHERE profileId IN (:ids)")
    suspend fun getNodeHistory(ids: List<Long>): List<NodeTrafficDailyEntity>

    @Query("DELETE FROM node_traffic_daily WHERE profileId IN (:ids)")
    suspend fun deleteNodeHistory(ids: List<Long>)

    // Called inside profile replacement / dedup / CloudSync transactions.
    // Remaps surviving nodes, archives deleted or colliding positive IDs onto unique
    // negative tombstones preserving their (profileName, protocol) snapshots, and returns
    // the full oldId -> newOrTombstoneId redirect map for NodeTrafficIds.
    suspend fun reconcileNodeHistory(
        remap: Map<Long, Long>,
        deletedProfileIds: Set<Long> = emptySet(),
        confirmedKeepingIds: Set<Long> = emptySet(),
        reservedNewIds: Set<Long> = emptySet(),
        metadataByOldId: Map<Long, Pair<String, String>> = emptyMap(),
        minAllocatedTombstoneId: Long = 0L,
    ): NodeTrafficReconcileResult {
        val positiveRows = getAllPositiveNodeHistory()
        val minId = minOf(getMinNodeProfileId(), minAllocatedTombstoneId)
        val plan = planNodeTrafficReconciliation(
            positiveRows = positiveRows,
            minExistingProfileId = minId,
            remap = remap,
            deletedProfileIds = deletedProfileIds,
            confirmedKeepingIds = confirmedKeepingIds,
            reservedNewIds = reservedNewIds,
            metadataByOldId = metadataByOldId,
        )
        if (plan.deleteProfileIds.isNotEmpty()) {
            plan.deleteProfileIds.toList().chunked(900).forEach { deleteNodeHistory(it) }
            plan.rewrittenRows.forEach { row ->
                mergeNodeTraffic(
                    dayKey = row.dayKey,
                    profileId = row.profileId,
                    up = row.uplinkBytes,
                    down = row.downlinkBytes,
                    profileName = row.profileName,
                    protocol = row.protocol,
                )
            }
        }
        return NodeTrafficReconcileResult(
            redirects = plan.redirects,
            tombstoneMetadata = plan.tombstoneMetadata,
        )
    }

    suspend fun remapNodeHistory(remap: Map<Long, Long>) {
        val moved = remap.filter { (old, new) -> old > 0L && new > 0L && old != new }
        val chunks = moved.keys.chunked(900)
        val rows = chunks.flatMap { getNodeHistory(it) }
        if (rows.isEmpty()) return
        chunks.forEach { deleteNodeHistory(it) }
        rows.forEach { row ->
            mergeNodeTraffic(
                dayKey = row.dayKey,
                profileId = moved.getValue(row.profileId),
                up = row.uplinkBytes,
                down = row.downlinkBytes,
                profileName = row.profileName,
                protocol = row.protocol,
            )
        }
    }

    suspend fun addNodeTraffic(
        dayKey: String,
        profileId: Long,
        up: Long,
        down: Long,
        profileName: String = "",
        protocol: String = "",
    ) {
        if (addNodeIfExists(dayKey, profileId, up, down, profileName, protocol) == 0) {
            val inserted = insertNodeIgnore(
                NodeTrafficDailyEntity(dayKey, profileId, up, down, profileName, protocol),
            )
            if (inserted == -1L) addNodeIfExists(dayKey, profileId, up, down, profileName, protocol)
        }
    }

    suspend fun mergeNodeTraffic(
        dayKey: String,
        profileId: Long,
        up: Long,
        down: Long,
        profileName: String = "",
        protocol: String = "",
    ) {
        if (mergeNodeIfExists(dayKey, profileId, up, down, profileName, protocol) == 0) {
            val inserted = insertNodeIgnore(
                NodeTrafficDailyEntity(dayKey, profileId, up, down, profileName, protocol),
            )
            if (inserted == -1L) mergeNodeIfExists(dayKey, profileId, up, down, profileName, protocol)
        }
    }

    @Query("DELETE FROM node_traffic_daily WHERE dayKey < :cutoffDayKey")
    suspend fun pruneNodesBefore(cutoffDayKey: String)

    @Query("DELETE FROM node_traffic_daily")
    suspend fun clearAllNodes()

    @Query("SELECT * FROM app_traffic_daily WHERE dayKey >= :sinceDayKey ORDER BY dayKey ASC")
    fun observeDailySince(sinceDayKey: String): Flow<List<AppTrafficDailyEntity>>

    @Query("SELECT * FROM domain_traffic_daily WHERE dayKey >= :sinceDayKey ORDER BY dayKey ASC")
    fun observeDomainDailySince(sinceDayKey: String): Flow<List<DomainTrafficDailyEntity>>

    @Query("SELECT * FROM traffic_hourly WHERE dayKey = :dayKey ORDER BY hour ASC")
    fun observeHourlyForDay(dayKey: String): Flow<List<TrafficHourlyEntity>>

    @Query(
        "SELECT EXISTS(SELECT 1 FROM app_traffic_daily LIMIT 1) " +
            "OR EXISTS(SELECT 1 FROM domain_traffic_daily LIMIT 1) " +
            "OR EXISTS(SELECT 1 FROM node_traffic_daily LIMIT 1) " +
            "OR EXISTS(SELECT 1 FROM traffic_hourly LIMIT 1)",
    )
    fun observeHasAnyHistory(): Flow<Boolean>

    @Query(
        "UPDATE app_traffic_daily SET proxyUp = proxyUp + :pu, proxyDown = proxyDown + :pd, " +
            "directUp = directUp + :du, directDown = directDown + :dd " +
            "WHERE dayKey = :dayKey AND packageName = :packageName",
    )
    suspend fun addDailyIfExists(
        dayKey: String,
        packageName: String,
        pu: Long,
        pd: Long,
        du: Long,
        dd: Long,
    ): Int

    @Insert(onConflict = OnConflictStrategy.IGNORE)
    suspend fun insertDailyIgnore(entity: AppTrafficDailyEntity): Long

    @Query(
        "UPDATE traffic_hourly SET proxyUp = proxyUp + :pu, proxyDown = proxyDown + :pd, " +
            "directUp = directUp + :du, directDown = directDown + :dd " +
            "WHERE dayKey = :dayKey AND hour = :hour",
    )
    suspend fun addHourlyIfExists(
        dayKey: String,
        hour: Int,
        pu: Long,
        pd: Long,
        du: Long,
        dd: Long,
    ): Int

    @Insert(onConflict = OnConflictStrategy.IGNORE)
    suspend fun insertHourlyIgnore(entity: TrafficHourlyEntity): Long

    @Transaction
    suspend fun recordBatch(
        dayKey: String,
        hour: Int,
        deltas: List<com.hacrubin.hacbox.data.model.AppTrafficDelta>,
        dailyCutoffDayKey: String,
        hourlyCutoffDayKey: String,
        tombstoneMetadata: Map<Long, Pair<String, String>> = emptyMap(),
    ) {
        var hourPu = 0L
        var hourPd = 0L
        var hourDu = 0L
        var hourDd = 0L
        val positiveProfileIds = deltas.asSequence()
            .filter { it.profileId > 0L && (it.proxyUp > 0L || it.proxyDown > 0L) }
            .map { it.profileId }
            .distinct()
            .toList()
        val metaById = if (positiveProfileIds.isEmpty()) {
            emptyMap()
        } else {
            positiveProfileIds.chunked(900)
                .flatMap { getProfileMetadataByIds(it) }
                .associateBy { it.id }
        }
        for (d in deltas) {
            val pu = d.proxyUp.coerceAtLeast(0L)
            val pd = d.proxyDown.coerceAtLeast(0L)
            val du = d.directUp.coerceAtLeast(0L)
            val dd = d.directDown.coerceAtLeast(0L)
            if (pu == 0L && pd == 0L && du == 0L && dd == 0L) continue
            val pkg = d.app.trim()
            if (addDailyIfExists(dayKey, pkg, pu, pd, du, dd) == 0) {
                val inserted = insertDailyIgnore(AppTrafficDailyEntity(dayKey, pkg, pu, pd, du, dd))
                if (inserted == -1L) {
                    addDailyIfExists(dayKey, pkg, pu, pd, du, dd)
                }
            }
            // Use the same deltas and transaction as the app and hourly totals.
            // Accept negative tombstone IDs redirected from recently deleted nodes so late
            // in-flight samples never recreate orphaned positive #<id> rows.
            if (d.profileId != 0L && (pu > 0L || pd > 0L)) {
                val (profileName, protocol) = if (d.profileId > 0L) {
                    val meta = metaById[d.profileId]
                    meta?.name.orEmpty() to meta?.protocol.orEmpty()
                } else {
                    tombstoneMetadata[d.profileId] ?: ("" to "")
                }
                addNodeTraffic(
                    dayKey = dayKey,
                    profileId = d.profileId,
                    up = pu,
                    down = pd,
                    profileName = profileName,
                    protocol = protocol,
                )
            }
            hourPu += pu
            hourPd += pd
            hourDu += du
            hourDd += dd
        }
        if (hourPu > 0L || hourPd > 0L || hourDu > 0L || hourDd > 0L) {
            if (addHourlyIfExists(dayKey, hour, hourPu, hourPd, hourDu, hourDd) == 0) {
                val inserted = insertHourlyIgnore(TrafficHourlyEntity(dayKey, hour, hourPu, hourPd, hourDu, hourDd))
                if (inserted == -1L) {
                    addHourlyIfExists(dayKey, hour, hourPu, hourPd, hourDu, hourDd)
                }
            }
        }
        pruneDailyBefore(dailyCutoffDayKey)
        pruneNodesBefore(dailyCutoffDayKey)
        pruneHourlyBefore(hourlyCutoffDayKey)
    }

    @Query("DELETE FROM app_traffic_daily WHERE dayKey < :cutoffDayKey")
    suspend fun pruneDailyBefore(cutoffDayKey: String)

    @Query("DELETE FROM traffic_hourly WHERE dayKey < :cutoffDayKey")
    suspend fun pruneHourlyBefore(cutoffDayKey: String)

    @Query(
        "UPDATE domain_traffic_daily SET proxyUp = proxyUp + :pu, proxyDown = proxyDown + :pd, " +
            "directUp = directUp + :du, directDown = directDown + :dd " +
            "WHERE dayKey = :dayKey AND domain = :domain",
    )
    suspend fun addDomainDailyIfExists(
        dayKey: String,
        domain: String,
        pu: Long,
        pd: Long,
        du: Long,
        dd: Long,
    ): Int

    @Insert(onConflict = OnConflictStrategy.IGNORE)
    suspend fun insertDomainDailyIgnore(entity: DomainTrafficDailyEntity): Long

    @Query("DELETE FROM domain_traffic_daily WHERE dayKey < :cutoffDayKey")
    suspend fun pruneDomainDailyBefore(cutoffDayKey: String)

    @Query(
        "DELETE FROM domain_traffic_daily WHERE dayKey = :dayKey AND domain NOT IN (" +
            "SELECT domain FROM domain_traffic_daily WHERE dayKey = :dayKey " +
            "ORDER BY (proxyUp + proxyDown + directUp + directDown) DESC LIMIT 120)",
    )
    suspend fun trimTopDomainsForDay(dayKey: String)

    @Transaction
    suspend fun recordDomainBatch(
        dayKey: String,
        deltas: List<com.hacrubin.hacbox.data.model.DomainTrafficDelta>,
        dailyCutoffDayKey: String,
    ) {
        var wroteAny = false
        for (d in deltas) {
            val pu = d.proxyUp.coerceAtLeast(0L)
            val pd = d.proxyDown.coerceAtLeast(0L)
            val du = d.directUp.coerceAtLeast(0L)
            val dd = d.directDown.coerceAtLeast(0L)
            val dom = d.domain.trim().lowercase()
            if (dom.isEmpty() || (pu == 0L && pd == 0L && du == 0L && dd == 0L)) continue
            if (addDomainDailyIfExists(dayKey, dom, pu, pd, du, dd) == 0) {
                val inserted = insertDomainDailyIgnore(DomainTrafficDailyEntity(dayKey, dom, pu, pd, du, dd))
                if (inserted == -1L) {
                    addDomainDailyIfExists(dayKey, dom, pu, pd, du, dd)
                }
            }
            wroteAny = true
        }
        if (wroteAny) {
            trimTopDomainsForDay(dayKey)
            pruneDomainDailyBefore(dailyCutoffDayKey)
        }
    }

    @Query("DELETE FROM app_traffic_daily")
    suspend fun clearAllDaily()

    @Query("DELETE FROM domain_traffic_daily")
    suspend fun clearAllDomainDaily()

    @Query("DELETE FROM traffic_hourly")
    suspend fun clearAllHourly()

    @Transaction
    suspend fun clearAll() {
        clearAllDaily()
        clearAllNodes()
        clearAllDomainDaily()
        clearAllHourly()
    }
}

@Dao
interface RoutingProfileDao {
    @Query("SELECT * FROM routing_profiles ORDER BY orderIndex ASC, id ASC")
    fun observeAll(): Flow<List<RoutingProfileEntity>>

    @Query("SELECT * FROM routing_profiles ORDER BY orderIndex ASC, id ASC")
    suspend fun getAll(): List<RoutingProfileEntity>

    @Query("SELECT * FROM routing_profiles WHERE id = :id LIMIT 1")
    suspend fun getById(id: String): RoutingProfileEntity?

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun upsert(profile: RoutingProfileEntity)

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun upsertAll(profiles: List<RoutingProfileEntity>)

    @Query("DELETE FROM routing_profiles WHERE id = :id")
    suspend fun deleteById(id: String)

    @Query("DELETE FROM routing_profiles WHERE originGroupId = :originGroupId")
    suspend fun deleteByOriginGroup(originGroupId: Long)

    @Query("DELETE FROM routing_profiles")
    suspend fun deleteAll()
}

@Dao
interface CustomRuleSetDao {
    @Query("SELECT * FROM custom_rule_sets ORDER BY tag ASC")
    fun observeAll(): Flow<List<CustomRuleSetEntity>>

    @Query("SELECT * FROM custom_rule_sets ORDER BY tag ASC")
    suspend fun getAll(): List<CustomRuleSetEntity>

    @Query("SELECT * FROM custom_rule_sets WHERE tag = :tag LIMIT 1")
    suspend fun getByTag(tag: String): CustomRuleSetEntity?

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun upsert(entry: CustomRuleSetEntity)

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun upsertAll(entries: List<CustomRuleSetEntity>)

    @Query("DELETE FROM custom_rule_sets WHERE tag = :tag")
    suspend fun deleteByTag(tag: String)

    @Query("DELETE FROM custom_rule_sets")
    suspend fun deleteAll()
}

@Dao
interface SyncTxDao {
    @Query("SELECT * FROM sync_tx_state WHERE id = 1 LIMIT 1")
    suspend fun get(): SyncTxStateEntity?

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun upsert(state: SyncTxStateEntity)
}
