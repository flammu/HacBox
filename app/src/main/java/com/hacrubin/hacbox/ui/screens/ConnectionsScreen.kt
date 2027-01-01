package com.hacrubin.hacbox.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.SystemClock
import android.widget.Toast
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import com.hacrubin.hacbox.data.model.ActiveConnection
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.stripLeadingGroupEmoji
import com.hacrubin.hacbox.service.FormatUtils
import com.hacrubin.hacbox.ui.components.FlagSafeText
import com.hacrubin.hacbox.ui.components.HacGlyph
import com.hacrubin.hacbox.ui.components.HacHaptics
import com.hacrubin.hacbox.ui.components.HacIcon
import com.hacrubin.hacbox.ui.components.PrismBottomSheet
import com.hacrubin.hacbox.ui.components.PrismDialog
import com.hacrubin.hacbox.ui.components.PrismDialogActionMode
import com.hacrubin.hacbox.ui.components.PrismGroupLabel
import com.hacrubin.hacbox.ui.components.PrismGroupedCard
import com.hacrubin.hacbox.ui.components.PrismHairlineDivider
import com.hacrubin.hacbox.ui.components.PrismHeaderDefaults
import com.hacrubin.hacbox.ui.components.PrismMenuAction
import com.hacrubin.hacbox.ui.components.PrismOverscrollStyle
import com.hacrubin.hacbox.ui.components.PrismPopoverMenu
import com.hacrubin.hacbox.ui.components.PrismSearchBar
import com.hacrubin.hacbox.ui.components.PrismSecondaryHeader
import com.hacrubin.hacbox.ui.components.PrismSegmentedControl
import com.hacrubin.hacbox.ui.components.PrismTopIconButton
import com.hacrubin.hacbox.ui.components.prismImeAndNavPadding
import com.hacrubin.hacbox.ui.components.prismPressable
import com.hacrubin.hacbox.ui.components.prismRowClickable
import com.hacrubin.hacbox.ui.components.prismVerticalOverscroll
import com.hacrubin.hacbox.ui.i18n.HacBoxStrings
import com.hacrubin.hacbox.ui.i18n.LocalStrings
import com.hacrubin.hacbox.ui.theme.LocalPrismSurfaces
import com.hacrubin.hacbox.ui.theme.MonoMetricStyle
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.hazeSource
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

data class QuickRouteRequest(
    val matchByApp: Boolean,
    val matchValue: String,
    val ruleName: String,
    val outbound: String,
)

internal enum class ConnectionRouteFilter {
    ALL,
    PROXY,
    DIRECT,
}

@Immutable
internal data class ConnectionRate(
    val upRate: Long = 0L,
    val downRate: Long = 0L,
)

internal class ConnectionRateTracker {
    private data class Sample(
        val upload: Long,
        val download: Long,
        val elapsedMs: Long,
        val upRate: Long,
        val downRate: Long,
    )

    private var prevMap: Map<String, Sample> = emptyMap()

    fun update(connections: List<ActiveConnection>, nowMonoMs: Long): Map<String, ConnectionRate> {
        if (connections.isEmpty()) {
            prevMap = emptyMap()
            return emptyMap()
        }
        val nextPrev = HashMap<String, Sample>(connections.size)
        val rates = HashMap<String, ConnectionRate>(connections.size)
        for (conn in connections) {
            val prev = prevMap[conn.id]
            val rate = when {
                prev == null -> ConnectionRate()
                conn.upload < prev.upload || conn.download < prev.download -> ConnectionRate()
                nowMonoMs <= prev.elapsedMs -> ConnectionRate(prev.upRate, prev.downRate)
                else -> {
                    val dtMs = nowMonoMs - prev.elapsedMs
                    val upDelta = conn.upload - prev.upload
                    val downDelta = conn.download - prev.download
                    if (dtMs < 150L && upDelta == 0L && downDelta == 0L) {
                        ConnectionRate(prev.upRate, prev.downRate)
                    } else {
                        val safeDt = dtMs.coerceAtLeast(100L)
                        ConnectionRate(
                            upRate = (upDelta * 1000L) / safeDt,
                            downRate = (downDelta * 1000L) / safeDt,
                        )
                    }
                }
            }
            nextPrev[conn.id] = Sample(
                upload = conn.upload,
                download = conn.download,
                elapsedMs = if (prev != null && nowMonoMs <= prev.elapsedMs) prev.elapsedMs else nowMonoMs,
                upRate = rate.upRate,
                downRate = rate.downRate,
            )
            rates[conn.id] = rate
        }
        prevMap = nextPrev
        return rates
    }

    fun activeTrackedCount(): Int = prevMap.size
}

@Immutable
internal data class ConnectionDetailState(
    val snapshot: ActiveConnection,
    val rate: ConnectionRate = ConnectionRate(),
    val isClosed: Boolean = false,
    val closedAtMs: Long? = null,
)

internal fun reconcileConnectionDetail(
    current: ConnectionDetailState?,
    connections: List<ActiveConnection>,
    rates: Map<String, ConnectionRate>,
    nowWallMs: Long,
): ConnectionDetailState? {
    if (current == null) return null
    val live = connections.firstOrNull { it.id == current.snapshot.id }
    return if (live != null) {
        ConnectionDetailState(
            snapshot = live,
            rate = rates[live.id] ?: ConnectionRate(),
            isClosed = false,
            closedAtMs = null,
        )
    } else {
        current.copy(
            rate = ConnectionRate(),
            isClosed = true,
            closedAtMs = current.closedAtMs ?: nowWallMs,
        )
    }
}

internal fun formatConnectionDuration(startTimeMs: Long, endTimeMs: Long): String {
    if (startTimeMs <= 0L) return "0s"
    val totalSec = ((endTimeMs - startTimeMs) / 1000L).coerceAtLeast(0L)
    val h = totalSec / 3600L
    val m = (totalSec % 3600L) / 60L
    val s = totalSec % 60L
    return when {
        h > 0L -> "${h}h ${m}m ${s}s"
        m > 0L -> "${m}m ${s}s"
        else -> "${s}s"
    }
}

