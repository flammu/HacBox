package com.hacrubin.hacbox

import android.content.Context
import android.content.ContextWrapper
import android.os.Looper
import androidx.room.Room
import androidx.room.RoomDatabase
import com.hacrubin.hacbox.data.db.HacBoxDatabase
import com.hacrubin.hacbox.data.db.PolicyGroupEntity
import com.hacrubin.hacbox.data.db.ProxyGroupEntity
import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.AppTrafficDelta
import com.hacrubin.hacbox.data.model.OutboundMode
import com.hacrubin.hacbox.data.model.ProxyConfig
import com.hacrubin.hacbox.data.model.ProxyProtocol
import com.hacrubin.hacbox.data.model.SmartModeSettings
import com.hacrubin.hacbox.data.model.TopologyCompileRequestDto
import com.hacrubin.hacbox.data.model.TopologyProfileInputDto
import com.hacrubin.hacbox.data.prefs.SettingsRepository
import com.hacrubin.hacbox.data.repo.HacBoxRepository
import com.hacrubin.hacbox.libcore.Libcore
import com.hacrubin.hacbox.service.CoreBridge
import com.hacrubin.hacbox.service.CoreController
import java.io.File
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketException
import java.util.concurrent.atomic.AtomicInteger
import kotlin.concurrent.thread
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking

/** Standalone Android test process. Only the supplied scratch directory and loopback are used. */
object LiveRemovalTest {
    @JvmStatic
    fun main(args: Array<String>) {
        val dir = File(args.first())
        val smart = args.getOrNull(1) == "smart"
        check(dir.isDirectory)
        if (Looper.getMainLooper() == null) Looper.prepareMainLooper()
        val context = object : ContextWrapper(null) {
            override fun getApplicationContext(): Context = this
            override fun getFilesDir() = dir
            override fun getNoBackupFilesDir() = dir
            override fun getCacheDir() = dir
            override fun getClassLoader() = LiveRemovalTest::class.java.classLoader!!
            override fun getPackageName() = "com.hacrubin.hacbox.live.test"
        }
        CoreBridge.setup(dir.path, dir.path, dir.path)
        val db = Room.inMemoryDatabaseBuilder(context, HacBoxDatabase::class.java)
            .setJournalMode(RoomDatabase.JournalMode.TRUNCATE).build()
        try {
            runBlocking(Dispatchers.IO) {
                val repo = HacBoxRepository(context, db, SettingsRepository(context))
                if (smart) runSmartMcp(context, db, repo) else {
                    runRemoval(db, repo)
                    checkPolicyRemoval(db, repo)
                    checkMissingMember(db, repo)
                    checkConnectionLabels()
                    checkSmartRestart()
                    checkSubscriptionUrl(repo)
                }
            }
            println(if (smart) "PASS Smart MCP" else "PASS live removal")
        } catch (failure: Throwable) {
            failure.printStackTrace()
            kotlin.system.exitProcess(1)
        } finally {
            Libcore.stop()
            db.close()
        }
        // The standalone VM has no ActivityThread to shut down HTTP worker threads.
        if (smart) kotlin.system.exitProcess(0)
    }

