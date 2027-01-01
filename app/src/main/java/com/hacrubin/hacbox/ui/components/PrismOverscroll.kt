package com.hacrubin.hacbox.ui.components

import android.os.SystemClock
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animate
import androidx.compose.animation.core.spring
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlin.math.E
import kotlin.math.abs
import kotlin.math.min
import kotlin.math.sign
import kotlin.math.sqrt

/**
 * Elastic overscroll physics for vertical scrollable containers:
 * - Rubber-band drag resistance: `delta * 0.4f * (1f - min(|offset| / viewport, 1f))`.
 * - Edge-impact fling deceleration cap: `maxDist = viewport * 0.3731f`,
 *   `extra = (d * maxDist) / sqrt(d^2 + maxDist^2)`.
 * - Critically damped spring-back (`stiffness = 209.93f`, `DampingRatioNoBouncy`)
 *   for a weighted, zero-jiggle return.
 */
object PrismOverscrollPhysics {
    const val DragDampingFactor = 0.4f // 2f / 5f
    const val OverFlingMaxRatio = 0.3731f
    const val SpringBackStiffness = 260f
    const val MinOverFlingVelocityPxPerSec = 320f
    const val MaxOverFlingPeakRatio = 0.12f

    val SpringBackSpec = spring<Float>(
        dampingRatio = Spring.DampingRatioNoBouncy,
        stiffness = SpringBackStiffness,
        visibilityThreshold = 0.5f,
    )

    /**
     * Computes damped rubber-band drag displacement relative to viewport size.
     */
    fun calcRealOverScrollDist(
        deltaPx: Float,
        currentOffsetPx: Float,
        viewportSizePx: Float,
    ): Float {
        if (deltaPx == 0f || viewportSizePx <= 0f) return 0f
        val ratio = min(abs(currentOffsetPx) / viewportSizePx, 1f)
        return deltaPx * (1f - ratio) * DragDampingFactor
    }

    /**
     * Computes asymptotically bounded over-fling displacement relative to viewport size.
     */
    fun calcOverFlingDecelerateDist(
        rawDistancePx: Float,
        viewportSizePx: Float,
    ): Float {
        if (rawDistancePx == 0f || viewportSizePx <= 0f) return 0f
        val maxDist = viewportSizePx * OverFlingMaxRatio
        val denom = sqrt((rawDistancePx * rawDistancePx + maxDist * maxDist).toDouble()).toFloat()
        if (denom <= 0f) return 0f
        return (rawDistancePx * maxDist) / denom
    }

    /**
     * Applies a vertical drag delta while already displaced in overscroll (`currentOffsetPx != 0f`):
     * - Pulling further past the edge applies rubber-band damping and consumes full delta.
     * - Pulling back toward rest tracks 1:1 until reaching 0, handing remaining delta back to the list.
     *
     * @return Pair(newOffsetPx, consumedDeltaPx)
     */
    fun applyDragDelta(
        currentOffsetPx: Float,
        deltaPx: Float,
        viewportSizePx: Float,
    ): Pair<Float, Float> {
        if (deltaPx == 0f) return currentOffsetPx to 0f
        if (currentOffsetPx == 0f) {
            val damped = calcRealOverScrollDist(deltaPx, 0f, viewportSizePx)
            return damped to deltaPx
        }
        val pullingFurther = sign(deltaPx) == sign(currentOffsetPx)
        return if (pullingFurther) {
            val damped = calcRealOverScrollDist(deltaPx, currentOffsetPx, viewportSizePx)
            (currentOffsetPx + damped) to deltaPx
        } else {
            val candidate = currentOffsetPx + deltaPx
            if (sign(candidate) == sign(currentOffsetPx)) {
                candidate to deltaPx
            } else {
                // Crossed zero: consume only the delta needed to return cleanly to rest
                0f to -currentOffsetPx
            }
        }
    }

    /**
     * Computes a bounded initial velocity for a critically damped spring (`x(0) = 0 -> peak -> 0`)
     * when a fling strikes the top or bottom boundary with residual velocity [edgeVelocityPxPerSec].
     *
     * For a critically damped spring, `x_peak = v0 / (e * sqrt(k))`. Scaling the asymptotic
     * `calcOverFlingDecelerateDist` peak guarantees silky cushioned edge absorption that never
     * throws content excessively far on rapid flicks.
     */
    fun calcOverFlingBounceVelocity(
        edgeVelocityPxPerSec: Float,
        viewportSizePx: Float,
    ): Float {
        if (abs(edgeVelocityPxPerSec) < MinOverFlingVelocityPxPerSec || viewportSizePx <= 0f) {
            return 0f
        }
        val rawDist = edgeVelocityPxPerSec * 0.032f
        val dampedPeak = calcOverFlingDecelerateDist(rawDist, viewportSizePx)
        val clampedPeak = dampedPeak.coerceIn(
            -viewportSizePx * MaxOverFlingPeakRatio,
            viewportSizePx * MaxOverFlingPeakRatio,
        )
        val omega = sqrt(SpringBackStiffness.toDouble()).toFloat()
        return clampedPeak * E.toFloat() * omega
    }
}

