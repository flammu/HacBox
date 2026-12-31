package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.ActiveConnection
import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.model.CoreLogEntry
import com.hacrubin.hacbox.data.model.PolicyGroupDto
import com.hacrubin.hacbox.data.model.ProxyConfig
import com.hacrubin.hacbox.data.model.ProxyProtocol
import com.hacrubin.hacbox.data.model.SmartGroupConfig
import com.hacrubin.hacbox.data.model.SmartModeSettings
import com.hacrubin.hacbox.data.model.TopologyCompileResultDto
import com.hacrubin.hacbox.data.model.normalizeCoreLogLevel
import com.hacrubin.hacbox.data.parser.SingBoxConfigBuilder
import com.hacrubin.hacbox.data.sync.CloudSyncMapper
import com.hacrubin.hacbox.data.sync.SyncPayloadDto
import com.hacrubin.hacbox.service.CoreBridge
import com.hacrubin.hacbox.service.outboundTitle
import com.hacrubin.hacbox.ui.i18n.StringsEn
import com.hacrubin.hacbox.ui.i18n.StringsZhCn
import com.hacrubin.hacbox.ui.i18n.StringsZhTw
import com.hacrubin.hacbox.ui.screens.ConnectionDetailState
import com.hacrubin.hacbox.ui.screens.ConnectionRate
import com.hacrubin.hacbox.ui.screens.ConnectionRateTracker
import com.hacrubin.hacbox.ui.screens.InstalledAppItem
import com.hacrubin.hacbox.ui.screens.InstalledAppsCache
import com.hacrubin.hacbox.ui.screens.InstalledPackageSnapshot
import com.hacrubin.hacbox.ui.screens.buildConnectionSummary
import com.hacrubin.hacbox.ui.screens.formatLogsForClipboard
import com.hacrubin.hacbox.ui.screens.reconcileConnectionDetail
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

class Wave2FeatureTest {

    @Test
    fun normalizeCoreLogLevelHandlesCanonicalAliasesAndFallback() {
        assertEquals("disabled", normalizeCoreLogLevel("disabled"))
        assertEquals("disabled", normalizeCoreLogLevel("SILENT"))
        assertEquals("disabled", normalizeCoreLogLevel("none"))
        assertEquals("disabled", normalizeCoreLogLevel(" Off "))
        assertEquals("error", normalizeCoreLogLevel("ERROR"))
        assertEquals("warn", normalizeCoreLogLevel("warn"))
        assertEquals("warn", normalizeCoreLogLevel("Warning"))
        assertEquals("info", normalizeCoreLogLevel("info"))
        assertEquals("debug", normalizeCoreLogLevel("DEBUG"))
        assertEquals("info", normalizeCoreLogLevel(""))
        assertEquals("info", normalizeCoreLogLevel("   "))
        assertEquals("info", normalizeCoreLogLevel("unknown-level"))
        assertEquals("info", normalizeCoreLogLevel(null))
    }

    @Test
    fun singBoxConfigBuilderEmitsCoreLogLevelInBothRuntimeBuilders() {
        val sampleConfig = ProxyConfig(
            protocol = ProxyProtocol.SOCKS5,
            server = "198.51.100.10",
            serverPort = 1080,
        )
        val topology = TopologyCompileResultDto(
            primaryTag = "proxy",
            finalOutbound = "proxy",
        )

        // Disabled log emits {"disabled": true} with no "level"
        val disabledSettings = AppSettings(coreLogLevel = "disabled")
        for (raw in listOf(
            SingBoxConfigBuilder.buildRuntimeConfig(sampleConfig, disabledSettings, emptyList()),
            SingBoxConfigBuilder.buildRuntimeConfigFromTopology(topology, disabledSettings, emptyList()),
        )) {
            val logObj = Json.parseToJsonElement(raw).jsonObject.getValue("log").jsonObject
            assertEquals(true, logObj["disabled"]?.jsonPrimitive?.booleanOrNull)
            assertNull(logObj["level"])
        }

        // Enabled levels emit {"level": level, "timestamp": false} with no "disabled"
        for ((input, expected) in listOf(
            "error" to "error",
            "warning" to "warn",
            "info" to "info",
            "debug" to "debug",
            "bogus" to "info",
        )) {
            val s = AppSettings(coreLogLevel = input)
            for (raw in listOf(
                SingBoxConfigBuilder.buildRuntimeConfig(sampleConfig, s, emptyList()),
                SingBoxConfigBuilder.buildRuntimeConfigFromTopology(topology, s, emptyList()),
            )) {
                val logObj = Json.parseToJsonElement(raw).jsonObject.getValue("log").jsonObject
                assertEquals(expected, logObj["level"]?.jsonPrimitive?.content)
                assertEquals(false, logObj["timestamp"]?.jsonPrimitive?.booleanOrNull)
                assertNull(logObj["disabled"])
            }
        }
    }