internal fun ActiveConnection.resolveConnectionHopLabel(
    raw: String,
    profileNamesById: Map<Long, String>,
    stripGroupEmojis: Boolean,
    deletedFallback: String,
): String {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return ""
    // A display name such as "node_42" is literal. Only older snapshots need tag resolution.
    if (labelsResolved) return stripLeadingGroupEmoji(trimmed, stripGroupEmojis)
    val nodeId = trimmed.nodeReferenceId()
    if (nodeId != null) {
        val resolved = profileNamesById[nodeId]?.trim()?.takeIf { it.isNotEmpty() }
            ?: return deletedFallback
        return stripLeadingGroupEmoji(resolved, stripGroupEmojis)
    }
    return stripLeadingGroupEmoji(trimmed, stripGroupEmojis)
}

internal fun isDirectConnection(conn: ActiveConnection): Boolean =
    conn.isDirect || (!conn.labelsResolved && conn.outboundType.isBlank() && conn.outbound.equals("direct", ignoreCase = true))

internal fun buildConnectionSummary(
    conn: ActiveConnection,
    appLabel: String,
    rate: ConnectionRate,
    isClosed: Boolean,
    nowWallMs: Long,
    closedAtMs: Long?,
    strings: HacBoxStrings,
    profileNamesById: Map<Long, String> = emptyMap(),
    stripGroupEmojis: Boolean = false,
): String = buildString {
    appendLine("${strings.connDetailHostLabel}: ${conn.displayHost}")
    if (conn.destination.isNotBlank() && conn.destination != conn.displayHost) {
        appendLine("${strings.connDetailDestLabel}: ${conn.destination}")
    }
    if (conn.originDestination.isNotBlank() && conn.originDestination != conn.destination) {
        appendLine("${strings.connDetailOriginDestLabel}: ${conn.originDestination}")
    }
    val netParts = buildList {
        if (conn.network.isNotBlank()) add(conn.network.uppercase())
        if (conn.protocol.isNotBlank()) add(conn.protocol)
        if (conn.fakeIp) add(strings.connDetailFakeIpBadge)
    }
    if (netParts.isNotEmpty()) {
        appendLine("${strings.connDetailNetworkLabel}: ${netParts.joinToString(" ")}")
    }
    if (conn.source.isNotBlank()) {
        appendLine("${strings.connDetailSourceLabel}: ${conn.source}")
    }
    if (conn.inbound.isNotBlank()) {
        appendLine("${strings.connDetailInboundLabel}: ${conn.inbound}")
    }
    appendLine("${strings.connDetailRuleLabel}: ${conn.rule.ifBlank { "final" }}")
    val directConn = isDirectConnection(conn)
    val chainText = if (conn.chains.isNotEmpty()) {
        conn.chains.joinToString(" → ") { hop ->
            conn.resolveConnectionHopLabel(hop, profileNamesById, stripGroupEmojis, strings.trafficDeletedNode)
        }
    } else {
        conn.resolveConnectionHopLabel(
            conn.outbound.ifBlank { if (directConn) "direct" else "—" },
            profileNamesById,
            stripGroupEmojis,
            strings.trafficDeletedNode,
        )
    }
    appendLine("${strings.connDetailChainLabel}: $chainText")
    if (conn.outboundType.isNotBlank()) {
        appendLine("${strings.connDetailOutboundTypeLabel}: ${conn.outboundType}")
    }
    if (conn.process.isNotBlank()) {
        val labelPart = if (appLabel.isNotBlank() && appLabel != conn.process) "$appLabel (${conn.process})" else conn.process
        appendLine("${strings.connDetailProcessLabel}: $labelPart")
    }
    if (conn.uid >= 0) {
        appendLine("${strings.connDetailUidLabel}: ${conn.uid}")
    }
    if (conn.pid > 0) {
        appendLine("${strings.connDetailPidLabel}: ${conn.pid}")
    }
    val upText = if (!isClosed && rate.upRate > 0L) {
        "${FormatUtils.formatBytes(conn.upload)} (${FormatUtils.formatSpeed(rate.upRate)})"
    } else {
        FormatUtils.formatBytes(conn.upload)
    }
    val downText = if (!isClosed && rate.downRate > 0L) {
        "${FormatUtils.formatBytes(conn.download)} (${FormatUtils.formatSpeed(rate.downRate)})"
    } else {
        FormatUtils.formatBytes(conn.download)
    }
    appendLine("${strings.connDetailUploadLabel}: $upText")
    appendLine("${strings.connDetailDownloadLabel}: $downText")
    if (conn.startTimeMs > 0L) {
        val endMs = if (isClosed) (closedAtMs ?: nowWallMs) else nowWallMs
        appendLine("${strings.connDetailDurationLabel}: ${formatConnectionDuration(conn.startTimeMs, endMs)}")
    }
}.trimEnd()