enum class PrismOverscrollStyle {
    /** Full-screen pages: generous elastic stretch + full linear-motor edge bounce haptic. */
    PAGE,
    /** Compact floating bottom sheets: tighter cushioned travel + whisper-light micro-tick. */
    SHEET,
}

/**
 * Global vertical elastic overscroll bounce for Compose scrollable containers
 * (`LazyColumn`, `LazyVerticalGrid`, `verticalScroll`).
 *
 * Translates pixels strictly in `drawWithContent` (draw phase only) instead of shifting input
 * coordinates via `graphicsLayer`, eliminating pointer-coordinate feedback jitter, recompositions,
 * and Android Compose 1.7 `EdgeEffect` fling-damping lockups.
 */
fun Modifier.prismVerticalOverscroll(
    enabled: Boolean = true,
    allowTopOverscroll: Boolean = true,
    style: PrismOverscrollStyle = PrismOverscrollStyle.PAGE,
    allowTopOverscrollProvider: (() -> Boolean)? = null,
): Modifier = composed {
    if (!enabled) return@composed this

    val scope = rememberCoroutineScope()
    val view = LocalView.current
    val isSheet = style == PrismOverscrollStyle.SHEET
    val dragDamping = if (isSheet) 0.28f else PrismOverscrollPhysics.DragDampingFactor
    val maxPeakRatio = if (isSheet) 0.055f else PrismOverscrollPhysics.MaxOverFlingPeakRatio
    val overFlingMaxRatio = if (isSheet) 0.22f else PrismOverscrollPhysics.OverFlingMaxRatio
    val springStiffness = if (isSheet) 340f else PrismOverscrollPhysics.SpringBackStiffness
    val springSpec = remember(springStiffness) {
        spring<Float>(
            dampingRatio = Spring.DampingRatioNoBouncy,
            stiffness = springStiffness,
            visibilityThreshold = 0.5f,
        )
    }
    val hapticThresholdPx = with(LocalDensity.current) { (if (isSheet) 16.dp else 4.dp).toPx() }
    val hapticCooldownMs = if (isSheet) 340L else 180L
    val overscrollOffset = remember { mutableFloatStateOf(0f) }
    val stateHolder = remember {
        object {
            var viewportHeightPx: Float = 1600f
            var reboundJob: Job? = null
            var lastHapticTimeMs: Long = 0L
        }
    }

    fun canOverscrollTop(): Boolean = allowTopOverscrollProvider?.invoke() ?: allowTopOverscroll

    fun calcDamped(deltaPx: Float, currentOffsetPx: Float, viewportPx: Float): Float {
        if (deltaPx == 0f || viewportPx <= 0f) return 0f
        val ratio = min(abs(currentOffsetPx) / viewportPx, 1f)
        return deltaPx * (1f - ratio) * dragDamping
    }

    fun calcBounceVelocity(edgeVelocityPxPerSec: Float, viewportPx: Float): Float {
        if (abs(edgeVelocityPxPerSec) < PrismOverscrollPhysics.MinOverFlingVelocityPxPerSec || viewportPx <= 0f) {
            return 0f
        }
        val rawDist = edgeVelocityPxPerSec * (if (isSheet) 0.022f else 0.032f)
        val maxDist = viewportPx * overFlingMaxRatio
        val denom = sqrt((rawDist * rawDist + maxDist * maxDist).toDouble()).toFloat()
        if (denom <= 0f) return 0f
        val dampedPeak = (rawDist * maxDist) / denom
        val clampedPeak = dampedPeak.coerceIn(-viewportPx * maxPeakRatio, viewportPx * maxPeakRatio)
        val omega = sqrt(springStiffness.toDouble()).toFloat()
        return clampedPeak * E.toFloat() * omega
    }

    fun triggerEdgeHaptic() {
        val now = SystemClock.uptimeMillis()
        if (now - stateHolder.lastHapticTimeMs >= hapticCooldownMs) {
            stateHolder.lastHapticTimeMs = now
            // Post past the active Choreographer draw frame so vibrator IPC never stalls impact rebound.
            view.post {
                if (isSheet) {
                    HacHaptics.sheetOverscrollTick(view)
                } else {
                    HacHaptics.overscrollEdge(view)
                }
            }
        }
    }

    fun snapOffsetSync(target: Float) {
        stateHolder.reboundJob?.cancel()
        stateHolder.reboundJob = null
        overscrollOffset.floatValue = target
    }

    fun launchRebound(initialVelocity: Float = 0f) {
        stateHolder.reboundJob?.cancel()
        var job: Job? = null
        job = scope.launch(start = CoroutineStart.UNDISPATCHED) {
            try {
                animate(
                    initialValue = overscrollOffset.floatValue,
                    targetValue = 0f,
                    initialVelocity = initialVelocity,
                    animationSpec = springSpec,
                ) { value, _ ->
                    overscrollOffset.floatValue = value
                }
            } finally {
                if (stateHolder.reboundJob == job) {
                    if (abs(overscrollOffset.floatValue) < 0.5f) {
                        overscrollOffset.floatValue = 0f
                    }
                    stateHolder.reboundJob = null
                }
            }
        }
        stateHolder.reboundJob = job
    }

    val connection = remember(scope, view, hapticThresholdPx, allowTopOverscroll, allowTopOverscrollProvider, style) {
        object : NestedScrollConnection {
            override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
                if (source != NestedScrollSource.UserInput) return Offset.Zero
                val current = overscrollOffset.floatValue
                if (abs(current) <= 0.01f || available.y == 0f) return Offset.Zero

                val pullingFurther = sign(available.y) == sign(current)
                val (next, consumedY) = if (pullingFurther) {
                    val damped = calcDamped(available.y, current, stateHolder.viewportHeightPx)
                    (current + damped) to available.y
                } else {
                    val candidate = current + available.y
                    if (sign(candidate) == sign(current)) {
                        candidate to available.y
                    } else {
                        0f to -current
                    }
                }
                snapOffsetSync(next)
                return Offset(0f, consumedY)
            }

            override fun onPostScroll(
                consumed: Offset,
                available: Offset,
                source: NestedScrollSource,
            ): Offset {
                if (source != NestedScrollSource.UserInput) return Offset.Zero
                if (available.y == 0f) return Offset.Zero
                if (available.y > 0f && !canOverscrollTop()) return Offset.Zero

                val current = overscrollOffset.floatValue
                val damped = calcDamped(available.y, current, stateHolder.viewportHeightPx)
                if (damped != 0f) {
                    snapOffsetSync(current + damped)
                }
                return Offset(0f, available.y)
            }

            override suspend fun onPreFling(available: Velocity): Velocity {
                val current = overscrollOffset.floatValue
                if (abs(current) > 0.5f) {
                    if (abs(current) >= hapticThresholdPx) {
                        triggerEdgeHaptic()
                    }
                    val inward = sign(available.y) != sign(current)
                    val releaseVel = if (inward) {
                        (available.y * 0.25f).coerceIn(-2400f, 2400f)
                    } else {
                        calcBounceVelocity(available.y * 0.5f, stateHolder.viewportHeightPx)
                    }
                    launchRebound(initialVelocity = releaseVel)
                    return Velocity(0f, available.y)
                }
                return Velocity.Zero
            }

            override suspend fun onPostFling(consumed: Velocity, available: Velocity): Velocity {
                val current = overscrollOffset.floatValue
                if (abs(current) > 0.5f) {
                    if (stateHolder.reboundJob?.isActive != true) {
                        if (abs(current) >= hapticThresholdPx) {
                            triggerEdgeHaptic()
                        }
                        launchRebound()
                    }
                    return Velocity(0f, available.y)
                }
                if (available.y > 0f && consumed.y <= 0f && !canOverscrollTop()) {
                    return Velocity.Zero
                }
                val bounceVel = calcBounceVelocity(available.y, stateHolder.viewportHeightPx)
                if (bounceVel != 0f) {
                    triggerEdgeHaptic()
                    launchRebound(initialVelocity = bounceVel)
                    return Velocity(0f, available.y)
                }
                return Velocity.Zero
            }
        }
    }

    this
        .onSizeChanged { size ->
            if (size.height > 0) {
                stateHolder.viewportHeightPx = size.height.toFloat()
            }
        }
        .nestedScroll(connection)
        .pointerInput(view, hapticThresholdPx, style) {
            awaitPointerEventScope {
                while (true) {
                    val event = awaitPointerEvent(PointerEventPass.Final)
                    val current = overscrollOffset.floatValue
                    if (event.changes.none { it.pressed } &&
                        abs(current) > 0.5f &&
                        stateHolder.reboundJob?.isActive != true
                    ) {
                        if (abs(current) >= hapticThresholdPx) {
                            triggerEdgeHaptic()
                        }
                        launchRebound()
                    }
                }
            }
        }
        .drawWithContent {
            val dy = overscrollOffset.floatValue
            if (abs(dy) > 0.1f) {
                if (isSheet) {
                    clipRect {
                        translate(top = dy) {
                            this@drawWithContent.drawContent()
                        }
                    }
                } else {
                    translate(top = dy) {
                        this@drawWithContent.drawContent()
                    }
                }
            } else {
                drawContent()
            }
        }
        // Isolate the scrollable container in its own hardware RenderNode (identity transform so
        // touch coordinates never shift) so 120Hz overscroll rebound replays a cached RenderNode
        // instead of re-recording every child card's Skia display list.
        .graphicsLayer()
}
