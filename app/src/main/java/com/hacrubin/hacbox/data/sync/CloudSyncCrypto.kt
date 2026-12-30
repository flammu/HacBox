package com.hacrubin.hacbox.data.sync

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.AEADBadTagException
import javax.crypto.Cipher
import javax.crypto.SecretKeyFactory
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.PBEKeySpec
import javax.crypto.spec.SecretKeySpec

/**
 * PBKDF2-HMAC-SHA256 (120,000 iterations, 256-bit key) + AES-256-GCM envelope codec.
 * Wire-compatible byte-for-byte with Go `core-daemon/internal/cloudsync/schema.go`.
 */
object CloudSyncCrypto {
    private val secureRandom = SecureRandom()
    private val b64Encoder = Base64.getEncoder()
    private val b64Decoder = Base64.getDecoder()

    internal fun isV2PartialOnly(payload: SyncPayloadDto): Boolean {
        if (payload.engineVersion < SYNC_ENGINE_VERSION) return false
        return !CloudSyncEngine.canProjectV1(payload.modules)
    }

    private fun envelopeAAD(schema: Int, engine: Int, updated: Long) =
        "hacbox-sync/1:$schema:$engine:$updated".toByteArray(Charsets.UTF_8)

    fun encodeEnvelope(payload: SyncPayloadDto, passphrase: String): ByteArray {
        // P1-06: Never re-promote a v2 payload whose schemaVersion was explicitly downgraded to 0
        // (or whose v1 core modules fail unified structural eligibility).
        val effectiveSchema = when {
            isV2PartialOnly(payload) -> 0
            payload.engineVersion >= SYNC_ENGINE_VERSION && payload.schemaVersion <= 0 -> 0
            payload.schemaVersion <= 0 -> SYNC_SCHEMA_VERSION
            else -> payload.schemaVersion
        }
        val normalized = payload.copy(schemaVersion = effectiveSchema)
        val pass = passphrase.trim()
        val moduleMetas = buildEnvelopeModuleMetas(normalized.modules)
        val env = if (pass.isEmpty()) {
            SyncEnvelopeDto(
                schemaVersion = effectiveSchema,
                engineVersion = normalized.engineVersion,
                encrypted = false,
                payload = normalized,
                updatedAtMs = normalized.updatedAtMs,
                deviceName = normalized.deviceName,
                platform = normalized.platform,
                groupCount = normalized.groups.size,
                profileCount = normalized.profiles.size,
                ruleCount = normalized.rules.size,
                moduleMetas = moduleMetas,
            )
        } else {
            val plain = CloudSyncCompactJson.encodeToString(SyncPayloadDto.serializer(), normalized)
                .toByteArray(Charsets.UTF_8)
            val salt = ByteArray(16).also(secureRandom::nextBytes)
            val nonce = ByteArray(12).also(secureRandom::nextBytes)
            val keyBytes = deriveKey(pass, salt, SYNC_KDF_ITERATIONS)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(
                Cipher.ENCRYPT_MODE,
                SecretKeySpec(keyBytes, "AES"),
                GCMParameterSpec(128, nonce),
            )
            cipher.updateAAD(envelopeAAD(effectiveSchema, normalized.engineVersion, normalized.updatedAtMs))
            val ciphertext = cipher.doFinal(plain)
            SyncEnvelopeDto(
                schemaVersion = effectiveSchema,
                engineVersion = normalized.engineVersion,
                encrypted = true,
                aadVersion = 1,
                kdf = SYNC_KDF_PBKDF2_SHA256,
                iterations = SYNC_KDF_ITERATIONS,
                salt = b64Encoder.encodeToString(salt),
                nonce = b64Encoder.encodeToString(nonce),
                ciphertext = b64Encoder.encodeToString(ciphertext),
                updatedAtMs = normalized.updatedAtMs,
                deviceName = normalized.deviceName,
                platform = normalized.platform,
                groupCount = normalized.groups.size,
                profileCount = normalized.profiles.size,
                ruleCount = normalized.rules.size,
                moduleMetas = moduleMetas,
            )
        }
        return CloudSyncJson.encodeToString(SyncEnvelopeDto.serializer(), env).toByteArray(Charsets.UTF_8)
    }

    internal fun buildEnvelopeModuleMetas(mods: Map<String, ModuleEnvelopeDto>): Map<String, ModuleMetaDto>? {
        if (mods.isEmpty()) return null
        val out = LinkedHashMap<String, ModuleMetaDto>(mods.size)
        for ((id, m) in mods) {
            var plats: List<String>? = null
            if (m.scope == SyncModuleIds.SCOPE_PLATFORM) {
                val parsed = runCatching {
                    CloudSyncCompactJson.decodeFromJsonElement(PerAppModuleData.serializer(), m.data)
                }.getOrNull()
                val keys = parsed?.byPlatform?.keys?.sorted().orEmpty()
                if (keys.isNotEmpty()) plats = keys
            }
            out[id] = ModuleMetaDto(
                version = m.version,
                scope = m.scope,
                updatedAtMs = m.updatedAtMs,
                deviceName = m.deviceName,
                platform = m.platform,
                platforms = plats,
                hash = m.hash,
                itemCount = m.itemCount,
            )
        }
        return out
    }