// Match the exact normalized host rather than guessing a 2-label suffix
// (which can collapse to public/private suffixes like com.br, co.in, or github.io).
private fun quickRouteHost(rawHost: String): String {
    val host = rawHost.trim().trimEnd('.').lowercase()
    if (host.isEmpty() || host.any { it in ":,;\n\r" }) return ""
    val parts = host.split('.').filter { it.isNotEmpty() }
    if (parts.size < 2) return ""
    if (parts.all { it.all(Char::isDigit) }) return ""
    return host
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ConnectionsScreen(
    connectionsFlow: StateFlow<List<ActiveConnection>>,
    policyGroups: List<PolicyGroupDto> = emptyList(),
    profileNamesById: Map<Long, String> = emptyMap(),
    stripGroupEmojis: Boolean = true,
    onRefreshConnections: suspend () -> Unit = {},
    onQuickRoute: ((QuickRouteRequest) -> Unit)? = null,
    onCloseConnection: (String) -> Unit,
    onCloseAll: () -> Unit,
    onBack: () -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val context = LocalContext.current
    val view = LocalView.current
    val primary = MaterialTheme.colorScheme.primary
    var query by remember { mutableStateOf("") }
    var routeFilter by remember { mutableStateOf(ConnectionRouteFilter.ALL) }
    var filterMenuOpen by remember { mutableStateOf(false) }
    var filteredCount by remember { mutableIntStateOf(connectionsFlow.value.size) }
    var quickRouteTarget by remember { mutableStateOf<ActiveConnection?>(null) }

    val listState = rememberLazyListState()
    val headerNeedsBlur by remember(listState) { derivedStateOf { listState.canScrollBackward } }
    val headerHazeState = remember { HazeState() }
    val density = LocalDensity.current
    val statusBarTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    var headerHeightPx by remember { mutableIntStateOf(0) }
    val contentTopPadding = if (headerHeightPx > 0) {
        with(density) { headerHeightPx.toDp() } + 8.dp
    } else {
        statusBarTop + PrismHeaderDefaults.ContentHeight + 56.dp
    }

    fun copyValue(label: String, value: String) {
        if (value.isBlank()) return
        val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        cm?.setPrimaryClip(ClipData.newPlainText(label, value))
        Toast.makeText(context, strings.copiedToClipboard, Toast.LENGTH_SHORT).show()
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(surfaces.page),
    ) {
        ConnectionsFeedBody(
            connectionsFlow = connectionsFlow,
            profileNamesById = profileNamesById,
            query = query,
            routeFilter = routeFilter,
            stripGroupEmojis = stripGroupEmojis,
            listState = listState,
            headerHazeState = headerHazeState,
            contentTopPadding = contentTopPadding,
            navBarBottom = navBarBottom,
            onRefreshConnections = onRefreshConnections,
            onFilteredCountChanged = { filteredCount = it },
            onQuickRoute = onQuickRoute?.let { _ -> { conn -> quickRouteTarget = conn } },
            onCloseConnection = onCloseConnection,
            onCopyValue = ::copyValue,
        )

        PrismSecondaryHeader(
            title = strings.connectionsWithCount(filteredCount),
            hazeState = headerHazeState,
            blurAllowed = headerNeedsBlur,
            onBack = onBack,
            modifier = Modifier.align(Alignment.TopCenter),
            onHeaderHeightChanged = { headerHeightPx = it },
            actions = {
                Box {
                    PrismTopIconButton(
                        glyph = HacGlyph.Filter,
                        contentDescription = null,
                        highlighted = routeFilter != ConnectionRouteFilter.ALL || filterMenuOpen,
                        onClick = { filterMenuOpen = true },
                    )
                    if (filterMenuOpen) {
                        PrismPopoverMenu(
                            expanded = true,
                            onDismissRequest = { filterMenuOpen = false },
                            offset = IntOffset(-12, 120),
                            minWidth = 148.dp,
                            actions = ConnectionRouteFilter.entries.map { filter ->
                                PrismMenuAction(
                                    title = when (filter) {
                                        ConnectionRouteFilter.ALL -> strings.connFilterAll
                                        ConnectionRouteFilter.PROXY -> strings.connFilterProxy
                                        ConnectionRouteFilter.DIRECT -> strings.connFilterDirect
                                    },
                                    selected = routeFilter == filter,
                                    onClick = { routeFilter = filter },
                                )
                            },
                        )
                    }
                }
                PrismTopIconButton(
                    glyph = HacGlyph.Delete,
                    contentDescription = null,
                    onClick = onCloseAll,
                )
            },
            subHeader = {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 6.dp),
                ) {
                    PrismSearchBar(
                        value = query,
                        onValueChange = { query = it },
                        placeholder = strings.filterConnectionsPlaceholder,
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            },
        )
    }

    val routeConn = quickRouteTarget
    if (routeConn != null && onQuickRoute != null) {
        val pkgName = routeConn.process.trim()
        val routeHost = remember(routeConn.domain) { quickRouteHost(routeConn.domain) }
        val hasApp = pkgName.isNotBlank()
        val hasDomain = routeHost.isNotBlank()
        var matchByApp by remember(routeConn.id) { mutableStateOf(hasApp && !hasDomain) }
        var selectedOutbound by remember(routeConn.id) {
            mutableStateOf(
                if (isDirectConnection(routeConn)) "proxy" else "direct",
            )
        }
        var appFriendlyName by remember(pkgName) {
            mutableStateOf(
                if (pkgName.isBlank()) {
                    ""
                } else {
                    InstalledAppsCache.apps?.firstOrNull { it.packageName == pkgName }?.label ?: pkgName
                },
            )
        }
        LaunchedEffect(pkgName) {
            if (pkgName.isNotBlank() && appFriendlyName == pkgName) {
                val resolved = withContext(Dispatchers.IO) {
                    runCatching {
                        val info = context.packageManager.getApplicationInfo(pkgName, 0)
                        context.packageManager.getApplicationLabel(info)?.toString()?.takeIf { it.isNotBlank() }
                    }.getOrNull()
                }
                if (!resolved.isNullOrBlank()) {
                    appFriendlyName = resolved
                }
            }
        }
        val matchValue = if (matchByApp) pkgName else routeHost
        val ruleTitle = if (matchByApp) appFriendlyName else routeHost
        val targets = remember(policyGroups, strings, stripGroupEmojis) {
            buildList {
                add("proxy" to strings.outboundProxyLabel)
                add("direct" to strings.outboundDirectLabel)
                add("block" to strings.outboundBlockLabel)
                policyGroups.forEach { pg ->
                    add("pg:${pg.tag}" to stripLeadingGroupEmoji(pg.tag, stripGroupEmojis))
                }
            }
        }

        PrismDialog(
            title = strings.connRouteViaTitle,
            onDismiss = { quickRouteTarget = null },
            onConfirm = {
                if (matchValue.isNotBlank()) {
                    onQuickRoute(
                        QuickRouteRequest(
                            matchByApp = matchByApp,
                            matchValue = matchValue,
                            ruleName = ruleTitle,
                            outbound = selectedOutbound,
                        ),
                    )
                }
                quickRouteTarget = null
            },
            confirmEnabled = matchValue.isNotBlank() && targets.any { it.first == selectedOutbound },
            actionMode = PrismDialogActionMode.HEADER_CHECK,
        ) {
            Column(
                modifier = Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (hasApp && hasDomain) {
                    PrismSegmentedControl(
                        options = listOf(true, false),
                        selected = matchByApp,
                        labelOf = { if (it) strings.connRouteByApp else strings.connRouteByDomain },
                        onSelect = { matchByApp = it },
                    )
                }

                Surface(
                    shape = RoundedCornerShape(14.dp),
                    color = surfaces.block,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 11.dp)) {
                        Text(
                            text = if (matchByApp) appFriendlyName else routeHost,
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.Medium,
                            color = MaterialTheme.colorScheme.onSurface,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (matchByApp && appFriendlyName != pkgName) {
                            Spacer(Modifier.height(2.dp))
                            Text(
                                text = pkgName,
                                style = MonoMetricStyle.copy(fontSize = 11.sp),
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }

                Text(
                    text = strings.connRouteTargetLabel,
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )

                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    targets.forEach { (value, label) ->
                        val active = selectedOutbound == value
                        Surface(
                            shape = CircleShape,
                            color = if (active) {
                                primary.copy(alpha = if (surfaces.isDark) 0.24f else 0.13f)
                            } else {
                                surfaces.block
                            },
                            modifier = Modifier
                                .clip(CircleShape)
                                .prismPressable(scaleDown = 0.94f) {
                                    HacHaptics.tabTick(view)
                                    selectedOutbound = value
                                },
                        ) {
                            Text(
                                text = label,
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                color = if (active) primary else MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier.padding(horizontal = 13.dp, vertical = 7.dp),
                            )
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ConnectionsFeedBody(
    connectionsFlow: StateFlow<List<ActiveConnection>>,
    profileNamesById: Map<Long, String>,
    query: String,
    routeFilter: ConnectionRouteFilter,
    stripGroupEmojis: Boolean,
    listState: androidx.compose.foundation.lazy.LazyListState,
    headerHazeState: HazeState,
    contentTopPadding: androidx.compose.ui.unit.Dp,
    navBarBottom: androidx.compose.ui.unit.Dp,
    onRefreshConnections: suspend () -> Unit,
    onFilteredCountChanged: (Int) -> Unit,
    onQuickRoute: ((ActiveConnection) -> Unit)?,
    onCloseConnection: (String) -> Unit,
    onCopyValue: (String, String) -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val primary = MaterialTheme.colorScheme.primary
    val lifecycleOwner = LocalLifecycleOwner.current

    val rateTracker = remember { ConnectionRateTracker() }
    var connections by remember { mutableStateOf(connectionsFlow.value) }
    var rates by remember { mutableStateOf<Map<String, ConnectionRate>>(emptyMap()) }
    var initialLoading by remember { mutableStateOf(connectionsFlow.value.isEmpty()) }
    var detailState by remember { mutableStateOf<ConnectionDetailState?>(null) }

    // Subscribe immediately on entry (t=0ms) so hasConnectionObservers() stays true
    // and background monitor ticks cannot wipe freshly loaded connections.
    LaunchedEffect(connectionsFlow, lifecycleOwner) {
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            val collector = launch {
                connectionsFlow.collect { list ->
                    val nextRates = rateTracker.update(list, SystemClock.elapsedRealtime())
                    connections = list
                    rates = nextRates
                    detailState = reconcileConnectionDetail(
                        current = detailState,
                        connections = list,
                        rates = nextRates,
                        nowWallMs = System.currentTimeMillis(),
                    )
                    if (list.isNotEmpty()) initialLoading = false
                }
            }
            try {
                onRefreshConnections()
                initialLoading = false
                collector.join()
            } finally {
                collector.cancel()
            }
        }
    }

    val filtered = remember(connections, profileNamesById, stripGroupEmojis, query, routeFilter, strings.trafficDeletedNode) {
        val q = query.trim().lowercase()
        connections.filter { conn ->
            val directConn = isDirectConnection(conn)
            val matchesFilter = when (routeFilter) {
                ConnectionRouteFilter.ALL -> true
                ConnectionRouteFilter.PROXY -> !directConn
                ConnectionRouteFilter.DIRECT -> directConn
            }
            if (!matchesFilter) return@filter false
            if (q.isEmpty()) return@filter true
            val resolvedOutbound = conn.resolveConnectionHopLabel(
                conn.outbound,
                profileNamesById,
                stripGroupEmojis,
                strings.trafficDeletedNode,
            )
            conn.displayHost.lowercase().contains(q) ||
                conn.destination.lowercase().contains(q) ||
                conn.originDestination.lowercase().contains(q) ||
                resolvedOutbound.lowercase().contains(q) ||
                conn.chains.any { hop ->
                    conn.resolveConnectionHopLabel(
                        hop,
                        profileNamesById,
                        stripGroupEmojis,
                        strings.trafficDeletedNode,
                    ).lowercase().contains(q)
                } ||
                conn.rule.lowercase().contains(q) ||
                conn.process.lowercase().contains(q) ||
                conn.network.lowercase().contains(q) ||
                conn.inbound.lowercase().contains(q)
        }
    }

    LaunchedEffect(filtered.size) {
        onFilteredCountChanged(filtered.size)
    }

    val sharedInstalledApps by InstalledAppsCache.appsFlow.collectAsStateWithLifecycle()
    val appLabelMap = remember(sharedInstalledApps) {
        sharedInstalledApps?.associate { it.packageName to it.label }.orEmpty()
    }

    val singleRowShape = remember { RoundedCornerShape(24.dp) }
    val topRowShape = remember { RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp) }
    val bottomRowShape = remember { RoundedCornerShape(bottomStart = 24.dp, bottomEnd = 24.dp) }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(surfaces.page)
            .hazeSource(state = headerHazeState),
    ) {
        if (filtered.isEmpty()) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .prismImeAndNavPadding()
                    .padding(top = contentTopPadding, bottom = 24.dp),
                contentAlignment = Alignment.Center,
            ) {
                if (initialLoading && query.isBlank() && routeFilter == ConnectionRouteFilter.ALL) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(22.dp),
                        strokeWidth = 2.dp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.5f),
                    )
                } else {
                    Text(
                        text = strings.noActiveConnections,
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        } else {
            LazyColumn(
                state = listState,
                modifier = Modifier
                    .fillMaxSize()
                    .prismImeAndNavPadding()
                    .prismVerticalOverscroll(),
                contentPadding = PaddingValues(
                    start = 16.dp,
                    end = 16.dp,
                    top = contentTopPadding + 4.dp,
                    bottom = 24.dp,
                ),
            ) {
                itemsIndexed(filtered, key = { _, item -> item.id }, contentType = { _, _ -> "conn" }) { index, conn ->
                    val isFirst = index == 0
                    val isLast = index == filtered.lastIndex
                    val rowShape = when {
                        isFirst && isLast -> singleRowShape
                        isFirst -> topRowShape
                        isLast -> bottomRowShape
                        else -> RectangleShape
                    }
                    val rate = rates[conn.id] ?: ConnectionRate()
                    val outboundDisplay = remember(
                        conn.outbound, conn.isDirect, conn.outboundType, conn.labelsResolved,
                        profileNamesById, stripGroupEmojis, strings.trafficDeletedNode,
                    ) {
                        val raw = conn.outbound.ifBlank { if (isDirectConnection(conn)) "direct" else "—" }
                        conn.resolveConnectionHopLabel(raw, profileNamesById, stripGroupEmojis, strings.trafficDeletedNode)
                    }
                    val appName = remember(conn.process, appLabelMap) {
                        val pkg = conn.process.trim()
                        if (pkg.isBlank()) "" else appLabelMap[pkg] ?: pkg
                    }
                    val ruleShort = remember(conn.rule) {
                        conn.rule.trim().removePrefix("rule_set=").ifBlank { "final" }
                    }
                    val hasLiveRate = rate.upRate > 0L || rate.downRate > 0L
                    val metricText = if (hasLiveRate) {
                        if (rate.downRate >= rate.upRate) {
                            "↓ ${FormatUtils.formatSpeed(rate.downRate)}"
                        } else {
                            "↑ ${FormatUtils.formatSpeed(rate.upRate)}"
                        }
                    } else {
                        FormatUtils.formatBytes(conn.upload + conn.download)
                    }

                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(rowShape)
                            .background(surfaces.card)
                            .prismRowClickable {
                                detailState = ConnectionDetailState(
                                    snapshot = conn,
                                    rate = rate,
                                    isClosed = false,
                                    closedAtMs = null,
                                )
                            },
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 16.dp, vertical = 13.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    Text(
                                        text = conn.displayHost,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = MaterialTheme.colorScheme.onSurface,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    Text(
                                        text = metricText,
                                        style = MonoMetricStyle.copy(fontSize = 12.sp),
                                        color = if (hasLiveRate) primary else MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                    )
                                }
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    Text(
                                        text = appName.ifBlank { ruleShort },
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Text(
                                            text = conn.network.uppercase().ifBlank { "TCP" },
                                            style = MonoMetricStyle.copy(fontSize = 11.sp),
                                            color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.68f),
                                            maxLines = 1,
                                        )
                                        FlagSafeText(
                                            text = outboundDisplay,
                                            style = MaterialTheme.typography.labelSmall,
                                            fontWeight = FontWeight.Medium,
                                            color = if (isDirectConnection(conn)) {
                                                MaterialTheme.colorScheme.onSurfaceVariant
                                            } else {
                                                primary
                                            },
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                            }
                            HacIcon(
                                glyph = HacGlyph.ChevronRight,
                                size = 14.dp,
                                tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.42f),
                            )
                        }
                        if (!isLast) {
                            PrismHairlineDivider(startIndent = 16.dp, endIndent = 16.dp)
                        }
                    }
                }
            }
        }
    }

    val activeDetail = detailState
    if (activeDetail != null) {
        ConnectionDetailSheet(
            state = activeDetail,
            profileNamesById = profileNamesById,
            initialAppLabel = appLabelMap[activeDetail.snapshot.process.trim()].orEmpty(),
            stripGroupEmojis = stripGroupEmojis,
            canQuickRoute = onQuickRoute != null &&
                (activeDetail.snapshot.process.isNotBlank() || quickRouteHost(activeDetail.snapshot.domain).isNotBlank()),
            onCopyValue = onCopyValue,
            onQuickRoute = {
                onQuickRoute?.invoke(activeDetail.snapshot)
            },
            onCloseConnection = {
                onCloseConnection(activeDetail.snapshot.id)
            },
            onDismiss = { detailState = null },
        )
    }
}

@Composable
private fun ConnectionDetailSheet(
    state: ConnectionDetailState,
    profileNamesById: Map<Long, String>,
    initialAppLabel: String,
    stripGroupEmojis: Boolean,
    canQuickRoute: Boolean,
    onCopyValue: (String, String) -> Unit,
    onQuickRoute: () -> Unit,
    onCloseConnection: () -> Unit,
    onDismiss: () -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val context = LocalContext.current
    val primary = MaterialTheme.colorScheme.primary
    val conn = state.snapshot
    val detailListState = rememberLazyListState()

    val pkgName = conn.process.trim()
    var appLabel by remember(pkgName, initialAppLabel) {
        mutableStateOf(
            when {
                pkgName.isBlank() -> ""
                initialAppLabel.isNotBlank() -> initialAppLabel
                else -> InstalledAppsCache.apps?.firstOrNull { it.packageName == pkgName }?.label ?: ""
            },
        )
    }
    var appIcon by remember(pkgName) {
        mutableStateOf(if (pkgName.isBlank()) null else InstalledAppsCache.icons.get(pkgName))
    }
    LaunchedEffect(pkgName) {
        if (pkgName.isNotBlank()) {
            if (appLabel.isBlank()) {
                val resolved = withContext(Dispatchers.IO) {
                    runCatching {
                        val info = context.packageManager.getApplicationInfo(pkgName, 0)
                        context.packageManager.getApplicationLabel(info)?.toString()?.takeIf { it.isNotBlank() }
                    }.getOrNull()
                }
                if (!resolved.isNullOrBlank()) appLabel = resolved
            }
            if (appIcon == null) {
                appIcon = InstalledAppsCache.loadIcon(context, pkgName)
            }
        }
    }

    val chainDisplay = remember(
        conn.chains, conn.outbound, conn.isDirect, conn.outboundType, conn.labelsResolved,
        profileNamesById, stripGroupEmojis, strings.trafficDeletedNode,
    ) {
        if (conn.chains.isNotEmpty()) {
            conn.chains.joinToString(" → ") { hop ->
                conn.resolveConnectionHopLabel(hop, profileNamesById, stripGroupEmojis, strings.trafficDeletedNode)
            }
        } else {
            conn.resolveConnectionHopLabel(
                conn.outbound.ifBlank { if (isDirectConnection(conn)) "direct" else "—" },
                profileNamesById,
                stripGroupEmojis,
                strings.trafficDeletedNode,
            )
        }
    }
    val destructiveTint = if (surfaces.isDark) Color(0xFFFF6961) else Color(0xFFE53935)
    val statusDotColor = if (state.isClosed) {
        MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.45f)
    } else {
        primary
    }

    PrismBottomSheet(
        onDismiss = onDismiss,
        containerColor = surfaces.page,
        maxHeightFraction = 0.86f,
        canScrollBackward = { detailListState.canScrollBackward },
        header = { requestDismiss ->
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 20.dp, end = 16.dp, top = 4.dp, bottom = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(3.dp),
                ) {
                    Text(
                        text = conn.displayHost,
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(6.dp)
                                    .clip(CircleShape)
                                    .background(statusDotColor),
                            )
                            Text(
                                text = if (state.isClosed) strings.connDetailStatusClosed else strings.connDetailStatusActive,
                                style = MaterialTheme.typography.labelSmall,
                                fontWeight = FontWeight.Medium,
                                color = if (state.isClosed) MaterialTheme.colorScheme.onSurfaceVariant else primary,
                            )
                        }
                        if (conn.network.isNotBlank()) {
                            Text(
                                text = conn.network.uppercase(),
                                style = MonoMetricStyle.copy(fontSize = 11.sp),
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        if (conn.protocol.isNotBlank()) {
                            Text(
                                text = conn.protocol.uppercase(),
                                style = MonoMetricStyle.copy(fontSize = 11.sp),
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .size(32.dp)
                        .clip(CircleShape)
                        .background(surfaces.block)
                        .prismPressable(scaleDown = 0.88f, onClick = requestDismiss),
                ) {
                    HacIcon(
                        glyph = HacGlyph.Close,
                        size = 15.dp,
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        },
    ) { headerPadding, bottomPadding, allowTopOverscroll ->
        LazyColumn(
            state = detailListState,
            modifier = Modifier
                .fillMaxWidth()
                .prismVerticalOverscroll(
                    style = PrismOverscrollStyle.SHEET,
                    allowTopOverscrollProvider = allowTopOverscroll,
                ),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = headerPadding + 4.dp, bottom = bottomPadding),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
                // Section 1: Target & Source
                item(key = "section_target") {
                    Column {
                        PrismGroupLabel(strings.connDetailSectionTarget)
                        PrismGroupedCard {
                            var hasPrev = false
                            if (conn.domain.isNotBlank()) {
                                DetailCopyRow(
                                    label = strings.connDetailHostLabel,
                                    value = conn.domain,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailHostLabel, conn.domain) },
                                )
                                hasPrev = true
                            }
                            if (conn.destination.isNotBlank()) {
                                if (hasPrev) PrismHairlineDivider()
                                DetailCopyRow(
                                    label = strings.connDetailDestLabel,
                                    value = conn.destination,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailDestLabel, conn.destination) },
                                )
                                hasPrev = true
                            }
                            if (conn.originDestination.isNotBlank() && conn.originDestination != conn.destination) {
                                if (hasPrev) PrismHairlineDivider()
                                DetailCopyRow(
                                    label = strings.connDetailOriginDestLabel,
                                    value = conn.originDestination,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailOriginDestLabel, conn.originDestination) },
                                )
                                hasPrev = true
                            }
                            if (hasPrev) PrismHairlineDivider()
                            val netValue = buildList {
                                if (conn.network.isNotBlank()) add(conn.network.uppercase())
                                if (conn.protocol.isNotBlank()) add(conn.protocol.uppercase())
                            }.joinToString(" ")
                            DetailCopyRow(
                                label = strings.connDetailNetworkLabel,
                                value = netValue.ifBlank { "TCP" },
                                badgeText = if (conn.fakeIp) strings.connDetailFakeIpBadge else null,
                                onCopy = { onCopyValue(strings.connDetailNetworkLabel, netValue.ifBlank { "TCP" }) },
                            )
                            if (conn.source.isNotBlank()) {
                                PrismHairlineDivider()
                                DetailCopyRow(
                                    label = strings.connDetailSourceLabel,
                                    value = conn.source,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailSourceLabel, conn.source) },
                                )
                            }
                            if (conn.inbound.isNotBlank()) {
                                PrismHairlineDivider()
                                DetailCopyRow(
                                    label = strings.connDetailInboundLabel,
                                    value = conn.inbound,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailInboundLabel, conn.inbound) },
                                )
                            }
                        }
                    }
                }

                // Section 2: Routing & Chain
                item(key = "section_routing") {
                    Column {
                        PrismGroupLabel(strings.connDetailSectionRouting)
                        PrismGroupedCard {
                            val ruleValue = conn.rule.ifBlank { "final" }
                            DetailCopyRow(
                                label = strings.connDetailRuleLabel,
                                value = ruleValue,
                                onCopy = { onCopyValue(strings.connDetailRuleLabel, ruleValue) },
                            )
                            PrismHairlineDivider()
                            DetailCopyRow(
                                label = strings.connDetailChainLabel,
                                value = chainDisplay,
                                flagSafe = true,
                                onCopy = { onCopyValue(strings.connDetailChainLabel, chainDisplay) },
                            )
                            if (conn.outboundType.isNotBlank()) {
                                PrismHairlineDivider()
                                DetailCopyRow(
                                    label = strings.connDetailOutboundTypeLabel,
                                    value = conn.outboundType,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailOutboundTypeLabel, conn.outboundType) },
                                )
                            }
                        }
                    }
                }

                // Section 3: App / Process
                if (pkgName.isNotBlank() || conn.uid >= 0 || conn.pid > 0) {
                    item(key = "section_app") {
                        Column {
                            PrismGroupLabel(strings.connDetailSectionApp)
                            PrismGroupedCard {
                                var hasPrev = false
                                if (pkgName.isNotBlank()) {
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .prismRowClickable { onCopyValue(strings.connDetailProcessLabel, pkgName) }
                                            .padding(horizontal = 16.dp, vertical = 12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                                    ) {
                                        if (appIcon != null) {
                                            Image(
                                                bitmap = appIcon!!,
                                                contentDescription = appLabel.ifBlank { pkgName },
                                                modifier = Modifier
                                                    .size(34.dp)
                                                    .clip(RoundedCornerShape(9.dp)),
                                            )
                                        } else {
                                            Box(
                                                modifier = Modifier
                                                    .size(34.dp)
                                                    .clip(RoundedCornerShape(9.dp))
                                                    .background(surfaces.block),
                                                contentAlignment = Alignment.Center,
                                            ) {
                                                HacIcon(
                                                    glyph = HacGlyph.Apps,
                                                    size = 16.dp,
                                                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                                )
                                            }
                                        }
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(
                                                text = appLabel.ifBlank { pkgName },
                                                style = MaterialTheme.typography.bodyMedium,
                                                fontWeight = FontWeight.Medium,
                                                color = MaterialTheme.colorScheme.onSurface,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (appLabel.isNotBlank() && appLabel != pkgName) {
                                                Text(
                                                    text = pkgName,
                                                    style = MonoMetricStyle.copy(fontSize = 11.sp),
                                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
                                        HacIcon(
                                            glyph = HacGlyph.Copy,
                                            size = 14.dp,
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.55f),
                                        )
                                    }
                                    hasPrev = true
                                }
                                if (conn.uid >= 0) {
                                    if (hasPrev) PrismHairlineDivider()
                                    val uidText = conn.uid.toString()
                                    DetailCopyRow(
                                        label = strings.connDetailUidLabel,
                                        value = uidText,
                                        mono = true,
                                        onCopy = { onCopyValue(strings.connDetailUidLabel, uidText) },
                                    )
                                    hasPrev = true
                                }
                                if (conn.pid > 0) {
                                    if (hasPrev) PrismHairlineDivider()
                                    val pidText = conn.pid.toString()
                                    DetailCopyRow(
                                        label = strings.connDetailPidLabel,
                                        value = pidText,
                                        mono = true,
                                        onCopy = { onCopyValue(strings.connDetailPidLabel, pidText) },
                                    )
                                }
                            }
                        }
                    }
                }

                // Section 4: Traffic & Lifetime
                item(key = "section_traffic") {
                    Column {
                        PrismGroupLabel(strings.connDetailSectionTraffic)
                        PrismGroupedCard {
                            val upRateActive = !state.isClosed && state.rate.upRate > 0L
                            val downRateActive = !state.isClosed && state.rate.downRate > 0L
                            val upCopy = if (upRateActive) {
                                "${FormatUtils.formatBytes(conn.upload)} (${FormatUtils.formatSpeed(state.rate.upRate)})"
                            } else {
                                FormatUtils.formatBytes(conn.upload)
                            }
                            val downCopy = if (downRateActive) {
                                "${FormatUtils.formatBytes(conn.download)} (${FormatUtils.formatSpeed(state.rate.downRate)})"
                            } else {
                                FormatUtils.formatBytes(conn.download)
                            }
                            DetailMetricRow(
                                label = strings.connDetailUploadLabel,
                                primaryText = FormatUtils.formatBytes(conn.upload),
                                liveRateText = if (upRateActive) FormatUtils.formatSpeed(state.rate.upRate) else null,
                                onCopy = { onCopyValue(strings.connDetailUploadLabel, upCopy) },
                            )
                            PrismHairlineDivider()
                            DetailMetricRow(
                                label = strings.connDetailDownloadLabel,
                                primaryText = FormatUtils.formatBytes(conn.download),
                                liveRateText = if (downRateActive) FormatUtils.formatSpeed(state.rate.downRate) else null,
                                onCopy = { onCopyValue(strings.connDetailDownloadLabel, downCopy) },
                            )
                            if (conn.startTimeMs > 0L) {
                                PrismHairlineDivider()
                                val startText = FormatUtils.formatTime(conn.startTimeMs)
                                DetailCopyRow(
                                    label = strings.connDetailStartTimeLabel,
                                    value = startText,
                                    mono = true,
                                    onCopy = { onCopyValue(strings.connDetailStartTimeLabel, startText) },
                                )
                                PrismHairlineDivider()
                                LiveConnectionDurationRow(
                                    connId = conn.id,
                                    startTimeMs = conn.startTimeMs,
                                    isClosed = state.isClosed,
                                    closedAtMs = state.closedAtMs,
                                    label = strings.connDetailDurationLabel,
                                    onCopy = { onCopyValue(strings.connDetailDurationLabel, it) },
                                )
                            }
                        }
                    }
                }

                // Section 5: Native Prism grouped actions (no pastel candy blocks)
                item(key = "section_actions") {
                    PrismGroupedCard {
                        if (canQuickRoute) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .prismRowClickable(onClick = onQuickRoute)
                                    .padding(horizontal = 16.dp, vertical = 14.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text(
                                    text = strings.connDetailActionQuickRoute,
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.Medium,
                                    color = primary,
                                )
                                HacIcon(
                                    glyph = HacGlyph.ChevronRight,
                                    size = 15.dp,
                                    tint = primary.copy(alpha = 0.72f),
                                )
                            }
                            PrismHairlineDivider()
                        }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .prismRowClickable {
                                    val summary = buildConnectionSummary(
                                        conn = conn,
                                        appLabel = appLabel,
                                        rate = state.rate,
                                        isClosed = state.isClosed,
                                        nowWallMs = System.currentTimeMillis(),
                                        closedAtMs = state.closedAtMs,
                                        strings = strings,
                                        profileNamesById = profileNamesById,
                                        stripGroupEmojis = stripGroupEmojis,
                                    )
                                    onCopyValue(conn.displayHost, summary)
                                }
                                .padding(horizontal = 16.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Text(
                                text = strings.connDetailActionCopySummary,
                                style = MaterialTheme.typography.bodyMedium,
                                color = MaterialTheme.colorScheme.onSurface,
                            )
                            HacIcon(
                                glyph = HacGlyph.Copy,
                                size = 15.dp,
                                tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.6f),
                            )
                        }
                        PrismHairlineDivider()
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .then(
                                    if (!state.isClosed) {
                                        Modifier.prismRowClickable(onClick = onCloseConnection)
                                    } else {
                                        Modifier
                                    },
                                )
                                .padding(horizontal = 16.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Text(
                                text = strings.connDetailActionClose,
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = FontWeight.Medium,
                                color = if (state.isClosed) {
                                    MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.4f)
                                } else {
                                    destructiveTint
                                },
                            )
                        }
                    }
                }
            }
    }
}

