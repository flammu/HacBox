package com.hacrubin.hacbox.ui.components

import org.junit.Assert.assertEquals
import org.junit.Test

class UnsavedChangesGuardTest {

    @Test
    fun dismissesImmediatelyWhenClean() {
        assertEquals(
            UnsavedBackAction.DISMISS_IMMEDIATELY,
            decideUnsavedBackAction(hasUnsavedChanges = false, blockedByOverlay = false),
        )
    }

    @Test
    fun promptsWhenDirtyAndNoOverlayIsOpen() {
        assertEquals(
            UnsavedBackAction.SHOW_CONFIRM_DIALOG,
            decideUnsavedBackAction(hasUnsavedChanges = true, blockedByOverlay = false),
        )
    }

    @Test
    fun yieldsToActiveChildOverlayRegardlessOfDirtyState() {
        assertEquals(
            UnsavedBackAction.IGNORE_OVERLAY_ACTIVE,
            decideUnsavedBackAction(hasUnsavedChanges = true, blockedByOverlay = true),
        )
        assertEquals(
            UnsavedBackAction.IGNORE_OVERLAY_ACTIVE,
            decideUnsavedBackAction(hasUnsavedChanges = false, blockedByOverlay = true),
        )
    }
}