    fun parseRemoteMeta(raw: ByteArray): CloudRemoteMeta {
        val env = parseEnvelope(raw)
        val groupCount = if (env.groupCount > 0) env.groupCount else env.payload?.groups?.size ?: 0
        val profileCount = if (env.profileCount > 0) env.profileCount else env.payload?.profiles?.size ?: 0
        val ruleCount = if (env.ruleCount > 0) env.ruleCount else env.payload?.rules?.size ?: 0
        val engineVer = if (env.engineVersion > 0) env.engineVersion else env.payload?.engineVersion ?: 0
        return CloudRemoteMeta(
            exists = true,
            encrypted = env.encrypted,
            schemaVersion = env.schemaVersion,
            engineVersion = engineVer,
            updatedAtMs = env.updatedAtMs,
            deviceName = env.deviceName,
            platform = env.platform,
            groupCount = groupCount,
            profileCount = profileCount,
            ruleCount = ruleCount,
            sizeBytes = raw.size.toLong(),
        )
    }

    internal fun parseRawEnvelope(raw: ByteArray): SyncEnvelopeDto = parseEnvelope(raw)

    /**
     * P1-09 (T26): Validates raw JSON structure of legacy v1 payloads BEFORE Kotlin DTO defaults
     * expand missing keys into empty lists, rejecting incomplete payloads like `{"payload":{}}`.
     */
    internal fun validateRawV1PayloadJson(payloadEl: kotlinx.serialization.json.JsonElement?, effectiveEngineVersion: Int) {
        if (effectiveEngineVersion >= SYNC_ENGINE_VERSION) return
        val obj = payloadEl as? JsonObject ?: throw CloudSyncException(
            CloudSyncErrorCode.INVALID_DATA,
            "Legacy v1 cloud sync payload is not a JSON object",
        )
        for (reqKey in listOf("groups", "profiles", "rules")) {
            val field = obj[reqKey] ?: throw CloudSyncException(
                CloudSyncErrorCode.INVALID_DATA,
                "Legacy v1 cloud sync payload is missing required '$reqKey' field",
            )
            if (field !is JsonArray && field !is JsonNull) {
                throw CloudSyncException(
                    CloudSyncErrorCode.INVALID_DATA,
                    "Legacy v1 cloud sync payload has invalid '$reqKey' field",
                )
            }
        }
    }

    private fun validateLegacyCounts(env: SyncEnvelopeDto, payload: SyncPayloadDto) {
        if ((env.groupCount > 0 && env.groupCount != payload.groups.size) ||
            (env.profileCount > 0 && env.profileCount != payload.profiles.size) ||
            (env.ruleCount > 0 && env.ruleCount != payload.rules.size)
        ) throw CloudSyncException(CloudSyncErrorCode.INVALID_DATA, "Legacy backup item counts do not match")
    }

    fun decodeEnvelope(raw: ByteArray, passphrase: String): SyncPayloadDto =
        decode(raw, passphrase, push = false)

    // Only an explicit push may preserve unselected modules from a plaintext backup.
    fun decodePushBase(raw: ByteArray, passphrase: String): SyncPayloadDto =
        decode(raw, passphrase, push = true)

