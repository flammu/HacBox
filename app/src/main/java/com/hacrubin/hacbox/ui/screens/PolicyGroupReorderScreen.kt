package com.hacrubin.hacbox.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.runtime.key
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
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.zIndex
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.stripLeadingGroupEmoji
import com.hacrubin.hacbox.ui.components.FlagSafeText
import com.hacrubin.hacbox.ui.components.HacGlyph
import com.hacrubin.hacbox.ui.components.HacHaptics
import com.hacrubin.hacbox.ui.components.HacIcon
import com.hacrubin.hacbox.ui.components.PrismGroupLabel
import com.hacrubin.hacbox.ui.components.PrismGroupedCard
import com.hacrubin.hacbox.ui.components.PrismHairlineDivider
import com.hacrubin.hacbox.ui.components.PrismHeaderDefaults
import com.hacrubin.hacbox.ui.components.PrismSecondaryHeader
import com.hacrubin.hacbox.ui.components.rememberUnsavedChangesBackHandler
import com.hacrubin.hacbox.ui.components.PrismTopIconButton
import com.hacrubin.hacbox.ui.components.prismPressable
import com.hacrubin.hacbox.ui.components.prismVerticalOverscroll
import com.hacrubin.hacbox.ui.i18n.LocalStrings
import com.hacrubin.hacbox.ui.theme.LocalPrismSurfaces
import com.hacrubin.hacbox.ui.theme.MonoMetricStyle
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.hazeSource
import kotlinx.coroutines.delay
import kotlin.math.abs

