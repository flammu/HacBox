package com.hacrubin.hacbox.service

import android.app.Notification
import org.junit.Assert.assertEquals
import org.junit.Test

class ForegroundRecoveryTest {
    @Test
    fun onlyPromotesAnObservedDemotion() {
        var promotions = 0
        for (flags in listOf(null, Notification.FLAG_FOREGROUND_SERVICE or Notification.FLAG_ONGOING_EVENT, Notification.FLAG_ONGOING_EVENT)) {
            recoverForegroundIfDemoted({ true }, { flags }, { promotions++ }) { _, e -> throw e }
            assertEquals(if (flags == Notification.FLAG_ONGOING_EVENT) 1 else 0, promotions)
        }
    }

    @Test
    fun ignoresStartupAndStopDuringQuery() {
        var running = false
        var queries = 0
        fun pause() = recoverForegroundIfDemoted(
            eligible = { running },
            notificationFlags = { queries++; running = false; 0 },
            promote = { error("stopped service promoted") },
            onFailure = { _, e -> throw e },
        )
        pause()
        assertEquals(0, queries)
        running = true
        pause()
        assertEquals(1, queries)
    }

    @Test
    fun reportsQueryAndPromotionFailuresSeparatelyWithoutRetrying() {
        val failures = mutableListOf<String>()
        recoverForegroundIfDemoted({ true }, { throw SecurityException() }, { error("unexpected promotion") }) { step, _ ->
            failures += step
        }
        recoverForegroundIfDemoted({ true }, { 0 }, { throw IllegalStateException() }) { step, _ ->
            failures += step
        }
        assertEquals(listOf("query", "promote"), failures)
    }
}
