package com.hacrubin.hacbox.data.repo

import androidx.compose.runtime.Immutable
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.IOException
import java.net.InetSocketAddress
import java.net.Proxy
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

enum class EgressIpType {
    RESIDENTIAL,
    BUSINESS,
    EDUCATION,
    DATACENTER,
    UNKNOWN,
}

enum class EgressQualityGrade {
    EXCELLENT,
    GOOD,
    FAIR,
    RISK,
    UNKNOWN,
}

@Immutable
data class EgressIpInfo(
    val ip: String,
    val countryCode: String = "",
    val country: String = "",
    val city: String = "",
    val org: String = "",
    val asn: String = "",
    val ipType: EgressIpType = EgressIpType.UNKNOWN,
    val quality: EgressQualityGrade = EgressQualityGrade.UNKNOWN,
    val abuserScore: Float? = null,
    val isProxyOrVpn: Boolean = false,
    val isDirect: Boolean = true,
    val source: String = "",
    val checkedAtMs: Long = 0L,
)

@Immutable
data class EgressIpUiState(
    val info: EgressIpInfo? = null,
    val loading: Boolean = false,
    val error: String? = null,
)

/**
 * High-speed 3-tier waterfall egress IP, organization & quality inspector.
 *
 * Key optimizations & accuracy improvements:
 * - Stage 1 races real 0-100 fraud-score providers (ipquery.io, my.ippure.com) first for up to
 *   2400 ms so percentage scores are not preempted by fast unscored providers. Unscored IPv6
 *   responses (e.g. my.ippure.com over IPv6 omitting fraudScore) are held as backup while waiting
 *   for the scored peer.
 * - Stage 2 falls back to fast rich-quality providers (ip-api.com, iplocate.io, ipapi.is).
 * - Stage 3 falls back to basic GeoIP providers (ipwho.is, ip.sb, ipinfo.io) only if Stage 2 fails
 *   and no Stage 1 backup is available.
 * - Aligns organization display with FlClash by preferring concise netblock/company `org` strings
 *   (e.g. "Cloudflare", "DigitalOcean", "Example Campus Net") over verbose upstream transit ISP names.
 * - Preserves strict proxy/direct path separation: never silently falls back from proxy -> direct.
 * - Fixes FlClash #2990 misclassification by preferring IP-level `company.type` over coarse ASN flags.
 */
object EgressIpInspector {
    private const val DEFAULT_STAGE1_TIMEOUT_MS = 1600L
    private const val DEFAULT_STAGE_RACE_TIMEOUT_MS = 2500L
    private val json = Json { ignoreUnknownKeys = true }
    private val scoreNumberRegex = Regex("""^\s*(\d+(?:\.\d+)?)(%?)(?:\s|$)""")
    private val leadingAsnRegex = Regex("""^AS\d+\s+""", RegexOption.IGNORE_CASE)

    private data class Endpoint(
        val id: String,
        val url: String,
        val parser: (String, Boolean, Long) -> EgressIpInfo?,
    )

    private data class ScoredRaceOutcome(
        val winner: EgressIpInfo?,
        val unscoredBackup: EgressIpInfo?,
        val lastError: Throwable?,
    )

    // Stage 1: real 0-100 fraud-score providers (IPv4 & IPv6).
    private val scoredEndpoints = listOf(
        Endpoint(
            id = "ipquery.io",
            url = "https://api.ipquery.io/?format=json",
            parser = ::parseIpQuery,
        ),
        Endpoint(
            id = "my.ippure.com",
            url = "https://my.ippure.com/v1/info",
            parser = ::parseIpPure,
        ),
    )