@Composable
fun PolicyGroupReorderScreen(
    groups: List<PolicyGroupDto>,
    scopeLabel: String?,
    stripEmojis: Boolean,
    isEnglish: Boolean,
    onSave: (List<Long>) -> Unit,
    onBack: () -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val view = LocalView.current
    val density = LocalDensity.current
    val primary = MaterialTheme.colorScheme.primary

    val orderedGroups = remember { mutableStateListOf<PolicyGroupDto>().apply { addAll(groups) } }
    var saving by remember { mutableStateOf(false) }
    var draggedId by remember { mutableStateOf<Long?>(null) }
    var dragOffsetY by remember { mutableFloatStateOf(0f) }
    var lastDragPointerY by remember { mutableFloatStateOf(0f) }
    var listCoords by remember { mutableStateOf<LayoutCoordinates?>(null) }
    val itemHeights = remember { HashMap<Long, Float>() }
    val rowTopY = remember { HashMap<Long, Float>() }
    val handleCoords = remember { HashMap<Long, LayoutCoordinates>() }
    val rowShape = remember { RoundedCornerShape(14.dp) }
    val handleLeftSlopPx = with(density) { 2.dp.toPx() }
    val handleRightSlopPx = with(density) { 12.dp.toPx() }
    val handleVertSlopPx = with(density) { 8.dp.toPx() }
    val maxBoundaryOverdragPx = with(density) { 14.dp.toPx() }

    LaunchedEffect(groups, draggedId) {
        if (draggedId != null) return@LaunchedEffect
        val byId = groups.associateBy { it.id }
        val kept = orderedGroups.mapNotNull { byId[it.id] }
        val existingIds = kept.mapTo(HashSet()) { it.id }
        val added = groups.filter { it.id !in existingIds }
        val next = kept + added
        if (next != orderedGroups.toList()) {
            orderedGroups.clear()
            orderedGroups.addAll(next)
        }
        if (!saving && orderedGroups.size < 2) {
            onBack()
        }
    }

    val hasChanges by remember(groups) {
        derivedStateOf {
            orderedGroups.map { it.id } != groups.map { it.id }
        }
    }
    val requestBack = rememberUnsavedChangesBackHandler(
        hasUnsavedChanges = hasChanges && !saving,
        onConfirmDiscard = onBack,
    )

    fun typeLabel(type: String): String = when (type.lowercase()) {
        "urltest" -> if (isEnglish) "Auto" else "自动"
        "fallback" -> if (isEnglish) "Fallback" else "备选"
        else -> if (isEnglish) "Manual" else "手动"
    }

    fun maybeSwapDraggedItem(gid: Long) {
        var safety = 0
        while (safety++ < 8) {
            val curIdx = orderedGroups.indexOfFirst { it.id == gid }
            if (curIdx == -1) return
            if (dragOffsetY > 0f && curIdx < orderedGroups.lastIndex) {
                val nextId = orderedGroups[curIdx + 1].id
                val step = (itemHeights[nextId] ?: 132f).coerceAtLeast(48f)
                if (dragOffsetY > step * 0.55f) {
                    val item = orderedGroups.removeAt(curIdx)
                    orderedGroups.add(curIdx + 1, item)
                    dragOffsetY -= step
                    HacHaptics.selectTick(view)
                    continue
                }
            } else if (dragOffsetY < 0f && curIdx > 0) {
                val prevId = orderedGroups[curIdx - 1].id
                val step = (itemHeights[prevId] ?: 132f).coerceAtLeast(48f)
                if (dragOffsetY < -step * 0.55f) {
                    val item = orderedGroups.removeAt(curIdx)
                    orderedGroups.add(curIdx - 1, item)
                    dragOffsetY += step
                    HacHaptics.selectTick(view)
                    continue
                }
            }
            break
        }
        val finalIdx = orderedGroups.indexOfFirst { it.id == gid }
        if (finalIdx == 0 && dragOffsetY < -maxBoundaryOverdragPx) {
            dragOffsetY = -maxBoundaryOverdragPx
        } else if (finalIdx == orderedGroups.lastIndex && dragOffsetY > maxBoundaryOverdragPx) {
            dragOffsetY = maxBoundaryOverdragPx
        }
    }

    val headerHazeState = remember { HazeState() }
    val statusBarTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    val headerTopDp = statusBarTop + PrismHeaderDefaults.ContentHeight + 8.dp
    val headerTopPx = with(density) { headerTopDp.toPx() }
    val listState = rememberLazyListState()
    val headerNeedsBlur by remember(listState) { derivedStateOf { listState.canScrollBackward } }
    var viewportTopY by remember { mutableFloatStateOf(0f) }
    var viewportBottomY by remember { mutableFloatStateOf(0f) }

    val edgeZonePx = with(density) { 84.dp.toPx() }
    val maxScrollStepPx = with(density) { 14.dp.toPx() }
    LaunchedEffect(draggedId) {
        val gid = draggedId ?: return@LaunchedEffect
        while (draggedId == gid) {
            val baseTop = rowTopY[gid]
            val rowH = itemHeights[gid] ?: 120f
            if (baseTop != null && viewportBottomY > viewportTopY) {
                val visualCenterY = baseTop + dragOffsetY + rowH * 0.5f
                val topEdge = viewportTopY + headerTopPx + edgeZonePx
                val bottomEdge = viewportBottomY - edgeZonePx
                val scrollDelta = when {
                    visualCenterY < topEdge && listState.canScrollBackward -> {
                        val ratio = ((topEdge - visualCenterY) / edgeZonePx).coerceIn(0f, 1f)
                        -maxScrollStepPx * ratio
                    }
                    visualCenterY > bottomEdge && listState.canScrollForward -> {
                        val ratio = ((visualCenterY - bottomEdge) / edgeZonePx).coerceIn(0f, 1f)
                        maxScrollStepPx * ratio
                    }
                    else -> 0f
                }
                if (abs(scrollDelta) > 0.5f) {
                    val consumed = listState.scrollBy(scrollDelta)
                    if (abs(consumed) > 0.5f) {
                        lastDragPointerY += consumed
                        dragOffsetY += consumed
                        maybeSwapDraggedItem(gid)
                    }
                }
            }
            delay(16L)
        }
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
                contentPadding = PaddingValues(
                    start = 16.dp,
                    end = 16.dp,
                    top = headerTopDp,
                    bottom = navBarBottom + 32.dp,
                ),
                modifier = Modifier
                    .fillMaxSize()
                    .prismVerticalOverscroll()
                    .onGloballyPositioned { coords ->
                        val top = coords.positionInRoot().y
                        viewportTopY = top
                        viewportBottomY = top + coords.size.height
                    },
            ) {
                item(key = "reorder_header") {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(bottom = 10.dp),
                    ) {
                        PrismGroupLabel(text = scopeLabel ?: strings.reorderPolicyGroups)
                        Text(
                            text = strings.reorderPolicyHint,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(horizontal = 14.dp),
                        )
                    }
                }

                item(key = "reorder_card") {
                    PrismGroupedCard {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .onGloballyPositioned { coords ->
                                    listCoords = coords
                                }
                                .pointerInput(Unit) {
                                    awaitEachGesture {
                                        val down = awaitFirstDown(requireUnconsumed = true)
                                        val parent = listCoords
                                        if (parent == null || !parent.isAttached) {
                                            return@awaitEachGesture
                                        }
                                        val hitId = orderedGroups.firstOrNull { g ->
                                            val hc = handleCoords[g.id]
                                            if (hc == null || !hc.isAttached) {
                                                false
                                            } else {
                                                val box = parent.localBoundingBoxOf(hc, clipBounds = false)
                                                val hitRect = Rect(
                                                    left = box.left - handleLeftSlopPx,
                                                    top = box.top - handleVertSlopPx,
                                                    right = box.right + handleRightSlopPx,
                                                    bottom = box.bottom + handleVertSlopPx,
                                                )
                                                hitRect.contains(down.position)
                                            }
                                        }?.id ?: return@awaitEachGesture
                                        down.consume()
                                        draggedId = hitId
                                        dragOffsetY = 0f
                                        lastDragPointerY = down.position.y
                                        HacHaptics.tabTick(view)
                                        try {
                                            while (true) {
                                                val event = awaitPointerEvent()
                                                val change = event.changes.firstOrNull { it.id == down.id }
                                                    ?: break
                                                change.consume()
                                                if (!change.pressed) {
                                                    break
                                                }
                                                val pointerY = change.position.y
                                                val dy = pointerY - lastDragPointerY
                                                lastDragPointerY = pointerY
                                                if (dy != 0f) {
                                                    dragOffsetY += dy
                                                    maybeSwapDraggedItem(hitId)
                                                }
                                            }
                                        } finally {
                                            draggedId = null
                                            dragOffsetY = 0f
                                        }
                                    }
                                },
                        ) {
                        orderedGroups.forEachIndexed { index, group ->
                            key(group.id) {
                            DisposableEffect(group.id) {
                                onDispose {
                                    handleCoords.remove(group.id)
                                    itemHeights.remove(group.id)
                                    rowTopY.remove(group.id)
                                }
                            }
                            val isDragging = draggedId == group.id
                            val rowBg = if (isDragging) surfaces.block else Color.Transparent

                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .zIndex(if (isDragging) 2f else 0f)
                                    .onGloballyPositioned { coords ->
                                        itemHeights[group.id] = coords.size.height.toFloat()
                                        rowTopY[group.id] = coords.positionInRoot().y
                                    }
                                    .graphicsLayer {
                                        if (isDragging) {
                                            translationY = dragOffsetY
                                            scaleX = 1.015f
                                            scaleY = 1.015f
                                            shadowElevation = 14.dp.toPx()
                                        }
                                    }
                                    .clip(rowShape)
                                    .background(rowBg)
                                    .padding(start = 14.dp, end = 8.dp, top = 11.dp, bottom = 11.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = "${index + 1}",
                                    style = MonoMetricStyle.copy(
                                        fontSize = 12.sp,
                                        fontWeight = FontWeight.SemiBold,
                                    ),
                                    color = if (index == 0) {
                                        primary
                                    } else {
                                        MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f)
                                    },
                                    textAlign = TextAlign.Center,
                                    modifier = Modifier.width(22.dp),
                                )
                                Spacer(Modifier.width(8.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        FlagSafeText(
                                            text = stripLeadingGroupEmoji(group.tag, stripEmojis),
                                            style = MaterialTheme.typography.titleSmall,
                                            fontWeight = FontWeight.Medium,
                                            color = MaterialTheme.colorScheme.onSurface,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f, fill = false),
                                        )
                                        if (index == 0) {
                                            TinyPolicyPill(
                                                text = strings.primaryGroupBadge,
                                                tone = PillTone.PRIMARY,
                                            )
                                        }
                                    }
                                    Spacer(Modifier.height(2.dp))
                                    Text(
                                        text = typeLabel(group.type),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }

                                Spacer(Modifier.width(4.dp))
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(36.dp)
                                            .clip(CircleShape)
                                            .semantics { contentDescription = strings.moveUp }
                                            .prismPressable(enabled = index > 0, scaleDown = 0.84f) {
                                                val curIdx = orderedGroups.indexOfFirst { it.id == group.id }
                                                if (curIdx > 0) {
                                                    HacHaptics.tabTick(view)
                                                    val item = orderedGroups.removeAt(curIdx)
                                                    orderedGroups.add(curIdx - 1, item)
                                                }
                                            },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        HacIcon(
                                            glyph = HacGlyph.ArrowUp,
                                            size = 18.dp,
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(
                                                alpha = if (index > 0) 0.85f else 0.28f,
                                            ),
                                        )
                                    }
                                    Box(
                                        modifier = Modifier
                                            .size(36.dp)
                                            .clip(CircleShape)
                                            .semantics { contentDescription = strings.moveDown }
                                            .prismPressable(enabled = index < orderedGroups.lastIndex, scaleDown = 0.84f) {
                                                val curIdx = orderedGroups.indexOfFirst { it.id == group.id }
                                                if (curIdx in 0 until orderedGroups.lastIndex) {
                                                    HacHaptics.tabTick(view)
                                                    val item = orderedGroups.removeAt(curIdx)
                                                    orderedGroups.add(curIdx + 1, item)
                                                }
                                            },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        HacIcon(
                                            glyph = HacGlyph.ArrowDown,
                                            size = 18.dp,
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(
                                                alpha = if (index < orderedGroups.lastIndex) 0.85f else 0.28f,
                                            ),
                                        )
                                    }
                                    Box(
                                        modifier = Modifier
                                            .size(40.dp)
                                            .onGloballyPositioned { coords ->
                                                handleCoords[group.id] = coords
                                            },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        HacIcon(
                                            glyph = HacGlyph.DragHandle,
                                            size = 18.dp,
                                            tint = if (isDragging) {
                                                primary
                                            } else {
                                                MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f)
                                            },
                                        )
                                    }
                                }
                            }

                            if (index < orderedGroups.lastIndex) {
                                PrismHairlineDivider(startIndent = 18.dp)
                            }
                            }
                        }
                        }
                    }
                }
            }
        }

        PrismSecondaryHeader(
            title = strings.reorderPolicyGroups,
            hazeState = headerHazeState,
            blurAllowed = headerNeedsBlur,
            onBack = requestBack,
            modifier = Modifier.align(Alignment.TopCenter),
            actions = {
                PrismTopIconButton(
                    glyph = HacGlyph.Check,
                    contentDescription = strings.save,
                    tint = primary,
                    highlighted = hasChanges,
                    onClick = {
                        if (saving) return@PrismTopIconButton
                        if (hasChanges) {
                            saving = true
                            HacHaptics.actionConfirm(view)
                            onSave(orderedGroups.map { it.id })
                        } else {
                            onBack()
                        }
                    },
                )
            },
        )
    }
}
