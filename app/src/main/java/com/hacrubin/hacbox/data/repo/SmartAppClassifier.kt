package com.hacrubin.hacbox.data.repo

enum class SmartAppPreset {
    BYPASS_CHINA_USER,
    BYPASS_CHINA_ALL,
    PROXY_OVERSEAS,
    PROXY_GOOGLE_ONLY,
}

enum class SmartMatchReason {
    CN_PREFIX,
    CN_OEM,
    CN_STORE,
    CN_LABEL,
    CAPTIVE_PORTAL,
    OVERSEAS_GUARD,
    PLAY_STORE,
    GOOGLE_SERVICE,
}

data class SmartAppInput(
    val packageName: String,
    val label: String,
    val isSystem: Boolean,
    val hasInternet: Boolean = true,
    val installerPackage: String? = null,
)

data class SmartAppMatch(
    val packageName: String,
    val label: String,
    val isSystem: Boolean,
    val reason: SmartMatchReason,
)

/**
 * Pure-Kotlin (<50ms for 500+ apps) multi-signal per-app proxy classifier.
 * Zero APK/DEX/ZIP I/O and zero network requests.
 *
 * 4-tier classification order:
 *  1. Hard Overseas Guard (~35 prefixes including Google/Telegram/WhatsApp/X/Meta/Discord/AI/etc.):
 *     NEVER marked China even if sideloaded, installed from a domestic OEM store, or localized in Chinese.
 *  2. CN Tier 1: ~65 domestic corporate/bank/travel/game/OEM prefixes + `.cn` reverse-DNS TLDs.
 *  3. CN Tier 2: domestic app-store attribution (`installerPackage` in Oppo/HeyTap, Huawei, Honor,
 *     Xiaomi, Vivo/BBK, Meizu, Lenovo, Tencent MyApp, CoolApk, Wandoujia, Baidu, 360).
 *     Explicitly excludes Google Play (`com.android.vending`) and Samsung Galaxy Store.
 *  4. CN Tier 3: CJK Han label tie-breaker ONLY when `installerPackage != "com.android.vending"`,
 *     label has no Japanese Kana, and package is not in Hard Overseas Guard.
 */
object SmartAppClassifier {
    const val DEFAULT_SELF_PACKAGE = "com.hacrubin.hacbox"
    const val GOOGLE_PLAY_INSTALLER = "com.android.vending"

    private val CAPTIVE_PORTAL_PACKAGES = setOf(
        "com.android.captiveportallogin",
        "com.google.android.captiveportallogin",
    )

    private val GOOGLE_PROXY_EXCLUDED = setOf(
        "com.google.android.webview",
        "com.google.android.captiveportallogin",
    )

    // Tier 0: Hard Overseas / Never-CN Guard (normalized lowercase).
    // Checked BEFORE CN Tier 1/2/3 so global apps (including international TikTok
    // `com.ss.android.ugc.trill` and Play-localized apps) are never falsely marked China.
    private val OVERSEAS_GUARD_EXACT = setOf(
        "com.android.vending",
        "com.android.chrome",
        "com.whatsapp",
        "com.whatsapp.w4b",
        "com.discord",
        "com.instagram.android",
        "com.facebook.katana",
        "com.facebook.orca",
        "com.facebook.lite",
        "com.twitter.android",
        "com.zhiliaoapp.musically",
        "com.ss.android.ugc.trill",
        "notion.id",
        "md.obsidian",
        "com.duolingo",
        "com.evernote",
        "com.slack",
        "org.thoughtcrime.securesms",
        "com.kakao.talk",
    )