    @Test
    fun cloudSyncMergePreservesLocalCoreLogLevelOnLegacySnapshot() {
        val local = AppSettings(coreLogLevel = "disabled")
        val merged = CloudSyncMapper.mergePayloadIntoSettings(local, SyncPayloadDto())
        assertEquals("disabled", merged.coreLogLevel)
    }

    @Test
    fun isLikelyInfoNodeMatchesGoLoopbackPlaceholderAndUnifiedKeywords() {
        fun profile(name: String, server: String = "198.51.100.1") = ProxyProfileEntity(
            id = 1L,
            groupId = 1L,
            name = name,
            protocol = ProxyProtocol.VLESS.name,
            server = server,
            serverPort = 443,
            configJson = "{}",
        )

        for (host in listOf("127.0.0.1", "0.0.0.0", "::1", "[::1]", "localhost", "EXAMPLE.COM")) {
            assertTrue("Expected info node for host=$host", HacBoxRepository.isLikelyInfoNode(profile("HK-01", host)))
        }
        for (name in listOf(
            "剩余流量：80GB",
            "距离下次重置还有5天",
            "备用地址 example.invalid",
            "联系客服",
            "点击续费",
            "官网地址",
            "电报群组",
            "Reset Day: 15",
            "Official Site",
        )) {
            assertTrue("Expected info node for name=$name", HacBoxRepository.isLikelyInfoNode(profile(name)))
        }
        assertFalse(HacBoxRepository.isLikelyInfoNode(profile("HK-IEPL-01", "203.0.113.20")))
    }

