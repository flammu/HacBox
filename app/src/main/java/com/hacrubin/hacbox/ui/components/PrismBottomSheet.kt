package com.hacrubin.hacbox.ui.components

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animate
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.State
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.layout.SubcomposeLayout
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import com.hacrubin.hacbox.ui.theme.LocalPrismSurfaces
import dev.chrisbanes.haze.ExperimentalHazeApi
import dev.chrisbanes.haze.HazeInputScale
import dev.chrisbanes.haze.HazeProgressive
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.HazeStyle
import dev.chrisbanes.haze.HazeTint
import dev.chrisbanes.haze.hazeEffect
import dev.chrisbanes.haze.hazeSource
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

@Stable
class PrismOverlayEntry internal constructor(val id: Long) {
    internal var content: @Composable () -> Unit by mutableStateOf({})
}

/**
 * In-Activity root overlay host mounted above `NavHost` and below `PrismToastHost`.
 *
 * Hosting bottom sheets inside the Activity's own edge-to-edge 120Hz window (instead of a
 * separate Android `Dialog` window) avoids:
 * - Android 15 floating-Dialog status bar icon inversion (white icons on light pages) and cutout gap,
 * - Floating-Dialog vertical shift / bottom item clipping,
 * - ColorOS LTPO 60Hz throttling on Dialog sub-windows,
 * - Platform Dialog window animation conflicts that cause two-stage pop-in.
 *
 * Any `PrismDialog` or `DropdownMenu` (`Popup`) opened from inside a sheet still renders in its
 * own window above the Activity, so modal dialogs and menus automatically stack on top.
 */
@Stable
class PrismOverlayHostState {
    internal val entries = mutableStateListOf<PrismOverlayEntry>()
    private var nextId: Long = 1L

    internal fun createEntry(): PrismOverlayEntry = PrismOverlayEntry(nextId++)

    internal fun add(entry: PrismOverlayEntry) {
        if (entries.none { it.id == entry.id }) {
            entries.add(entry)
        }
    }

    internal fun remove(entry: PrismOverlayEntry) {
        entries.removeAll { it.id == entry.id }
    }
}

val LocalPrismOverlayHost = staticCompositionLocalOf<PrismOverlayHostState?> { null }

@Composable
fun PrismOverlayHost(
    state: PrismOverlayHostState,
    modifier: Modifier = Modifier,
) {
    if (state.entries.isEmpty()) return
    Box(modifier = modifier.fillMaxSize()) {
        for (entry in state.entries) {
            key(entry.id) {
                entry.content()
            }
        }
    }
}

/**
 * Unified Prism bottom sheet following iOS `UISheetPresentationController` / ColorOS / Telegram
 * nested-scroll ergonomics:
 * - **In-Activity Edge-to-Edge Portal**: inherits the Activity's exact 120Hz display mode,
 *   light/dark status-bar icon appearance, display cutout coverage, and live IME/nav-bar insets.
 * - **Single-Pass SubcomposeLayout**: measures header, optional floating footer, and content with
 *   exact top/bottom padding in one single Frame-0 pass — zero two-stage pop-in or layout jump.
 * - **Scroll-Origin Isolation**: mid-list drags/flings hitting the top edge cushion with
 *   [PrismOverscrollStyle.SHEET] and never accidentally dismiss the sheet; only header/grabber drags
 *   or fresh touch-downs at scroll top can pull to dismiss (>= 28% height / >= 140dp or >= 1250dp/s).
 * - **Progressive Frosted Header & Seamless Floating Footer**: top header uses [HazeProgressive]
 *   over `.hazeSource` content; optional [floatingFooter] floats over a transparent feather veil.
 */
