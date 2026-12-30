package com.hacrubin.hacbox.ui.screens

import com.hacrubin.hacbox.data.db.NodeTrafficDailyEntity
import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.model.ProxyProtocol

internal data class NodeTrafficTotal(
    val profileId: Long,
    val uplinkBytes: Long,
    val downlinkBytes: Long,
    val profileName: String = "",
    val protocol: String = "",
)

internal fun rankNodeTraffic(
    rows: List<NodeTrafficDailyEntity>,
    startKey: String,
    endKey: String,
    includeProxy: Boolean,
    minBytes: Long,
): List<NodeTrafficTotal> {
    if (!includeProxy) return emptyList()
    return rows.asSequence()
        .filter { it.dayKey in startKey..endKey }
        .groupBy { it.profileId }
        .map { (id, days) ->
            val orderedDesc = days.sortedByDescending { it.dayKey }
            val latestName = orderedDesc.asSequence()
                .map { it.profileName.trim() }
                .firstOrNull { it.isNotEmpty() }
                .orEmpty()
            val latestProtocol = orderedDesc.asSequence()
                .map { it.protocol.trim() }
                .firstOrNull { it.isNotEmpty() }
                .orEmpty()
            NodeTrafficTotal(
                profileId = id,
                uplinkBytes = days.sumOf { it.uplinkBytes },
                downlinkBytes = days.sumOf { it.downlinkBytes },
                profileName = latestName,
                protocol = latestProtocol,
            )
        }
        .filter { it.uplinkBytes + it.downlinkBytes >= minBytes.coerceAtLeast(1L) }
        .sortedByDescending { it.uplinkBytes + it.downlinkBytes }
}

internal fun resolveNodeTrafficDisplay(
    node: NodeTrafficTotal,
    liveProfile: ProxyProfileEntity?,
    deletedFallback: String,
    deletedWithIdFallback: (Long) -> String,
): Pair<String, String> {
    val name = liveProfile?.name?.trim()?.takeIf { it.isNotEmpty() }
        ?: node.profileName.trim().takeIf { it.isNotEmpty() }
        ?: if (node.profileId > 0L) deletedWithIdFallback(node.profileId) else deletedFallback
    val rawProto = liveProfile?.protocol?.trim()?.takeIf { it.isNotEmpty() }
        ?: node.protocol.trim().takeIf { it.isNotEmpty() }
        ?: ""
    val protocolTag = if (rawProto.isEmpty()) {
        ""
    } else {
        runCatching { ProxyProtocol.valueOf(rawProto).shortTag }.getOrElse { rawProto }
    }
    return name to protocolTag
}
