package com.hacrubin.hacbox.data.repo

import okhttp3.ConnectionPool
import okhttp3.Dns
import okhttp3.OkHttpClient
import java.net.Inet6Address
import java.net.InetAddress
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

// OkHttp 4 tries addresses serially. Keep Android's preferred family first,
// then try the other family before another address of the same kind.
internal fun interleaveDualStackAddresses(addresses: List<InetAddress>): List<InetAddress> {
    if (addresses.size < 2) return addresses
    val preferV6 = addresses.first() is Inet6Address
    val (first, second) = addresses.partition { (it is Inet6Address) == preferV6 }
    if (second.isEmpty()) return addresses
    return buildList(addresses.size) {
        for (i in 0 until maxOf(first.size, second.size)) {
            first.getOrNull(i)?.let { add(it) }
            second.getOrNull(i)?.let { add(it) }
        }
    }
}

internal object SubscriptionDns : Dns {
    override fun lookup(hostname: String): List<InetAddress> =
        interleaveDualStackAddresses(Dns.SYSTEM.lookup(hostname))
}

/**
 * Single shared OkHttp foundation (one Dispatcher thread pool + one bounded ConnectionPool)
 * derived via [newBuilder] across subscriptions, egress probing, rule-sets, updates, and WebDAV.
 */
internal object SharedHttpClients {
    private val initialized = AtomicBoolean(false)

    val base: OkHttpClient by lazy {
        initialized.set(true)
        OkHttpClient.Builder()
            .connectionPool(ConnectionPool(4, 90, TimeUnit.SECONDS))
            .build()
    }

    fun newBuilder(): OkHttpClient.Builder = base.newBuilder()

    fun evictIdleConnections() {
        if (!initialized.get()) return
        runCatching { base.connectionPool.evictAll() }
    }
}