@Composable
fun PrismBottomSheet(
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
    containerColor: Color = LocalPrismSurfaces.current.page,
    maxHeightFraction: Float = 0.86f,
    canScrollBackward: () -> Boolean = { false },
    useImePadding: Boolean = false,
    header: @Composable (requestDismiss: () -> Unit) -> Unit,
    floatingFooter: (@Composable BoxScope.() -> Unit)? = null,
    content: @Composable BoxScope.(
        headerPadding: Dp,
        bottomContentPadding: Dp,
        allowTopOverscrollProvider: () -> Boolean,
    ) -> Unit,
) {
    val overlayHost = LocalPrismOverlayHost.current
    val latestOnDismiss = rememberUpdatedState(onDismiss)
    val latestModifier = rememberUpdatedState(modifier)
    val latestContainerColor = rememberUpdatedState(containerColor)
    val latestMaxHeightFraction = rememberUpdatedState(maxHeightFraction)
    val latestCanScrollBackward = rememberUpdatedState(canScrollBackward)
    val latestUseImePadding = rememberUpdatedState(useImePadding)
    val latestHeader = rememberUpdatedState(header)
    val latestFloatingFooter = rememberUpdatedState(floatingFooter)
    val latestContent = rememberUpdatedState(content)

    if (overlayHost == null) {
        PrismBottomSheetBody(
            onDismissState = latestOnDismiss,
            modifierState = latestModifier,
            containerColorState = latestContainerColor,
            maxHeightFractionState = latestMaxHeightFraction,
            canScrollBackwardState = latestCanScrollBackward,
            useImePaddingState = latestUseImePadding,
            headerState = latestHeader,
            floatingFooterState = latestFloatingFooter,
            contentState = latestContent,
        )
        return
    }

    val entry = remember(overlayHost) {
        overlayHost.createEntry().apply {
            this.content = {
                PrismBottomSheetBody(
                    onDismissState = latestOnDismiss,
                    modifierState = latestModifier,
                    containerColorState = latestContainerColor,
                    maxHeightFractionState = latestMaxHeightFraction,
                    canScrollBackwardState = latestCanScrollBackward,
                    useImePaddingState = latestUseImePadding,
                    headerState = latestHeader,
                    floatingFooterState = latestFloatingFooter,
                    contentState = latestContent,
                )
            }
        }
    }

    DisposableEffect(overlayHost, entry) {
        overlayHost.add(entry)
        onDispose {
            overlayHost.remove(entry)
        }
    }
}

private class SheetMotionHolder {
    var sheetHeightPx: Float = 0f
    var settleJob: Job? = null
    var pointerDown: Boolean = false
    var startedAtTop: Boolean = true
    var ownedByInnerList: Boolean = false
    var draggedSheet: Boolean = false
}

