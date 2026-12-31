package com.hacrubin.hacbox.ui.screens

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.hacrubin.hacbox.data.db.ProxyGroupEntity
import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.ProxySortMode
import com.hacrubin.hacbox.ui.components.FlagSafeText
import com.hacrubin.hacbox.ui.components.HacGlyph
import com.hacrubin.hacbox.ui.components.HacHaptics
import com.hacrubin.hacbox.ui.components.HacIcon
import com.hacrubin.hacbox.ui.components.PrismFloatingHeader
import com.hacrubin.hacbox.ui.components.PrismHeaderDefaults
import com.hacrubin.hacbox.ui.components.PrismMenuAction
import com.hacrubin.hacbox.ui.components.PrismMotion
import com.hacrubin.hacbox.ui.components.PrismPopoverMenu
import com.hacrubin.hacbox.ui.components.PrismScrollableTabBar
import com.hacrubin.hacbox.ui.components.PrismSearchBar
import com.hacrubin.hacbox.ui.components.PrismTabItem
import com.hacrubin.hacbox.ui.components.PrismTopIconButton
import com.hacrubin.hacbox.ui.components.prismCombinedPressable
import com.hacrubin.hacbox.ui.components.prismPressable
import com.hacrubin.hacbox.ui.components.prismVerticalOverscroll
import com.hacrubin.hacbox.ui.i18n.LocalStrings
import com.hacrubin.hacbox.ui.theme.LocalPrismSurfaces
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.hazeSource
import kotlinx.coroutines.flow.StateFlow
import kotlin.math.abs

private fun policyOriginId(group: ProxyGroupEntity?, policies: List<PolicyGroupDto>): Long {
    if (group == null || !group.importMode.equals("FULL_CONFIG", ignoreCase = true)) return 0L
    return if (policies.any { it.originGroupId == group.id }) group.id else 0L
}