    private suspend fun checkMissingMember(db: HacBoxDatabase, repo: HacBoxRepository) {
        fun config(members: String, port: Int = 8080) = """
            proxies:
              - {name: exit, type: http, server: 127.0.0.1, port: $port}
            proxy-groups:
              - {name: Main, type: select, proxies: [$members]}
            rules:
              - RULE-SET,external,exit
              - MATCH,Main
        """.trimIndent()
        val before = db.groupDao().count()
        check(repo.importRawFullConfig("unsafe", config("missing, DIRECT, exit")).isFailure)
        check(db.groupDao().count() == before)
        val valid = repo.importRawFullConfig("valid", config("exit, DIRECT")).getOrThrow()
        val group = repo.decodePolicyGroup(db.policyGroupDao().getByOriginGroup(valid.groupId).single())
        check(group.selected.startsWith("node:") && group.memberRefs.last() == "direct")
        println("PASS missing selector cannot promote DIRECT, valid manual option retained")
        listener().use { relay ->
            val hits = AtomicInteger()
            serve(relay, true, hits)
            val raw = config("missing, DIRECT, exit", relay.localPort).replace("  - RULE-SET,external,exit", "")
            val id = repo.importRawFullConfig("fallback", raw).getOrThrow().groupId
            val pg = repo.decodePolicyGroup(db.policyGroupDao().getByOriginGroup(id).single())
            val node = db.profileDao().getByGroup(id).single()
            val compiled = CoreBridge.compileTopology(
                TopologyCompileRequestDto(
                    activeProfileId = node.id, activeGroupId = id, policyGroupsEnabled = true,
                    profiles = listOf(TopologyProfileInputDto(node.id, id, node.name, "HTTP", repo.decodeConfig(node))),
                    policyGroups = listOf(pg),
                ),
            ).getOrThrow()
            val port = listener().use { it.localPort }
            val json = """
                {"log":{"level":"error"},"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":$port}],
                "outbounds":[${compiled.outbounds.joinToString(",")},{"type":"direct","tag":"direct"}],
                "route":{"final":"${compiled.primaryTag}"}}
            """.trimIndent()
            Libcore.start(json, -1, null)
            check(request(port) && hits.get() == 1)
            Libcore.stop()
            println("PASS first connection used imported relay after unresolved first member")
        }
    }

    private suspend fun checkPolicyRemoval(db: HacBoxDatabase, repo: HacBoxRepository) {
        suspend fun group(name: String) = db.groupDao().insert(ProxyGroupEntity(
            name = name, type = "SUBSCRIPTION", importMode = "FULL_CONFIG", finalOutbound = "pg:edge",
        ))
        val first = group("one")
        val second = group("two")
        for (id in listOf(first, second)) {
            db.policyGroupDao().insert(PolicyGroupEntity(tag = "edge", originGroupId = id))
            repo.saveRule(RoutingRuleEntity(name = "legacy", domains = "host.example", outbound = "edge", originGroupId = id))
        }
        val pid = repo.saveProfile(0, second, "relay", ProxyConfig(
            protocol = ProxyProtocol.HTTP, server = "node.example", serverPort = 8080, detourRef = "pg:edge",
        ))
        val toDelete = db.policyGroupDao().getByOriginGroup(first).single().id
        for (kind in listOf("urltest", "fallback", "selector")) {
            db.policyGroupDao().insert(PolicyGroupEntity(
                tag = "keep-$kind", type = kind, selected = "pg:edge", originGroupId = first,
                memberRefsJson = """["pg:edge","node:3","edge"]""",
            ))
        }
        repo.deletePolicyGroup(toDelete)
        val retained = db.policyGroupDao().getByOriginGroup(first).map(repo::decodePolicyGroup)
        check(retained.size == 3)
        for (pg in retained) {
            if (pg.type == "selector") {
                check(pg.memberRefs == listOf("block", "node:3") && pg.selected == "block")
            } else {
                check(pg.memberRefs == listOf("node:3") && pg.selected.isEmpty())
            }
        }
        println("PASS removed both aliases, automatic groups retain usable members, selector blocks once")
        check(db.groupDao().getById(first)?.finalOutbound == "block")
        check(db.routingRuleDao().getByOriginGroup(first).single().outbound == "block")
        check(db.routingRuleDao().getByOriginGroup(second).single().outbound == "edge")
        check(repo.decodeConfig(requireNotNull(repo.getProfile(pid))).detourRef == "pg:edge")
        repo.updateGroupInfo(second, "two", "", "", false, 24, "NODES_ONLY")
        check(db.policyGroupDao().getByOriginGroup(second).isEmpty())
        check(repo.decodeConfig(requireNotNull(repo.getProfile(pid))).detourRef == "block")
        println("PASS scoped policy removal and subscription downgrade preserve required detours")
    }