    // Stage 2: fast rich-quality fallback providers (IP type + quality signals without 0-100 fraud %).
    private val fallbackRichEndpoints = listOf(
        Endpoint(
            id = "ip-api.com",
            url = "http://ip-api.com/json/?fields=status,countryCode,country,city,isp,org,as,asname,mobile,proxy,hosting,query",
            parser = ::parseIpApiCom,
        ),
        Endpoint(
            id = "iplocate.io",
            url = "https://iplocate.io/api/lookup",
            parser = ::parseIpLocate,
        ),
        Endpoint(
            id = "ipapi.is",
            url = "https://api.ipapi.is/",
            parser = ::parseIpApiIs,
        ),
    )

    // Stage 3: basic GeoIP fallback only if Stage 2 fails and no Stage 1 backup exists.
    private val fallbackBasicEndpoints = listOf(
        Endpoint("ipwho.is", "https://ipwho.is/", ::parseIpWhoIs),
        Endpoint("ip.sb", "https://api.ip.sb/geoip", ::parseIpSb),
        Endpoint("ipinfo.io", "https://ipinfo.io/json", ::parseIpInfo),
    )

    private val baseClient: OkHttpClient by lazy {
        SharedHttpClients.newBuilder()
            .connectTimeout(2600, TimeUnit.MILLISECONDS)
            .readTimeout(2800, TimeUnit.MILLISECONDS)
            .callTimeout(3400, TimeUnit.MILLISECONDS)
            .followRedirects(true)
            .build()
    }

    private val directClient: OkHttpClient by lazy {
        baseClient.newBuilder()
            .proxy(Proxy.NO_PROXY)
            .build()
    }

    private val proxyClientLock = Any()

    @Volatile
    private var cachedProxyClient: Pair<Int, OkHttpClient>? = null

    private fun clientFor(proxyPort: Int?): OkHttpClient {
        if (proxyPort == null) return directClient
        cachedProxyClient?.let { (port, client) ->
            if (port == proxyPort) return client
        }
        return synchronized(proxyClientLock) {
            cachedProxyClient?.let { (port, client) ->
                if (port == proxyPort) return@synchronized client
            }
            val next = baseClient.newBuilder()
                .proxy(Proxy(Proxy.Type.HTTP, InetSocketAddress("127.0.0.1", proxyPort)))
                .build()
            cachedProxyClient = proxyPort to next
            next
        }
    }

    /**
     * Evicts idle keep-alive sockets after route/proxy/network changes so the next probe
     * never hits a stale TCP connection from an earlier sing-box instance or previous Wi-Fi/5G interface.
     */
    fun evictConnections() {
        SharedHttpClients.evictIdleConnections()
    }

    suspend fun inspect(
        proxyPort: Int?,
        nowMs: Long = System.currentTimeMillis(),
        isDirectOverride: Boolean? = null,
        outboundFetcher: ((url: String) -> Result<String>)? = null,
        outboundFetcherWithCancel: ((url: String, registerCancel: (() -> Unit) -> Unit) -> Result<String>)? = null,
        stage1TimeoutMs: Long = DEFAULT_STAGE1_TIMEOUT_MS,
        stageRaceTimeoutMs: Long = DEFAULT_STAGE_RACE_TIMEOUT_MS,
    ): Result<EgressIpInfo> = withContext(Dispatchers.IO) {
        val effectiveFetcher: ((url: String, registerCancel: (() -> Unit) -> Unit) -> Result<String>)? =
            outboundFetcherWithCancel ?: outboundFetcher?.let { legacy ->
                { url, _ -> legacy(url) }
            }
        val isDirect = isDirectOverride ?: (proxyPort == null && effectiveFetcher == null)
        val client = if (effectiveFetcher == null) clientFor(proxyPort) else null

        val stage1 = raceScoredEndpoints(
            endpoints = scoredEndpoints,
            client = client,
            outboundFetcher = effectiveFetcher,
            isDirect = isDirect,
            nowMs = nowMs,
            timeoutMs = stage1TimeoutMs,
        )
        if (stage1.winner != null) {
            return@withContext Result.success(stage1.winner)
        }
        val stage1Backup = stage1.unscoredBackup
        if (stage1Backup != null && stage1Backup.quality != EgressQualityGrade.UNKNOWN) {
            return@withContext Result.success(stage1Backup)
        }

        val stage2 = raceEndpoints(
            endpoints = fallbackRichEndpoints,
            client = client,
            outboundFetcher = effectiveFetcher,
            isDirect = isDirect,
            nowMs = nowMs,
            timeoutMs = stageRaceTimeoutMs,
        )
        if (stage2.isSuccess) return@withContext stage2

        if (stage1Backup != null) {
            return@withContext Result.success(stage1Backup)
        }

        val stage3 = raceEndpoints(
            endpoints = fallbackBasicEndpoints,
            client = client,
            outboundFetcher = effectiveFetcher,
            isDirect = isDirect,
            nowMs = nowMs,
            timeoutMs = stageRaceTimeoutMs,
        )
        if (stage3.isSuccess) return@withContext stage3

        Result.failure(
            stage3.exceptionOrNull()
                ?: stage2.exceptionOrNull()
                ?: stage1.lastError
                ?: IOException("All IP inspection endpoints failed"),
        )
    }

