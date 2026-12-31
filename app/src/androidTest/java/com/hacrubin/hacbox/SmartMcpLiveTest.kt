package com.hacrubin.hacbox

import android.content.ContextWrapper
import android.content.Context
import com.hacrubin.hacbox.data.db.HacBoxDatabase
import com.hacrubin.hacbox.data.model.*
import com.hacrubin.hacbox.data.repo.HacBoxRepository
import com.hacrubin.hacbox.data.repo.validateCandidateConfig
import com.hacrubin.hacbox.data.sync.CloudSyncManager
import com.hacrubin.hacbox.libcore.AgentHostBridge
import com.hacrubin.hacbox.libcore.Libcore
import com.hacrubin.hacbox.service.AgentBridgeController
import com.hacrubin.hacbox.service.CoreController
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.*
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.Proxy
import java.net.ServerSocket
import java.net.URL
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

// Invoked by app_process64 with a private ContextWrapper and an in-memory Room DB.
// Replace only the VPN service lifecycle: never start an installed app or create a TUN.
internal suspend fun runSmartMcp(context: Context, db: HacBoxDatabase, repo: HacBoxRepository) {

    val app = HacBoxApp()
    ContextWrapper::class.java.getDeclaredMethod("attachBaseContext", Context::class.java)
        .apply { isAccessible = true }.invoke(app, context)

    val controller = CoreController(repo)
    fun bind(name: String, value: Any) {
        HacBoxApp::class.java.getDeclaredField(name).apply { isAccessible = true }.set(app, value)
    }
    bind("repository", repo)
    bind("database", db)
    bind("settingsRepository", repo.settings)
    bind("coreController", controller)
    bind("cloudSync", CloudSyncManager(context, repo, repo.settings, controller))
    fun port() = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }

    val group = repo.createManualGroup("fixture")
    val other = repo.createManualGroup("inactive")
    suspend fun node(name: String, id: Long) = repo.saveProfile(
        0, id, name, ProxyConfig(protocol = ProxyProtocol.HTTP, server = "127.0.0.1", serverPort = 1),
    )
    val first = node("excluded", group)
    val second = node("https://qa-secret.invalid/opaque", group)
    node("other", other)
    val mixed = port()
    val local = generateSequence { port() }.first { it != mixed }
    repo.settings.update {
        it.copy(
            serviceMode = ServiceMode.PROXY_ONLY, mixedPort = mixed, allowLan = false,
            selectedProfileId = first, selectedGroupId = group, policyGroupsEnabled = false,
            outboundMode = OutboundMode.GLOBAL, smartMode = SmartModeSettings(),
            urlTestUrl = "http://127.0.0.1:1/", remoteMcp = RemoteMcpSettings(notifyOnWrite = false),
        )
    }
    val initial = repo.settings.current()
    val bridge = AgentBridgeController(app)
    val reloaded = LinkedBlockingQueue<Boolean>()
    suspend fun start(reload: Boolean) {
        val settings = repo.settings.current()
        check(settings.serviceMode == ServiceMode.PROXY_ONLY && !settings.allowLan)

        val config = repo.validateCandidateConfig(app, settings, requireNodeForPreview = true).getOrThrow()
        check(Json.parseToJsonElement(config).jsonObject["inbounds"]!!.jsonArray.none {
            it.jsonObject["type"]?.jsonPrimitive?.content == "tun"
        })
        if (reload) Libcore.stopForReload()

        Libcore.start(config, -1, null)
    }
    start(false)
    @Suppress("UNCHECKED_CAST")
    (CoreController::class.java.getDeclaredField("_coreState").apply { isAccessible = true }
        .get(controller) as MutableStateFlow<CoreState>).value = CoreState.RUNNING

    Libcore.setAgentHostBridge(object : AgentHostBridge {
        override fun handleRpc(method: String, paramsJson: String): String {
            if (method != "agent/deferred/reload") return bridge.handleRpc(method, paramsJson)
            val ok = runCatching { runBlocking { start(true) } }.isSuccess
            reloaded.add(ok)
            return "{}"
        }
    })
    val keys = Json.parseToJsonElement(Libcore.newAgentSecretsJson()).jsonObject
    val token = keys.getValue("bearerToken").jsonPrimitive.content
    fun configure(scope: String) = Libcore.configureRemoteMcp(buildJsonObject {
        keys.forEach { (key, value) -> put(key, value) }
        put("local", true)
        put("localPort", local)
        put("mixedPort", mixed)
        put("permission", scope)
    }.toString())
    fun post(method: String, params: JsonObject): JsonObject {
        val body = buildJsonObject {
            put("id", 1)
            put("jsonrpc", "2.0")
            put("method", method)
            put("params", params)
        }
        val c = URL("http://127.0.0.1:$local/mcp").openConnection(Proxy.NO_PROXY) as HttpURLConnection
        try {
            c.connectTimeout = 4000
            c.readTimeout = 12000
            c.doOutput = true
            c.setRequestProperty("Content-Type", "application/json")
            c.setRequestProperty("Authorization", "Bearer $token")
            c.outputStream.use { it.write(body.toString().toByteArray()) }
            val response = c.inputStream.bufferedReader().use { it.readText() }
            check(token !in response && "qa-secret" !in response && "core_stopped" !in response)
            return Json.parseToJsonElement(response).jsonObject
        } finally {
            c.disconnect()
        }
    }
    fun call(action: String, fields: String = "", tool: String = "nodes", error: String = ""): JsonObject {
        val input = buildJsonObject {
            put("name", "hacbox_$tool")
            putJsonObject("arguments") {
                if (action.isNotEmpty()) put("action", action)
                Json.parseToJsonElement("{$fields}").jsonObject.forEach { (key, value) -> put(key, value) }
            }
        }
        val env = post("tools/call", input)
        if ("error" in env) {
            check(error == "invalid_parameters" && env.getValue("error").jsonObject["code"]?.jsonPrimitive?.int == -32602)
            return JsonObject(emptyMap())
        }
        val result = env.getValue("result").jsonObject
        val value = Json.parseToJsonElement(result.getValue("content").jsonArray[0].jsonObject.getValue("text").jsonPrimitive.content)
        val code = if (result["isError"]?.jsonPrimitive?.boolean == true) value.jsonObject["code"]?.jsonPrimitive?.content else ""
        check(code == error) { "$action returned $code, expected $error" }
        return value.jsonObject
    }
    fun waitForReload() = check(reloaded.poll(12, TimeUnit.SECONDS) == true)
    fun undo(receipt: JsonObject) {
        val result = call("apply", "\"snapshotId\":" + receipt.getValue("snapshotId"), "rollback")
        if (result["wouldReload"] == JsonPrimitive(true)) waitForReload()
    }
    val gid = "\"groupId\":$group"
    try {

        configure("readonly")

        val tools = post("tools/list", JsonObject(emptyMap())).getValue("result").jsonObject.getValue("tools").jsonArray
        check(tools.size == 10)
        val actions = tools.single { it.jsonObject["name"] == JsonPrimitive("hacbox_nodes") }.jsonObject
            .getValue("inputSchema").jsonObject.getValue("properties").jsonObject.getValue("action").jsonObject.getValue("enum").jsonArray
        check(actions.count { it.jsonPrimitive.content.startsWith("smart-") } == 5)
        val before = call("smart-get")
        call("smart-set", "\"enabled\":true", error = "permission_denied")
        call("smart-reset", error = "permission_denied")
        configure("control")
        call("smart-probe", error = "operation_failed")
        call("smart-select", gid, error = "invalid_parameters")
        call("smart-set", "\"enabled\":true,\"dryRun\":true")
        check(before == call("smart-get") && initial == repo.settings.current())
        println("PASS Android 10 tools, 5 actions, permissions, disabled, inactive and preview")
        for (bad in listOf("", "\"includeRegex\":\"[\"", "\"priorityRules\":\"bad:NaN\"",
            "\"strategy\":\"custom\",\"latencyWeight\":0,\"stabilityWeight\":0,\"throughputWeight\":0")) {
            call("smart-set", bad, error = "invalid_parameters")
        }
        val base = call("smart-set", "\"enabled\":true,\"strategy\":\"stability\",\"stickySession\":false")
        check(base["wouldReload"] == JsonPrimitive(false))
        val all = call("smart-set", "$gid,\"excludedNodeNames\":[\"excluded\",\"https://qa-secret.invalid/opaque\"]")
        call("smart-select", gid, error = "config_rejected")
        check(call("smart-get", gid)["candidateCount"] == JsonPrimitive(0))
        undo(all)
        val scoped = call("smart-set", "$gid,\"excludedNodeNames\":[\"excluded\"],\"toleranceMs\":0")
        val view = call("smart-get", gid)
        check(view["candidateIds"] == buildJsonArray { add(second) } && view["groupOverride"] == JsonPrimitive(true))
        check(view.getValue("effective").jsonObject["stickySession"] == JsonPrimitive(false))
        check(call("smart-select", "$gid,\"dryRun\":true")["wouldReload"] == JsonPrimitive(true))
        check(!repo.settings.current().smartMode.active)
        val sel = call("smart-select", gid)
        waitForReload()
        val status = call("", tool = "status").getValue("smart").jsonObject
        check(status["active"] == JsonPrimitive(true) && status["running"] == JsonPrimitive(true))
        check(status["resolvedNodeId"] == JsonPrimitive(second) && status["resolvedNodeName"] == JsonPrimitive("[redacted]"))
        check(repo.settings.current().selectedProfileId == second)
        println("PASS Android scoped exclusions, rollback, Smart selection and redacted live leaf")
        for (op in listOf("smart-probe", "smart-reset")) {
            check(call(op, "\"dryRun\":true")["dryRun"] == JsonPrimitive(true))
            check(call(op)["success"] == JsonPrimitive(true))
        }
        val otherNode = repo.getProfilesInGroup(other).single().id
        // An omitted group uses the active pool for candidates. Explicit scopes stay independent.
        val globalActiveView = call("smart-get")
        check(globalActiveView["groupOverride"] == JsonPrimitive(false))
        check(globalActiveView["candidateGroupId"] == JsonPrimitive(group))
        check(globalActiveView["candidateGroupOverride"] == JsonPrimitive(true))
        check(globalActiveView["candidateIds"] == buildJsonArray { add(second) })
        call("smart-set", "\"groupId\":$other,\"includeRegex\":\"[\"", error = "invalid_parameters")
        call("smart-set", "\"groupId\":0,\"includeRegex\":\"[\"", error = "invalid_parameters")
        val otherEdit = call("smart-set", "\"groupId\":$other,\"includeRegex\":\"(?i)other\",\"priorityRules\":\"(?i)other-\\\\d?:1.5\"")
        val otherView = call("smart-get", "\"groupId\":$other")
        check(otherView["candidateIds"] == buildJsonArray { add(otherNode) })
        check(otherView.getValue("effective").jsonObject["includeRegex"] == JsonPrimitive("(?i)other"))
        check(otherView.getValue("effective").jsonObject["priorityRules"] == JsonPrimitive("(?i)other-\\d?:1.5"))
        // An unchanged write should not consume an undo slot.
        check(call("smart-set", "\"groupId\":$other,\"includeRegex\":\"(?i)other\"")["canUndo"] == JsonPrimitive(false))
        undo(otherEdit)
        call("smart-set", "$gid,\"excludeRegex\":\".*\"", error = "config_rejected")
        val globalEdit = call("smart-set", "\"groupId\":0,\"toleranceMs\":20")
        val inactiveEdit = call("smart-set", "\"groupId\":$other,\"toleranceMs\":229")
        check(globalEdit["wouldReload"] == JsonPrimitive(false))
        check(inactiveEdit["wouldReload"] == JsonPrimitive(false))
        undo(globalEdit)
        check(repo.settings.current().smartMode.effectiveGroupConfig(other).toleranceMs == 229)
        undo(inactiveEdit)
        check(reloaded.poll(800, TimeUnit.MILLISECONDS) == null)
        val clear = call("smart-set", "$gid,\"excludedNodeNames\":[]")
        waitForReload()
        check(call("smart-get", gid)["candidateCount"] == JsonPrimitive(2))
        // DIRECT updates the fallback without reloading the running core.
        call("mode-set", "\"mode\":\"DIRECT\"", "proxy_control")
        waitForReload()
        val directExcl = call("smart-set", "$gid,\"excludedNodeNames\":[\"excluded\"]")
        check(directExcl["wouldReload"] == JsonPrimitive(false))
        check(repo.settings.current().selectedProfileId == second)
        undo(directExcl)
        call("mode-set", "\"mode\":\"GLOBAL\"", "proxy_control")
        waitForReload()
        undo(clear)
        check(call("smart-get", gid)["candidateIds"] == buildJsonArray { add(second) })
        undo(sel)
        check(repo.settings.current().selectedProfileId == first && !repo.settings.current().smartMode.active)
        undo(scoped)
        check(call("smart-get", gid)["groupOverride"] == JsonPrimitive(false))
        undo(base)
        check(repo.settings.current() == initial)
        println("PASS Android probe, reset, reload scope, clear, complete undo and listener continuity")
        val enable = call("smart-set", "\"enabled\":true")
        val editA = call("smart-set", "$gid,\"toleranceMs\":38")
        val editB = call("smart-set", "\"groupId\":$other,\"toleranceMs\":229")
        val selectB = call("smart-select", "\"groupId\":$other")
        waitForReload()
        undo(editA)
        val after = repo.settings.current()
        check(after.smartMode.activeGroupId == other && after.selectedProfileId == otherNode)
        check(after.smartMode.effectiveGroupConfig(other).toleranceMs == 229)

        // Removing B's override would now exclude its only node, even while Smart is paused.
        val excludeB = call("smart-set", "\"excludeRegex\":\"^other$\"")
        call("mode-set", "\"mode\":\"DIRECT\"", "proxy_control")
        waitForReload()
        val paused = repo.settings.current()
        call("apply", "\"snapshotId\":" + editB.getValue("snapshotId"), "rollback", "config_rejected")
        check(repo.settings.current() == paused)
        undo(excludeB)
        check(reloaded.poll(800, TimeUnit.MILLISECONDS) == null)
        call("mode-set", "\"mode\":\"GLOBAL\"", "proxy_control")
        waitForReload()
        undo(selectB)
        undo(editB)
        undo(enable)
        check(repo.settings.current() == initial)
        println("PASS Android undo preserves a later subscription and Smart selection")
        call("smart-set", "\"enabled\":true")
        call("smart-select", gid)
        waitForReload()
        call("select", "\"id\":\"$first\"")
        waitForReload()
        check(!repo.settings.current().smartMode.active)
        println("PASS Android manual deselection")
        call("set", "\"settings\":{\"policyGroupsEnabled\":true}", "settings")
        waitForReload()
        call("smart-select", gid, error = "invalid_parameters")
        call("set", "\"settings\":{\"policyGroupsEnabled\":false}", "settings")
        waitForReload()
        call("mode-set", "\"mode\":\"DIRECT\"", "proxy_control")
        waitForReload()
        call("smart-select", gid, error = "invalid_parameters")
        call("mode-set", "\"mode\":\"GLOBAL\"", "proxy_control")
        waitForReload()
        call("smart-set", "$gid,\"excludedNodeNames\":[\"excluded\"]")
        call("smart-select", gid)
        waitForReload()
        call("node-delete", "\"id\":\"$second\"")
        waitForReload()
        check(!repo.settings.current().smartMode.active)
        call("smart-select", "\"groupId\":$other")
        waitForReload()
        configure("admin")
        call("group-delete", "\"groupId\":$other")
        waitForReload()
        check(!repo.settings.current().smartMode.active && repo.getGroup(other) == null)
        println("PASS Android policy, DIRECT, last eligible node and active group deletion")
    } finally {
        Libcore.closeRemoteMcp()
        Libcore.setAgentHostBridge(null)
    }
}