    private fun listener() = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))

    private fun serve(server: ServerSocket, available: Boolean, hits: AtomicInteger) = thread(isDaemon = true) {
        while (!server.isClosed) {
            val socket = try { server.accept() } catch (e: SocketException) {
                if (server.isClosed) return@thread
                throw e
            }
            socket.use {
                it.soTimeout = 3000
                val reader = it.getInputStream().bufferedReader()
                val request = reader.readLine() ?: return@use
                while (!reader.readLine().isNullOrEmpty()) Unit
                val test = request.startsWith("CONNECT 127.0.0.1:60123 ")
                if (test) hits.incrementAndGet()
                val result = if (test && available) "200 OK" else "502 Unavailable"
                it.getOutputStream().write("HTTP/1.1 $result\r\n\r\n".toByteArray())
                if (available && test && reader.readLine() == "ping") it.getOutputStream().write("pong\n".toByteArray())
            }
        }
    }

    private fun checkSmartRestart() {
        val hitsA = AtomicInteger()
        val hitsB = AtomicInteger()
        listener().use { a ->
            listener().use { b ->
                serve(a, true, hitsA)
                serve(b, true, hitsB)
                val port = listener().use { it.localPort }
                val config = """
                    {"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":$port}],
                     "outbounds":[{"type":"smart","tag":"proxy","outbounds":["node_81","node_82"],
                       "url":"http://127.0.0.1:1/","settings":{"fastFailover":false}},
                      {"type":"http","tag":"node_81","server":"127.0.0.1","server_port":${a.localPort}},
                      {"type":"http","tag":"node_82","server":"127.0.0.1","server_port":${b.localPort}}],
                     "route":{"final":"proxy"}}
                """.trimIndent()
                // Isolate the manual measurements from periodic probes.
                Libcore.setScreenInteractive(false)
                try {
                    val invalid = config.replace("\"final\":\"proxy\"", "\"final\":\"missing\"")
                    check(runCatching { Libcore.start(invalid, -1, null) }.isFailure)
                    check(!Libcore.isRunning())
                    Libcore.start(config, -1, null)
                    Libcore.setOutboundDelay("node_81", 320)
                    Libcore.setOutboundDelay("node_82", 45)
                    check(request(port) && hitsB.get() == 1 && hitsA.get() == 0)
                    Libcore.stop()
                    Libcore.start(config, -1, null)
                    // A dial would add passive metrics independent of the cached measurements.
                    check(CoreBridge.getOutboundGroups().single { it.tag == "proxy" }.selected == "node_82")
                    val gen = CoreBridge.getCoreInstanceGen()
                    check(CoreBridge.clearOutboundDelaysForGen(gen, listOf("node_82")))
                    check(CoreBridge.getCoreInstanceGen() == gen)
                    check(CoreBridge.getOutboundGroups().single { it.tag == "proxy" }.selected == "node_81")
                    check(request(port) && hitsA.get() == 1 && hitsB.get() == 1)
                    Libcore.stop()
                    Libcore.start(config, -1, null)
                    check(request(port) && hitsA.get() == 2 && hitsB.get() == 1)
                    println("PASS invalid start recovery, Smart warm start and selective clear without reload")
                } finally {
                    Libcore.stop()
                    Libcore.setScreenInteractive(true)
                }
            }
        }
    }

    private fun checkConnectionLabels() {
        listener().use { upstream ->
            serve(upstream, true, AtomicInteger())
            val port = listener().use { it.localPort }
            val config = """
                {"log":{"level":"error"},"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":$port}],
                 "outbounds":[{"type":"selector","tag":"Main","outbounds":["node_7"]},
                   {"type":"http","tag":"node_7","server":"127.0.0.1","server_port":${upstream.localPort}}],
                 "route":{"final":"Main"}}
            """.trimIndent()
            Libcore.startWithProfiles(config, -1, null, "{}", 0L, """{"node_7":"direct"}""")
            try {
                val generation = CoreBridge.getCoreInstanceGen()
                check(request(port) {
                    val deadline = System.nanoTime() + 2_000_000_000L
                    var active = CoreBridge.getConnections()
                    while (active.isEmpty() && System.nanoTime() < deadline) {
                        Thread.sleep(10)
                        active = CoreBridge.getConnections()
                    }
                    val first = active.single()
                    check(first.labelsResolved && !first.isDirect && first.chains == listOf("Main", "direct"))
                    CoreBridge.updateProfileNames(mapOf("node_7" to "node_42"))
                    val renamed = CoreBridge.getConnections().single()
                    check(renamed.id == first.id && renamed.chains == listOf("Main", "node_42"))
                    check(CoreBridge.getCoreInstanceGen() == generation)
                })
                println("PASS active selector chain, literal node name and rename on the same TCP connection")
            } finally {
                Libcore.stop()
            }
        }
    }

    private suspend fun checkSubscriptionUrl(repo: HacBoxRepository) {
        listener().use { server ->
            val body = "proxies:\n  - {name: Fixture, type: socks5, server: 192.0.2.1, port: 1080}\n"
            thread(isDaemon = true) {
                server.accept().use { socket ->
                    socket.soTimeout = 4000
                    val reader = socket.getInputStream().bufferedReader()
                    while (!reader.readLine().isNullOrEmpty()) Unit
                    val response = "HTTP/1.1 200 OK\r\nContent-Length: ${body.length}\r\nConnection: close\r\n\r\n$body"
                    socket.getOutputStream().write(response.toByteArray())
                }
            }
            val imported = repo.createAndFetchSubscriptionDetailed(
                name = "URL fixture", url = "http://127.0.0.1:${server.localPort}/subscription",
            ).getOrThrow()
            check(imported.second == 1)
            println("PASS URL subscription over loopback with one imported node")
        }
    }

    private fun request(port: Int, onConnected: () -> Unit = {}): Boolean = Socket("127.0.0.1", port).use {
        it.soTimeout = 4000
        val reader = it.getInputStream().bufferedReader()
        val out = it.getOutputStream()
        out.write("CONNECT 127.0.0.1:60123 HTTP/1.1\r\nHost: 127.0.0.1:60123\r\n\r\n".toByteArray())
        if (reader.readLine()?.contains(" 200 ") != true) return false
        while (!reader.readLine().isNullOrEmpty()) Unit
        out.write("pi".toByteArray())
        onConnected()
        out.write("ng\n".toByteArray())
        try {
            reader.readLine() == "pong"
        } catch (_: SocketException) {
            // A refused CONNECT can end with either EOF or a TCP reset.
            false
        }
    }

    private suspend fun runRemoval(db: HacBoxDatabase, repo: HacBoxRepository) {
        val group = repo.createManualGroup("local")
        val primary = AtomicInteger()
        val secondary = AtomicInteger()
        listener().use { a ->
            listener().use { b ->
                serve(a, false, primary)
                serve(b, true, secondary)
                suspend fun add(name: String, port: Int) = repo.saveProfile(
                    0, group, name, ProxyConfig(protocol = ProxyProtocol.HTTP, server = "127.0.0.1", serverPort = port),
                )
                val first = add("one", a.localPort)
                val second = add("two", b.localPort)
                val stale = requireNotNull(repo.getProfile(second))
                db.profileDao().update(stale.copy(latencyMs = 0))
                repo.settings.update {
                    it.copy(
                        selectedGroupId = group, selectedProfileId = first, policyGroupsEnabled = false,
                        outboundMode = OutboundMode.GLOBAL,
                        smartMode = SmartModeSettings(enabled = true, active = true, activeGroupId = group),
                    )
                }
                val port = listener().use { it.localPort }
                fun start(type: String, other: Long, otherPort: Int) {
                    val tag = if (type == "smart") "proxy" else "Main"
                    val options = buildString {
                        if (type != "selector") append("\"url\":\"http://127.0.0.1:1/\",")
                        if (type == "smart") append("\"settings\":{\"fastFailover\":false},")
                    }
                    val config = """
                        {"log":{"level":"error"},"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":$port}],
                         "outbounds":[{"type":"$type","tag":"$tag",${options}"outbounds":["node_$first","node_$other"]},
                          {"type":"http","tag":"node_$first","server":"127.0.0.1","server_port":${a.localPort}},
                          {"type":"http","tag":"node_$other","server":"127.0.0.1","server_port":$otherPort}],
                         "route":{"final":"$tag"}}
                    """.trimIndent()
                    Libcore.start(config, -1, null)
                }
                start("smart", second, b.localPort)
                val gen = CoreBridge.getCoreInstanceGen()
                check(gen > 0 && request(port))
                Libcore.setOutboundDelay("node_$first", 20)
                Libcore.setOutboundDelay("node_$second", 0)
                check(secondary.get() == 1)
                val primaryBefore = primary.get()
                check(!repo.removeFailedInGroup(group) { emptySet() })
                check(repo.getProfile(second) == null && repo.getProfile(first) != null)
                check(CoreBridge.getCoreInstanceGen() == gen)
                check(CoreBridge.getOutboundGroups().single { it.type == "smart" }.all == listOf("node_$first"))
                check(!request(port))
                check(secondary.get() == 1 && primary.get() > primaryBefore)
                println("PASS Room timeout cleanup, generation unchanged, deleted proxy received no further CONNECT")
                repo.recordAppTrafficDeltas(listOf(AppTrafficDelta(app = "local", profileId = second, proxyUp = 54, proxyDown = 8288)))
                val row = db.trafficStatsDao().observeNodesSince("").first().single()
                check(row.profileId < 0 && row.profileName == "two" && row.protocol == "HTTP")
                check(row.uplinkBytes == 54L && row.downlinkBytes == 8288L)
                println("PASS first late delta preserved with archived metadata")
                Libcore.stop()

                val duplicate = add("duplicate", a.localPort)
                start("smart", duplicate, a.localPort)
                Libcore.setOutboundDelay("node_$first", 20)
                Libcore.setOutboundDelay("node_$duplicate", 0)
                val dedupGen = CoreBridge.getCoreInstanceGen()
                val dedup = repo.deduplicateGroupProfiles(group)
                check(dedup.removed == 1 && !dedup.needsReload)
                check(repo.getProfile(duplicate) == null && repo.getProfile(first) != null)
                check(CoreBridge.getCoreInstanceGen() == dedupGen)
                check(CoreBridge.getOutboundGroups().single { it.type == "smart" }.all == listOf("node_$first"))
                println("PASS Smart deduplication pruned only the duplicate without restart")
                Libcore.stop()

                val idle = add("idle", b.localPort)
                db.profileDao().update(requireNotNull(repo.getProfile(idle)).copy(latencyMs = 0))
                db.policyGroupDao().insert(
                    PolicyGroupEntity(tag = "Main", selected = "node:$first", includeAllNodes = true),
                )
                repo.settings.update { it.copy(policyGroupsEnabled = true, smartMode = SmartModeSettings()) }
                start("selector", idle, b.localPort)
                val selectorGen = CoreBridge.getCoreInstanceGen()
                check(!repo.removeFailedInGroup(group) { emptySet() })
                check(repo.getProfile(idle) == null)
                check("node_$idle" in CoreBridge.getOutboundGroups().single { it.tag == "Main" }.all)
                val result = CoreController(repo).selectPolicyOutbound("Main", "node_$idle", group)
                check(result.isFailure)
                check(db.policyGroupDao().getByTag("Main")?.selected == "node:$first")
                check(CoreBridge.getCoreInstanceGen() == selectorGen)
                check(CoreBridge.getOutboundGroups().single { it.tag == "Main" }.selected == "node_$first")
                val before = primary.get()
                check(!request(port))
                check(primary.get() > before && secondary.get() == 1)
                println("PASS stale selector rejected, selection and next TCP route preserved without restart")
                Libcore.stop()

                for (type in listOf("urltest", "fallback")) {
                    val policy = requireNotNull(db.policyGroupDao().getByTag("Main"))
                    db.policyGroupDao().update(policy.copy(type = type))
                    val auto = add("automatic", b.localPort)
                    db.profileDao().update(requireNotNull(repo.getProfile(auto)).copy(latencyMs = 0))
                    start(type, auto, b.localPort)
                    Libcore.setOutboundDelay("node_$first", 20)
                    Libcore.setOutboundDelay("node_$auto", 0)
                    val snapshot = CoreBridge.getOutboundGroups().single { it.type == type }
                    check("node_$auto" in snapshot.all && snapshot.selected != "node_$auto")
                    check(repo.removeFailedInGroup(group) { emptySet() })
                    check(repo.getProfile(auto) == null)
                    println("PASS $type idle member removal requested reload")
                    Libcore.stop()
                }
            }
        }
    }
}