    private val OVERSEAS_GUARD_PREFIXES = listOf(
        "com.google.",
        "com.android.vending.",
        "com.android.chrome.",
        "org.telegram.",
        "com.whatsapp.",
        "com.twitter.",
        "com.facebook.",
        "com.instagram.",
        "com.threads.",
        "com.discord.",
        "com.openai.",
        "com.anthropic.",
        "com.perplexity.",
        "com.github.",
        "com.microsoft.",
        "com.apple.",
        "com.spotify.",
        "com.netflix.",
        "com.zhiliaoapp.musically.",
        "com.ss.android.ugc.trill.",
        "com.reddit.",
        "com.snapchat.",
        "jp.naver.line.",
        "com.pinterest.",
        "com.linkedin.",
        "com.tumblr.",
        "com.quora.",
        "com.dropbox.",
        "com.figma.",
        "tv.twitch.",
        "com.disney.",
        "com.amazon.avod.",
        "com.hulu.",
        "com.soundcloud.",
        "com.vimeo.",
        "com.nytimes.",
        "com.bbc.",
        "org.mozilla.",
        "com.brave.",
        "com.opera.",
        "com.vivaldi.",
        "com.duckduckgo.",
        "app.revanced.",
        "com.cloudflare.",
        "com.proton.",
        "ch.protonmail.",
        "me.proton.",
        "com.bitwarden.",
        "com.x8bit.bitwarden",
        "com.onepassword.",
    )

    // Tier 1A: Domestic corporate / bank / travel / media / game prefixes (normalized lowercase).
    private val CN_CORPORATE_EXACT = setOf(
        "com.eg.android.alipaygphone",
        "com.xunmeng.pinduoduo",
        "com.xingin.xhs",
        "tv.danmaku.bili",
        "com.smile.gifmaker",
        "com.mobileticket",
        "com.ucmobile",
        "com.ele.me",
        "me.ele",
        "com.sf.activity",
        "com.achievo.vipshop",
        "com.hpbr.bosszhipin",
        "com.greenpoint.android.mc10086",
        "com.ct.client",
        "com.tmri.app.main",
        "com.dragon.read",
        "com.lemon.lv",
        "com.larus.nova",
        "com.gotokeep",
    )

    private val CN_CORPORATE_PREFIXES = listOf(
        "com.tencent.",
        "com.alibaba.",
        "com.alipay.",
        "com.eg.android.alipaygphone",
        "com.taobao.",
        "com.tmall.",
        "com.antgroup.",
        "com.cainiao.",
        "com.autonavi.",
        "com.amap.",
        "com.youku.",
        "com.ucmobile.",
        "com.quark.",
        "com.ele.me.",
        "me.ele.",
        "com.alimama.",
        "com.baidu.",
        "com.bytedance.",
        "com.ss.android.",
        "com.dragon.read.",
        "com.lemon.lv.",
        "com.larus.nova.",
        "com.sina.",
        "com.weibo.",
        "com.netease.",
        "com.jd.",
        "com.jingdong.",
        "com.xunmeng.",
        "com.meituan.",
        "com.sankuai.",
        "com.dianping.",
        "com.ctrip.",
        "com.qunar.",
        "com.sdu.didi.",
        "com.didi.",
        "com.umetrip.",
        "com.mafengwo.",
        "com.hellobike.",
        "com.xingin.",
        "tv.danmaku.",
        "com.bilibili.",
        "com.zhihu.",
        "com.kuaishou.",
        "com.smile.gifmaker.",
        "com.douban.",
        "com.iqiyi.",
        "com.qiyi.",
        "com.hunantv.",
        "com.mgtv.",
        "com.kugou.",
        "com.kuwo.",
        "com.ximalaya.",
        "com.huya.",
        "air.tv.douyu.",
        "com.sohu.",
        "com.ifeng.",
        "com.chaoxing.",
        "com.unionpay.",
        "com.icbc",
        "com.chinamworld.",
        "com.cmbchina.",
        "com.bankcomm.",
        "com.abchina.",
        "com.boc.",
        "com.psbc.",
        "com.spdb.",
        "com.pingan.",
        "com.cib.",
        "com.ecitic.",
        "com.cebbank.",
        "com.hxb.",
        "com.eastmoney.",
        "com.hexin.",
        "com.sinovatech.",
        "com.chinaunicom.",
        "com.kingsoft.",
        "com.iflytek.",
        "com.mihoyo.",
        "com.hypergryph.",
        "com.kurogame.",
        "com.lilithgame.",
        "com.papegames.",
        "com.suning.",
        "com.wuba.",
        "com.anjuke.",
        "com.lianjia.",
        "com.ke.",
        "com.zhaopin.",
        "com.zuoyebang.",
        "com.fenbi.",
        "com.sogou.",
        "com.moji.",
        "com.tmri.app.",
        "com.cn.",
    )