@Composable
private fun LiveConnectionDurationRow(
    connId: String,
    startTimeMs: Long,
    isClosed: Boolean,
    closedAtMs: Long?,
    label: String,
    onCopy: (String) -> Unit,
) {
    var nowWallMs by remember(connId) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(connId, isClosed) {
        if (!isClosed) {
            while (true) {
                nowWallMs = System.currentTimeMillis()
                delay(1000L)
            }
        }
    }
    val durationEnd = if (isClosed) (closedAtMs ?: nowWallMs) else nowWallMs
    val durationText = formatConnectionDuration(startTimeMs, durationEnd)
    DetailCopyRow(
        label = label,
        value = durationText,
        mono = true,
        onCopy = { onCopy(durationText) },
    )
}

@Composable
private fun DetailMetricRow(
    label: String,
    primaryText: String,
    liveRateText: String?,
    onCopy: () -> Unit,
) {
    val primary = MaterialTheme.colorScheme.primary
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .prismRowClickable(onClick = onCopy)
            .padding(horizontal = 16.dp, vertical = 11.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.width(86.dp),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Row(
            modifier = Modifier.weight(1f),
            horizontalArrangement = Arrangement.End,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (!liveRateText.isNullOrBlank()) {
                Text(
                    text = liveRateText,
                    style = MonoMetricStyle.copy(fontSize = 11.5.sp, fontWeight = FontWeight.Medium),
                    color = primary,
                    maxLines = 1,
                    modifier = Modifier.padding(end = 10.dp),
                )
            }
            Text(
                text = primaryText,
                style = MonoMetricStyle.copy(fontSize = 12.sp),
                color = MaterialTheme.colorScheme.onSurface,
                maxLines = 1,
            )
        }
    }
}

