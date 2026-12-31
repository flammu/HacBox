package com.hacrubin.hacbox.data.repo

import com.hacrubin.hacbox.data.db.ProxyProfileEntity
import com.hacrubin.hacbox.data.model.ActiveConnection
import com.hacrubin.hacbox.ui.i18n.StringsEn
import com.hacrubin.hacbox.ui.i18n.StringsZhCn
import com.hacrubin.hacbox.ui.screens.ConnectionRate
import com.hacrubin.hacbox.ui.screens.buildConnectionSummary
import com.hacrubin.hacbox.ui.screens.isDirectConnection
import com.hacrubin.hacbox.ui.screens.resolveConnectionHopLabel
import com.hacrubin.hacbox.ui.screens.routeOutboundLabel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.InetAddress

class IssueFixesTest {

    @Test
    fun subscriptionDnsPreservesPreferredFamilyAndAlternates() {
        val v6a = InetAddress.getByName("2001:db8::1")
        val v6b = InetAddress.getByName("2001:db8::2")
        val v6c = InetAddress.getByName("2001:db8::3")
        val v4a = InetAddress.getByName("192.0.2.1")
        val v4b = InetAddress.getByName("192.0.2.2")

        val out = interleaveDualStackAddresses(listOf(v6a, v6b, v6c, v4a, v4b))
        assertEquals(listOf(v6a, v4a, v6b, v4b, v6c), out)
        assertEquals(listOf(v4a, v6a, v4b), interleaveDualStackAddresses(listOf(v4a, v4b, v6a)))
        assertTrue(SharedHttpClients.base.dns === okhttp3.Dns.SYSTEM)

        // Single-family inputs stay in original order.
        assertEquals(listOf(v6a, v6b), interleaveDualStackAddresses(listOf(v6a, v6b)))
        assertEquals(listOf(v4a, v4b), interleaveDualStackAddresses(listOf(v4a, v4b)))
    }

    @Test
    fun connectionHopResolutionNeverLeaksNodeIdAndPreservesDirectClassification() {
        val names = mapOf(5700L to "🇭🇰 香港 01 [S]", 42L to "direct")
        assertEquals(
            "香港 01 [S]",
            ActiveConnection().resolveConnectionHopLabel("node_5700", names, stripGroupEmojis = true, deletedFallback = StringsZhCn.trafficDeletedNode),
        )
        assertEquals(
            StringsZhCn.trafficDeletedNode,
            ActiveConnection().resolveConnectionHopLabel("node_9999", names, stripGroupEmojis = true, deletedFallback = StringsZhCn.trafficDeletedNode),
        )
        assertEquals(
            "Deleted node",
            ActiveConnection().resolveConnectionHopLabel("node:9999", names, stripGroupEmojis = false, deletedFallback = StringsEn.trafficDeletedNode),
        )

        val conn = ActiveConnection(
            id = "c1",
            network = "tcp",
            destination = "example.com:443",
            domain = "example.com",
            outbound = "node_5700",
            outboundType = "shadowsocks",
            isDirect = false,
            chains = listOf("主选择", "自动优选", "node_5700"),
            rule = "rule_set=geosite-geolocation-!cn",
        )
        val summary = buildConnectionSummary(
            conn = conn,
            appLabel = "Browser",
            rate = ConnectionRate(),
            isClosed = false,
            nowWallMs = 2_000L,
            closedAtMs = null,
            strings = StringsZhCn,
            profileNamesById = names,
            stripGroupEmojis = true,
        )
        assertTrue(summary.contains("主选择 → 自动优选 → 香港 01 [S]"))
        assertFalse(summary.contains("node_5700"))

        // A proxy node literally named "direct" must not be misclassified as a direct route.
        val proxyNamedDirect = ActiveConnection(
            id = "c2",
            network = "tcp",
            destination = "example.com:443",
            outbound = "direct",
            outboundType = "shadowsocks",
            isDirect = false,
        )
        assertFalse(isDirectConnection(proxyNamedDirect))
        val resolved = proxyNamedDirect.copy(labelsResolved = true, outboundType = "")
        assertFalse(isDirectConnection(resolved))
        assertEquals("node_42", resolved.resolveConnectionHopLabel("node_42", names, false, "deleted"))
        assertTrue(
            isDirectConnection(
                ActiveConnection(id = "c3", network = "tcp", destination = "example.com:80", outbound = "direct", isDirect = false),
            ),
        )
    }

    @Test
    fun routeLabelsHideMissingIdsButKeepLiteralGroupNames() {
        val profiles = mapOf(42L to ProxyProfileEntity(id = 42, groupId = 1, name = "Fixture"))
        for (raw in listOf("node:42", "node_42")) {
            assertEquals("Fixture", routeOutboundLabel(raw, profiles, false, StringsEn))
            assertEquals(StringsEn.trafficDeletedNode, routeOutboundLabel(raw, emptyMap(), false, StringsEn))
        }
        assertEquals("node_42", routeOutboundLabel("pg:node_42", emptyMap(), false, StringsEn))
        assertEquals("node_local", routeOutboundLabel("node_local", emptyMap(), false, StringsEn))
    }

    @Test
    fun loopbackDirectRetryOnlyTriggersForLoopbackGatewayOrTransportFailure() {
        assertTrue(isLoopbackSubscriptionHost("127.0.0.1"))
        assertTrue(isLoopbackSubscriptionHost("127.0.1.5"))
        assertTrue(isLoopbackSubscriptionHost("localhost"))
        assertTrue(isLoopbackSubscriptionHost("sub.localhost."))
        assertTrue(isLoopbackSubscriptionHost("::1"))
        assertTrue(isLoopbackSubscriptionHost("[::1]"))
        assertTrue(isLoopbackSubscriptionHost("::ffff:127.0.0.1"))
        assertFalse(isLoopbackSubscriptionHost("example.com"))
        assertFalse(isLoopbackSubscriptionHost("198.51.100.1"))
        assertFalse(isLoopbackSubscriptionHost("localhost.example.com"))

        // Loopback recovers on proxy gateway errors (502/503/504) or transport failure, never on 403.
        assertTrue(shouldRetryLoopbackSubscriptionDirect("127.0.0.1", 7890, 502, false))
        assertTrue(shouldRetryLoopbackSubscriptionDirect("localhost", 7890, null, true))
        assertFalse(shouldRetryLoopbackSubscriptionDirect("127.0.0.1", 7890, 403, false))
        assertFalse(shouldRetryLoopbackSubscriptionDirect("127.0.0.1", 0, 502, false))

        // Remote hosts never retry outside the proxy.
        assertFalse(shouldRetryLoopbackSubscriptionDirect("sub.example.com", 7890, 502, false))
        assertFalse(shouldRetryLoopbackSubscriptionDirect("sub.example.com", 7890, null, true))
    }
}