    // Tier 1B: Domestic OEM ecosystem prefixes (normalized lowercase).
    private val CN_OEM_PREFIXES = listOf(
        "com.huawei.",
        "com.hihonor.",
        "com.honor.",
        "com.xiaomi.",
        "com.miui.",
        "com.mi.",
        "com.oppo.",
        "com.coloros.",
        "com.oplus.",
        "com.heytap.",
        "com.oneplus.",
        "com.nearme.",
        "com.vivo.",
        "com.bbk.",
        "com.iqoo.",
        "com.meizu.",
        "com.flyme.",
        "cn.nubia.",
        "com.lenovo.",
        "com.zui.",
        "com.smartisan.",
    )

    // Tier 2: Domestic app-store installers ONLY (excludes Google Play & Samsung Galaxy Store).
    private val CN_DOMESTIC_STORES = setOf(
        "com.heytap.market",
        "com.oppo.market",
        "com.oplus.market",
        "com.nearme.gamecenter",
        "com.huawei.appmarket",
        "com.hihonor.appmarket",
        "com.honor.appmarket",
        "com.xiaomi.market",
        "com.xiaomi.mipicks",
        "com.bbk.appstore",
        "com.vivo.appstore",
        "com.meizu.mstore",
        "com.lenovo.leos.appstore",
        "com.tencent.android.qqdownloader",
        "com.coolapk.market",
        "com.wandoujia.phoenix2",
        "com.baidu.appsearch",
        "com.qihoo.appstore",
        "com.pp.assistant",
        "com.sogou.androidtool",
    )

    fun presetsForMode(bypassMode: Boolean): List<SmartAppPreset> = if (bypassMode) {
        listOf(SmartAppPreset.BYPASS_CHINA_USER, SmartAppPreset.BYPASS_CHINA_ALL)
    } else {
        listOf(SmartAppPreset.PROXY_OVERSEAS, SmartAppPreset.PROXY_GOOGLE_ONLY)
    }

    fun isOverseasGuarded(packageName: String): Boolean {
        val pkg = packageName.trim().lowercase()
        if (pkg.isEmpty() || pkg in GOOGLE_PROXY_EXCLUDED) return false
        if (pkg in OVERSEAS_GUARD_EXACT) return true
        return OVERSEAS_GUARD_PREFIXES.any { pkg.startsWith(it) }
    }

    fun isGoogleService(packageName: String): Boolean {
        val pkg = packageName.trim().lowercase()
        if (pkg.isEmpty() || pkg in GOOGLE_PROXY_EXCLUDED) return false
        return pkg == GOOGLE_PLAY_INSTALLER ||
            pkg == "com.android.chrome" ||
            pkg.startsWith("com.google.")
    }

    fun isCnCorporateOrTld(packageName: String): Boolean {
        val pkg = packageName.trim().lowercase()
        if (pkg.isEmpty()) return false
        if (pkg.startsWith("cn.") || pkg.endsWith(".cn")) return true
        if (pkg in CN_CORPORATE_EXACT) return true
        return CN_CORPORATE_PREFIXES.any { pkg.startsWith(it) }
    }

    fun isCnOem(packageName: String): Boolean {
        val pkg = packageName.trim().lowercase()
        if (pkg.isEmpty()) return false
        return CN_OEM_PREFIXES.any { pkg.startsWith(it) }
    }

    fun isDomesticStoreInstaller(installerPackage: String?): Boolean {
        val installer = installerPackage?.trim()?.lowercase().orEmpty()
        return installer.isNotEmpty() && installer in CN_DOMESTIC_STORES
    }

    fun isGooglePlayInstaller(installerPackage: String?): Boolean =
        installerPackage?.trim()?.equals(GOOGLE_PLAY_INSTALLER, ignoreCase = true) == true

    fun hasChineseHanWithoutJapaneseKana(label: String): Boolean {
        var hasHan = false
        var i = 0
        while (i < label.length) {
            val cp = label.codePointAt(i)
            when (Character.UnicodeScript.of(cp)) {
                Character.UnicodeScript.HIRAGANA,
                Character.UnicodeScript.KATAKANA,
                -> return false
                Character.UnicodeScript.HAN -> hasHan = true
                else -> Unit
            }
            i += Character.charCount(cp)
        }
        return hasHan
    }

