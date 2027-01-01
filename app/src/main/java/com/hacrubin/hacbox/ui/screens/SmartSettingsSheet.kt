package com.hacrubin.hacbox.ui.screens

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.model.OutboundGroupSnapshot
import com.hacrubin.hacbox.data.model.SmartGroupConfig
import com.hacrubin.hacbox.data.model.SmartModeSettings
import com.hacrubin.hacbox.ui.components.CountryFlagIcon
import com.hacrubin.hacbox.ui.components.HacGlyph
import com.hacrubin.hacbox.ui.components.HacHaptics
import com.hacrubin.hacbox.ui.components.HacIcon
import com.hacrubin.hacbox.ui.components.PrismBottomSheet
import com.hacrubin.hacbox.ui.components.PrismDialog
import com.hacrubin.hacbox.ui.components.PrismDialogActionMode
import com.hacrubin.hacbox.ui.components.PrismDropdownRow
import com.hacrubin.hacbox.ui.components.PrismGroupLabel
import com.hacrubin.hacbox.ui.components.PrismGroupedCard
import com.hacrubin.hacbox.ui.components.PrismHairlineDivider
import com.hacrubin.hacbox.ui.components.PrismHeaderDefaults
import com.hacrubin.hacbox.ui.components.PrismMenuAction
import com.hacrubin.hacbox.ui.components.PrismOverscrollStyle
import com.hacrubin.hacbox.ui.components.PrismPopoverMenu
import com.hacrubin.hacbox.ui.components.PrismSearchBar
import com.hacrubin.hacbox.ui.components.PrismSecondaryHeader
import com.hacrubin.hacbox.ui.components.rememberUnsavedChangesBackHandler
import com.hacrubin.hacbox.ui.components.PrismSettingRow
import com.hacrubin.hacbox.ui.components.PrismSwitchRow
import com.hacrubin.hacbox.ui.components.PrismTextField
import com.hacrubin.hacbox.ui.components.PrismTopIconButton
import com.hacrubin.hacbox.ui.components.QuietLatencyText
import com.hacrubin.hacbox.ui.components.inferCountryCodeFromNodeName
import com.hacrubin.hacbox.ui.components.neutralizeRegionFlagsForDisplay
import com.hacrubin.hacbox.ui.components.prismCombinedPressable
import com.hacrubin.hacbox.ui.components.prismPressable
import com.hacrubin.hacbox.ui.components.prismRowClickable
import com.hacrubin.hacbox.ui.components.prismVerticalOverscroll
import com.hacrubin.hacbox.ui.i18n.HacBoxStrings
import com.hacrubin.hacbox.ui.i18n.LocalStrings
import com.hacrubin.hacbox.ui.theme.LocalPrismSurfaces
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.hazeSource

internal fun matchesSmart(query: String): Boolean {
    val needle = query.trim()
    return "smart".contains(needle, true) || "智能".contains(needle) || "智慧".contains(needle)
}

private fun smartStrategyOptions(s: HacBoxStrings): List<Pair<String, String>> = listOf(
    "balanced" to s.smartBalanced,
    "low_latency" to s.smartLatency,
    "stability" to s.smartStability,
    "throughput" to s.smartThroughput,
    "custom" to s.smartCustom,
)

internal fun smartStrategyLabel(strategy: String, s: HacBoxStrings): String =
    smartStrategyOptions(s).firstOrNull { it.first == strategy }?.second ?: s.smartBalanced

