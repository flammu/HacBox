package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.RoutingRuleEntity
import com.hacrubin.hacbox.data.model.*
import com.hacrubin.hacbox.data.parser.SingBoxConfigBuilder
import com.hacrubin.hacbox.data.parser.SubscriptionParser
import com.hacrubin.hacbox.data.sync.CloudSyncCompactJson
import com.hacrubin.hacbox.data.sync.CloudSyncMapper
import com.hacrubin.hacbox.data.sync.SyncRoutingRuleDto
import java.io.File
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class RoutingRegressionTest {
    private val settings = AppSettings(
        serviceMode = ServiceMode.PROXY_ONLY, enableFakeDns = false,
        bypassLanInCore = false, enableDnsRouting = true, resolveDestination = false,
    )
    private val config = ProxyConfig(protocol = ProxyProtocol.HTTP, server = "127.0.0.1", serverPort = 1)
    private val json = CloudSyncCompactJson

    private fun roundTrip(rule: RoutingRuleEntity): RoutingRuleEntity {
        val payload = json.encodeToString(CloudSyncMapper.toSyncRule(rule))
        return requireNotNull(CloudSyncMapper.fromSyncRuleOrNull(json.decodeFromString<SyncRoutingRuleDto>(payload)))
    }

    @Test fun legacyRegexListsMatchTheSameHostsInRoutingAndDns() {
        val expressions = listOf("^a{1,3}$", "^[,;]b$", "^(?:c,d)$", """^e\,f$""")
        val rule = RoutingRuleEntity(name = "legacy", domainRegexes = expressions.joinToString(","), outbound = "direct")
        val raw = SingBoxConfigBuilder.buildRuntimeConfig(config, settings, listOf(roundTrip(rule)))
        val runtime = json.parseToJsonElement(raw).jsonObject
        for (field in listOf("route", "dns")) {
            val rows = runtime.getValue(field).jsonObject.getValue("rules").jsonArray
            val regexes = rows.mapNotNull { it.jsonObject["domain_regex"] }.first().jsonArray
            assertEquals(expressions, regexes.map { it.jsonPrimitive.content })
        }
    }

    @Test fun importRefreshAndSyncPreserveScopeAndMatchers() {
        val incoming = json.decodeFromString<ParsedFullRuleDto>(
            """{"domains":"EXAMPLE.org","domainRegexes":"^only[.]example.{0,2}$","sourceIpCidrs":"192.0.2.0/24","protocols":"http,tls","invert":true,"network":"tcp,udp","ports":"443,8000:8100","outbound":"DIRECT"}""",
        ).toImportedRule(7, 0, "DIRECT")
        val user = incoming.copy(
            id = 10, name = "local", orderIndex = -1, profileId = RoutingRuleEntity.USER_SUB_OVERRIDE_PROFILE_ID,
        )
        val synced = roundTrip(user)
        assertEquals(user, synced)
        val previous = listOf(synced, incoming, user.copy(originGroupId = 9, orderIndex = -15))
        assertEquals(-2, previous.nextRuleOrder(7, user.profileId))
        val merged = mergeSubscriptionRules(previous.filter { it.originGroupId == 7L }, listOf(incoming))
        assertEquals(10L, merged.first().id)
        val runtime = json.parseToJsonElement(
            SingBoxConfigBuilder.buildRuntimeConfig(config, settings, listOf(synced)),
        ).jsonObject
        val route = runtime.getValue("route").jsonObject.getValue("rules").jsonArray.single {
            it.jsonObject.containsKey("domain_regex")
        }.jsonObject
        assertEquals("direct", route.getValue("outbound").jsonPrimitive.content)
        assertEquals("example.org", route.getValue("domain").jsonArray.single().jsonPrimitive.content)
        assertEquals(synced.domainRegexes, route.getValue("domain_regex").jsonArray.single().jsonPrimitive.content)
        assertEquals("8000:8100", route.getValue("port_range").jsonArray.single().jsonPrimitive.content)
        assertEquals(443, route.getValue("port").jsonArray.single().jsonPrimitive.int)
        assertEquals("192.0.2.0/24", route.getValue("source_ip_cidr").jsonArray.single().jsonPrimitive.content)
        assertTrue(route.getValue("invert").jsonPrimitive.boolean)
        assertEquals(2, route.getValue("network").jsonArray.size)
        assertEquals(listOf("http", "tls"), route.getValue("protocol").jsonArray.map { it.jsonPrimitive.content })
        assertFalse(runtime.getValue("dns").jsonObject["rules"]?.jsonArray.orEmpty().any {
            it.jsonObject.containsKey("domain_regex")
        })
    }

    @Test fun invalidOrDesktopOnlyConditionsNeverBecomeGeneralRoutes() {
        val rule = RoutingRuleEntity(name = "r", domains = "restricted.example", outbound = "direct")
        for (bad in listOf(rule.copy(ports = "443 8443"), rule.copy(ports = "65536"), rule.copy(network = "[invalid]"), rule.copy(domains = ""))) {
            assertThrows(IllegalArgumentException::class.java) { SingBoxConfigBuilder.validateRuleInput(bad) }
        }
        val legacy = SingBoxConfigBuilder.buildRuntimeConfig(config, settings, listOf(rule.copy(network = "[udp]")))
        val route = json.parseToJsonElement(legacy).jsonObject.getValue("route").jsonObject
            .getValue("rules").jsonArray.single { it.jsonObject.containsKey("domain") }
        assertEquals("udp", route.jsonObject.getValue("network").jsonPrimitive.content)
        for (desktop in listOf(rule.copy(processNames = "app.exe"), rule.copy(processPaths = "/app"), rule.copy(processPathRegexes = "^app$"))) {
            assertFalse(SingBoxConfigBuilder.buildRuntimeConfig(config, settings, listOf(desktop)).contains(rule.domains))
            assertNull(CloudSyncMapper.fromSyncRuleOrNull(CloudSyncMapper.toSyncRule(desktop)))
        }
        assertEquals("node:3", routingTargets(listOf(rule.copy(outbound = "chain:3")), "proxy", OutboundMode.RULE).single())
        assertEquals("pg:PROXY", SingBoxConfigBuilder.canonicalTarget("pg:PROXY"))
        assertEquals("block", HacBoxRepository.resolveOwnedTarget("pg:gone", setOf("here")))
    }

    // libcore TestMobileRoutingPipeline supplies actual Go bridge outputs to this JVM
    // test and starts the generated configs. No APK, AAR build or device is needed.
    @Test fun buildMobileRoutingFixtures() {
        val dir = System.getenv("HACBOX_ROUTING_FIXTURES")?.let(::File) ?: return
        val bundle = json.decodeFromString<FullSubscriptionBundleDto>(dir.resolve("input.json").readText())
        val topology = json.decodeFromString<TopologyCompileResultDto>(dir.resolve("topology.json").readText())
        val rules = bundle.rules.mapIndexed { i, dto ->
            val row = dto.toImportedRule(1, i, normalizeImportedTargetRef(dto.outbound, emptySet(), emptyMap()))
            if (row.processNames.isNotEmpty() || row.processPaths.isNotEmpty()) row else roundTrip(row)
        }
        val source = """{"outbounds":[
            {"type":"http","tag":"node","server":"127.0.0.1","server_port":1,"detour":"local"},
            {"type":"direct","tag":"local"}
        ]}"""
        val imported = SubscriptionParser.parseContent(source, nodesOnly = true).single()
        val proxyRule = RoutingRuleEntity(name = "alias", domains = "route.example", outbound = "proxy")
        val directRule = RoutingRuleEntity(name = "legacy", domainRegexes = "^miss$,^route[.]exampl[e]{1,2}$", outbound = "direct")
        for (rule in listOf(proxyRule, directRule)) {
            val raw = SingBoxConfigBuilder.buildRuntimeConfig(imported.config, settings, listOf(roundTrip(rule)))
            dir.resolve(rule.name + "-runtime.json").writeText(raw)
        }
        for (mode in listOf("disabled", "missing")) {
            val compiled = json.decodeFromString<TopologyCompileResultDto>(dir.resolve("$mode.json").readText())
            val rule = RoutingRuleEntity(name = "group", domains = "route.example", outbound = "pg:Lost")
            val raw = SingBoxConfigBuilder.buildRuntimeConfigFromTopology(
                compiled, settings.copy(policyGroupsEnabled = mode == "missing"), listOf(rule),
            )
            dir.resolve("$mode-runtime.json").writeText(raw)
        }
        for ((index, rule) in rules.withIndex()) {
            val active = listOf(rule)
            val single = SingBoxConfigBuilder.buildRuntimeConfig(config, settings.copy(bypassLanInCore = true), active)
            val multi = SingBoxConfigBuilder.buildRuntimeConfigFromTopology(topology, settings.copy(policyGroupsEnabled = true), active)
            for (raw in listOf(single, multi)) {
                val runtime = json.parseToJsonElement(raw).jsonObject
                val dns = runtime.getValue("dns").jsonObject["rules"]?.jsonArray.orEmpty()
                if (rule.domains.isNotEmpty() && rule.packages.isBlank() &&
                    (rule.ports.isNotBlank() || rule.network.isNotBlank() || rule.invert || rule.sourceIpCidrs.isNotBlank() ||
                        rule.protocols.isNotBlank() || rule.processNames.isNotBlank() || rule.processPaths.isNotBlank())) {
                    assertFalse(dns.any { "route.example" in it.toString() })
                }
                if (rule.protocols.isNotBlank()) {
                    assertTrue(runtime.getValue("route").jsonObject.getValue("rules").jsonArray.any {
                        it.jsonObject["protocol"] == JsonArray(listOf(JsonPrimitive("quic"), JsonPrimitive("bittorrent")))
                    })
                }
            }
            dir.resolve("single-$index.json").writeText(single)
            dir.resolve("multi-$index.json").writeText(multi)
            val vpn = SingBoxConfigBuilder.buildRuntimeConfigFromTopology(
                topology, settings.copy(serviceMode = ServiceMode.VPN, policyGroupsEnabled = true), active,
            )
            dir.resolve("vpn-$index.json").writeText(vpn)
        }
    }
}