    private fun decode(raw: ByteArray, passphrase: String, push: Boolean): SyncPayloadDto {
        val rawText = raw.toString(Charsets.UTF_8)
        val env = parseEnvelope(raw)
        if (!env.encrypted) {
            if (env.aadVersion != 0 || !env.ciphertext.isNullOrEmpty() || !env.salt.isNullOrEmpty() ||
                !env.nonce.isNullOrEmpty() || !env.kdf.isNullOrEmpty() || (env.iterations ?: 0) != 0
            ) throw CloudSyncException(CloudSyncErrorCode.INVALID_DATA, "Inconsistent cloud backup format")
            if (!push && passphrase.isNotBlank()) throw CloudSyncException(
                CloudSyncErrorCode.DECRYPT_FAILED, "Expected an encrypted cloud backup",
            )
            val payload = env.payload ?: throw CloudSyncException(
                CloudSyncErrorCode.INVALID_DATA,
                "Cloud sync document is missing payload",
            )
            val effEngine = maxOf(env.engineVersion, payload.engineVersion)
            if (effEngine < SYNC_ENGINE_VERSION) {
                val rootObj = runCatching { CloudSyncJson.parseToJsonElement(rawText) as? JsonObject }.getOrNull()
                validateRawV1PayloadJson(rootObj?.get("payload"), effEngine)
                validateLegacyCounts(env, payload)
            }
            if (push && passphrase.isNotBlank()) {
                for ((id, module) in payload.modules) {
                    if (id !in SyncModuleIds.ALL || module.version != 1 ||
                        CloudSyncEngine.validateModuleStructure(id, module) != null
                    ) {
                        throw CloudSyncException(CloudSyncErrorCode.INVALID_DATA, "Cannot encrypt unsupported plaintext module")
                    }
                }
            }
            return if (env.engineVersion >= SYNC_ENGINE_VERSION && payload.engineVersion < SYNC_ENGINE_VERSION) {
                payload.copy(engineVersion = env.engineVersion)
            } else {
                payload
            }
        }
        val pass = passphrase.trim()
        if (pass.isEmpty()) {
            throw CloudSyncException(
                CloudSyncErrorCode.PASSWORD_REQUIRED,
                "Cloud backup is encrypted; enter your sync password to decrypt",
            )
        }
        val kdf = env.kdf?.trim().orEmpty()
        if (kdf.isNotEmpty() && !kdf.equals(SYNC_KDF_PBKDF2_SHA256, ignoreCase = true)) {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Unsupported sync KDF: $kdf")
        }
        val salt = runCatching { b64Decoder.decode(env.salt.orEmpty()) }.getOrElse {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync salt", it)
        }
        val nonce = runCatching { b64Decoder.decode(env.nonce.orEmpty()) }.getOrElse {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync nonce", it)
        }
        val ciphertext = runCatching { b64Decoder.decode(env.ciphertext.orEmpty()) }.getOrElse {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync ciphertext", it)
        }
        // P1-13: Strictly validate KDF / AES-GCM parameter bounds before crypto initialization.
        if (salt.size !in 8..64) {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync salt length")
        }
        if (nonce.size != 12) {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync nonce length")
        }
        if (ciphertext.size < 16) {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync ciphertext length")
        }
        val rawIters = env.iterations ?: SYNC_KDF_ITERATIONS
        val iterations = when {
            rawIters == 0 -> SYNC_KDF_ITERATIONS
            rawIters in 1..1_000_000 -> rawIters
            else -> throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Invalid sync KDF iterations")
        }
        if (env.aadVersion !in 0..1) {
            throw CloudSyncException(CloudSyncErrorCode.DECRYPT_FAILED, "Unsupported cloud backup format")
        }
        val plain = try {
            val keyBytes = deriveKey(pass, salt, iterations)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(
                Cipher.DECRYPT_MODE,
                SecretKeySpec(keyBytes, "AES"),
                GCMParameterSpec(128, nonce),
            )
            if (env.aadVersion == 1) {
                cipher.updateAAD(envelopeAAD(env.schemaVersion, env.engineVersion, env.updatedAtMs))
            }
            cipher.doFinal(ciphertext)
        } catch (e: AEADBadTagException) {
            throw CloudSyncException(
                CloudSyncErrorCode.DECRYPT_FAILED,
                "Failed to decrypt cloud backup; check your sync password",
                e,
            )
        } catch (e: Exception) {
            throw CloudSyncException(
                CloudSyncErrorCode.DECRYPT_FAILED,
                "Failed to decrypt cloud backup; check your sync password",
                e,
            )
        }
        val plainText = plain.toString(Charsets.UTF_8)
        val decoded = runCatching {
            CloudSyncCompactJson.decodeFromString(SyncPayloadDto.serializer(), plainText)
        }.getOrElse {
            throw CloudSyncException(
                CloudSyncErrorCode.INVALID_DATA,
                "Decrypted cloud backup payload is invalid: ${it.message}",
                it,
            )
        }
        val effEngine = decoded.engineVersion
        if (effEngine < SYNC_ENGINE_VERSION) {
            val plainObj = runCatching { CloudSyncCompactJson.parseToJsonElement(plainText) }.getOrNull()
            validateRawV1PayloadJson(plainObj, effEngine)
            validateLegacyCounts(env, decoded)
        }
        return decoded
    }

    private fun parseEnvelope(raw: ByteArray): SyncEnvelopeDto {
        val env = runCatching {
            CloudSyncJson.decodeFromString(SyncEnvelopeDto.serializer(), raw.toString(Charsets.UTF_8))
        }.getOrElse {
            throw CloudSyncException(
                CloudSyncErrorCode.INVALID_DATA,
                "Invalid cloud sync document: ${it.message}",
                it,
            )
        }
        if (env.schemaVersion <= 0 && env.engineVersion < SYNC_ENGINE_VERSION) {
            throw CloudSyncException(
                CloudSyncErrorCode.INVALID_DATA,
                "Unsupported cloud sync schema version: ${env.schemaVersion}",
            )
        }
        return env
    }

    private fun deriveKey(passphrase: String, salt: ByteArray, iterations: Int): ByteArray {
        val spec = PBEKeySpec(passphrase.toCharArray(), salt, iterations, 256)
        return try {
            SecretKeyFactory.getInstance("PBKDF2WithHmacSHA256").generateSecret(spec).encoded
        } finally {
            spec.clearPassword()
        }
    }
}