internal fun filterNodeModeProfiles(
    profiles: List<ProxyProfileEntity>,
    searchQuery: String,
    sortMode: ProxySortMode,
    hideTimeoutNodes: Boolean,
    selectedProfileId: Long,
    testingProfileIds: Set<Long>,
): Pair<List<ProxyProfileEntity>, Int> {
    val matchedSearch = if (searchQuery.isBlank()) {
        profiles
    } else {
        val q = searchQuery.trim().lowercase()
        profiles.filter {
            it.name.lowercase().contains(q) ||
                it.server.lowercase().contains(q) ||
                it.protocolEnum.displayName.lowercase().contains(q)
        }
    }
    var hiddenCount = 0
    val visible = if (!hideTimeoutNodes) {
        matchedSearch
    } else {
        matchedSearch.filter { profile ->
            val shouldHide = profile.latencyMs == 0 &&
                profile.id != selectedProfileId &&
                profile.id !in testingProfileIds
            if (shouldHide) hiddenCount++
            !shouldHide
        }
    }
    val sorted = when (sortMode) {
        ProxySortMode.DEFAULT -> visible
        ProxySortMode.LATENCY_ASC -> visible.sortedBy {
            when {
                it.latencyMs > 0 -> it.latencyMs
                it.latencyMs < 0 -> Int.MAX_VALUE - 1
                else -> Int.MAX_VALUE
            }
        }
        ProxySortMode.NAME_ASC -> visible.sortedBy { it.name.lowercase() }
    }
    return sorted to hiddenCount
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ProxiesScreen(
    groups: List<ProxyGroupEntity>,
    fileActions: GroupFileActions,
    selectedGroupId: Long,
    activeSubGroupId: Long = selectedGroupId,
    profiles: List<ProxyProfileEntity>,
    smartMode: com.hacrubin.hacbox.data.model.SmartModeSettings = com.hacrubin.hacbox.data.model.SmartModeSettings(),
    onOpenSmartSettings: () -> Unit = {},
    onSelectSmart: (Long) -> Unit = {},
    onSmartAction: (Boolean) -> Unit = {},
    selectedProfileId: Long,
    testingProfileIdsFlow: StateFlow<Set<Long>>,
    gridColumns: Int,
    sortMode: ProxySortMode,
    hideTimeoutNodes: Boolean = false,
    onToggleHideTimeoutNodes: () -> Unit = {},
    showFloatingTestFab: Boolean,
    showFloatingLocateFab: Boolean = true,
    isDirectMode: Boolean = false,
    hazeState: HazeState = remember { HazeState() },
    hazeSourceKey: Any? = "tab_proxies",
    isActiveTab: Boolean = true,
    policyGroupsEnabled: Boolean = false,
    stripGroupEmojis: Boolean = true,
    language: com.hacrubin.hacbox.data.model.AppLanguage = com.hacrubin.hacbox.data.model.AppLanguage.SYSTEM,
    isCoreRunning: Boolean = false,
    policyGroups: List<com.hacrubin.hacbox.data.model.PolicyGroupDto> = emptyList(),
    ruleCountByGroupTag: Map<String, Int> = emptyMap(),
    runtimeGroupsFlow: StateFlow<List<com.hacrubin.hacbox.data.model.OutboundGroupSnapshot>>? = null,
    testingGroupTagsFlow: StateFlow<Set<String>>? = null,
    locateNodeRequestSeq: Int = 0,
    onConsumeLocate: () -> Unit = {},
    onLocateCurrent: () -> Unit = {},
    focusedPolicyGroupTag: String? = null,
    onConsumeFocusedPolicyGroup: () -> Unit = {},
    decodeConfig: (ProxyProfileEntity) -> com.hacrubin.hacbox.data.model.ProxyConfig = { com.hacrubin.hacbox.data.model.ProxyConfig() },
    onToggleStripGroupEmojis: () -> Unit = {},
    onSelectPolicyOutbound: (groupTag: String, targetTag: String, subGroupId: Long) -> Unit = { _, _, _ -> },
    onTestPolicyGroup: (groupTag: String) -> Unit = {},
    onApplyPolicyTemplate: () -> Unit = {},
    onOpenPolicyGroupEditor: (com.hacrubin.hacbox.data.model.PolicyGroupDto) -> Unit = {},
    onDeletePolicyGroup: (com.hacrubin.hacbox.data.model.PolicyGroupDto) -> Unit = {},
    onReorderPolicyGroups: (originGroupId: Long, orderedIds: List<Long>) -> Unit = { _, _ -> },
    onOpenPolicyGroupReorder: (originGroupId: Long) -> Unit = {},
    onCreateNewChainProfile: (Long) -> Unit = {},
    onDirectModeTapHint: () -> Unit = {},
    onSelectGroup: (Long) -> Unit,
    onSelectSortMode: (ProxySortMode) -> Unit,
    onSelectProfile: (ProxyProfileEntity) -> Unit,
    onTestSingle: (ProxyProfileEntity) -> Unit,
    onTestAllInGroup: (Long) -> Unit,
    onEditProfile: (ProxyProfileEntity) -> Unit,
    onCreateNewProfile: (Long) -> Unit,
    onImportClipboard: (Long) -> Unit,
    onScanQrCode: (Long) -> Unit = {},
    onCopyShareLink: (ProxyProfileEntity) -> Unit,
    onDeleteProfile: (ProxyProfileEntity) -> Unit,
    onToggleGridColumns: () -> Unit,
    onExportAllNodes: (Long) -> Unit = {},
    onDeduplicateNodes: (Long) -> Unit = {},
    onClearLatencies: (Long) -> Unit,
    onRemoveFailed: (Long) -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val view = LocalView.current
    val isEnglish = isEnglishLanguage(language)
    val isZhTw = language == com.hacrubin.hacbox.data.model.AppLanguage.ZH_TW ||
        (language == com.hacrubin.hacbox.data.model.AppLanguage.SYSTEM && java.util.Locale.getDefault().let {
            it.language.equals("zh", ignoreCase = true) && (it.country.equals("TW", ignoreCase = true) || it.country.equals("HK", ignoreCase = true) || it.script.equals("Hant", ignoreCase = true))
        })
    val testingProfileIds by testingProfileIdsFlow.collectAsStateWithLifecycle()
    val runtimeGroups = if (policyGroupsEnabled || smartMode.active) {
        runtimeGroupsFlow?.collectAsStateWithLifecycle()?.value.orEmpty()
    } else {
        emptyList()
    }
    val testingGroupTags = testingGroupTagsFlow?.collectAsStateWithLifecycle()?.value.orEmpty()

    var searchVisible by remember { mutableStateOf(false) }
    var searchQuery by remember { mutableStateOf("") }
    var overflowExpanded by remember { mutableStateOf(false) }
    var policyHeaderNeedsBlur by remember { mutableStateOf(false) }
    var nodesHeaderNeedsBlur by remember { mutableStateOf(false) }
    var activeItemVisibleInViewport by remember { mutableStateOf(true) }
    var expandedPolicyTags by remember { mutableStateOf<Set<String>>(emptySet()) }

    val isViewingActiveGroup = selectedGroupId == activeSubGroupId
    val isPolicyView = policyGroupsEnabled

    // The toolbar needs only the primary tag. Each visible page owns its
    // display models, including the no-subscription case below.
    val viewedOriginId = remember(isPolicyView, groups, selectedGroupId, policyGroups) {
        if (isPolicyView) policyOriginId(groups.firstOrNull { it.id == selectedGroupId }, policyGroups) else 0L
    }
    val visibleScopedPolicyCount = remember(isPolicyView, policyGroups, viewedOriginId) {
        if (isPolicyView) policyGroups.count { it.originGroupId == viewedOriginId && !it.hidden && it.id > 0L } else 0
    }
    val primaryPolicyTag = if (isPolicyView) {
        runtimeGroups.firstOrNull()?.tag.takeIf { isViewingActiveGroup }
            ?: policyGroups.firstOrNull { it.originGroupId == viewedOriginId && !it.hidden }?.tag
    } else {
        null
    }
    LaunchedEffect(primaryPolicyTag) {
        if (primaryPolicyTag != null && expandedPolicyTags.isEmpty()) {
            expandedPolicyTags = setOf(primaryPolicyTag)
        }
    }
    LaunchedEffect(focusedPolicyGroupTag) {
        if (!focusedPolicyGroupTag.isNullOrBlank()) {
            expandedPolicyTags = expandedPolicyTags + focusedPolicyGroupTag
        }
    }
    val profileById = remember(profiles) { profiles.associateBy { it.id } }

    val profilesByGroup = remember(profiles, isPolicyView) {
        if (isPolicyView) emptyMap() else profiles.groupBy { it.groupId }
    }

    val groupTabItems = remember(groups) {
        groups.map { PrismTabItem(value = it.id, label = it.name) }
    }

    val selectedGroupIndex = remember(groups, selectedGroupId) {
        groups.indexOfFirst { it.id == selectedGroupId }.coerceAtLeast(0)
    }

    val pagerState = rememberPagerState(
        initialPage = selectedGroupIndex,
        pageCount = { groups.size.coerceAtLeast(1) },
    )
    var pendingTargetPage by remember { mutableStateOf<Int?>(null) }
    val latestGroups by rememberUpdatedState(groups)
    val latestSelectedGroupId by rememberUpdatedState(selectedGroupId)
    val latestOnSelectGroup by rememberUpdatedState(onSelectGroup)

    // Sync user horizontal swipe -> top tab bar selection (ignoring intermediate programmatic pages)
    LaunchedEffect(pagerState) {
        snapshotFlow { pagerState.currentPage }.collect { page ->
            if (pendingTargetPage != null) return@collect
            val targetGroup = latestGroups.getOrNull(page) ?: return@collect
            if (targetGroup.id != latestSelectedGroupId) {
                latestOnSelectGroup(targetGroup.id)
            }
        }
    }

    // Single source of truth for programmatic group jumps (top tab tap, Dashboard jump, group delete)
    LaunchedEffect(selectedGroupIndex, groups.size) {
        if (groups.isNotEmpty() && selectedGroupIndex in groups.indices) {
            if (pagerState.currentPage != selectedGroupIndex) {
                pendingTargetPage = selectedGroupIndex
                try {
                    val dist = abs(pagerState.currentPage - selectedGroupIndex)
                    if (dist <= 3) {
                        pagerState.animateScrollToPage(
                            page = selectedGroupIndex,
                            animationSpec = spring(dampingRatio = 0.90f, stiffness = 420f),
                        )
                    } else {
                        pagerState.scrollToPage(selectedGroupIndex)
                    }
                } finally {
                    pendingTargetPage = null
                }
            }
        }
    }

    val headerHazeState = hazeState
    val density = LocalDensity.current
    val statusBarTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    val imeVisible = WindowInsets.isImeVisible
    val listBottomPadding = if (searchVisible && imeVisible) {
        24.dp
    } else {
        navBarBottom + if (showFloatingTestFab) 148.dp else 104.dp
    }
    var headerHeightPx by remember { mutableIntStateOf(0) }
    val showGroupTabBar = if (isPolicyView) groupTabItems.size > 1 else groupTabItems.isNotEmpty()
    val fallbackHeaderTop = statusBarTop + PrismHeaderDefaults.ContentHeight +
        (if (showGroupTabBar) 46.dp else 0.dp) +
        (if (searchVisible) 54.dp else 0.dp)
    val contentTopPadding = if (headerHeightPx > 0) {
        with(density) { headerHeightPx.toDp() } + 4.dp
    } else {
        fallbackHeaderTop + 4.dp
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(surfaces.page),
    ) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(surfaces.page)
                .then(
                    if (isActiveTab) {
                        Modifier.hazeSource(state = headerHazeState, key = hazeSourceKey)
                    } else {
                        Modifier
                    },
                ),
        ) {
            if (groups.isEmpty()) {
                if (isPolicyView) {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .then(if (searchVisible) Modifier.imePadding() else Modifier),
                    ) {
                    PolicyGroupsContent(
                        models = rememberPolicyGroupModels(
                            persistedGroups = policyGroups.filter { it.originGroupId == 0L },
                            runtimeGroups = if (isViewingActiveGroup) runtimeGroups else emptyList(),
                            profiles = profiles,
                            decodeConfig = decodeConfig,
                            stripEmojis = stripGroupEmojis,
                            isEnglish = isEnglish,
                            activeSubGroupId = selectedGroupId,
                            ruleCountByGroupTag = ruleCountByGroupTag,
                        ),
                        profileById = profileById,
                        onConsumeFocus = onConsumeFocusedPolicyGroup,
                        onClearSearch = { searchQuery = "" },
                        isCoreRunning = isCoreRunning,
                        isDirectMode = isDirectMode,
                        gridColumns = 2,
                        searchQuery = searchQuery,
                        testingGroupTags = testingGroupTags,
                        testingProfileIds = testingProfileIds,
                        expandedGroupTags = expandedPolicyTags,
                        focusedGroupTag = focusedPolicyGroupTag,
                        activeGroupTag = primaryPolicyTag,
                        onActiveVisibleChanged = { activeItemVisibleInViewport = it },
                        contentTopPadding = contentTopPadding,
                        contentBottomPadding = listBottomPadding,
                        isEnglish = isEnglish,
                        hideTimeoutNodes = hideTimeoutNodes,
                        onToggleHideTimeoutNodes = onToggleHideTimeoutNodes,
                        onReorderGroups = { ids -> onReorderPolicyGroups(0L, ids) },
                        onOpenReorderScreen = { onOpenPolicyGroupReorder(0L) },
                        onHeaderBlurNeededChanged = { policyHeaderNeedsBlur = it },
                        onToggleExpanded = { tag ->
                            expandedPolicyTags = if (tag in expandedPolicyTags) {
                                expandedPolicyTags - tag
                            } else {
                                expandedPolicyTags + tag
                            }
                        },
                        onSelectOutbound = { gTag, targetTag -> onSelectPolicyOutbound(gTag, targetTag, -1L) },
                        onTestGroup = onTestPolicyGroup,
                        onApplyTemplate = onApplyPolicyTemplate,
                        onCreateGroup = {
                            onOpenPolicyGroupEditor(
                                com.hacrubin.hacbox.data.model.PolicyGroupDto(
                                    type = "selector",
                                    sourceGroupIds = emptyList(),
                                    includeAllNodes = false,
                                ),
                            )
                        },
                        onEditGroup = { onOpenPolicyGroupEditor(it) },
                        onDeleteGroup = onDeletePolicyGroup,
                        onTestSingleProfile = onTestSingle,
                        onEditProfile = onEditProfile,
                        onCopyShareLink = onCopyShareLink,
                        onDeleteProfile = onDeleteProfile,
                        onDirectModeTapHint = onDirectModeTapHint,
                    )
                    }
                } else {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .padding(
                                start = 32.dp,
                                end = 32.dp,
                                top = contentTopPadding + 48.dp,
                                bottom = navBarBottom + 104.dp,
                            ),
                        contentAlignment = Alignment.Center,
                    ) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            Text(
                                text = strings.noNodesYet,
                                style = MaterialTheme.typography.titleMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            Spacer(Modifier.height(6.dp))
                            Text(
                                text = strings.noNodesHint,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.7f),
                            )
                        }
                    }
                }
            } else {
                HorizontalPager(
                    state = pagerState,
                    beyondViewportPageCount = 1,
                    userScrollEnabled = groups.size > 1,
                    key = { page -> groups.getOrNull(page)?.id ?: page.toLong() },
                    modifier = Modifier
                        .fillMaxSize()
                        .then(if (searchVisible) Modifier.imePadding() else Modifier),
                ) { page ->
                    val pageGroup = groups.getOrNull(page)
                    val pageGroupId = pageGroup?.id ?: -1L
                    // Only compose the current page at rest. Keep the outgoing
                    // page through the spring's last few pixels of movement.
                    val visible by remember(pagerState, page) {
                        derivedStateOf {
                            page == pagerState.currentPage || (pagerState.isScrollInProgress &&
                                (page == pagerState.settledPage ||
                                    pagerState.layoutInfo.visiblePagesInfo.any { it.index == page }))
                        }
                    }
                    if (isPolicyView) {
                        if (!visible) return@HorizontalPager
                        val isPageActive = pageGroupId == activeSubGroupId
                        val pageOriginId = remember(pageGroup, policyGroups) {
                            policyOriginId(pageGroup, policyGroups)
                        }
                        val pageScopedGroups = remember(policyGroups, pageOriginId) {
                            policyGroups.filter { it.originGroupId == pageOriginId }
                        }
                        PolicyGroupsContent(
                            models = rememberPolicyGroupModels(
                                persistedGroups = pageScopedGroups,
                                runtimeGroups = if (isPageActive) runtimeGroups else emptyList(),
                                profiles = profiles,
                                decodeConfig = decodeConfig,
                                stripEmojis = stripGroupEmojis,
                                isEnglish = isEnglish,
                                activeSubGroupId = pageGroupId,
                                ruleCountByGroupTag = if (pageGroupId == selectedGroupId) ruleCountByGroupTag else emptyMap(),
                            ),
                            profileById = profileById,
                            onConsumeFocus = onConsumeFocusedPolicyGroup,
                            onClearSearch = { searchQuery = "" },
                            isCoreRunning = isCoreRunning && isPageActive,
                            isDirectMode = isDirectMode,
                            gridColumns = 2,
                            searchQuery = searchQuery,
                            testingGroupTags = if (isPageActive) testingGroupTags else emptySet(),
                            testingProfileIds = testingProfileIds,
                            expandedGroupTags = expandedPolicyTags,
                            focusedGroupTag = focusedPolicyGroupTag?.takeIf {
                                pageGroupId == selectedGroupId && page == pagerState.currentPage
                            },
                            activeGroupTag = if (isPageActive) primaryPolicyTag else null,
                            onActiveVisibleChanged = { visible ->
                                if (page == pagerState.currentPage) {
                                    activeItemVisibleInViewport = isPageActive && visible
                                }
                            },
                            contentTopPadding = contentTopPadding,
                            contentBottomPadding = listBottomPadding,
                            isEnglish = isEnglish,
                            hideTimeoutNodes = hideTimeoutNodes,
                            onToggleHideTimeoutNodes = onToggleHideTimeoutNodes,
                            onReorderGroups = { ids -> onReorderPolicyGroups(pageOriginId, ids) },
                            onOpenReorderScreen = { onOpenPolicyGroupReorder(pageOriginId) },
                            onHeaderBlurNeededChanged = { needed ->
                                if (page == pagerState.currentPage) policyHeaderNeedsBlur = needed
                            },
                            onToggleExpanded = { tag ->
                                expandedPolicyTags = if (tag in expandedPolicyTags) {
                                    expandedPolicyTags - tag
                                } else {
                                    expandedPolicyTags + tag
                                }
                            },
                            onSelectOutbound = { gTag, targetTag ->
                                onSelectPolicyOutbound(gTag, targetTag, pageGroupId)
                            },
                            onTestGroup = { gTag ->
                                if (isPageActive && isCoreRunning) {
                                    onTestPolicyGroup(gTag)
                                } else if (pageGroupId > 0L) {
                                    onTestAllInGroup(pageGroupId)
                                }
                            },
                            onApplyTemplate = onApplyPolicyTemplate,
                            onCreateGroup = {
                                onOpenPolicyGroupEditor(
                                    com.hacrubin.hacbox.data.model.PolicyGroupDto(
                                        type = "selector",
                                        sourceGroupIds = emptyList(),
                                        includeAllNodes = false,
                                        originGroupId = pageOriginId,
                                    ),
                                )
                            },
                            onEditGroup = { onOpenPolicyGroupEditor(it) },
                            onDeleteGroup = onDeletePolicyGroup,
                            onTestSingleProfile = onTestSingle,
                            onEditProfile = onEditProfile,
                            onCopyShareLink = onCopyShareLink,
                            onDeleteProfile = onDeleteProfile,
                            onDirectModeTapHint = onDirectModeTapHint,
                        )
                    } else {
                    val gridState = rememberLazyGridState()
                    if (!visible) return@HorizontalPager
                    val pageRawProfiles = remember(profilesByGroup, pageGroup?.id) {
                        if (pageGroup != null) profilesByGroup[pageGroup.id].orEmpty() else emptyList()
                    }
                    val filterSelectedId = if (hideTimeoutNodes) selectedProfileId else -1L
                    val filterTestingIds = if (hideTimeoutNodes) testingProfileIds else emptySet()
                    val (displayedProfiles, hiddenTimeoutCount) = remember(
                        pageRawProfiles,
                        searchQuery,
                        sortMode,
                        hideTimeoutNodes,
                        filterSelectedId,
                        filterTestingIds,
                    ) {
                        filterNodeModeProfiles(
                            profiles = pageRawProfiles,
                            searchQuery = searchQuery,
                            sortMode = sortMode,
                            hideTimeoutNodes = hideTimeoutNodes,
                            selectedProfileId = filterSelectedId,
                            testingProfileIds = filterTestingIds,
                        )
                    }
                    val showHiddenBanner = hideTimeoutNodes && hiddenTimeoutCount > 0

                    val smartActive = !isDirectMode && smartMode.forGroup(pageGroup?.id ?: 0L, false) != null
                    val showCard = smartMode.enabled && matchesSmart(searchQuery) && pageRawProfiles.any {
                        it.protocolEnum != com.hacrubin.hacbox.data.model.ProxyProtocol.CUSTOM &&
                            it.protocolEnum != com.hacrubin.hacbox.data.model.ProxyProtocol.SHADOWTLS
                    }
                    var locatedId by remember { mutableStateOf<Long?>(null) }
                    var locatedFlashSeq by remember { mutableIntStateOf(0) }
                    val gridLeadOffset = (if (showHiddenBanner) 1 else 0) + (if (showCard) 1 else 0)
                    val locateIndex = if (locateNodeRequestSeq > 0 && page == pagerState.currentPage &&
                        pageGroup?.id == activeSubGroupId && isActiveTab
                    ) {
                        if (smartActive) (if (showCard) (if (showHiddenBanner) 1 else 0) else -1)
                        else displayedProfiles.indexOfFirst { it.id == selectedProfileId }.let { if (it >= 0) it + gridLeadOffset else it }
                    } else null
                    LaunchedEffect(locateNodeRequestSeq, locateIndex, searchQuery) {
                        val index = locateIndex ?: return@LaunchedEffect
                        if (index < 0 && searchQuery.isNotBlank()) {
                            searchQuery = ""
                            return@LaunchedEffect
                        }
                        try {
                            if (index >= 0 && !isDirectMode) {
                                gridState.animateScrollToItem(index)
                                locatedId = selectedProfileId
                                locatedFlashSeq++
                            }
                        } finally {
                            onConsumeLocate()
                        }
                    }
                    LaunchedEffect(locatedFlashSeq) {
                        if (locatedId != null) {
                            kotlinx.coroutines.delay(1200)
                            locatedId = null
                        }
                    }
                    LaunchedEffect(page, pagerState.currentPage, displayedProfiles.isEmpty(), gridState) {
                        if (page == pagerState.currentPage) {
                            if (displayedProfiles.isEmpty()) {
                                nodesHeaderNeedsBlur = false
                            } else {
                                snapshotFlow { gridState.canScrollBackward }.collect { nodesHeaderNeedsBlur = it }
                            }
                        }
                    }
                    val activeGridItemKey: Any? = if (pageGroup?.id == activeSubGroupId) {
                        if (smartActive) {
                            if (showCard) "smart-${pageGroup.id}" else null
                        } else {
                            selectedProfileId.takeIf { it in profileById }
                        }
                    } else {
                        null
                    }
                    val dockOccludedPx = if (searchVisible && imeVisible) {
                        0
                    } else {
                        with(density) { (navBarBottom + 78.dp).roundToPx() }
                    }
                    LaunchedEffect(page, pagerState.currentPage, activeGridItemKey, pageGroup?.id, activeSubGroupId, gridState, dockOccludedPx) {
                        if (page == pagerState.currentPage) {
                            if (pageGroup?.id != activeSubGroupId || activeGridItemKey == null) {
                                activeItemVisibleInViewport = false
                            } else {
                                snapshotFlow {
                                    val info = gridState.layoutInfo
                                    val item = info.visibleItemsInfo.firstOrNull { it.key == activeGridItemKey }
                                        ?: return@snapshotFlow false
                                    val visibleBottom = (info.viewportEndOffset - dockOccludedPx).coerceAtLeast(1)
                                    val itemTop = item.offset.y
                                    val itemHeight = item.size.height.coerceAtLeast(1)
                                    val itemBottom = itemTop + itemHeight
                                    val visibleOverlap = (minOf(itemBottom, visibleBottom) - maxOf(itemTop, 0)).coerceAtLeast(0)
                                    val minVisible = minOf((itemHeight * 0.65f).toInt(), (visibleBottom * 0.4f).toInt()).coerceAtLeast(1)
                                    visibleOverlap >= minVisible
                                }.collect { activeItemVisibleInViewport = it }
                            }
                        }
                    }

                    if (displayedProfiles.isEmpty() && !showCard) {
                        Box(
                            modifier = Modifier
                                .fillMaxSize()
                                .padding(
                                    start = 32.dp,
                                    end = 32.dp,
                                    top = contentTopPadding + 48.dp,
                                    bottom = navBarBottom + 104.dp,
                                ),
                            contentAlignment = Alignment.Center,
                        ) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                                if (showHiddenBanner && searchQuery.isBlank()) {
                                    Text(
                                        text = strings.hiddenTimedOutCount(hiddenTimeoutCount),
                                        style = MaterialTheme.typography.titleMedium,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    Spacer(Modifier.height(14.dp))
                                    Surface(
                                        shape = RoundedCornerShape(14.dp),
                                        color = MaterialTheme.colorScheme.primary,
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(14.dp))
                                            .prismPressable(scaleDown = 0.94f) {
                                                HacHaptics.selectTick(view)
                                                onToggleHideTimeoutNodes()
                                            },
                                    ) {
                                        Text(
                                            text = strings.showAllNodes,
                                            style = MaterialTheme.typography.labelLarge,
                                            fontWeight = FontWeight.SemiBold,
                                            color = MaterialTheme.colorScheme.onPrimary,
                                            modifier = Modifier.padding(horizontal = 18.dp, vertical = 10.dp),
                                        )
                                    }
                                } else {
                                    Text(
                                        text = strings.noNodesYet,
                                        style = MaterialTheme.typography.titleMedium,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    Spacer(Modifier.height(6.dp))
                                    Text(
                                        text = strings.noNodesHint,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.7f),
                                    )
                                }
                            }
                        }
                    } else {
                        val cardShape = remember { RoundedCornerShape(20.dp) }
                        LazyVerticalGrid(
                            state = gridState,
                            columns = GridCells.Fixed(gridColumns.coerceIn(1, 2)),
                            contentPadding = PaddingValues(
                                start = 16.dp,
                                end = 16.dp,
                                top = contentTopPadding,
                                bottom = listBottomPadding,
                            ),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                            modifier = Modifier
                                .fillMaxSize()
                                .prismVerticalOverscroll(),
                        ) {
                        if (showHiddenBanner) {
                            item(
                                key = "hidden-timeout-banner-${pageGroup?.id}",
                                span = { GridItemSpan(maxLineSpan) },
                                contentType = "timeout_banner",
                            ) {
                                HiddenTimeoutBanner(
                                    hiddenCount = hiddenTimeoutCount,
                                    onShowAll = onToggleHideTimeoutNodes,
                                )
                            }
                        }
                        if (showCard && pageGroup != null) item(
                            key = "smart-${pageGroup.id}",
                            contentType = "smart_card",
                        ) {
                            SmartNodeCard(
                                settings = smartMode.effectiveForGroup(pageGroup.id),
                                active = smartActive,
                                located = smartActive && locatedId != null,
                                group = runtimeGroups.firstOrNull { it.type == "smart" && it.tag == "proxy" },
                                profiles = profileById,
                                isDirectMode = isDirectMode,
                                select = { if (isDirectMode) onDirectModeTapHint() else onSelectSmart(pageGroup.id) },
                                edit = onOpenSmartSettings,
                                action = onSmartAction,
                                running = isCoreRunning,
                            )
                        }
                        items(
                            items = displayedProfiles,
                            key = { it.id },
                            contentType = {
                                if (it.protocolEnum == com.hacrubin.hacbox.data.model.ProxyProtocol.CHAIN) {
                                    "chain_card"
                                } else {
                                    "node_card"
                                }
                            },
                        ) { profile ->
                    var menuOpen by remember { mutableStateOf(false) }
                    val isSelected = !smartActive && !isDirectMode && profile.id == selectedProfileId
                    val isTesting = testingProfileIds.contains(profile.id)

                    val cardBg by animateColorAsState(
                        targetValue = if (!smartActive && locatedId == profile.id) {
                            MaterialTheme.colorScheme.primary.copy(alpha = 0.28f).compositeOver(surfaces.card)
                        } else if (isSelected) {
                            MaterialTheme.colorScheme.primary.copy(
                                alpha = if (surfaces.isDark) 0.15f else 0.10f,
                            ).compositeOver(surfaces.card)
                        } else {
                            surfaces.card
                        },
                        animationSpec = tween(180),
                        label = "proxyCardBg",
                    )
                    val titleColor by animateColorAsState(
                        targetValue = if (isSelected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                        animationSpec = tween(180),
                        label = "proxyTitle",
                    )

                    Box {
                        Surface(
                            shape = cardShape,
                            color = cardBg,
                            contentColor = MaterialTheme.colorScheme.onSurface,
                            modifier = Modifier
                                .fillMaxWidth()
                                .graphicsLayer {
                                    alpha = if (isDirectMode) 0.66f else 1f
                                }
                                .then(
                                    if (!surfaces.isDark) {
                                        Modifier.shadow(
                                            elevation = 7.dp,
                                            shape = cardShape,
                                            clip = false,
                                            ambientColor = Color.Black.copy(alpha = 0.04f),
                                            spotColor = Color.Black.copy(alpha = 0.08f),
                                        )
                                    } else {
                                        Modifier
                                    },
                                )
                                .clip(cardShape)
                                .prismCombinedPressable(
                                    scaleDown = if (isDirectMode) 0.985f else 0.968f,
                                    onLongClick = { menuOpen = true },
                                    onClick = {
                                        if (isDirectMode) {
                                            HacHaptics.selectTick(view)
                                            onDirectModeTapHint()
                                        } else {
                                            if (!isSelected) {
                                                HacHaptics.selectTick(view)
                                            }
                                            onSelectProfile(profile)
                                        }
                                    },
                                ),
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(14.dp),
                            ) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 22.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                ) {
                                    Row(
                                        modifier = Modifier.weight(1f),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        if (isSelected) {
                                            Box(
                                                modifier = Modifier
                                                    .size(6.dp)
                                                    .clip(CircleShape)
                                                    .background(MaterialTheme.colorScheme.primary),
                                            )
                                        }
                                        FlagSafeText(
                                            text = profile.name,
                                            style = MaterialTheme.typography.titleSmall,
                                            fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                                            color = titleColor,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                    }
                                    Box(
                                        contentAlignment = Alignment.Center,
                                        modifier = Modifier
                                            .size(22.dp)
                                            .clip(CircleShape)
                                            .prismPressable(scaleDown = 0.85f) {
                                                HacHaptics.tabTick(view)
                                                menuOpen = true
                                            },
                                    ) {
                                        HacIcon(
                                            glyph = HacGlyph.More,
                                            size = 13.dp,
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.52f),
                                        )
                                    }
                                }

                                val isChainProfile = profile.protocolEnum == com.hacrubin.hacbox.data.model.ProxyProtocol.CHAIN
                                val chainCfg = remember(profile.id, profile.configJson, isChainProfile) {
                                    if (isChainProfile) decodeConfig(profile) else null
                                }
                                val missingLabel = if (isEnglish) "Missing node" else "已失效节点"
                                val chainLookupProfiles = if (isChainProfile) profileById else null
                                val (hasMissingHop, chainSubText) = remember(
                                    chainCfg,
                                    chainLookupProfiles,
                                    stripGroupEmojis,
                                    missingLabel,
                                    isChainProfile,
                                ) {
                                    if (!isChainProfile || chainCfg == null || chainCfg.chainHops.isEmpty()) {
                                        false to ""
                                    } else {
                                        var missing = false
                                        val text = chainCfg.chainHops.joinToString(" → ") { hop ->
                                            val t = hop.trim()
                                            when {
                                                t.startsWith("node:") -> {
                                                    val resolved = t.removePrefix("node:").toLongOrNull()
                                                        ?.let { chainLookupProfiles?.get(it)?.name }
                                                    if (resolved == null) {
                                                        missing = true
                                                        missingLabel
                                                    } else {
                                                        com.hacrubin.hacbox.data.model.stripLeadingGroupEmoji(
                                                            resolved,
                                                            stripGroupEmojis,
                                                        )
                                                    }
                                                }
                                                t.startsWith("pg:") -> com.hacrubin.hacbox.data.model.stripLeadingGroupEmoji(
                                                    t.removePrefix("pg:"),
                                                    stripGroupEmojis,
                                                )
                                                else -> t
                                            }
                                        }
                                        missing to text
                                    }
                                }
                                if (gridColumns == 1) {
                                    val subText = if (isChainProfile) chainSubText else profile.displayAddress()
                                    if (subText.isNotBlank()) {
                                        Spacer(Modifier.height(2.dp))
                                        FlagSafeText(
                                            text = subText,
                                            style = MaterialTheme.typography.bodySmall.copy(fontSize = 11.5.sp),
                                            color = if (hasMissingHop) {
                                                if (surfaces.isDark) Color(0xFFFF7A70) else Color(0xFFC53929)
                                            } else {
                                                MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.78f)
                                            },
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }

                                Spacer(Modifier.height(8.dp))
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 18.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                ) {
                                    val bottomTag = when {
                                        isChainProfile && gridColumns > 1 && chainSubText.isNotBlank() ->
                                            "CHAIN $chainSubText"
                                        isChainProfile -> "CHAIN"
                                        else -> profile.protocolEnum.shortTag
                                    }
                                    val bottomTagColor = if (isChainProfile && gridColumns > 1 && hasMissingHop) {
                                        if (surfaces.isDark) Color(0xFFFF7A70) else Color(0xFFC53929)
                                    } else {
                                        MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f)
                                    }
                                    FlagSafeText(
                                        text = bottomTag,
                                        style = MaterialTheme.typography.labelSmall.copy(
                                            fontSize = 10.5.sp,
                                            fontWeight = FontWeight.Medium,
                                            letterSpacing = 0.2.sp,
                                        ),
                                        color = bottomTagColor,
                                        maxLines = 1,
                                        softWrap = false,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    Spacer(Modifier.width(6.dp))
                                    Box(
                                        contentAlignment = Alignment.Center,
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(6.dp))
                                            .prismPressable(scaleDown = 0.90f) {
                                                HacHaptics.actionConfirm(view)
                                                onTestSingle(profile)
                                            }
                                            .padding(horizontal = 2.dp, vertical = 1.dp),
                                    ) {
                                        com.hacrubin.hacbox.ui.components.QuietLatencyText(
                                            latencyMs = profile.latencyMs,
                                            testing = isTesting,
                                            timeoutLabel = strings.timeout,
                                            fallbackText = "--",
                                            fontSizeSp = 11f,
                                        )
                                    }
                                }
                            }
                        }

                        if (menuOpen) {
                            PrismPopoverMenu(
                                expanded = true,
                                onDismissRequest = { menuOpen = false },
                                offset = IntOffset(0, 96),
                                actions = listOf(
                                    PrismMenuAction(
                                        title = strings.testLatency,
                                        glyph = HacGlyph.Bolt,
                                        onClick = { onTestSingle(profile) },
                                    ),
                                    PrismMenuAction(
                                        title = strings.editProfile,
                                        glyph = HacGlyph.Edit,
                                        onClick = { onEditProfile(profile) },
                                    ),
                                    PrismMenuAction(
                                        title = strings.copyShareLink,
                                        glyph = HacGlyph.Copy,
                                        onClick = { onCopyShareLink(profile) },
                                    ),
                                    PrismMenuAction(
                                        title = strings.delete,
                                        glyph = HacGlyph.Delete,
                                        destructive = true,
                                        onClick = { onDeleteProfile(profile) },
                                    ),
                                ),
                            )
                        }
                    }
                }
                    }
                    }
                }
            }
        }
        }

        // Progressive frosted-blur header + expandable search & group tabs
        PrismFloatingHeader(
            hazeState = headerHazeState,
            hazeSourceKey = hazeSourceKey,
            blurAllowed = isActiveTab && (if (isPolicyView) policyHeaderNeedsBlur else nodesHeaderNeedsBlur),
            modifier = Modifier.align(Alignment.TopCenter),
            onHeaderHeightChanged = { headerHeightPx = it },
            leading = {
                Text(
                    text = strings.proxiesTitle,
                    style = MaterialTheme.typography.titleLarge.copy(
                        fontSize = 21.sp,
                        fontWeight = FontWeight.SemiBold,
                        letterSpacing = (-0.3).sp,
                    ),
                    color = MaterialTheme.colorScheme.onSurface,
                    maxLines = 1,
                    softWrap = false,
                )
            },
            actions = {
                PrismTopIconButton(
                    glyph = if (searchVisible) HacGlyph.Close else HacGlyph.Search,
                    contentDescription = strings.search,
                    highlighted = searchVisible,
                    onClick = {
                        searchVisible = !searchVisible
                        if (!searchVisible) searchQuery = ""
                    },
                )
                if (isPolicyView && visibleScopedPolicyCount >= 2) {
                    PrismTopIconButton(
                        glyph = HacGlyph.Sort,
                        contentDescription = strings.reorderPolicyGroups,
                        onClick = {
                            HacHaptics.tabTick(view)
                            onOpenPolicyGroupReorder(viewedOriginId)
                        },
                    )
                }
                if (!isPolicyView) {
                    PrismTopIconButton(
                        glyph = if (gridColumns <= 1) HacGlyph.List else HacGlyph.Cols2,
                        contentDescription = null,
                        onClick = onToggleGridColumns,
                    )
                }
                if (!showFloatingTestFab) {
                    PrismTopIconButton(
                        glyph = HacGlyph.Bolt,
                        contentDescription = strings.testLatency,
                        tint = MaterialTheme.colorScheme.primary,
                        onClick = {
                            HacHaptics.actionConfirm(view)
                            if (isPolicyView && isViewingActiveGroup && isCoreRunning) {
                                primaryPolicyTag?.let(onTestPolicyGroup)
                                    ?: onTestAllInGroup(selectedGroupId)
                            } else {
                                onTestAllInGroup(selectedGroupId)
                            }
                        },
                    )
                }
                Box {
                    PrismTopIconButton(
                        glyph = HacGlyph.More,
                        contentDescription = null,
                        highlighted = overflowExpanded,
                        onClick = { overflowExpanded = true },
                    )
                    if (overflowExpanded) {
                        val activeGroup = groups.firstOrNull { it.id == selectedGroupId }
                        val importFileItem = fileActions.importAction(
                            strings,
                            activeGroup,
                            importAsNewGroup = isPolicyView || activeGroup == null,
                        )
                        val exportSubItems = activeGroup?.let { grp ->
                            buildList {
                                if (!isPolicyView) {
                                    add(
                                        PrismMenuAction(
                                            title = strings.exportAllNodes,
                                            glyph = HacGlyph.Copy,
                                            onClick = { onExportAllNodes(selectedGroupId) },
                                        ),
                                    )
                                }
                                addAll(fileActions.exportSubActions(strings, grp, includePolicies = isPolicyView))
                            }
                        }.orEmpty()
                        val newChainLabel = when {
                            isEnglish -> "New Chain Proxy"
                            isZhTw -> "新建鏈式代理"
                            else -> "新建链式代理"
                        }
                        val importExportSubItems = buildList {
                            add(
                                PrismMenuAction(
                                    title = strings.scanQrCode,
                                    glyph = HacGlyph.QrCode,
                                    onClick = { onScanQrCode(selectedGroupId) },
                                ),
                            )
                            if (!isPolicyView) {
                                add(
                                    PrismMenuAction(
                                        title = strings.importFromClipboard,
                                        glyph = HacGlyph.Clipboard,
                                        onClick = { onImportClipboard(selectedGroupId) },
                                    ),
                                )
                            }
                            add(importFileItem)
                            addAll(exportSubItems)
                        }
                        PrismPopoverMenu(
                            expanded = true,
                            onDismissRequest = { overflowExpanded = false },
                            offset = IntOffset(0, 126),
                            actions = if (isPolicyView) {
                                listOf(
                                    PrismMenuAction(
                                        title = strings.newMenuTitle,
                                        glyph = HacGlyph.Add,
                                        subActions = listOf(
                                            PrismMenuAction(
                                                title = when {
                                                    isEnglish -> "New Policy Group"
                                                    isZhTw -> "新建策略組"
                                                    else -> "新建策略组"
                                                },
                                                onClick = {
                                                    onOpenPolicyGroupEditor(
                                                        com.hacrubin.hacbox.data.model.PolicyGroupDto(
                                                            type = "selector",
                                                            sourceGroupIds = emptyList(),
                                                            includeAllNodes = false,
                                                            originGroupId = viewedOriginId,
                                                        ),
                                                    )
                                                },
                                            ),
                                            PrismMenuAction(
                                                title = strings.newNodeTitle,
                                                onClick = { onCreateNewProfile(selectedGroupId) },
                                            ),
                                            PrismMenuAction(
                                                title = newChainLabel,
                                                onClick = { onCreateNewChainProfile(selectedGroupId) },
                                            ),
                                        ),
                                    ),
                                    PrismMenuAction(
                                        title = strings.nodeManageMenuTitle,
                                        glyph = HacGlyph.Tune,
                                        subActions = listOf(
                                            PrismMenuAction(
                                                title = strings.hideTimedOutNodes,
                                                glyph = HacGlyph.EyeOff,
                                                selected = hideTimeoutNodes,
                                                onClick = onToggleHideTimeoutNodes,
                                            ),
                                            PrismMenuAction(
                                                title = strings.deduplicateNodes,
                                                onClick = { onDeduplicateNodes(selectedGroupId) },
                                            ),
                                            PrismMenuAction(
                                                title = strings.clearTestResults,
                                                onClick = { onClearLatencies(selectedGroupId) },
                                            ),
                                            PrismMenuAction(
                                                title = strings.deleteTimedOutNodes,
                                                destructive = true,
                                                onClick = { onRemoveFailed(selectedGroupId) },
                                            ),
                                        ),
                                    ),
                                    PrismMenuAction(
                                        title = strings.importExportMenuTitle,
                                        glyph = HacGlyph.Folder,
                                        subActions = importExportSubItems,
                                    ),
                                    PrismMenuAction(
                                        title = when {
                                            isEnglish -> "Hide Leading Emoji"
                                            isZhTw -> "淨化組名 Emoji"
                                            else -> "净化组名 Emoji"
                                        },
                                        glyph = HacGlyph.Filter,
                                        selected = stripGroupEmojis,
                                        onClick = onToggleStripGroupEmojis,
                                    ),
                                    PrismMenuAction(
                                        title = when {
                                            isEnglish -> "Reset Preset"
                                            isZhTw -> "恢復預設範本"
                                            else -> "恢复默认模板"
                                        },
                                        glyph = HacGlyph.Reset,
                                        onClick = onApplyPolicyTemplate,
                                    ),
                                )
                            } else {
                                listOf(
                                    PrismMenuAction(
                                        title = strings.newMenuTitle,
                                        glyph = HacGlyph.Add,
                                        subActions = listOf(
                                            PrismMenuAction(
                                                title = strings.newNodeTitle,
                                                onClick = { onCreateNewProfile(selectedGroupId) },
                                            ),
                                            PrismMenuAction(
                                                title = newChainLabel,
                                                onClick = { onCreateNewChainProfile(selectedGroupId) },
                                            ),
                                        ),
                                    ),
                                    PrismMenuAction(
                                        title = strings.sortMenuTitle,
                                        glyph = HacGlyph.Sort,
                                        subActions = listOf(
                                            PrismMenuAction(
                                                title = strings.defaultOrder,
                                                selected = sortMode == ProxySortMode.DEFAULT,
                                                onClick = { onSelectSortMode(ProxySortMode.DEFAULT) },
                                            ),
                                            PrismMenuAction(
                                                title = strings.sortByLatency,
                                                selected = sortMode == ProxySortMode.LATENCY_ASC,
                                                onClick = { onSelectSortMode(ProxySortMode.LATENCY_ASC) },
                                            ),
                                            PrismMenuAction(
                                                title = strings.sortByName,
                                                selected = sortMode == ProxySortMode.NAME_ASC,
                                                onClick = { onSelectSortMode(ProxySortMode.NAME_ASC) },
                                            ),
                                        ),
                                    ),
                                    PrismMenuAction(
                                        title = strings.nodeManageMenuTitle,
                                        glyph = HacGlyph.Tune,
                                        subActions = listOf(
                                            PrismMenuAction(
                                                title = strings.smartModeTitle,
                                                glyph = HacGlyph.Bolt,
                                                onClick = onOpenSmartSettings,
                                            ),
                                            PrismMenuAction(
                                                title = strings.hideTimedOutNodes,
                                                glyph = HacGlyph.EyeOff,
                                                selected = hideTimeoutNodes,
                                                onClick = onToggleHideTimeoutNodes,
                                            ),
                                            PrismMenuAction(
                                                title = strings.deduplicateNodes,
                                                onClick = { onDeduplicateNodes(selectedGroupId) },
                                            ),
                                            PrismMenuAction(
                                                title = strings.clearTestResults,
                                                onClick = { onClearLatencies(selectedGroupId) },
                                            ),
                                            PrismMenuAction(
                                                title = strings.deleteTimedOutNodes,
                                                destructive = true,
                                                onClick = { onRemoveFailed(selectedGroupId) },
                                            ),
                                        ),
                                    ),
                                    PrismMenuAction(
                                        title = strings.importExportMenuTitle,
                                        glyph = HacGlyph.Folder,
                                        subActions = importExportSubItems,
                                    ),
                                )
                            },
                        )
                    }
                }
            },
            subHeader = {
                AnimatedVisibility(
                    visible = searchVisible,
                    enter = PrismMotion.expandEnter,
                    exit = PrismMotion.shrinkExit,
                ) {
                    PrismSearchBar(
                        value = searchQuery,
                        onValueChange = { searchQuery = it },
                        placeholder = strings.filterNodesPlaceholder,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 6.dp),
                    )
                }
                if (showGroupTabBar) {
                    PrismScrollableTabBar(
                        items = groupTabItems,
                        selected = selectedGroupId,
                        pagePositionProvider = {
                            pagerState.currentPage + pagerState.currentPageOffsetFraction
                        },
                        onSelect = { gid ->
                            if (gid == selectedGroupId && gid == activeSubGroupId && !isDirectMode) {
                                onLocateCurrent()
                            } else {
                                onSelectGroup(gid)
                            }
                        },
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 6.dp),
                    )
                }
            },
        )

        val hasLocatableTarget = !isDirectMode && (
            if (isPolicyView) runtimeGroups.isNotEmpty() || policyGroups.any { !it.hidden }
            else selectedProfileId in profileById || smartMode.forGroup(activeSubGroupId, false) != null
        )
        val showLocateFabNow = showFloatingLocateFab && hasLocatableTarget && !activeItemVisibleInViewport
        if (showFloatingTestFab || showFloatingLocateFab) {
            val isTestingAny = testingGroupTags.isNotEmpty() || testingProfileIds.isNotEmpty()
            val primary = MaterialTheme.colorScheme.primary
            val onPrimary = MaterialTheme.colorScheme.onPrimary
            Column(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .navigationBarsPadding()
                    .padding(end = 20.dp, bottom = 86.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                AnimatedVisibility(
                    visible = showLocateFabNow,
                    enter = fadeIn(tween(180)) + scaleIn(initialScale = 0.85f, animationSpec = tween(180)),
                    exit = fadeOut(tween(150)) + scaleOut(targetScale = 0.85f, animationSpec = tween(150)),
                ) {
                    Surface(
                        shape = CircleShape,
                        color = primary,
                        modifier = Modifier
                            .size(46.dp)
                            .shadow(
                                elevation = if (surfaces.isDark) 8.dp else 11.dp,
                                shape = CircleShape,
                                clip = false,
                                ambientColor = primary.copy(alpha = 0.24f),
                                spotColor = primary.copy(alpha = 0.36f),
                            )
                            .clip(CircleShape)
                            .prismPressable(scaleDown = 0.90f) {
                                HacHaptics.selectTick(view)
                                onLocateCurrent()
                            }
                            .semantics { contentDescription = strings.locateCurrentNode },
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            HacIcon(
                                glyph = HacGlyph.Locate,
                                size = 20.dp,
                                tint = onPrimary,
                            )
                        }
                    }
                }
                if (showFloatingTestFab) {
                    Surface(
                        shape = CircleShape,
                        color = primary,
                        modifier = Modifier
                            .size(50.dp)
                            .shadow(
                                elevation = if (surfaces.isDark) 8.dp else 12.dp,
                                shape = CircleShape,
                                clip = false,
                                ambientColor = primary.copy(alpha = 0.24f),
                                spotColor = primary.copy(alpha = 0.36f),
                            )
                            .clip(CircleShape)
                            .prismPressable(scaleDown = 0.90f) {
                                HacHaptics.actionConfirm(view)
                                if (isPolicyView && isViewingActiveGroup && isCoreRunning) {
                                    primaryPolicyTag?.let(onTestPolicyGroup)
                                        ?: onTestAllInGroup(selectedGroupId)
                                } else {
                                    onTestAllInGroup(selectedGroupId)
                                }
                            },
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            if (isTestingAny) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(20.dp),
                                    strokeWidth = 2.2.dp,
                                    color = onPrimary,
                                )
                            } else {
                                HacIcon(
                                    glyph = HacGlyph.Bolt,
                                    size = 22.dp,
                                    tint = onPrimary,
                                    filled = true,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