    fun classify(
        apps: List<SmartAppInput>,
        preset: SmartAppPreset,
        selfPackageName: String = DEFAULT_SELF_PACKAGE,
    ): List<SmartAppMatch> {
        val selfLower = selfPackageName.trim().lowercase()
        val matches = ArrayList<SmartAppMatch>()
        for (app in apps) {
            val pkg = app.packageName.trim()
            if (pkg.isEmpty()) continue
            val pkgLower = pkg.lowercase()
            if (pkgLower == selfLower) continue
            if (!app.hasInternet) continue

            val reason = matchReason(app, pkgLower, preset) ?: continue
            matches.add(
                SmartAppMatch(
                    packageName = pkg,
                    label = app.label.ifBlank { pkg },
                    isSystem = app.isSystem,
                    reason = reason,
                ),
            )
        }
        matches.sortWith(compareBy<SmartAppMatch> { it.label.lowercase() }.thenBy { it.packageName.lowercase() })
        return matches
    }

    private fun matchReason(
        app: SmartAppInput,
        pkgLower: String,
        preset: SmartAppPreset,
    ): SmartMatchReason? {
        return when (preset) {
            SmartAppPreset.BYPASS_CHINA_USER -> classifyChina(app, pkgLower, includeSystemOem = false)
            SmartAppPreset.BYPASS_CHINA_ALL -> classifyChina(app, pkgLower, includeSystemOem = true)
            SmartAppPreset.PROXY_OVERSEAS -> classifyOverseas(app, pkgLower)
            SmartAppPreset.PROXY_GOOGLE_ONLY -> {
                if (isGoogleService(pkgLower)) SmartMatchReason.GOOGLE_SERVICE else null
            }
        }
    }

    private fun classifyChina(
        app: SmartAppInput,
        pkgLower: String,
        includeSystemOem: Boolean,
    ): SmartMatchReason? {
        if (pkgLower in CAPTIVE_PORTAL_PACKAGES) {
            return SmartMatchReason.CAPTIVE_PORTAL
        }
        // Tier 0: Hard Overseas Guard ALWAYS blocks CN classification.
        if (isOverseasGuarded(pkgLower)) {
            return null
        }
        // Tier 1: Domestic corporate/bank/travel/game/.cn or CN OEM prefixes.
        if (isCnCorporateOrTld(pkgLower)) {
            return if (!app.isSystem || includeSystemOem) SmartMatchReason.CN_PREFIX else null
        }
        if (isCnOem(pkgLower)) {
            return if (!app.isSystem || includeSystemOem) SmartMatchReason.CN_OEM else null
        }
        if (app.isSystem) {
            return null
        }
        // Tier 2: Domestic app-store attribution (never triggers for Google Play or Samsung Galaxy Store).
        if (isDomesticStoreInstaller(app.installerPackage)) {
            return SmartMatchReason.CN_STORE
        }
        // Tier 3: CJK Han label tie-breaker ONLY when installer != Google Play and not Overseas Guarded.
        if (!isGooglePlayInstaller(app.installerPackage) && hasChineseHanWithoutJapaneseKana(app.label)) {
            return SmartMatchReason.CN_LABEL
        }
        return null
    }

    private fun classifyOverseas(
        app: SmartAppInput,
        pkgLower: String,
    ): SmartMatchReason? {
        if (isGoogleService(pkgLower)) {
            return SmartMatchReason.GOOGLE_SERVICE
        }
        if (isOverseasGuarded(pkgLower)) {
            return SmartMatchReason.OVERSEAS_GUARD
        }
        // User apps installed via Google Play that are NOT domestic CN Tier 1 apps.
        if (!app.isSystem &&
            isGooglePlayInstaller(app.installerPackage) &&
            !isCnCorporateOrTld(pkgLower) &&
            !isCnOem(pkgLower)
        ) {
            return SmartMatchReason.PLAY_STORE
        }
        return null
    }
}