    private suspend fun raceScoredEndpoints(
        endpoints: List<Endpoint>,
        client: OkHttpClient?,
        outboundFetcher: ((url: String, registerCancel: (() -> Unit) -> Unit) -> Result<String>)?,
        isDirect: Boolean,
        nowMs: Long,
        timeoutMs: Long,
    ): ScoredRaceOutcome = coroutineScope {
        val channel = Channel<Result<EgressIpInfo>>(capacity = endpoints.size)
        val jobs = endpoints.map { ep ->
            launch {
                val result = fetchEndpoint(ep, client, outboundFetcher, isDirect, nowMs)
                channel.trySend(result)
            }
        }

        var winner: EgressIpInfo? = null
        var unscoredBackup: EgressIpInfo? = null
        var lastError: Throwable? = null
        try {
            withTimeoutOrNull(timeoutMs.coerceAtLeast(1L)) {
                repeat(endpoints.size) {
                    val result = channel.receive()
                    result.exceptionOrNull()?.let { lastError = it }
                    val candidate = result.getOrNull() ?: return@repeat
                    if (candidate.abuserScore != null && candidate.quality != EgressQualityGrade.UNKNOWN) {
                        winner = candidate
                        return@withTimeoutOrNull
                    }
                    if (unscoredBackup == null ||
                        (unscoredBackup!!.quality == EgressQualityGrade.UNKNOWN &&
                            candidate.quality != EgressQualityGrade.UNKNOWN)
                    ) {
                        unscoredBackup = candidate
                    }
                }
            }
        } finally {
            jobs.forEach { it.cancel() }
            channel.close()
        }

        ScoredRaceOutcome(
            winner = winner,
            unscoredBackup = unscoredBackup,
            lastError = lastError,
        )
    }

    private suspend fun raceEndpoints(
        endpoints: List<Endpoint>,
        client: OkHttpClient?,
        outboundFetcher: ((url: String, registerCancel: (() -> Unit) -> Unit) -> Result<String>)?,
        isDirect: Boolean,
        nowMs: Long,
        timeoutMs: Long,
    ): Result<EgressIpInfo> = coroutineScope {
        val channel = Channel<Result<EgressIpInfo>>(capacity = endpoints.size)
        val jobs = endpoints.map { ep ->
            launch {
                val result = fetchEndpoint(ep, client, outboundFetcher, isDirect, nowMs)
                channel.trySend(result)
            }
        }

        var lastError: Throwable? = null
        var winner: EgressIpInfo? = null
        try {
            withTimeoutOrNull(timeoutMs.coerceAtLeast(1L)) {
                for (i in endpoints.indices) {
                    val result = channel.receive()
                    result.exceptionOrNull()?.let { lastError = it }
                    val candidate = result.getOrNull() ?: continue
                    winner = candidate
                    break
                }
            }
        } finally {
            jobs.forEach { it.cancel() }
            channel.close()
        }

        val resolved = winner
        if (resolved != null) {
            Result.success(resolved)
        } else {
            Result.failure(lastError ?: IOException("All IP inspection endpoints failed"))
        }
    }

