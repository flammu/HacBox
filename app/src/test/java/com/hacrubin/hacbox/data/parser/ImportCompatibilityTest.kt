package com.hacrubin.hacbox.data.parser

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ImportCompatibilityTest {
    @Test
    fun shareLinksKeepTransportOptions() {
        val links = listOf(
            "https://node.example:8443?sni=edge.example&insecure=1",
            "hysteria2://demo@node.example:443?upmbps=21&downmbps=37",
            "anytls://demo@node.example:443?pbk=fixture&sid=abcd&fp=chrome",
            "juicity://demo:fixture@node.example:443?alpn=h3",
            "tt://demo:fixture@node.example:443?alpn=h2",
            "masque://node.example:443?alpn=h3",
        )
        for (uri in links) {
            val original = requireNotNull(ShareLinkParser.parseLine(uri)).config
            val exported = ShareLinkParser.exportLink("sample", original)
            assertTrue(uri.substringBefore(":"), exported.isNotBlank())
            val cfg = requireNotNull(ShareLinkParser.parseLine(exported)).config
            when (uri.substringBefore(":")) {
                "https" -> assertTrue(cfg.sni == "edge.example" && cfg.allowInsecure)
                "hysteria2" -> assertTrue(cfg.upMbps == 21 && cfg.downMbps == 37)
                "anytls" -> assertTrue(cfg.realityEnabled && cfg.realityPublicKey == "fixture" && cfg.realityShortId == "abcd")
                "tt" -> assertEquals(listOf("h2"), cfg.alpn)
                else -> assertEquals(listOf("h3"), cfg.alpn)
            }
        }
        assertNull(ShareLinkParser.parseLine("https://node.example:443?sni=host.example&token=fixture"))
    }

    @Test
    fun xtlsImportsTheMatchingStreamSettings() {
        val cfg = SubscriptionParser.parseContent("""
            {"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"relay.example","port":443,
            "users":[{"id":"demo"}]}]},"streamSettings":{"security":"xtls",
            "xtlsSettings":{"serverName":"edge.example","fingerprint":"chrome","alpn":["h2"]}}}]}
        """.trimIndent()).single().config
        assertTrue(cfg.tlsEnabled)
        assertEquals("edge.example", cfg.sni)
        assertEquals("chrome", cfg.utlsFingerprint)
        assertEquals(listOf("h2"), cfg.alpn)
    }

    @Test
    fun tuicShareRetainsEarlyDataAndAlpn() {
        val node = requireNotNull(ShareLinkParser.parseLine(
            "tuic://demo:fixture@node.example:443?reduce_rtt=1&alpn=h3&sni=node.example",
        ))
        val link = ShareLinkParser.exportLink("test", node.config)
        val restored = requireNotNull(ShareLinkParser.parseLine(link))
        assertTrue(restored.config.zeroRttHandshake)
        assertEquals(listOf("h3"), restored.config.alpn)
    }

    @Test
    fun httpPageCannotReplaceTheProxyList() {
        for (url in listOf("https://error.example", "http://error.example:80/login", "https://error.example:443/?token=test")) {
            assertNull(ShareLinkParser.parseLine(url))
        }
        val proxy = requireNotNull(ShareLinkParser.parseLine("https://node.example:8443"))
        val exported = ShareLinkParser.exportLink("test", proxy.config.copy(
            serverDns = "dns.example", serverDnsFallbacks = listOf("alt.example"),
        ))
        assertTrue(exported.isNotEmpty())
        assertTrue(requireNotNull(ShareLinkParser.parseLine("vless://demo@node.example:443?security=xtls")).config.tlsEnabled)
        assertEquals(1500, bandwidthMbps("1.5 Gbps", 0))
        assertEquals(2, bandwidthMbps("2048 Kbps", 0))
    }

    @Test
    fun yamlTextAndMieruDialerSurviveImport() {
        val parsed = SubscriptionParser.parseContent("""
            proxies:
              - name: NO
                type: mieru
                server: node.example
                port: 8443
                username: 0123
                password: 0012
                dialer:
                  protocol: socks5
                  host: relay.example
                  port: 1080
                  socks5-udp-associate: true
        """.trimIndent()).single()
        assertEquals("NO", parsed.name)
        assertEquals("0123", parsed.config.username)
        assertEquals("0012", parsed.config.password)
        assertEquals("relay.example", parsed.config.mieruDialerHost)
        assertTrue(parsed.config.mieruDialerUdpAssociate)
    }

    @Test
    fun scalarWireGuardAddressSurvivesImport() {
        val wg = SubscriptionParser.parseContent("""
            {"outbounds":[{"type":"wireguard","server":"wg.example","server_port":1234,
            "local_address":"192.0.2.3/32","private_key":"fixture","peer_public_key":"peer"}]}
        """.trimIndent()).single()
        assertEquals(listOf("192.0.2.3/32"), wg.config.wgLocalAddresses)
    }
}