@OptIn(ExperimentalHazeApi::class)
@Composable
private fun PrismBottomSheetBody(
    onDismissState: State<() -> Unit>,
    modifierState: State<Modifier>,
    containerColorState: State<Color>,
    maxHeightFractionState: State<Float>,
    canScrollBackwardState: State<() -> Boolean>,
    useImePaddingState: State<Boolean>,
    headerState: State<@Composable (requestDismiss: () -> Unit) -> Unit>,
    floatingFooterState: State<(@Composable BoxScope.() -> Unit)?>,
    contentState: State<@Composable BoxScope.(Dp, Dp, () -> Boolean) -> Unit>,
) {
    val surfaces = LocalPrismSurfaces.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()

    val containerColor = containerColorState.value
    val useImePadding = useImePaddingState.value
    val maxSheetHeight = (LocalConfiguration.current.screenHeightDp.dp * maxHeightFractionState.value)
        .coerceAtLeast(360.dp)
    val sheetShape = remember { RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp) }
    val sheetHazeState = remember { HazeState() }

    val enterProgress = remember { Animatable(0f) }
    val sheetOffsetY = remember { mutableFloatStateOf(0f) }
    val motion = remember { SheetMotionHolder() }
    var dismissing by remember { mutableStateOf(false) }

    val minDismissTravelPx = with(density) { 140.dp.toPx() }
    val minFlingTravelPx = with(density) { 28.dp.toPx() }
    val dismissVelocityPxPerSec = with(density) { 1250.dp.toPx() }
    val maxUpwardStretchPx = with(density) { 16.dp.toPx() }

    fun snapOffsetSync(next: Float) {
        motion.settleJob?.cancel()
        motion.settleJob = null
        sheetOffsetY.floatValue = next
    }

    fun animateDismiss() {
        if (dismissing) return
        dismissing = true
        motion.settleJob?.cancel()
        motion.settleJob = scope.launch {
            enterProgress.stop()
            val curH = motion.sheetHeightPx.coerceAtLeast(with(density) { 360.dp.toPx() })
            val start = (curH * (1f - enterProgress.value) + sheetOffsetY.floatValue).coerceAtLeast(0f)
            enterProgress.snapTo(1f)
            sheetOffsetY.floatValue = start
            animate(
                initialValue = start,
                targetValue = curH,
                animationSpec = tween(durationMillis = 190, easing = FastOutSlowInEasing),
            ) { value, _ ->
                sheetOffsetY.floatValue = value
            }
            onDismissState.value()
        }
    }

    fun settleSheet(releaseVelocityY: Float) {
        if (dismissing) return
        val cur = sheetOffsetY.floatValue
        val distanceThreshold = maxOf(motion.sheetHeightPx * 0.28f, minDismissTravelPx)
        val shouldDismiss = cur >= distanceThreshold ||
            (cur >= minFlingTravelPx && releaseVelocityY >= dismissVelocityPxPerSec)
        if (shouldDismiss) {
            animateDismiss()
        } else {
            motion.settleJob?.cancel()
            motion.settleJob = scope.launch {
                animate(
                    initialValue = cur,
                    targetValue = 0f,
                    initialVelocity = releaseVelocityY.coerceIn(-2000f, 1200f),
                    animationSpec = spring(
                        dampingRatio = Spring.DampingRatioNoBouncy,
                        stiffness = 420f,
                        visibilityThreshold = 0.5f,
                    ),
                ) { value, _ ->
                    sheetOffsetY.floatValue = value
                }
            }
        }
    }

    BackHandler(enabled = !dismissing) {
        animateDismiss()
    }

    // Single-stage 120Hz entrance starting immediately on Frame 0 (SubcomposeLayout already
    // resolves exact header/footer/sheet height in pass 1, so zero second-stage height jump).
    LaunchedEffect(Unit) {
        enterProgress.animateTo(
            targetValue = 1f,
            animationSpec = spring(
                dampingRatio = Spring.DampingRatioNoBouncy,
                stiffness = 400f,
                visibilityThreshold = 0.001f,
            ),
        )
    }

    val sheetNestedScroll = remember(scope, minDismissTravelPx, minFlingTravelPx, dismissVelocityPxPerSec) {
        object : NestedScrollConnection {
            override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
                if (dismissing || source != NestedScrollSource.UserInput || available.y == 0f) {
                    return Offset.Zero
                }
                val cur = sheetOffsetY.floatValue
                if (cur > 0.5f) {
                    val next = (cur + available.y).coerceAtLeast(0f)
                    val consumedY = next - cur
                    motion.draggedSheet = true
                    snapOffsetSync(next)
                    return Offset(0f, consumedY)
                }
                if (available.y < 0f) {
                    motion.ownedByInnerList = true
                }
                return Offset.Zero
            }

            override fun onPostScroll(
                consumed: Offset,
                available: Offset,
                source: NestedScrollSource,
            ): Offset {
                if (dismissing || source != NestedScrollSource.UserInput) return Offset.Zero
                if (consumed.y != 0f) {
                    motion.ownedByInnerList = true
                }
                if (available.y > 0f && motion.startedAtTop && !motion.ownedByInnerList) {
                    val next = (sheetOffsetY.floatValue + available.y).coerceAtLeast(0f)
                    motion.draggedSheet = true
                    snapOffsetSync(next)
                    return Offset(0f, available.y)
                }
                return Offset.Zero
            }

            override suspend fun onPreFling(available: Velocity): Velocity {
                if (dismissing) return Velocity.Zero
                if (sheetOffsetY.floatValue > 0.5f) {
                    settleSheet(available.y)
                    return Velocity(0f, available.y)
                }
                return Velocity.Zero
            }

            override suspend fun onPostFling(consumed: Velocity, available: Velocity): Velocity {
                if (dismissing) return Velocity.Zero
                if (sheetOffsetY.floatValue > 0.5f) {
                    settleSheet(available.y)
                    return Velocity(0f, available.y)
                }
                return Velocity.Zero
            }
        }
    }

    val footerFadeBrush = remember(containerColor) {
        Brush.verticalGradient(
            0.00f to Color.Transparent,
            0.26f to containerColor.copy(alpha = 0.78f),
            0.55f to containerColor,
            1.00f to containerColor,
        )
    }

    val enterSettledState = remember {
        derivedStateOf { enterProgress.value >= 0.995f && !dismissing }
    }
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    val scrimInteraction = remember { MutableInteractionSource() }
    val sheetInteraction = remember { MutableInteractionSource() }

    Box(modifier = Modifier.fillMaxSize()) {
        // Full-screen dynamic scrim covering behind status bar and gesture bar
        Box(
            modifier = Modifier
                .fillMaxSize()
                .graphicsLayer {
                    val h = motion.sheetHeightPx.coerceAtLeast(1f)
                    val dragFrac = 1f - (sheetOffsetY.floatValue / h).coerceIn(0f, 1f)
                    alpha = (enterProgress.value * dragFrac).coerceIn(0f, 1f)
                }
                .background(Color.Black.copy(alpha = if (surfaces.isDark) 0.52f else 0.34f))
                .clickable(
                    interactionSource = scrimInteraction,
                    indication = null,
                    onClick = ::animateDismiss,
                ),
        )

        // Sheet placement container respects status bar clearance & optional live IME lift
        Box(
            modifier = Modifier
                .fillMaxSize()
                .statusBarsPadding()
                .then(
                    if (useImePadding) {
                        Modifier.windowInsetsPadding(WindowInsets.ime)
                    } else {
                        Modifier
                    },
                ),
        ) {
            Surface(
                shape = sheetShape,
                color = containerColor,
                contentColor = MaterialTheme.colorScheme.onSurface,
                modifier = modifierState.value
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .heightIn(max = maxSheetHeight)
                    .graphicsLayer {
                        val h = size.height.coerceAtLeast(1f)
                        motion.sheetHeightPx = h
                        translationY = h * (1f - enterProgress.value) + sheetOffsetY.floatValue
                    }
                    .clip(sheetShape)
                    .clickable(
                        interactionSource = sheetInteraction,
                        indication = null,
                        onClick = {},
                    ),
            ) {
                SubcomposeLayout(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clipToBounds(),
                ) { constraints ->
                    val maxWidth = constraints.maxWidth
                    val maxHeight = constraints.maxHeight
                    val childConstraints = Constraints(
                        minWidth = maxWidth,
                        maxWidth = maxWidth,
                        minHeight = 0,
                        maxHeight = maxHeight,
                    )

                    // 1. Measure floating frosted header first to obtain exact top clearance on pass 1
                    val headerPlaceables = subcompose("header") {
                        PrismSheetHeaderOverlay(
                            containerColor = containerColor,
                            sheetHazeState = sheetHazeState,
                            canScrollBackwardState = canScrollBackwardState,
                            enterSettledState = enterSettledState,
                            isDismissing = { dismissing },
                            maxUpwardStretchPx = maxUpwardStretchPx,
                            currentOffsetY = { sheetOffsetY.floatValue },
                            onSnapOffset = ::snapOffsetSync,
                            onSettle = ::settleSheet,
                            onRequestDismiss = ::animateDismiss,
                            headerState = headerState,
                        )
                    }.map { it.measure(childConstraints) }
                    val headerHeightPx = headerPlaceables.maxOfOrNull { it.height } ?: 0

                    // 2. Measure optional seamless floating footer on pass 1
                    val hasFooter = floatingFooterState.value != null
                    val footerBottomPad = maxOf(navBarBottom, 12.dp)
                    val footerPlaceables = if (hasFooter) {
                        subcompose("footer") {
                            val footer = floatingFooterState.value
                            if (footer != null) {
                                Box(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .background(footerFadeBrush)
                                        .padding(top = 20.dp, bottom = footerBottomPad),
                                ) {
                                    footer()
                                }
                            }
                        }.map { it.measure(childConstraints) }
                    } else {
                        emptyList()
                    }
                    val footerHeightPx = footerPlaceables.maxOfOrNull { it.height } ?: 0

                    // 3. Derive exact top/bottom content padding synchronously in the same Frame-0 pass
                    val headerPaddingDp = headerHeightPx.toDp()
                    val bottomContentPaddingDp = if (hasFooter) {
                        footerHeightPx.toDp() + 10.dp
                    } else if (useImePadding) {
                        maxOf(navBarBottom, 16.dp) + 16.dp
                    } else {
                        maxOf(navBarBottom, 16.dp) + 20.dp
                    }

                    // 4. Measure scrollable content layer with exact padding on pass 1
                    val contentPlaceables = subcompose("content") {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .hazeSource(state = sheetHazeState)
                                .pointerInput(Unit) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            val event = awaitPointerEvent(PointerEventPass.Initial)
                                            val anyPressed = event.changes.any { it.pressed }
                                            if (anyPressed && !motion.pointerDown) {
                                                motion.pointerDown = true
                                                motion.startedAtTop = !canScrollBackwardState.value()
                                                motion.ownedByInnerList = false
                                                motion.draggedSheet = false
                                            } else if (!anyPressed && motion.pointerDown) {
                                                motion.pointerDown = false
                                                if (sheetOffsetY.floatValue > 0.5f && !dismissing) {
                                                    settleSheet(0f)
                                                }
                                            }
                                        }
                                    }
                                }
                                .nestedScroll(sheetNestedScroll),
                        ) {
                            contentState.value(
                                this,
                                headerPaddingDp,
                                bottomContentPaddingDp,
                            ) { !motion.startedAtTop || motion.ownedByInnerList }
                        }
                    }.map { it.measure(childConstraints) }
                    val contentHeightPx = contentPlaceables.maxOfOrNull { it.height } ?: 0

                    val sheetHeight = contentHeightPx
                        .coerceAtLeast(headerHeightPx + footerHeightPx)
                        .coerceAtMost(maxHeight)
                    motion.sheetHeightPx = sheetHeight.toFloat()

                    layout(maxWidth, sheetHeight) {
                        contentPlaceables.forEach { it.placeRelative(0, 0) }
                        headerPlaceables.forEach { it.placeRelative(0, 0) }
                        footerPlaceables.forEach { it.placeRelative(0, sheetHeight - it.height) }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalHazeApi::class)