    private suspend fun fetchEndpoint(
        ep: Endpoint,
        client: OkHttpClient?,
        outboundFetcher: ((url: String, registerCancel: (() -> Unit) -> Unit) -> Result<String>)?,
        isDirect: Boolean,
        nowMs: Long,
    ): Result<EgressIpInfo> = suspendCancellableCoroutine { cont ->
        val call = client?.newCall(
            Request.Builder().url(ep.url)
                .header("User-Agent", "HacBox/1.0")
                .header("Accept", "application/json")
                .build(),
        )
        val cancelHook = AtomicReference<(() -> Unit)?>(null)
        val cancelled = AtomicBoolean(false)
        fun registerCancel(cb: () -> Unit) {
            cancelHook.set(cb)
            if (cancelled.get()) {
                cancelHook.getAndSet(null)?.let { runCatching { it() } }
            }
        }
        cont.invokeOnCancellation {
            cancelled.set(true)
            call?.cancel()
            cancelHook.getAndSet(null)?.let { runCatching { it() } }
        }
        // DNS and JNI can block until their own I/O timeout. Never hold up the
        // winner while cancelling them or start another probe on timeout.
        Dispatchers.IO.dispatch(cont.context) {
            if (!cont.isActive || cancelled.get()) return@dispatch
            cont.resume(runCatching {
                val body = if (outboundFetcher != null) {
                    outboundFetcher(ep.url, ::registerCancel).getOrThrow()
                } else {
                    checkNotNull(call).execute().use { response ->
                        if (!response.isSuccessful) throw IOException("${ep.id}: HTTP ${response.code}")
                        response.body?.string().orEmpty()
                    }
                }
                ep.parser(body, isDirect, nowMs)?.takeIf { it.ip.isNotBlank() }
                    ?: throw IOException("${ep.id}: empty payload")
            })
        }
    }