    @Test
    fun validateRuleOutboundScopeEnforcesPgScopeAndNodeExistence() {
        val policyGroups = listOf(
            PolicyGroupDto(id = 1, tag = "Proxy", originGroupId = 0L),
            PolicyGroupDto(id = 2, tag = "SubOnly", originGroupId = 7L),
        )
        val profileIds = setOf(10L, 20L)

        // Built-ins always allowed
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "a", outbound = "proxy"), policyGroups, profileIds))
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "b", outbound = "direct"), policyGroups, profileIds))
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "c", outbound = "block"), policyGroups, profileIds))

        // Valid same-scope pg:<tag> and existing node:<id>
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "g", outbound = "pg:Proxy", originGroupId = 0L), policyGroups, profileIds))
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "s", outbound = "pg:SubOnly", originGroupId = 7L), policyGroups, profileIds))
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "n", outbound = "node:10", originGroupId = 0L), policyGroups, profileIds))

        // Cross-scope pg:<tag> rejected
        assertNotNull(validateRuleOutboundScope(RoutingRuleEntity(name = "x1", outbound = "pg:SubOnly", originGroupId = 0L), policyGroups, profileIds))
        assertNotNull(validateRuleOutboundScope(RoutingRuleEntity(name = "x2", outbound = "pg:Proxy", originGroupId = 7L), policyGroups, profileIds))
        assertNotNull(validateRuleOutboundScope(RoutingRuleEntity(name = "x3", outbound = "pg:Missing", originGroupId = 0L), policyGroups, profileIds))

        // Missing or malformed node:<id> rejected
        assertNotNull(validateRuleOutboundScope(RoutingRuleEntity(name = "n1", outbound = "node:99", originGroupId = 0L), policyGroups, profileIds))
        assertNotNull(validateRuleOutboundScope(RoutingRuleEntity(name = "n2", outbound = "node:abc", originGroupId = 0L), policyGroups, profileIds))
        assertNotNull(validateRuleOutboundScope(RoutingRuleEntity(name = "n3", outbound = "node:0", originGroupId = 0L), policyGroups, profileIds))

        // Disabled rules are allowed to save even with stale target (matches Go rpc/server.go)
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "off", enabled = false, outbound = "pg:Missing", originGroupId = 0L), policyGroups, profileIds))
        assertNull(validateRuleOutboundScope(RoutingRuleEntity(name = "off2", enabled = false, outbound = "node:999", originGroupId = 0L), policyGroups, profileIds))
    }

    @Test
    fun decodeCoreStatsAndActiveConnectionHandleAdditiveAndMissingFields() {
        val fullStats = CoreBridge.decodeStatsJson(
            """{"running":true,"uplinkTotal":100,"downlinkTotal":200,"groupsRevision":42,"smartLeaf":"node_7"}""",
        )
        assertTrue(fullStats.running)
        assertEquals(42L, fullStats.groupsRevision)
        assertEquals("node_7", fullStats.smartLeaf)

        val legacyStats = CoreBridge.decodeStatsJson("""{"running":true,"uplinkTotal":50}""")
        assertEquals(0L, legacyStats.groupsRevision)
        assertEquals("", legacyStats.smartLeaf)

        val fullConns = CoreBridge.decodeConnectionsJson(
            """[{
                "id":"c1","network":"tcp","source":"127.0.0.1:50000","destination":"example.com:443",
                "domain":"example.com","protocol":"tls","isDirect":false,"outbound":"HK-01","rule":"geosite-cn",
                "process":"com.example.app","startTimeMs":1700000000000,"upload":1024,"download":4096,
                "inbound":"tun/tun-in","chains":["Proxy","Auto","HK-01"],"outboundType":"vless",
                "originDestination":"198.18.0.1:443","fakeIp":true,"uid":10234,"pid":9876
            }]""",
        )
        assertEquals(1, fullConns.size)
        val c = fullConns.single()
        assertEquals("tun/tun-in", c.inbound)
        assertEquals(listOf("Proxy", "Auto", "HK-01"), c.chains)
        assertEquals("vless", c.outboundType)
        assertEquals("198.18.0.1:443", c.originDestination)
        assertTrue(c.fakeIp)
        assertEquals(10234, c.uid)
        assertEquals(9876, c.pid)

        // Legacy payload omitting new fields + explicit null chains
        val legacyConns = CoreBridge.decodeConnectionsJson(
            """[{"id":"c2","network":"udp","destination":"192.0.2.1:53","chains":null}]""",
        )
        val c2 = legacyConns.single()
        assertEquals("", c2.inbound)
        assertEquals(emptyList<String>(), c2.chains)
        assertEquals("", c2.outboundType)
        assertEquals("", c2.originDestination)
        assertFalse(c2.fakeIp)
        assertEquals(-1, c2.uid)
        assertEquals(0, c2.pid)
    }

    @Test
    fun connectionRateTrackerComputesRatesHandlesResetAndPrunesClosedIds() {
        val tracker = ConnectionRateTracker()
        val c1 = ActiveConnection(id = "a", upload = 1000L, download = 2000L)
        val c2 = ActiveConnection(id = "b", upload = 500L, download = 500L)

        // First observation seeds baseline -> 0 B/s
        val r0 = tracker.update(listOf(c1, c2), nowMonoMs = 1000L)
        assertEquals(ConnectionRate(0L, 0L), r0["a"])
        assertEquals(2, tracker.activeTrackedCount())

        // 1s later: +2000 up, +4000 down -> 2000 B/s, 4000 B/s
        val r1 = tracker.update(
            listOf(c1.copy(upload = 3000L, download = 6000L), c2.copy(upload = 500L, download = 1500L)),
            nowMonoMs = 2000L,
        )
        assertEquals(ConnectionRate(2000L, 4000L), r1["a"])
        assertEquals(ConnectionRate(0L, 1000L), r1["b"])

        // Counter reset on "a" -> 0 B/s, and "b" disappears -> pruned
        val r2 = tracker.update(listOf(c1.copy(upload = 100L, download = 200L)), nowMonoMs = 3000L)
        assertEquals(ConnectionRate(0L, 0L), r2["a"])
        assertNull(r2["b"])
        assertEquals(1, tracker.activeTrackedCount())
    }

    @Test
    fun reconcileConnectionDetailFreezesSnapshotWhenClosedWithoutDismissing() {
        val live = ActiveConnection(
            id = "conn-1",
            domain = "api.example.com",
            destination = "198.51.100.2:443",
            chains = listOf("Proxy", "Node-A"),
            outbound = "Node-A",
            upload = 1024L,
            download = 8192L,
            startTimeMs = 10_000L,
        )
        val initial = ConnectionDetailState(snapshot = live, rate = ConnectionRate(100L, 200L))

        val updated = reconcileConnectionDetail(
            current = initial,
            connections = listOf(live.copy(download = 16384L)),
            rates = mapOf("conn-1" to ConnectionRate(50L, 8192L)),
            nowWallMs = 12_000L,
        )!!
        assertFalse(updated.isClosed)
        assertEquals(16384L, updated.snapshot.download)
        assertEquals(8192L, updated.rate.downRate)

        val closed = reconcileConnectionDetail(
            current = updated,
            connections = emptyList(),
            rates = emptyMap(),
            nowWallMs = 15_000L,
        )!!
        assertTrue(closed.isClosed)
        assertEquals(16384L, closed.snapshot.download)
        assertEquals(ConnectionRate(0L, 0L), closed.rate)
        assertEquals(15_000L, closed.closedAtMs)

        // Subsequent ticks preserve original closedAtMs
        val stillClosed = reconcileConnectionDetail(closed, emptyList(), emptyMap(), nowWallMs = 20_000L)!!
        assertEquals(15_000L, stillClosed.closedAtMs)

        // Summary must never contain middle dots
        val summary = buildConnectionSummary(
            conn = closed.snapshot,
            appLabel = "Example App",
            rate = closed.rate,
            isClosed = true,
            nowWallMs = 20_000L,
            closedAtMs = closed.closedAtMs,
            strings = StringsEn,
        )
        assertTrue(summary.contains("Proxy → Node-A"))
        assertFalse(summary.contains('·'))
        assertFalse(summary.contains('•'))
        assertFalse(summary.contains('・'))
    }

    @Test
    fun outboundTitleUsesLockFreeSmartLeafWithoutRuntimeGroups() {
        val title = outboundTitle(
            profileId = 7L,
            sessionName = "Fallback",
            policyMode = false,
            groups = emptyList(),
            observed = null,
            directLabel = "Direct",
            smartLeafOverride = "node_42",
        )
        assertEquals(42L, title.id)
        assertTrue(title.smart)
        assertEquals("Smart Tokyo-01", title.display("Tokyo-01"))
    }

    @Test
    fun egressInspectorCapsStage2And3RaceTimeoutAndInvokesCancelHandles() = runBlocking {
        val cancelledCount = AtomicInteger(0)
        val latch = CountDownLatch(1)
        try {
            val startNs = System.nanoTime()
            val result = EgressIpInspector.inspect(
                proxyPort = null,
                stage1TimeoutMs = 150L,
                stageRaceTimeoutMs = 200L,
                outboundFetcherWithCancel = { _, registerCancel ->
                    registerCancel {
                        cancelledCount.incrementAndGet()
                    }
                    latch.await(5, TimeUnit.SECONDS)
                    Result.success("{}")
                },
            )
            val elapsedMs = TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - startNs)
            assertTrue(result.isFailure)
            // Stage 1 (150ms) + Stage 2 (200ms) + Stage 3 (200ms) = ~550ms, well below 2000ms
            assertTrue("Expected bounded total race timeout, got ${elapsedMs}ms", elapsedMs in 450L..2000L)
            assertTrue("Expected cancel handles to be invoked on timeout, got ${cancelledCount.get()}", cancelledCount.get() >= 2)
        } finally {
            latch.countDown()
        }
    }

    @Test
    fun installedAppsCachePreservesInternetAndInstallerMetadataAcrossIncrementalRefresh() = runBlocking {
        InstalledAppsCache.trimMemory(clearAppList = true)
        try {
            val initial = listOf(
                InstalledAppItem("WeChat", "com.tencent.mm", isSystem = false, lastUpdateTime = 100L, hasInternet = true, installerPackage = "com.xiaomi.market"),
                InstalledAppItem("Offline", "com.example.offline", isSystem = false, lastUpdateTime = 100L, hasInternet = false, installerPackage = null),
            )
            val installerCalls = AtomicInteger(0)
            val res = InstalledAppsCache.refreshWithPackages(
                priorList = initial,
                packages = listOf(
                    InstalledPackageSnapshot("com.tencent.mm", isSystem = false, lastUpdateTime = 100L, hasInternet = true),
                    InstalledPackageSnapshot("com.example.offline", isSystem = false, lastUpdateTime = 100L, hasInternet = false),
                    InstalledPackageSnapshot("com.example.newapp", isSystem = false, lastUpdateTime = 200L, hasInternet = true),
                ),
                permDenied = false,
                forceFullRelabel = false,
                resolveLabel = { if (it.packageName == "com.example.newapp") "New App" else it.packageName },
                resolveInstaller = {
                    installerCalls.incrementAndGet()
                    "com.heytap.market"
                },
            )
            assertEquals(1, installerCalls.get())
            val byPkg = res.apps.associateBy { it.packageName }
            assertEquals("com.xiaomi.market", byPkg["com.tencent.mm"]?.installerPackage)
            assertEquals(true, byPkg["com.tencent.mm"]?.hasInternet)
            assertEquals(false, byPkg["com.example.offline"]?.hasInternet)
            assertEquals("com.heytap.market", byPkg["com.example.newapp"]?.installerPackage)
        } finally {
            InstalledAppsCache.trimMemory(clearAppList = true)
        }
    }

    @Test
    fun newWave2I18nStringsContainZeroMiddleDots() {
        val forbidden = listOf('·', '•', '・')
        for (s in listOf(StringsZhCn, StringsZhTw, StringsEn)) {
            val samples = listOf(
                s.connFilterAll, s.connFilterProxy, s.connFilterDirect,
                s.connDetailStatusActive, s.connDetailStatusClosed,
                s.connDetailSectionTarget, s.connDetailSectionRouting,
                s.connDetailSectionApp, s.connDetailSectionTraffic,
                s.connDetailActionQuickRoute, s.connDetailActionCopySummary, s.connDetailActionClose,
                s.coreLogLevelLabel, s.coreLogLevelDisabled, s.coreLogsDisabledTitle,
                s.coreLogsDisabledHint, s.coreLogsEnableBtn,
                s.smartSelectBtn, s.smartSelectTitle, s.smartPresetChinaUser,
                s.smartPresetChinaAll, s.smartPresetOverseas, s.smartPresetGoogleOnly,
                s.smartModeMerge, s.smartModeReplace, s.smartMatchedCount(12),
                s.smartApplyBtn, s.smartAppliedToast(12), s.smartNoMatches,
                s.appProxySelectAllVisible, s.appProxyInvertVisible, s.appProxyClearSelection,
                s.appProxyImportClipboard, s.appProxyExportClipboard, s.appProxyShowNoInternet,
                s.smartManualExclude, s.smartManualExcludeCount(3), s.smartManualExcludeSearch,
                s.smartManualExcludeEmpty, s.smartManualExcludeClear, s.smartSubscriptionScope,
                s.egressRowLabel, s.egressDetailsTitle,
            )
            for (text in samples) {
                for (dot in forbidden) {
                    assertFalse("Forbidden middle dot '$dot' found in: $text", text.contains(dot))
                }
            }
        }
    }

    @Test
    fun smartModePerSubscriptionOverridesAndManualExcludePersistAndRemap() {
        val base = SmartModeSettings(enabled = true, active = true, activeGroupId = 10L)
        val sub10 = SmartGroupConfig(
            strategy = "low_latency",
            toleranceMs = 80,
            excludedNodeNames = listOf(" HK-02 ", "JP-01", "HK-02", ""),
        )
        val updated = base.withGroupConfig(10L, sub10, enabled = true)
        val eff10 = updated.forGroup(10L, policy = false)
        assertNotNull(eff10)
        assertEquals("low_latency", eff10!!.strategy)
        assertEquals(80, eff10.toleranceMs)
        assertEquals(listOf("HK-02", "JP-01"), eff10.excludedNodeNames)

        // Unrelated subscription keeps base defaults without group 10's exclusions.
        val eff20 = updated.effectiveForGroup(20L)
        assertEquals("balanced", eff20.strategy)
        assertTrue(eff20.excludedNodeNames.isEmpty())

        // JVM fallback candidate evaluation respects manual exclusions.
        val profiles = listOf(
            ProxyProfileEntity(id = 1L, groupId = 10L, name = "HK-01", protocol = "VLESS", server = "1.1.1.1", serverPort = 443, configJson = "{}"),
            ProxyProfileEntity(id = 2L, groupId = 10L, name = "HK-02", protocol = "VLESS", server = "1.1.1.2", serverPort = 443, configJson = "{}"),
            ProxyProfileEntity(id = 3L, groupId = 10L, name = "JP-01 ", protocol = "HYSTERIA2", server = "1.1.1.3", serverPort = 443, configJson = "{}"),
        )
        val eligible = evaluateSmartCandidatesOrNull(
            eff10,
            profiles,
            nativeEvaluator = { _, _ -> throw UnsatisfiedLinkError("jvm-test") },
        )
        assertNotNull(eligible)
        assertEquals(listOf(1L), eligible!!.map { it.id })

        // Remap & prune work deterministically across CloudSync & group deletion.
        val remapped = updated.remapGroups { old -> if (old == 10L) 77L else null }
        assertEquals("low_latency", remapped.effectiveForGroup(77L).strategy)
        assertEquals("balanced", remapped.effectiveForGroup(10L).strategy)
        val pruned = remapped.withoutGroupsMissingFrom(setOf(99L))
        assertTrue(pruned.groupOverrides.isEmpty())
    }

    @Test
    fun formatLogsForClipboardExportsFilteredNewestFirstAndCapsSize() {
        val newestFirst = listOf(
            CoreLogEntry(id = 3L, timestampMs = 1_700_000_003_000L, level = 2, message = "latest failure"),
            CoreLogEntry(id = 2L, timestampMs = 1_700_000_002_000L, level = 2, message = "middle failure"),
            CoreLogEntry(id = 1L, timestampMs = 1_700_000_001_000L, level = 2, message = "oldest failure"),
        )
        val full = formatLogsForClipboard(newestFirst)
        val lines = full.lines()
        assertEquals(3, lines.size)
        assertTrue(lines[0].contains("[ERROR] latest failure"))
        assertTrue(lines[2].contains("[ERROR] oldest failure"))

        // Under tight byte cap, newest entries remain at the top and older ones are summarized.
        val limit = (lines.first() + "\n... (2 older entries omitted)").encodeToByteArray().size
        val capped = formatLogsForClipboard(newestFirst, maxBytes = limit)
        assertEquals(limit, capped.encodeToByteArray().size)
        assertTrue(capped.lines().first().contains("[ERROR] latest failure"))
        assertTrue(capped.contains("older entries omitted"))
        val huge = listOf(newestFirst.first().copy(message = "🚀测".repeat(30_000)))
        for (limit in listOf(0, 1, 59, 60, 61, 200_000)) {
            val text = formatLogsForClipboard(huge, limit)
            assertTrue(text.encodeToByteArray().size <= limit)
            assertFalse(text.contains('\uFFFD'))
        }
        assertEquals(lines.first(), formatLogsForClipboard(newestFirst, 60))
    }
}