@Composable
private fun PrismSheetHeaderOverlay(
    containerColor: Color,
    sheetHazeState: HazeState,
    canScrollBackwardState: State<() -> Boolean>,
    enterSettledState: State<Boolean>,
    isDismissing: () -> Boolean,
    maxUpwardStretchPx: Float,
    currentOffsetY: () -> Float,
    onSnapOffset: (Float) -> Unit,
    onSettle: (Float) -> Unit,
    onRequestDismiss: () -> Unit,
    headerState: State<@Composable (requestDismiss: () -> Unit) -> Unit>,
) {
    val surfaces = LocalPrismSurfaces.current
    val headerHazeStyle = remember(containerColor) {
        HazeStyle(
            backgroundColor = containerColor,
            tints = emptyList(),
            fallbackTint = HazeTint(Color.Transparent),
            blurRadius = 18.dp,
            noiseFactor = 0f,
        )
    }
    val headerFadeBrush = remember(surfaces.isDark, containerColor) {
        if (surfaces.isDark) {
            Brush.verticalGradient(
                0.00f to containerColor.copy(alpha = 0.94f),
                0.45f to containerColor.copy(alpha = 0.84f),
                0.78f to containerColor.copy(alpha = 0.45f),
                1.00f to containerColor.copy(alpha = 0.00f),
            )
        } else {
            Brush.verticalGradient(
                0.00f to containerColor.copy(alpha = 0.96f),
                0.45f to containerColor.copy(alpha = 0.86f),
                0.78f to containerColor.copy(alpha = 0.48f),
                1.00f to containerColor.copy(alpha = 0.00f),
            )
        }
    }

    val blurActive by remember { derivedStateOf { canScrollBackwardState.value() } }
    // Read animated alpha ONLY inside graphicsLayer (draw phase) so header fade never recomposes.
    val backdropAlphaState = animateFloatAsState(
        targetValue = if (blurActive) 1f else 0f,
        animationSpec = tween(160),
        label = "sheetHeaderBackdropAlpha",
    )

    Box(
        modifier = Modifier
            .fillMaxWidth()
            .pointerInput(Unit) {
                val velocityTracker = VelocityTracker()
                detectVerticalDragGestures(
                    onDragStart = {
                        velocityTracker.resetTracking()
                    },
                    onVerticalDrag = { change, dragAmount ->
                        if (isDismissing()) return@detectVerticalDragGestures
                        velocityTracker.addPosition(change.uptimeMillis, change.position)
                        val cur = currentOffsetY()
                        val next = if (cur + dragAmount < 0f) {
                            (cur + dragAmount * 0.18f).coerceAtLeast(-maxUpwardStretchPx)
                        } else {
                            cur + dragAmount
                        }
                        onSnapOffset(next)
                    },
                    onDragEnd = {
                        onSettle(velocityTracker.calculateVelocity().y)
                    },
                    onDragCancel = {
                        onSettle(0f)
                    },
                )
            },
    ) {
        // Base smooth veil prevents overscroll text overlap at rest; cross-fades cleanly
        // into the frosted blur layer without double overdraw once scrolling begins.
        Box(
            modifier = Modifier
                .matchParentSize()
                .graphicsLayer { alpha = 1f - backdropAlphaState.value }
                .background(headerFadeBrush),
        )
        // Progressive Gaussian blur (only active once entrance settles and list has scrolled)
        Box(
            modifier = Modifier
                .matchParentSize()
                .graphicsLayer { alpha = backdropAlphaState.value }
                .hazeEffect(state = sheetHazeState, style = headerHazeStyle) {
                    blurEnabled = blurActive && enterSettledState.value
                    inputScale = HazeInputScale.Fixed(0.4f)
                    progressive = HazeProgressive.verticalGradient(
                        easing = FastOutSlowInEasing,
                        startIntensity = 1f,
                        endIntensity = 0f,
                        preferPerformance = true,
                    )
                }
                .background(headerFadeBrush),
        )

        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(bottom = 10.dp),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = 10.dp, bottom = 4.dp),
                contentAlignment = Alignment.Center,
            ) {
                Box(
                    modifier = Modifier
                        .size(width = 36.dp, height = 4.dp)
                        .clip(CircleShape)
                        .background(MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.28f)),
                )
            }
            headerState.value(onRequestDismiss)
        }
    }
}