@Composable
private fun DetailCopyRow(
    label: String,
    value: String,
    mono: Boolean = false,
    flagSafe: Boolean = false,
    badgeText: String? = null,
    onCopy: () -> Unit,
) {
    val surfaces = LocalPrismSurfaces.current
    val primary = MaterialTheme.colorScheme.primary
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .prismRowClickable(onClick = onCopy)
            .padding(horizontal = 16.dp, vertical = 11.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.width(86.dp),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Row(
            modifier = Modifier.weight(1f),
            horizontalArrangement = Arrangement.End,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (!badgeText.isNullOrBlank()) {
                Box(
                    modifier = Modifier
                        .padding(end = 6.dp)
                        .clip(RoundedCornerShape(6.dp))
                        .background(primary.copy(alpha = if (surfaces.isDark) 0.22f else 0.12f))
                        .padding(horizontal = 6.dp, vertical = 2.dp),
                ) {
                    Text(
                        text = badgeText,
                        style = MaterialTheme.typography.labelSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = primary,
                        maxLines = 1,
                    )
                }
            }
            if (flagSafe) {
                FlagSafeText(
                    text = value,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurface,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            } else {
                Text(
                    text = value,
                    style = if (mono) MonoMetricStyle.copy(fontSize = 12.sp) else MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurface,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}