@Composable
internal fun SmartNodeCard(
    settings: SmartModeSettings,
    active: Boolean,
    located: Boolean,
    group: OutboundGroupSnapshot?,
    profiles: Map<Long, ProxyProfileEntity>,
    isDirectMode: Boolean,
    select: () -> Unit,
    edit: () -> Unit,
    action: (Boolean) -> Unit,
    running: Boolean,
) {
    val s = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val view = LocalView.current
    val cardShape = remember { RoundedCornerShape(20.dp) }
    var menu by remember { mutableStateOf(false) }
    var probing by remember { mutableStateOf(false) }
    LaunchedEffect(probing) {
        if (probing) {
            kotlinx.coroutines.delay(1500)
            probing = false
        }
    }

    val node = if (active && running) {
        group?.resolved?.removePrefix("node_")?.toLongOrNull()?.let(profiles::get)
    } else {
        null
    }
    val subtitle = if (node != null) {
        neutralizeRegionFlagsForDisplay(node.name)
    } else {
        smartStrategyLabel(settings.strategy, s)
    }
    val latencyMs = if (active && running && node != null) {
        group?.delayMs ?: -1
    } else {
        -1
    }

    val cardBg by animateColorAsState(
        targetValue = if (active && located) {
            MaterialTheme.colorScheme.primary.copy(alpha = 0.28f).compositeOver(surfaces.card)
        } else if (active) {
            MaterialTheme.colorScheme.primary.copy(
                alpha = if (surfaces.isDark) 0.15f else 0.10f,
            ).compositeOver(surfaces.card)
        } else {
            surfaces.card
        },
        animationSpec = tween(180),
        label = "smartCardBg",
    )
    val titleColor by animateColorAsState(
        targetValue = if (active) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
        animationSpec = tween(180),
        label = "smartCardTitle",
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
                    onLongClick = { menu = true },
                    onClick = {
                        if (!active || isDirectMode) HacHaptics.selectTick(view)
                        select()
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
                        if (active) {
                            Box(
                                modifier = Modifier
                                    .size(6.dp)
                                    .clip(CircleShape)
                                    .background(MaterialTheme.colorScheme.primary),
                            )
                        }
                        Text(
                            text = "Smart",
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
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
                                menu = true
                            },
                    ) {
                        HacIcon(
                            glyph = HacGlyph.More,
                            size = 13.dp,
                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.52f),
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
                    Text(
                        text = subtitle,
                        style = MaterialTheme.typography.labelSmall.copy(
                            fontSize = 10.5.sp,
                            fontWeight = FontWeight.Medium,
                            letterSpacing = 0.2.sp,
                        ),
                        color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(Modifier.width(6.dp))
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .then(
                                if (active && running) {
                                    Modifier.prismPressable(scaleDown = 0.90f) {
                                        HacHaptics.actionConfirm(view)
                                        probing = true
                                        action(false)
                                    }
                                } else {
                                    Modifier
                                },
                            )
                            .padding(horizontal = 2.dp, vertical = 1.dp),
                    ) {
                        QuietLatencyText(
                            latencyMs = latencyMs,
                            testing = probing,
                            timeoutLabel = s.timeout,
                            fallbackText = "--",
                            fontSizeSp = 11f,
                        )
                    }
                }
            }
        }

        if (menu) {
            PrismPopoverMenu(
                expanded = true,
                onDismissRequest = { menu = false },
                offset = IntOffset(0, 96),
                actions = buildList {
                    add(PrismMenuAction(title = s.smartAdjust, glyph = HacGlyph.Tune, onClick = edit))
                    if (active && running) {
                        add(PrismMenuAction(title = s.smartProbe, glyph = HacGlyph.Bolt, onClick = {
                            HacHaptics.actionConfirm(view)
                            probing = true
                            action(false)
                        }))
                        add(PrismMenuAction(title = s.smartReset, glyph = HacGlyph.Sync, destructive = true, onClick = {
                            HacHaptics.actionConfirm(view)
                            action(true)
                        }))
                    }
                },
            )
        }
    }
}

private data class SmartFieldEditor(
    val title: String,
    val hint: String? = null,
    val initial: String,
    val numeric: Boolean = false,
    val minValue: Int = 0,
    val onApply: (String) -> Unit,
)

