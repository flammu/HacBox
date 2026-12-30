package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.ui.i18n.StringsEn
import com.hacrubin.hacbox.ui.i18n.StringsZhCn
import com.hacrubin.hacbox.ui.i18n.StringsZhTw
import com.hacrubin.hacbox.ui.screens.formatIpGradeDetailText
import com.hacrubin.hacbox.ui.screens.formatIpMeterText
import com.hacrubin.hacbox.ui.screens.fraudPoints
import com.hacrubin.hacbox.ui.screens.riskPoints
import com.hacrubin.hacbox.ui.screens.scoreText
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class EgressQualityRaceTest {
    private val fast = """{"status":"success","query":"192.0.2.1","hosting":true}"""

    @Test fun realScoresAndMissingScoresAreDistinct() {
        assertNull(EgressIpInspector.parseIpApiCom(fast, true, 0)!!.riskPoints())
        for (v in listOf(0, 8, 100)) {
            val json = """{"ip":"192.0.2.1","risk":{"risk_score":$v}}"""
            assertEquals(v.toString(), scoreText(EgressIpInspector.parseIpQuery(json, false, 0)!!.riskPoints()!!))
        }
        val fractional = """{"ip":"192.0.2.1","risk":{"risk_score":8.25}}"""
        assertEquals("8.25", scoreText(EgressIpInspector.parseIpQuery(fractional, false, 0)!!.riskPoints()!!))
        val raw = """{"ip":"192.0.2.1","company":{"abuser_score":"0.08 (High)"}}"""
        assertEquals("8", scoreText(EgressIpInspector.parseIpApiIs(raw, false, 0)!!.riskPoints()!!))
        assertNull(EgressIpInspector.parseIpApiIs(raw, false, 0)!!.fraudPoints())
        assertEquals("99.88", scoreText(100f - EgressIpInspector.parseAbuserScore("0.0012 (Very Low)")!! * 100))
        assertEquals("1", scoreText(EgressIpInspector.parseAbuserScore("1%")!! * 100))
        for (invalid in listOf("-0.08", "error 8", "101", "unrated")) {
            assertNull(EgressIpInspector.parseAbuserScore(invalid))
        }
        val fallback = EgressIpInspector.parseIpPure("""{"ip":"192.0.2.1","fraudScore":8}""", false, 0)!!
        assertEquals("my.ippure.com", fallback.source)
        assertEquals("8", scoreText(fallback.riskPoints()!!))
    }

    @Test fun inFlightScoreWinsWithoutRetry() = runBlocking {
        val fetches = AtomicInteger()
        val info = EgressIpInspector.inspect(null, outboundFetcher = { url ->
            fetches.incrementAndGet()
            Result.success(when {
                "ip-api.com" in url -> fast
                "ipquery.io" in url -> {
                    Thread.sleep(90)
                    """{"ip":"192.0.2.2","risk":{"risk_score":8}}"""
                }
                else -> "{}"
            })
        }).getOrThrow()
        assertEquals(2, fetches.get())
        assertEquals("ipquery.io", info.source)
        assertEquals("192.0.2.2", info.ip)
        assertEquals("8", scoreText(info.riskPoints()!!))
    }

    @Test fun ipApiIsDoesNotPreemptFraudScoreProvider() = runBlocking {
        val fetches = AtomicInteger()
        val info = EgressIpInspector.inspect(null, outboundFetcher = { url ->
            fetches.incrementAndGet()
            Result.success(when {
                "ipapi.is" in url -> """{"ip":"192.0.2.1","company":{"abuser_score":"0.08 (High)"}}"""
                "my.ippure.com" in url -> {
                    Thread.sleep(90)
                    """{"ip":"192.0.2.3","fraudScore":12,"isResidential":true}"""
                }
                else -> "{}"
            })
        }).getOrThrow()
        assertEquals(2, fetches.get())
        assertEquals("my.ippure.com", info.source)
        assertEquals("12", scoreText(info.fraudPoints()!!))
    }

    @Test fun onlyAllFailedPrimariesStartFallback() = runBlocking {
        val primaries = AtomicInteger()
        val info = EgressIpInspector.inspect(null, outboundFetcher = { url ->
            val body = when {
                "ip.sb" in url -> """{"ip":"192.0.2.2","country_code":"SG"}"""
                "ipwho.is" in url || "ipinfo.io" in url -> "{}"
                else -> {
                    primaries.incrementAndGet()
                    "{}"
                }
            }
            Result.success(body)
        }).getOrThrow()
        assertEquals(5, primaries.get())
        assertEquals("api.ip.sb", info.source)
        assertEquals("192.0.2.2", info.ip)
    }

    @Test fun slowBlockingSourceCannotDelayTheFirstResultPastStage1Timeout() = runBlocking {
        val release = CountDownLatch(1)
        try {
            val start = System.nanoTime()
            val info = EgressIpInspector.inspect(
                proxyPort = null,
                stage1TimeoutMs = 250L,
                outboundFetcher = { url ->
                    if ("ipquery.io" in url) release.await(3, TimeUnit.SECONDS)
                    Result.success(if ("ip-api.com" in url) fast else "{}")
                },
            ).getOrThrow()
            val elapsed = TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - start)
            assertTrue("elapsed $elapsed ms", elapsed in 200..1500)
            assertEquals("ip-api.com", info.source)
            assertNull(info.riskPoints())
        } finally {
            release.countDown()
        }
    }

    @Test fun ipv6UnscoredIpPureWaitsForIpQueryToWinStage1() = runBlocking {
        val stage2Hits = AtomicInteger()
        val info = EgressIpInspector.inspect(
            proxyPort = null,
            stage1TimeoutMs = 600L,
            outboundFetcher = { url ->
                Result.success(when {
                    "my.ippure.com" in url -> """{"ip":"2001:db8::1","countryCode":"US","asOrganization":"Example Net"}"""
                    "ipquery.io" in url -> {
                        Thread.sleep(100)
                        """{"ip":"192.0.2.9","risk":{"risk_score":15,"is_datacenter":false}}"""
                    }
                    else -> {
                        stage2Hits.incrementAndGet()
                        fast
                    }
                })
            },
        ).getOrThrow()
        assertEquals(0, stage2Hits.get())
        assertEquals("ipquery.io", info.source)
        assertEquals("192.0.2.9", info.ip)
        assertEquals("15", scoreText(info.riskPoints()!!))
    }

    @Test fun ipv6UnscoredIpPureFallsBackToStage2RichProviderWhenIpQueryFails() = runBlocking {
        val stage3Hits = AtomicInteger()
        val info = EgressIpInspector.inspect(
            proxyPort = null,
            stage1TimeoutMs = 400L,
            outboundFetcher = { url ->
                Result.success(when {
                    "my.ippure.com" in url -> """{"ip":"2001:db8::1","countryCode":"US","asOrganization":"Example Net"}"""
                    "ipquery.io" in url -> "{}"
                    "ip-api.com" in url -> fast
                    "ipwho.is" in url || "ip.sb" in url || "ipinfo.io" in url -> {
                        stage3Hits.incrementAndGet()
                        "{}"
                    }
                    else -> "{}"
                })
            },
        ).getOrThrow()
        assertEquals(0, stage3Hits.get())
        assertEquals("ip-api.com", info.source)
        assertEquals(EgressIpType.DATACENTER, info.ipType)
        assertNotEquals(EgressQualityGrade.UNKNOWN, info.quality)
    }

    @Test fun ipv6UnscoredIpPureBackupReturnedWithoutStage3WhenStage2Fails() = runBlocking {
        val stage3Hits = AtomicInteger()
        val info = EgressIpInspector.inspect(
            proxyPort = null,
            stage1TimeoutMs = 400L,
            outboundFetcher = { url ->
                Result.success(when {
                    "my.ippure.com" in url -> """{"ip":"2001:db8::99","countryCode":"JP","asOrganization":"IPv6 Net"}"""
                    "ipwho.is" in url || "ip.sb" in url || "ipinfo.io" in url -> {
                        stage3Hits.incrementAndGet()
                        """{"ip":"192.0.2.99","country_code":"SG"}"""
                    }
                    else -> "{}"
                })
            },
        ).getOrThrow()
        assertEquals(0, stage3Hits.get())
        assertEquals("my.ippure.com", info.source)
        assertEquals("2001:db8::99", info.ip)
        assertEquals(EgressQualityGrade.UNKNOWN, info.quality)
    }

    @Test fun ipMeterAndDetailFollowSchemeARawRiskWithoutMiddleDots() {
        // Datacenter IP with risk_score=0 -> GOOD + raw 0% (not inverted 100%)
        val dcInfo = EgressIpInspector.parseIpQuery(
            """{"ip":"192.0.2.10","isp":{"org":"Example Cloud"},"risk":{"risk_score":0,"is_datacenter":true}}""",
            false,
            0,
        )!!
        assertEquals(EgressQualityGrade.GOOD, dcInfo.quality)
        assertEquals("良好 风险 0%", formatIpMeterText(dcInfo.quality, dcInfo.fraudPoints(), StringsZhCn))
        assertEquals("良好 (风险 0/100)", formatIpGradeDetailText(dcInfo.quality, dcInfo.fraudPoints(), StringsZhCn))
        assertEquals("良好 風險 0%", formatIpMeterText(dcInfo.quality, dcInfo.fraudPoints(), StringsZhTw))
        assertEquals("良好 (風險 0/100)", formatIpGradeDetailText(dcInfo.quality, dcInfo.fraudPoints(), StringsZhTw))
        assertEquals("Good Risk 0%", formatIpMeterText(dcInfo.quality, dcInfo.fraudPoints(), StringsEn))
        assertEquals("Good (Risk 0/100)", formatIpGradeDetailText(dcInfo.quality, dcInfo.fraudPoints(), StringsEn))

        // EXCELLENT and FAIR tiers keep single-space "<grade> <riskWord> <risk>%"
        assertEquals("极佳 风险 0%", formatIpMeterText(EgressQualityGrade.EXCELLENT, 0f, StringsZhCn))
        assertEquals("極佳 風險 0%", formatIpMeterText(EgressQualityGrade.EXCELLENT, 0f, StringsZhTw))
        assertEquals("Clean Risk 0%", formatIpMeterText(EgressQualityGrade.EXCELLENT, 0f, StringsEn))
        assertEquals("一般 风险 45%", formatIpMeterText(EgressQualityGrade.FAIR, 45f, StringsZhCn))
        assertEquals("一般 風險 45%", formatIpMeterText(EgressQualityGrade.FAIR, 45f, StringsZhTw))
        assertEquals("Fair Risk 45%", formatIpMeterText(EgressQualityGrade.FAIR, 45f, StringsEn))
        assertEquals("良好 风险 8.25%", formatIpMeterText(EgressQualityGrade.GOOD, 8.25f, StringsZhCn))

        // RISK tier uses "高风险"/"高風險"/"Risky" and omits redundant riskWord in meter
        assertEquals("高风险 78%", formatIpMeterText(EgressQualityGrade.RISK, 78f, StringsZhCn))
        assertEquals("高风险 (风险 78/100)", formatIpGradeDetailText(EgressQualityGrade.RISK, 78f, StringsZhCn))
        assertEquals("高風險 78%", formatIpMeterText(EgressQualityGrade.RISK, 78f, StringsZhTw))
        assertEquals("高風險 (風險 78/100)", formatIpGradeDetailText(EgressQualityGrade.RISK, 78f, StringsZhTw))
        assertEquals("Risky 78%", formatIpMeterText(EgressQualityGrade.RISK, 78f, StringsEn))
        assertEquals("Risky (Risk 78/100)", formatIpGradeDetailText(EgressQualityGrade.RISK, 78f, StringsEn))

        // ipapi.is has no fraud score percentage -> grade only, never fabricates "%"
        val ipApiIs = EgressIpInspector.parseIpApiIs(
            """{"ip":"192.0.2.1","is_datacenter":true,"company":{"abuser_score":"0.005 (Low)"}}""",
            false,
            0,
        )!!
        assertNull(ipApiIs.fraudPoints())
        val meterNoPct = formatIpMeterText(ipApiIs.quality, ipApiIs.fraudPoints(), StringsZhCn)
        assertFalse("ipapi.is meter must not contain %: $meterNoPct", '%' in meterNoPct)
        assertEquals("良好", meterNoPct)
        assertEquals("良好", formatIpGradeDetailText(ipApiIs.quality, ipApiIs.fraudPoints(), StringsZhCn))

        // Strictly zero middle dots in any tier or locale
        val allStrings = listOf(StringsZhCn, StringsZhTw, StringsEn)
        val allGrades = listOf(
            EgressQualityGrade.EXCELLENT,
            EgressQualityGrade.GOOD,
            EgressQualityGrade.FAIR,
            EgressQualityGrade.RISK,
            EgressQualityGrade.UNKNOWN,
        )
        for (s in allStrings) {
            for (g in allGrades) {
                for (r in listOf(null, 0f, 45f, 78f)) {
                    assertFalse('·' in formatIpMeterText(g, r, s))
                    assertFalse('·' in formatIpGradeDetailText(g, r, s))
                }
            }
        }
    }
}
