package com.hacrubin.hacbox.data.repo

// Subscription refresh and CloudSync can reallocate or swap Room IDs while a core
// session is running. Compose mappings across successive remaps, track a monotonic
// remap epoch so a newly compiled session clears pre-read redirects even on ID reuse
// or swaps, and retain negative tombstone metadata in memory for late final flushes.
internal class NodeTrafficIds {
    private var epoch: Long = 0L
    private var minAllocatedTombstoneId: Long = 0L
    private val redirects = mutableMapOf<Long, Long>()
    private val remapHistory = ArrayDeque<Pair<Long, Map<Long, Long>>>()
    private val tombstoneMeta = mutableMapOf<Long, Pair<String, String>>()

    fun currentEpoch(): Long = epoch

    fun minTombstoneId(): Long = minAllocatedTombstoneId

    fun resolve(id: Long): Long = redirects[id] ?: id

    fun tombstoneMetadata(id: Long): Pair<String, String>? =
        if (id < 0L) tombstoneMeta[id] else null

    fun remap(
        ids: Map<Long, Long>,
        tombstoneMetadata: Map<Long, Pair<String, String>> = emptyMap(),
    ) {
        val clean = ids.filter { (old, new) -> old > 0L && new != 0L && old != new }
        if (clean.isEmpty() && tombstoneMetadata.isEmpty()) return
        epoch++
        if (clean.isNotEmpty()) {
            applyStep(redirects, clean)
            remapHistory.addLast(epoch to clean)
            if (remapHistory.size > MAX_REMAP_HISTORY) {
                remapHistory.removeFirst()
            }
            for (target in clean.values) {
                if (target < minAllocatedTombstoneId) {
                    minAllocatedTombstoneId = target
                }
            }
        }
        tombstoneMetadata.forEach { (id, meta) ->
            if (id < 0L) {
                if (id < minAllocatedTombstoneId) {
                    minAllocatedTombstoneId = id
                }
                if (meta.first.isNotBlank() || meta.second.isNotBlank()) {
                    tombstoneMeta[id] = meta
                }
            }
        }
    }

    fun beginSession(
        capturedEpoch: Long,
        activeId: Long,
        compiledIds: Collection<Long>,
    ) {
        while (remapHistory.isNotEmpty() && remapHistory.first().first <= capturedEpoch) {
            remapHistory.removeFirst()
        }
        redirects.clear()
        if (remapHistory.isNotEmpty()) {
            for ((_, mapping) in remapHistory) {
                applyStep(redirects, mapping)
            }
            val live = HashSet<Long>(compiledIds.size + 1).apply {
                addAll(compiledIds)
                if (activeId > 0L) add(activeId)
            }
            redirects.keys.retainAll(live)
        }
        if (tombstoneMeta.isNotEmpty()) {
            val activeTombstones = redirects.values.filterTo(HashSet()) { it < 0L }
            tombstoneMeta.keys.retainAll(activeTombstones)
        }
    }

    private companion object {
        private const val MAX_REMAP_HISTORY = 64

        private fun applyStep(target: MutableMap<Long, Long>, ids: Map<Long, Long>) {
            target.entries.forEach { entry ->
                ids[entry.value]?.let { entry.setValue(it) }
            }
            ids.forEach { (old, new) ->
                if (old > 0L && new != 0L && old != new) {
                    target.putIfAbsent(old, new)
                }
            }
            val it = target.entries.iterator()
            while (it.hasNext()) {
                val entry = it.next()
                if (entry.key == entry.value) {
                    it.remove()
                }
            }
        }
    }
}
