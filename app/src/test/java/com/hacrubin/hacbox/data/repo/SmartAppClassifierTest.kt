package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.ui.screens.parsePackageNamesClipboard
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SmartAppClassifierTest {

    private val sampleApps = listOf(
        // Self package — must NEVER appear in any preset
        SmartAppInput("com.hacrubin.hacbox", "HacBox", isSystem = false, hasInternet = true, installerPackage = null),
        // Non-internet app — must be skipped
        SmartAppInput("com.tencent.offlineplugin", "腾讯离线插件", isSystem = false, hasInternet = false, installerPackage = "com.xiaomi.market"),
        // Overseas Guard apps (even if installed via domestic OEM store or with Chinese label!)
        SmartAppInput("com.google.android.youtube", "油管", isSystem = false, hasInternet = true, installerPackage = "com.xiaomi.market"),
        SmartAppInput("com.android.vending", "Google Play 商店", isSystem = true, hasInternet = true, installerPackage = null),
        SmartAppInput("com.android.chrome", "Chrome", isSystem = false, hasInternet = true, installerPackage = "com.huawei.appmarket"),
        SmartAppInput("com.google.android.webview", "Android System WebView", isSystem = true, hasInternet = true, installerPackage = null),
        SmartAppInput("com.google.android.captiveportallogin", "CaptivePortalLogin", isSystem = true, hasInternet = true, installerPackage = null),
        SmartAppInput("com.android.captiveportallogin", "CaptivePortalLogin", isSystem = true, hasInternet = true, installerPackage = null),
        SmartAppInput("org.telegram.messenger", "电报", isSystem = false, hasInternet = true, installerPackage = "com.huawei.appmarket"),
        SmartAppInput("com.openai.chatgpt", "ChatGPT", isSystem = false, hasInternet = true, installerPackage = "com.heytap.market"),
        SmartAppInput("com.ss.android.ugc.trill", "TikTok", isSystem = false, hasInternet = true, installerPackage = "com.android.vending"),
        // CN Tier 1 corporate / .cn apps (including one installed from Play Store)
        SmartAppInput("com.tencent.mm", "WeChat", isSystem = false, hasInternet = true, installerPackage = "com.android.vending"),
        SmartAppInput("com.eg.android.AlipayGphone", "支付宝", isSystem = false, hasInternet = true, installerPackage = "com.android.vending"),
        SmartAppInput("com.ss.android.ugc.aweme", "抖音", isSystem = false, hasInternet = true, installerPackage = "com.xiaomi.market"),
        SmartAppInput("com.xingin.xhs", "小红书", isSystem = false, hasInternet = true, installerPackage = "com.heytap.market"),
        SmartAppInput("tv.danmaku.bili", "哔哩哔哩", isSystem = false, hasInternet = true, installerPackage = "com.coolapk.market"),
        SmartAppInput("cn.gov.tax.its", "个人所得税", isSystem = false, hasInternet = true, installerPackage = null),
        SmartAppInput("com.MobileTicket", "铁路12306", isSystem = false, hasInternet = true, installerPackage = "com.huawei.appmarket"),
        // CN OEM user vs system apps
        SmartAppInput("com.xiaomi.shop", "小米商城", isSystem = false, hasInternet = true, installerPackage = "com.xiaomi.market"),
        SmartAppInput("com.miui.weather2", "天气", isSystem = true, hasInternet = true, installerPackage = null),
        SmartAppInput("com.huawei.hwid", "HMS Core", isSystem = true, hasInternet = true, installerPackage = null),
        // CN Tier 2 domestic app store attribution (unknown regional app)
        SmartAppInput("com.regional.transit.app", "MetroGo", isSystem = false, hasInternet = true, installerPackage = "com.bbk.appstore"),
        // Samsung Galaxy Store must NOT trigger CN Tier 2
        SmartAppInput("com.global.samsung.demo", "Galaxy Demo", isSystem = false, hasInternet = true, installerPackage = "com.sec.android.app.samsungapps"),
        // Play-installed Chinese-localized global app must NOT trigger CN Tier 3
        SmartAppInput("com.global.notes.app", "云端笔记", isSystem = false, hasInternet = true, installerPackage = "com.android.vending"),
        // Sideloaded regional Chinese app triggers CN Tier 3
        SmartAppInput("com.local.campus.card", "校园一卡通", isSystem = false, hasInternet = true, installerPackage = null),
        // Sideloaded Japanese app with Kana + Kanji must NOT trigger CN Tier 3
        SmartAppInput("jp.co.example.game", "東京クエスト", isSystem = false, hasInternet = true, installerPackage = null),
    )

    @Test
    fun bypassChinaUserRespectsOverseasGuardPlayStoreAndExcludesSystemAndSelf() {
        val matches = SmartAppClassifier.classify(sampleApps, SmartAppPreset.BYPASS_CHINA_USER)
        val byPkg = matches.associateBy { it.packageName }

        // Must never include self or offline app
        assertFalse("com.hacrubin.hacbox" in byPkg)
        assertFalse("com.tencent.offlineplugin" in byPkg)

        // Hard Overseas Guard apps NEVER marked China (even via OEM stores / Chinese labels / TikTok intl)
        for (overseas in listOf(
            "com.google.android.youtube",
            "com.android.vending",
            "com.android.chrome",
            "org.telegram.messenger",
            "com.openai.chatgpt",
            "com.ss.android.ugc.trill",
        )) {
            assertFalse("Overseas app $overseas falsely marked China", overseas in byPkg)
        }

        // CN Tier 1 corporate / .cn apps matched regardless of Google Play installer
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["com.tencent.mm"]?.reason)
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["com.eg.android.AlipayGphone"]?.reason)
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["com.ss.android.ugc.aweme"]?.reason)
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["com.xingin.xhs"]?.reason)
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["tv.danmaku.bili"]?.reason)
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["cn.gov.tax.its"]?.reason)
        assertEquals(SmartMatchReason.CN_PREFIX, byPkg["com.MobileTicket"]?.reason)

        // User-space CN OEM app included, system CN OEM apps excluded in BYPASS_CHINA_USER
        assertEquals(SmartMatchReason.CN_OEM, byPkg["com.xiaomi.shop"]?.reason)
        assertFalse("com.miui.weather2" in byPkg)
        assertFalse("com.huawei.hwid" in byPkg)

        // Captive portal login packages included in bypass preset
        assertEquals(SmartMatchReason.CAPTIVE_PORTAL, byPkg["com.android.captiveportallogin"]?.reason)
        assertEquals(SmartMatchReason.CAPTIVE_PORTAL, byPkg["com.google.android.captiveportallogin"]?.reason)

        // Tier 2 domestic store catches unknown regional app; Samsung Galaxy Store excluded
        assertEquals(SmartMatchReason.CN_STORE, byPkg["com.regional.transit.app"]?.reason)
        assertFalse("com.global.samsung.demo" in byPkg)

        // Tier 3 CJK label catches sideloaded CN app, NOT Play Store localized app or Japanese app
        assertEquals(SmartMatchReason.CN_LABEL, byPkg["com.local.campus.card"]?.reason)
        assertFalse("com.global.notes.app" in byPkg)
        assertFalse("jp.co.example.game" in byPkg)
    }

    @Test
    fun bypassChinaAllIncludesCnOemSystemAppsWithoutBreakingGuards() {
        val matches = SmartAppClassifier.classify(sampleApps, SmartAppPreset.BYPASS_CHINA_ALL)
        val byPkg = matches.associateBy { it.packageName }

        assertEquals(SmartMatchReason.CN_OEM, byPkg["com.miui.weather2"]?.reason)
        assertEquals(SmartMatchReason.CN_OEM, byPkg["com.huawei.hwid"]?.reason)
        assertFalse("com.google.android.youtube" in byPkg)
        assertFalse("com.android.vending" in byPkg)
        assertFalse("com.hacrubin.hacbox" in byPkg)
    }

    @Test
    fun proxyOverseasIncludesGuardsAndPlayNonCnExcludesCnTier1AndWebview() {
        val matches = SmartAppClassifier.classify(sampleApps, SmartAppPreset.PROXY_OVERSEAS)
        val byPkg = matches.associateBy { it.packageName }

        assertEquals(SmartMatchReason.GOOGLE_SERVICE, byPkg["com.google.android.youtube"]?.reason)
        assertEquals(SmartMatchReason.GOOGLE_SERVICE, byPkg["com.android.vending"]?.reason)
        assertEquals(SmartMatchReason.GOOGLE_SERVICE, byPkg["com.android.chrome"]?.reason)
        assertEquals(SmartMatchReason.OVERSEAS_GUARD, byPkg["org.telegram.messenger"]?.reason)
        assertEquals(SmartMatchReason.OVERSEAS_GUARD, byPkg["com.openai.chatgpt"]?.reason)
        assertEquals(SmartMatchReason.OVERSEAS_GUARD, byPkg["com.ss.android.ugc.trill"]?.reason)
        assertEquals(SmartMatchReason.PLAY_STORE, byPkg["com.global.notes.app"]?.reason)

        // Play-installed WeChat/Alipay must NOT be proxied as overseas
        assertFalse("com.tencent.mm" in byPkg)
        assertFalse("com.eg.android.AlipayGphone" in byPkg)
        // WebView & CaptivePortal excluded
        assertFalse("com.google.android.webview" in byPkg)
        assertFalse("com.google.android.captiveportallogin" in byPkg)
        assertFalse("com.hacrubin.hacbox" in byPkg)
    }

    @Test
    fun proxyGoogleOnlyMatchesGoogleServicesExcludingWebviewAndCaptive() {
        val matches = SmartAppClassifier.classify(sampleApps, SmartAppPreset.PROXY_GOOGLE_ONLY)
        val pkgs = matches.map { it.packageName }.toSet()

        assertEquals(
            setOf("com.google.android.youtube", "com.android.vending", "com.android.chrome"),
            pkgs,
        )
    }

    @Test
    fun modePresetsAndPerformanceBudgetUnder50msFor600Apps() {
        assertEquals(
            listOf(SmartAppPreset.BYPASS_CHINA_USER, SmartAppPreset.BYPASS_CHINA_ALL),
            SmartAppClassifier.presetsForMode(bypassMode = true),
        )
        assertEquals(
            listOf(SmartAppPreset.PROXY_OVERSEAS, SmartAppPreset.PROXY_GOOGLE_ONLY),
            SmartAppClassifier.presetsForMode(bypassMode = false),
        )

        val largeList = (1..600).map { i ->
            SmartAppInput(
                packageName = "com.vendor$i.app$i",
                label = if (i % 3 == 0) "测试应用 $i" else "Sample App $i",
                isSystem = i % 4 == 0,
                hasInternet = true,
                installerPackage = if (i % 5 == 0) "com.xiaomi.market" else "com.android.vending",
            )
        }
        // Warm up JIT once, then measure
        SmartAppClassifier.classify(largeList, SmartAppPreset.BYPASS_CHINA_USER)
        val startNs = System.nanoTime()
        val result = SmartAppClassifier.classify(largeList, SmartAppPreset.BYPASS_CHINA_USER)
        val elapsedMs = (System.nanoTime() - startNs) / 1_000_000L
        assertTrue("Expected matches in synthetic corpus", result.isNotEmpty())
        assertTrue("Classification took ${elapsedMs}ms (budget < 50ms)", elapsedMs < 50L)
    }

    @Test
    fun clipboardPackageParserFiltersInvalidLinesAndExcludesSelf() {
        val raw = """
            com.tencent.mm
            com.eg.android.AlipayGphone, org.telegram.messenger
            not a package
            com.hacrubin.hacbox
            #comment
            com.google.android.youtube;
        """.trimIndent()
        assertEquals(
            setOf("com.tencent.mm", "com.eg.android.AlipayGphone", "org.telegram.messenger", "com.google.android.youtube"),
            parsePackageNamesClipboard(raw, "com.hacrubin.hacbox"),
        )
    }
}