    internal fun parseIpApiCom(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        if (root.str("status").equals("fail", ignoreCase = true)) return null
        val ip = root.str("query").ifBlank { return null }

        val isMobile = root.bool("mobile") == true
        val isProxy = root.bool("proxy") == true
        val isHosting = root.bool("hosting") == true
        val hasFlags = root.containsKey("hosting") || root.containsKey("proxy") || root.containsKey("mobile")

        val ipType = when {
            isMobile -> EgressIpType.RESIDENTIAL
            isHosting -> EgressIpType.DATACENTER
            hasFlags -> EgressIpType.RESIDENTIAL
            else -> EgressIpType.UNKNOWN
        }

        val quality = evaluateQuality(
            ipType = ipType,
            abuserScore = null,
            isAbuser = false,
            isTor = false,
            isVpn = false,
            isProxy = isProxy,
            isHosting = isHosting,
            hasRiskSignals = hasFlags,
        )

        val rawAs = root.str("as")
        val asn = if (rawAs.startsWith("AS", ignoreCase = true)) {
            rawAs.substringBefore(' ').uppercase()
        } else {
            ""
        }
        // Align with FlClash: prefer specific `org` (e.g. "Cloudflare"), fallback to `isp`, `asname`, `as`
        val orgName = cleanOrgName(
            root.str("org")
                .ifBlank { root.str("isp") }
                .ifBlank { root.str("asname") }
                .ifBlank { rawAs },
        )

        return EgressIpInfo(
            ip = ip,
            countryCode = root.str("countryCode").uppercase(),
            country = root.str("country"),
            city = root.str("city"),
            org = orgName,
            asn = asn,
            ipType = ipType,
            quality = quality,
            isProxyOrVpn = isProxy,
            isDirect = isDirect,
            source = "ip-api.com",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpQuery(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        val ip = root.str("ip").ifBlank { return null }
        val ispObj = root.obj("isp")
        val locObj = root.obj("location")
        val riskObj = root.obj("risk")

        val isMobile = riskObj?.bool("is_mobile") == true
        val isVpn = riskObj?.bool("is_vpn") == true
        val isTor = riskObj?.bool("is_tor") == true
        val isProxy = riskObj?.bool("is_proxy") == true
        val isDatacenter = riskObj?.bool("is_datacenter") == true
        val riskScore = riskObj?.str("risk_score")?.toFloatOrNull()?.takeIf { it in 0f..100f }

        val ipType = when {
            isMobile -> EgressIpType.RESIDENTIAL
            isDatacenter -> EgressIpType.DATACENTER
            riskObj != null -> EgressIpType.RESIDENTIAL
            else -> EgressIpType.UNKNOWN
        }

        val quality = evaluateFraudScoreQuality(
            ipType = ipType,
            fraudScore = riskScore,
            isTor = isTor,
            isVpn = isVpn,
            isProxy = isProxy,
            isHosting = isDatacenter,
            hasRiskSignals = riskObj != null,
        )

        val rawAsn = ispObj?.str("asn").orEmpty()
        val asn = when {
            rawAsn.isBlank() -> ""
            rawAsn.startsWith("AS", ignoreCase = true) -> rawAsn.uppercase()
            else -> "AS$rawAsn"
        }
        val orgName = cleanOrgName(
            ispObj?.str("org").orEmpty().ifBlank { ispObj?.str("isp").orEmpty() },
        )

        return EgressIpInfo(
            ip = ip,
            countryCode = locObj?.str("country_code").orEmpty().uppercase(),
            country = locObj?.str("country").orEmpty(),
            city = locObj?.str("city").orEmpty(),
            org = orgName,
            asn = asn,
            ipType = ipType,
            quality = quality,
            abuserScore = riskScore?.let { it / 100f },
            isProxyOrVpn = isVpn || isProxy || isTor,
            isDirect = isDirect,
            source = "ipquery.io",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpApiIs(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        val ip = root.str("ip").ifBlank { return null }
        val location = root.obj("location")
        val company = root.obj("company")
        val asnObj = root.obj("asn")

        val isDatacenter = root.bool("is_datacenter") == true
        val isVpn = root.bool("is_vpn") == true
        val isProxy = root.bool("is_proxy") == true
        val isTor = root.bool("is_tor") == true
        val isAbuser = root.bool("is_abuser") == true
        val isMobile = root.bool("is_mobile") == true

        val companyType = company?.str("type").orEmpty()
        val asnType = asnObj?.str("type").orEmpty()
        val ipType = classifyType(
            companyType = companyType,
            asnType = asnType,
            isHosting = isDatacenter,
            isMobile = isMobile,
        )

        val abuserScore = parseAbuserScore(company?.str("abuser_score"))
            ?: parseAbuserScore(asnObj?.str("abuser_score"))

        val quality = evaluateQuality(
            ipType = ipType,
            abuserScore = abuserScore,
            isAbuser = isAbuser,
            isTor = isTor,
            isVpn = isVpn,
            isProxy = isProxy,
            isHosting = isDatacenter,
            hasRiskSignals = true,
        )

        val asnNum = asnObj?.int("asn")?.takeIf { it > 0 }?.let { "AS$it" }.orEmpty()
        val orgName = cleanOrgName(
            company?.str("name").orEmpty().ifBlank { asnObj?.str("org").orEmpty() },
        )

        return EgressIpInfo(
            ip = ip,
            countryCode = location?.str("country_code").orEmpty().uppercase(),
            country = location?.str("country").orEmpty(),
            city = location?.str("city").orEmpty(),
            org = orgName,
            asn = asnNum,
            ipType = ipType,
            quality = quality,
            abuserScore = abuserScore,
            isProxyOrVpn = isVpn || isProxy || isTor,
            isDirect = isDirect,
            source = "ipapi.is",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpLocate(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        val ip = root.str("ip").ifBlank { return null }
        val asnObj = root.obj("asn")
        val company = root.obj("company")
        val privacy = root.obj("privacy")

        val isHosting = privacy?.bool("is_hosting") == true
        val isVpn = privacy?.bool("is_vpn") == true
        val isProxy = privacy?.bool("is_proxy") == true
        val isTor = privacy?.bool("is_tor") == true
        val isAbuser = privacy?.bool("is_abuser") == true

        val ipType = classifyType(
            companyType = company?.str("type").orEmpty(),
            asnType = asnObj?.str("type").orEmpty(),
            isHosting = isHosting,
            isMobile = false,
        )

        val quality = evaluateQuality(
            ipType = ipType,
            abuserScore = null,
            isAbuser = isAbuser,
            isTor = isTor,
            isVpn = isVpn,
            isProxy = isProxy,
            isHosting = isHosting,
            hasRiskSignals = privacy != null,
        )

        val rawAsn = asnObj?.str("asn").orEmpty()
        val asnFormatted = when {
            rawAsn.isBlank() -> ""
            rawAsn.startsWith("AS", ignoreCase = true) -> rawAsn.uppercase()
            else -> "AS$rawAsn"
        }
        val orgName = cleanOrgName(
            root.str("org")
                .ifBlank { company?.str("name").orEmpty() }
                .ifBlank { asnObj?.str("name").orEmpty() },
        )

        return EgressIpInfo(
            ip = ip,
            countryCode = root.str("country_code").uppercase(),
            country = root.str("country"),
            city = root.str("city"),
            org = orgName,
            asn = asnFormatted,
            ipType = ipType,
            quality = quality,
            isProxyOrVpn = isVpn || isProxy || isTor,
            isDirect = isDirect,
            source = "iplocate.io",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpPure(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        val ip = root.str("ip").ifBlank { return null }
        val isResidential = root.bool("isResidential")
        val isDataCenter = root.bool("isDataCenter")
        val fraudScore = root.str("fraudScore").toFloatOrNull()?.takeIf { it in 0f..100f }

        val ipType = when {
            isResidential == true -> EgressIpType.RESIDENTIAL
            isDataCenter == true || isResidential == false -> EgressIpType.DATACENTER
            else -> EgressIpType.UNKNOWN
        }
        val quality = evaluateFraudScoreQuality(
            ipType = ipType,
            fraudScore = fraudScore,
            isTor = false,
            isVpn = false,
            isProxy = false,
            isHosting = ipType == EgressIpType.DATACENTER,
            hasRiskSignals = fraudScore != null || isResidential != null,
        )
        val asnNum = root.int("asn")?.takeIf { it > 0 }?.let { "AS$it" }.orEmpty()
        val orgName = cleanOrgName(root.str("asOrganization"))

        return EgressIpInfo(
            ip = ip,
            countryCode = root.str("countryCode").uppercase(),
            country = root.str("country"),
            city = root.str("city"),
            org = orgName,
            asn = asnNum,
            ipType = ipType,
            quality = quality,
            abuserScore = fraudScore?.let { it / 100f },
            isDirect = isDirect,
            source = "my.ippure.com",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpWhoIs(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        if (root.bool("success") == false) return null
        val ip = root.str("ip").ifBlank { return null }
        val conn = root.obj("connection")
        val sec = root.obj("security")

        val isHosting = sec?.bool("hosting") == true
        val isVpn = sec?.bool("vpn") == true
        val isProxy = sec?.bool("proxy") == true
        val isTor = sec?.bool("tor") == true
        val hasSecurity = sec != null

        val ipType = when {
            isHosting -> EgressIpType.DATACENTER
            hasSecurity -> EgressIpType.RESIDENTIAL
            else -> EgressIpType.UNKNOWN
        }
        val quality = evaluateQuality(
            ipType = ipType,
            abuserScore = null,
            isAbuser = false,
            isTor = isTor,
            isVpn = isVpn,
            isProxy = isProxy,
            isHosting = isHosting,
            hasRiskSignals = hasSecurity,
        )

        val asnNum = conn?.int("asn")?.takeIf { it > 0 }?.let { "AS$it" }.orEmpty()
        // Prefer concise `org` over generic `isp` to match FlClash organization names
        val orgName = cleanOrgName(
            conn?.str("org").orEmpty().ifBlank { conn?.str("isp").orEmpty() },
        )

        return EgressIpInfo(
            ip = ip,
            countryCode = root.str("country_code").uppercase(),
            country = root.str("country"),
            city = root.str("city"),
            org = orgName,
            asn = asnNum,
            ipType = ipType,
            quality = quality,
            isProxyOrVpn = isVpn || isProxy || isTor,
            isDirect = isDirect,
            source = "ipwho.is",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpSb(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        val ip = root.str("ip").ifBlank { return null }
        val asnNum = root.int("asn")?.takeIf { it > 0 }?.let { "AS$it" }.orEmpty()
        val orgName = cleanOrgName(
            root.str("organization").ifBlank { root.str("isp") },
        )
        return EgressIpInfo(
            ip = ip,
            countryCode = root.str("country_code").uppercase(),
            country = root.str("country"),
            city = root.str("city"),
            org = orgName,
            asn = asnNum,
            ipType = EgressIpType.UNKNOWN,
            quality = EgressQualityGrade.UNKNOWN,
            isDirect = isDirect,
            source = "api.ip.sb",
            checkedAtMs = nowMs,
        )
    }

    internal fun parseIpInfo(raw: String, isDirect: Boolean, nowMs: Long): EgressIpInfo? {
        val root = parseObj(raw) ?: return null
        val ip = root.str("ip").ifBlank { return null }
        val rawOrg = root.str("org").trim()
        val (asn, orgName) = if (rawOrg.startsWith("AS", ignoreCase = true) && rawOrg.contains(' ')) {
            rawOrg.substringBefore(' ').uppercase() to cleanOrgName(rawOrg.substringAfter(' '))
        } else {
            "" to cleanOrgName(rawOrg)
        }
        return EgressIpInfo(
            ip = ip,
            countryCode = root.str("country").uppercase(),
            country = "",
            city = root.str("city"),
            org = orgName,
            asn = asn,
            ipType = EgressIpType.UNKNOWN,
            quality = EgressQualityGrade.UNKNOWN,
            isDirect = isDirect,
            source = "ipinfo.io",
            checkedAtMs = nowMs,
        )
    }

    internal fun classifyType(
        companyType: String,
        asnType: String,
        isHosting: Boolean,
        isMobile: Boolean,
    ): EgressIpType {
        // Prioritize IP-level companyType over coarse ASN/datacenter flags (avoids FlClash #2990 bug).
        mapTypeToken(companyType)?.let { return it }
        if (isMobile) return EgressIpType.RESIDENTIAL
        mapTypeToken(asnType)?.let { return it }
        return if (isHosting) EgressIpType.DATACENTER else EgressIpType.UNKNOWN
    }

    private fun mapTypeToken(token: String): EgressIpType? = when (token.trim().lowercase()) {
        "isp", "residential", "mobile", "banking" -> EgressIpType.RESIDENTIAL
        "education", "government", "edu" -> EgressIpType.EDUCATION
        "business", "corporate", "commercial" -> EgressIpType.BUSINESS
        "hosting", "datacenter", "cdn" -> EgressIpType.DATACENTER
        else -> null
    }

    internal fun parseAbuserScore(raw: String?): Float? {
        if (raw.isNullOrBlank()) return null
        val match = scoreNumberRegex.find(raw) ?: return null
        val score = match.groupValues[1].toFloatOrNull()?.takeIf { it in 0f..100f } ?: return null
        return if (match.groupValues[2] == "%" || score > 1f) score / 100f else score
    }

    internal fun evaluateQuality(
        ipType: EgressIpType,
        abuserScore: Float?,
        isAbuser: Boolean,
        isTor: Boolean,
        isVpn: Boolean,
        isProxy: Boolean,
        isHosting: Boolean,
        hasRiskSignals: Boolean,
    ): EgressQualityGrade {
        if (!hasRiskSignals && ipType == EgressIpType.UNKNOWN) {
            return EgressQualityGrade.UNKNOWN
        }
        if (isAbuser || isTor || (abuserScore != null && abuserScore >= 0.05f)) {
            return EgressQualityGrade.RISK
        }
        val isCleanNonHosting = ipType == EgressIpType.RESIDENTIAL ||
            ipType == EgressIpType.EDUCATION ||
            ipType == EgressIpType.BUSINESS
        if (isCleanNonHosting && !isVpn && !isProxy && !isHosting && (abuserScore == null || abuserScore <= 0.005f)) {
            return EgressQualityGrade.EXCELLENT
        }
        if (isCleanNonHosting && !isVpn && !isProxy && (abuserScore == null || abuserScore <= 0.02f)) {
            return EgressQualityGrade.GOOD
        }
        if (!isVpn && !isProxy && (abuserScore == null || abuserScore <= 0.01f)) {
            return EgressQualityGrade.GOOD
        }
        return EgressQualityGrade.FAIR
    }

    internal fun evaluateFraudScoreQuality(
        ipType: EgressIpType,
        fraudScore: Float?,
        isTor: Boolean,
        isVpn: Boolean,
        isProxy: Boolean,
        isHosting: Boolean,
        hasRiskSignals: Boolean,
    ): EgressQualityGrade {
        if (!hasRiskSignals && ipType == EgressIpType.UNKNOWN) return EgressQualityGrade.UNKNOWN
        if (isTor || (fraudScore != null && fraudScore >= 60)) return EgressQualityGrade.RISK
        val isCleanNonHosting = ipType == EgressIpType.RESIDENTIAL ||
            ipType == EgressIpType.EDUCATION ||
            ipType == EgressIpType.BUSINESS
        if (isCleanNonHosting && !isVpn && !isProxy && !isHosting && (fraudScore == null || fraudScore <= 10)) {
            return EgressQualityGrade.EXCELLENT
        }
        if (!isVpn && !isProxy && (fraudScore == null || fraudScore <= 30)) {
            return EgressQualityGrade.GOOD
        }
        return EgressQualityGrade.FAIR
    }

    internal fun cleanOrgName(raw: String): String {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return ""
        return leadingAsnRegex.replace(trimmed, "").trim()
    }

    /**
     * Masks sensitive trailing segments of an IPv4 or IPv6 address for default privacy display.
     */
    fun maskIp(ip: String): String {
        val trimmed = ip.trim()
        if (trimmed.isEmpty()) return ""
        val ipv4Parts = trimmed.split('.')
        if (ipv4Parts.size == 4) {
            return "${ipv4Parts[0]}.${ipv4Parts[1]}.*.*"
        }
        val ipv6Parts = trimmed.split(':')
        if (ipv6Parts.size >= 3) {
            return "${ipv6Parts[0]}:${ipv6Parts[1]}:••••"
        }
        return trimmed
    }

    private fun parseObj(raw: String): JsonObject? = runCatching {
        json.parseToJsonElement(raw).jsonObject
    }.getOrNull()

    private fun JsonObject.obj(key: String): JsonObject? =
        (this[key] as? JsonObject)

    private fun JsonObject.str(key: String): String =
        (this[key] as? JsonPrimitive)?.contentOrNull?.trim().orEmpty()

    private fun JsonObject.bool(key: String): Boolean? =
        (this[key] as? JsonPrimitive)?.booleanOrNull

    private fun JsonObject.int(key: String): Int? =
        (this[key] as? JsonPrimitive)?.intOrNull
}