@Composable
fun SmartSettingsScreen(
    initial: SmartModeSettings,
    targetGroupId: Long = 0L,
    targetGroupName: String = "",
    groupProfiles: List<ProxyProfileEntity> = emptyList(),
    isSmartActiveAndRunning: Boolean,
    onSave: (SmartModeSettings) -> Unit,
    onProbeNow: (onFinished: () -> Unit) -> Unit,
    onResetLearning: (onFinished: () -> Unit) -> Unit,
    onBack: () -> Unit,
) {
    val s = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val view = LocalView.current
    val primary = MaterialTheme.colorScheme.primary

    val initialDraft = remember(initial, targetGroupId) {
        val base = initial.effectiveGroupConfig(targetGroupId)
        if (base.probeIntervalSec < 60) base.copy(probeIntervalSec = 60) else base
    }
    var draftEnabled by remember(initial, targetGroupId) { mutableStateOf(initial.enabled) }
    var draft by remember(initial, targetGroupId) { mutableStateOf(initialDraft) }
    var strategyMenuOpen by remember { mutableStateOf(false) }
    var activeEditor by remember { mutableStateOf<SmartFieldEditor?>(null) }
    var showExcludedPicker by remember { mutableStateOf(false) }
    var probingNow by remember { mutableStateOf(false) }
    var resettingNow by remember { mutableStateOf(false) }

    val hasUnsavedChanges = draftEnabled != initial.enabled || draft != initialDraft
    val requestBack = rememberUnsavedChangesBackHandler(
        hasUnsavedChanges = hasUnsavedChanges,
        onConfirmDiscard = onBack,
        blockedByOverlay = activeEditor != null || showExcludedPicker,
    )

    val canSave = !draftEnabled || (
        draft.probeIntervalSec >= 60 &&
            (!draft.stickySession || draft.stickyTtlSec > 0) &&
            (draft.strategy != "custom" || draft.latencyWeight > 0 || draft.stabilityWeight > 0 || draft.throughputWeight > 0)
        )

    val headerHazeState = remember { HazeState() }
    val statusBarTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    val listState = rememberLazyListState()
    val headerNeedsBlur by remember(listState) { derivedStateOf { listState.canScrollBackward } }

    fun openNumberEditor(title: String, current: Int, minValue: Int, onSet: (Int) -> Unit) {
        activeEditor = SmartFieldEditor(
            title = title,
            initial = current.toString(),
            numeric = true,
            minValue = minValue,
            onApply = { raw -> raw.toIntOrNull()?.takeIf { it >= minValue }?.let(onSet) },
        )
    }

    fun openTextEditor(title: String, hint: String? = null, current: String, onSet: (String) -> Unit) {
        activeEditor = SmartFieldEditor(
            title = title,
            hint = hint,
            initial = current,
            numeric = false,
            onApply = { raw -> onSet(raw.trim()) },
        )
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
                .hazeSource(state = headerHazeState),
        ) {
            LazyColumn(
                state = listState,
                modifier = Modifier
                    .fillMaxSize()
                    .prismVerticalOverscroll(),
                contentPadding = PaddingValues(
                    start = 16.dp,
                    end = 16.dp,
                    top = statusBarTop + PrismHeaderDefaults.ContentHeight + 10.dp,
                    bottom = navBarBottom + 40.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                // Card 1: Enable switch + subscription scope + footer note
                item(key = "smart_enable") {
                    Column {
                        PrismGroupedCard {
                            PrismSwitchRow(
                                title = s.smartModeTitle,
                                checked = draftEnabled,
                                onCheckedChange = { draftEnabled = it },
                            )
                            if (draftEnabled && targetGroupName.isNotBlank()) {
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartSubscriptionScope,
                                    valueText = targetGroupName,
                                    showChevron = false,
                                    onClick = {},
                                )
                            }
                        }
                        Text(
                            text = s.smartNote,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(start = 6.dp, end = 6.dp, top = 8.dp),
                        )
                    }
                }

                if (draftEnabled) {
                    // Card 2: Strategy + optional Custom weights
                    item(key = "smart_strategy") {
                        Column {
                            PrismGroupLabel(s.smartStrategy)
                            PrismGroupedCard {
                                PrismDropdownRow(
                                    title = s.smartStrategy,
                                    valueText = smartStrategyLabel(draft.strategy, s),
                                    expanded = strategyMenuOpen,
                                    onExpandedChange = { strategyMenuOpen = it },
                                    actions = {
                                        smartStrategyOptions(s).map { (key, label) ->
                                            PrismMenuAction(
                                                title = label,
                                                selected = draft.strategy == key,
                                                onClick = { draft = draft.copy(strategy = key) },
                                            )
                                        }
                                    },
                                )
                                if (draft.strategy == "custom") {
                                    PrismHairlineDivider()
                                    PrismSettingRow(
                                        title = s.smartLatencyWeight,
                                        valueText = "${draft.latencyWeight}",
                                        onClick = {
                                            openNumberEditor(s.smartLatencyWeight, draft.latencyWeight, 0) {
                                                draft = draft.copy(latencyWeight = it)
                                            }
                                        },
                                    )
                                    PrismHairlineDivider()
                                    PrismSettingRow(
                                        title = s.smartStabilityWeight,
                                        valueText = "${draft.stabilityWeight}",
                                        onClick = {
                                            openNumberEditor(s.smartStabilityWeight, draft.stabilityWeight, 0) {
                                                draft = draft.copy(stabilityWeight = it)
                                            }
                                        },
                                    )
                                    PrismHairlineDivider()
                                    PrismSettingRow(
                                        title = s.smartThroughputWeight,
                                        valueText = "${draft.throughputWeight}",
                                        onClick = {
                                            openNumberEditor(s.smartThroughputWeight, draft.throughputWeight, 0) {
                                                draft = draft.copy(throughputWeight = it)
                                            }
                                        },
                                    )
                                }
                            }
                        }
                    }

                    // Card 3: Connection & Switching
                    item(key = "smart_connection") {
                        Column {
                            PrismGroupLabel(s.smartConnectionSection)
                            PrismGroupedCard {
                                PrismSwitchRow(
                                    title = s.smartSticky,
                                    checked = draft.stickySession,
                                    onCheckedChange = { draft = draft.copy(stickySession = it) },
                                )
                                if (draft.stickySession) {
                                    PrismHairlineDivider()
                                    PrismSettingRow(
                                        title = s.smartTtl,
                                        valueText = "${draft.stickyTtlSec} s",
                                        onClick = {
                                            openNumberEditor(s.smartTtl, draft.stickyTtlSec, 1) {
                                                draft = draft.copy(stickyTtlSec = it)
                                            }
                                        },
                                    )
                                }
                                PrismHairlineDivider()
                                PrismSwitchRow(
                                    title = s.smartFast,
                                    checked = draft.fastFailover,
                                    onCheckedChange = { draft = draft.copy(fastFailover = it) },
                                )
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartTolerance,
                                    valueText = "${draft.toleranceMs} ms",
                                    onClick = {
                                        openNumberEditor(s.smartTolerance, draft.toleranceMs, 0) {
                                            draft = draft.copy(toleranceMs = it)
                                        }
                                    },
                                )
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartInterval,
                                    valueText = "${draft.probeIntervalSec} s",
                                    onClick = {
                                        openNumberEditor(s.smartInterval, draft.probeIntervalSec, 60) {
                                            draft = draft.copy(probeIntervalSec = it)
                                        }
                                    },
                                )
                            }
                        }
                    }

                    // Card 4: Node Filtering
                    item(key = "smart_filtering") {
                        Column {
                            PrismGroupLabel(s.smartFilterSection)
                            PrismGroupedCard {
                                PrismSwitchRow(
                                    title = s.smartExclude,
                                    checked = draft.excludeInfoNodes,
                                    onCheckedChange = { draft = draft.copy(excludeInfoNodes = it) },
                                )
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartManualExclude,
                                    valueText = if (draft.excludedNodeNames.isEmpty()) {
                                        s.localDnsSuffixesNotSet
                                    } else {
                                        s.smartManualExcludeCount(draft.excludedNodeNames.size)
                                    },
                                    onClick = { showExcludedPicker = true },
                                )
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartIncludeRegex,
                                    valueText = draft.includeRegex.ifBlank { s.localDnsSuffixesNotSet },
                                    onClick = {
                                        openTextEditor(s.smartIncludeRegex, null, draft.includeRegex) {
                                            draft = draft.copy(includeRegex = it)
                                        }
                                    },
                                )
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartExcludeRegex,
                                    valueText = draft.excludeRegex.ifBlank { s.localDnsSuffixesNotSet },
                                    onClick = {
                                        openTextEditor(s.smartExcludeRegex, null, draft.excludeRegex) {
                                            draft = draft.copy(excludeRegex = it)
                                        }
                                    },
                                )
                                PrismHairlineDivider()
                                PrismSettingRow(
                                    title = s.smartPriorityShort,
                                    valueText = draft.priorityRules.ifBlank { s.localDnsSuffixesNotSet },
                                    onClick = {
                                        openTextEditor(s.smartPriorityShort, s.smartPriority, draft.priorityRules) {
                                            draft = draft.copy(priorityRules = it)
                                        }
                                    },
                                )
                            }
                        }
                    }

                    // Card 5: Runtime actions (only when Smart is active & running)
                    if (isSmartActiveAndRunning) {
                        item(key = "smart_runtime") {
                            Column {
                                PrismGroupLabel(s.smartRuntimeSection)
                                PrismGroupedCard {
                                    PrismSettingRow(
                                        title = if (probingNow) s.smartProbing else s.smartProbe,
                                        glyph = HacGlyph.Bolt,
                                        showChevron = false,
                                        onClick = {
                                            if (!probingNow) {
                                                HacHaptics.actionConfirm(view)
                                                probingNow = true
                                                onProbeNow { probingNow = false }
                                            }
                                        },
                                        trailing = if (probingNow) {
                                            {
                                                CircularProgressIndicator(
                                                    modifier = Modifier.size(16.dp),
                                                    strokeWidth = 2.dp,
                                                    color = primary,
                                                )
                                            }
                                        } else {
                                            null
                                        },
                                    )
                                    PrismHairlineDivider()
                                    PrismSettingRow(
                                        title = s.smartReset,
                                        glyph = HacGlyph.Sync,
                                        showChevron = false,
                                        destructive = true,
                                        onClick = {
                                            if (!resettingNow) {
                                                HacHaptics.actionConfirm(view)
                                                resettingNow = true
                                                onResetLearning { resettingNow = false }
                                            }
                                        },
                                        trailing = if (resettingNow) {
                                            {
                                                CircularProgressIndicator(
                                                    modifier = Modifier.size(16.dp),
                                                    strokeWidth = 2.dp,
                                                    color = Color(0xFFFF3B30),
                                                )
                                            }
                                        } else {
                                            null
                                        },
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        PrismSecondaryHeader(
            title = s.smartModeTitle,
            hazeState = headerHazeState,
            blurAllowed = headerNeedsBlur,
            onBack = requestBack,
            modifier = Modifier.align(Alignment.TopCenter),
            actions = {
                PrismTopIconButton(
                    glyph = HacGlyph.Check,
                    contentDescription = s.save,
                    tint = primary,
                    enabled = canSave,
                    onClick = {
                        HacHaptics.actionConfirm(view)
                        onSave(initial.withGroupConfig(targetGroupId, draft, enabled = draftEnabled))
                    },
                )
            },
        )
    }

    activeEditor?.let { editor ->
        var value by remember(editor) { mutableStateOf(editor.initial) }
        val valid = !editor.numeric || (value.toIntOrNull()?.let { it >= editor.minValue } == true)
        PrismDialog(
            title = editor.title,
            onDismiss = { activeEditor = null },
            confirmText = s.save,
            cancelText = s.cancel,
            confirmEnabled = valid,
            actionMode = PrismDialogActionMode.HEADER_CHECK,
            onConfirm = {
                if (valid) {
                    editor.onApply(value)
                    activeEditor = null
                }
            },
        ) {
            PrismTextField(
                value = value,
                onValueChange = { next ->
                    if (!editor.numeric || next.isEmpty() || next.all(Char::isDigit)) {
                        value = next
                    }
                },
                placeholder = editor.hint ?: if (editor.numeric && editor.minValue > 0) "≥ ${editor.minValue}" else "",
                keyboardOptions = if (editor.numeric) {
                    KeyboardOptions(keyboardType = KeyboardType.Number)
                } else {
                    KeyboardOptions.Default
                },
            )
            if (editor.numeric && !valid) {
                Spacer(Modifier.height(6.dp))
                Text(
                    text = "≥ ${editor.minValue}",
                    style = MaterialTheme.typography.labelSmall,
                    color = Color(0xFFFF3B30),
                )
            }
        }
    }

    if (showExcludedPicker) {
        SmartExcludedNodesPickerSheet(
            profiles = groupProfiles,
            excludedNames = draft.excludedNodeNames,
            onUpdateExcluded = { next -> draft = draft.copy(excludedNodeNames = next) },
            onDismiss = { showExcludedPicker = false },
        )
    }
}

@Composable
private fun SmartExcludedNodesPickerSheet(
    profiles: List<ProxyProfileEntity>,
    excludedNames: List<String>,
    onUpdateExcluded: (List<String>) -> Unit,
    onDismiss: () -> Unit,
) {
    val s = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val primary = MaterialTheme.colorScheme.primary
    val view = LocalView.current
    var query by remember { mutableStateOf("") }
    val listState = rememberLazyListState()

    val excludedSet = remember(excludedNames) {
        excludedNames.mapNotNullTo(LinkedHashSet()) { it.trim().takeIf(String::isNotEmpty) }
    }
    val filteredProfiles = remember(profiles, query) {
        val q = query.trim()
        if (q.isEmpty()) profiles
        else profiles.filter {
            it.name.contains(q, ignoreCase = true) || it.protocol.contains(q, ignoreCase = true)
        }
    }
    val rowShape = remember { RoundedCornerShape(16.dp) }

    PrismBottomSheet(
        onDismiss = onDismiss,
        containerColor = surfaces.page,
        maxHeightFraction = 0.86f,
        canScrollBackward = { listState.canScrollBackward },
        useImePadding = true,
        header = { requestDismiss ->
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 20.dp, end = 16.dp, top = 4.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = if (excludedSet.isEmpty()) {
                            s.smartManualExclude
                        } else {
                            "${s.smartManualExclude} (${excludedSet.size})"
                        },
                        style = MaterialTheme.typography.titleLarge,
                        fontWeight = FontWeight.SemiBold,
                        color = MaterialTheme.colorScheme.onSurface,
                        modifier = Modifier.weight(1f),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (excludedSet.isNotEmpty()) {
                            Box(
                                modifier = Modifier
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(surfaces.block)
                                    .prismPressable(scaleDown = 0.94f) {
                                        HacHaptics.selectTick(view)
                                        onUpdateExcluded(emptyList())
                                    }
                                    .padding(horizontal = 10.dp, vertical = 6.dp),
                            ) {
                                Text(
                                    text = s.smartManualExcludeClear,
                                    style = MaterialTheme.typography.labelMedium,
                                    fontWeight = FontWeight.Medium,
                                    color = primary,
                                )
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
                }
                if (profiles.isNotEmpty()) {
                    PrismSearchBar(
                        value = query,
                        onValueChange = { query = it },
                        placeholder = s.smartManualExcludeSearch,
                        modifier = Modifier.fillMaxWidth().padding(end = 4.dp),
                    )
                }
            }
        },
    ) { headerPadding, bottomPadding, allowTopOverscroll ->
        if (filteredProfiles.isEmpty()) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = headerPadding + 36.dp, bottom = bottomPadding + 36.dp),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = s.smartManualExcludeEmpty,
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        } else {
            LazyColumn(
                state = listState,
                modifier = Modifier
                    .fillMaxWidth()
                    .prismVerticalOverscroll(
                        style = PrismOverscrollStyle.SHEET,
                        allowTopOverscroll = allowTopOverscroll(),
                    ),
                contentPadding = PaddingValues(
                    start = 16.dp,
                    end = 16.dp,
                    top = headerPadding + 6.dp,
                    bottom = bottomPadding + 12.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                items(filteredProfiles, key = { it.id }) { profile ->
                    val trimmedName = profile.name.trim()
                    val isExcluded = trimmedName in excludedSet
                    val countryCode = remember(profile.name) { inferCountryCodeFromNodeName(profile.name) }
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(rowShape)
                            .background(surfaces.card)
                            .prismRowClickable {
                                HacHaptics.selectTick(view)
                                val next = LinkedHashSet(excludedSet)
                                if (isExcluded) next.remove(trimmedName) else next.add(trimmedName)
                                onUpdateExcluded(next.toList())
                            }
                            .padding(horizontal = 14.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        CountryFlagIcon(
                            countryCode = countryCode,
                            width = 24.dp,
                            height = 16.dp,
                            cornerRadius = 3.dp,
                        )
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = neutralizeRegionFlagsForDisplay(profile.name),
                                style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium),
                                color = if (isExcluded) {
                                    MaterialTheme.colorScheme.onSurfaceVariant
                                } else {
                                    MaterialTheme.colorScheme.onSurface
                                },
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Spacer(Modifier.height(2.dp))
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    text = profile.protocol,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.78f),
                                    maxLines = 1,
                                )
                                if (profile.latencyMs > 0 || profile.latencyMs == -2) {
                                    QuietLatencyText(
                                        latencyMs = profile.latencyMs,
                                        testing = false,
                                        timeoutLabel = s.timeout,
                                        fallbackText = "",
                                        fontSizeSp = 11f,
                                    )
                                }
                            }
                        }
                        Box(
                            contentAlignment = Alignment.Center,
                            modifier = Modifier
                                .size(22.dp)
                                .clip(CircleShape)
                                .background(if (isExcluded) primary else Color.Transparent)
                                .then(
                                    if (isExcluded) Modifier
                                    else Modifier.border(
                                        width = 1.5.dp,
                                        color = MaterialTheme.colorScheme.outlineVariant,
                                        shape = CircleShape,
                                    ),
                                ),
                        ) {
                            if (isExcluded) {
                                HacIcon(
                                    glyph = HacGlyph.Check,
                                    size = 13.dp,
                                    tint = Color.White,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
