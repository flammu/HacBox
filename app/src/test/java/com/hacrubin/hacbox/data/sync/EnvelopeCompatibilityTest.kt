package com.hacrubin.hacbox.data.sync

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class EnvelopeCompatibilityTest {
    @Test
    fun plaintextUpgradeRequiresVerifiableModules() {
        val data = CloudSyncJson.parseToJsonElement("{}")
        for ((id, version) in listOf(SyncModuleIds.APPEARANCE to 2, "unknown" to 1, SyncModuleIds.SUBSCRIPTIONS to 1)) {
            val payload = SyncPayloadDto(
                engineVersion = SYNC_ENGINE_VERSION,
                modules = mapOf(id to ModuleEnvelopeDto(version = version, data = data)),
            )
            val raw = CloudSyncCrypto.encodeEnvelope(payload, "")
            val failure = runCatching { CloudSyncCrypto.decodePushBase(raw, "new") }.exceptionOrNull()
            assertTrue(failure is CloudSyncException)
            val encrypted = CloudSyncCrypto.encodeEnvelope(payload, "new")
            assertEquals(payload.modules, CloudSyncCrypto.decodePushBase(encrypted, "new").modules)
        }
    }

    @Test
    fun pushUpgradesLegacyPlaintextWithoutWeakeningPull() {
        val old = SyncPayloadDto(updatedAtMs = 42L, deviceName = "fixture")
        val clear = CloudSyncCrypto.encodeEnvelope(old, "")
        val base = CloudSyncCrypto.decodePushBase(clear, "new")
        val raw = CloudSyncCrypto.encodeEnvelope(base, "new")
        assertEquals("fixture", CloudSyncCrypto.decodeEnvelope(raw, "new").deviceName)
        assertTrue(runCatching { CloudSyncCrypto.decodeEnvelope(clear, "new") }.isFailure)
        assertTrue(runCatching { CloudSyncCrypto.decodePushBase(raw, "wrong") }.isFailure)
        val env = CloudSyncJson.decodeFromString(SyncEnvelopeDto.serializer(), raw.decodeToString())
        fun encoded(v: SyncEnvelopeDto) = CloudSyncJson.encodeToString(SyncEnvelopeDto.serializer(), v).encodeToByteArray()
        assertTrue(runCatching { CloudSyncCrypto.decodePushBase(encoded(env.copy(encrypted = false, payload = old)), "new") }.isFailure)
        val err = runCatching { CloudSyncCrypto.decodeEnvelope(encoded(env.copy(aadVersion = 7)), "new") }.exceptionOrNull()
        assertEquals("Unsupported cloud backup format", err?.message)
    }

    @Test
    fun androidAndGoReadTheSameLegacyAndAuthenticatedEnvelopes() {
        for (version in 0..1) {
            val raw = File("../core-daemon/internal/cloudsync/testdata/envelope-v$version.json").readBytes()
            val payload = CloudSyncCrypto.decodeEnvelope(raw, "fixture")
            assertEquals("fixture", payload.deviceName)
            assertEquals(42L, payload.updatedAtMs)
        }
    }

    @Test
    fun encryptedSyncRejectsPlaintextAndModifiedHeaders() {
        val payload = SyncPayloadDto(updatedAtMs = 42L)
        val clear = CloudSyncCrypto.encodeEnvelope(payload, "")
        assertTrue(runCatching { CloudSyncCrypto.decodeEnvelope(clear, "fixture") }.isFailure)
        val raw = CloudSyncCrypto.encodeEnvelope(payload, "fixture")
        val env = CloudSyncJson.decodeFromString(SyncEnvelopeDto.serializer(), raw.decodeToString())
        val changed = CloudSyncJson.encodeToString(SyncEnvelopeDto.serializer(), env.copy(updatedAtMs = 43L))
        assertTrue(runCatching { CloudSyncCrypto.decodeEnvelope(changed.encodeToByteArray(), "fixture") }.isFailure)
    }
}
