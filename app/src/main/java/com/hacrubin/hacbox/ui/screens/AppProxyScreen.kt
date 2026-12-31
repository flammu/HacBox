package com.hacrubin.hacbox.ui.screens

import android.Manifest
import android.app.AppOpsManager
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Process
import android.os.SystemClock
import android.provider.Settings
import android.util.LruCache
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.graphics.drawable.toBitmap
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.hacrubin.hacbox.data.model.AppSettings
import com.hacrubin.hacbox.data.repo.SmartAppClassifier
import com.hacrubin.hacbox.data.repo.SmartAppInput
import com.hacrubin.hacbox.data.repo.SmartAppPreset
import com.hacrubin.hacbox.data.repo.SmartMatchReason
import com.hacrubin.hacbox.ui.components.HacGlyph
import com.hacrubin.hacbox.ui.components.HacIcon
import com.hacrubin.hacbox.ui.components.PrismBottomSheet
import com.hacrubin.hacbox.ui.components.PrismCheckbox
import com.hacrubin.hacbox.ui.components.PrismDialog
import com.hacrubin.hacbox.ui.components.PrismDropdownRow
import com.hacrubin.hacbox.ui.components.PrismGroupLabel
import com.hacrubin.hacbox.ui.components.PrismGroupedCard
import com.hacrubin.hacbox.ui.components.PrismHairlineDivider
import com.hacrubin.hacbox.ui.components.PrismHeaderDefaults
import com.hacrubin.hacbox.ui.components.PrismMenuAction
import com.hacrubin.hacbox.ui.components.PrismMotion
import com.hacrubin.hacbox.ui.components.PrismOverscrollStyle
import com.hacrubin.hacbox.ui.components.PrismPopoverMenu
import com.hacrubin.hacbox.ui.components.PrismSearchBar
import com.hacrubin.hacbox.ui.components.PrismSecondaryHeader
import com.hacrubin.hacbox.ui.components.PrismSwitchRow
import com.hacrubin.hacbox.ui.components.PrismTopIconButton
import com.hacrubin.hacbox.ui.components.prismImeAndNavPadding
import com.hacrubin.hacbox.ui.components.prismPressable
import com.hacrubin.hacbox.ui.components.prismRowClickable
import com.hacrubin.hacbox.ui.components.prismVerticalOverscroll
import com.hacrubin.hacbox.ui.i18n.HacBoxStrings
import com.hacrubin.hacbox.ui.i18n.LocalStrings
import com.hacrubin.hacbox.ui.theme.LocalPrismSurfaces
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.hazeSource
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.io.File
import java.util.concurrent.atomic.AtomicLong

@Serializable
internal data class InstalledAppItem(
    val label: String,
    val packageName: String,
    val isSystem: Boolean,
    val lastUpdateTime: Long = 0L,
    val hasInternet: Boolean = true,
    val installerPackage: String? = null,
)

private val PACKAGE_NAME_REGEX = Regex("""^[a-zA-Z][a-zA-Z0-9_]*(?:\.[a-zA-Z][a-zA-Z0-9_]*)+$""")

internal fun parsePackageNamesClipboard(
    raw: String,
    selfPackageName: String = SmartAppClassifier.DEFAULT_SELF_PACKAGE,
): Set<String> {
    if (raw.isBlank()) return emptySet()
    val selfLower = selfPackageName.trim().lowercase()
    return raw.split('\n', '\r', ',', ';', ' ', '\t')
        .asSequence()
        .map { it.trim() }
        .filter { it.length in 3..255 && PACKAGE_NAME_REGEX.matches(it) && it.lowercase() != selfLower }
        .toCollection(LinkedHashSet())
}

internal object InstalledAppsPermission {
    const val PERMISSION_GET_INSTALLED_APPS = "com.android.permission.GET_INSTALLED_APPS"

    enum class State { GRANTED, DENIED, UNKNOWN }

    private val RESTRICTIVE_OEM_BRANDS = setOf(
        "oppo", "oneplus", "realme", "xiaomi", "redmi", "poco",
        "vivo", "iqoo", "huawei", "honor", "meizu", "nubia",
    )

    fun isRomRuntimePermissionDeclared(context: Context): Boolean =
        runCatching {
            context.packageManager.getPermissionInfo(PERMISSION_GET_INSTALLED_APPS, 0) != null
        }.getOrDefault(false)

    private fun checkAppOpsState(context: Context): State {
        val appOps = context.getSystemService(Context.APP_OPS_SERVICE) as? AppOpsManager ?: return State.UNKNOWN
        val uid = Process.myUid()
        val pkg = context.packageName

        fun evalMode(mode: Int): State = when (mode) {
            AppOpsManager.MODE_ALLOWED -> State.GRANTED
            AppOpsManager.MODE_IGNORED, AppOpsManager.MODE_ERRORED, AppOpsManager.MODE_DEFAULT -> State.DENIED
            else -> State.UNKNOWN
        }

        val candidateOps = buildList {
            runCatching { AppOpsManager.permissionToOp(PERMISSION_GET_INSTALLED_APPS) }
                .getOrNull()
                ?.takeIf { it.isNotBlank() }
                ?.let { add(it) }
            add("android:get_installed_apps")
            add("GET_INSTALLED_APPS")
        }.distinct()

        for (opStr in candidateOps) {
            val mode = runCatching {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    appOps.unsafeCheckOpNoThrow(opStr, uid, pkg)
                } else {
                    @Suppress("DEPRECATION")
                    appOps.checkOpNoThrow(opStr, uid, pkg)
                }
            }.getOrNull() ?: continue
            val st = evalMode(mode)
            if (st != State.UNKNOWN) return st
        }

        // Reflection fallback for OEMs exposing OP_GET_INSTALLED_APPS integer code
        val reflectedMode = runCatching {
            val field = AppOpsManager::class.java.getDeclaredField("OP_GET_INSTALLED_APPS")
            field.isAccessible = true
            val opCode = field.getInt(null)
            val method = AppOpsManager::class.java.getMethod(
                "checkOpNoThrow",
                Int::class.javaPrimitiveType,
                Int::class.javaPrimitiveType,
                String::class.java,
            )
            method.invoke(appOps, opCode, uid, pkg) as? Int
        }.getOrNull()
        if (reflectedMode != null) {
            val st = evalMode(reflectedMode)
            if (st != State.UNKNOWN) return st
        }
        return State.UNKNOWN
    }

    fun checkState(context: Context): State {
        val opState = checkAppOpsState(context)
        if (opState != State.UNKNOWN) return opState
        if (isRomRuntimePermissionDeclared(context)) {
            return if (ContextCompat.checkSelfPermission(context, PERMISSION_GET_INSTALLED_APPS) == PackageManager.PERMISSION_GRANTED) {
                State.GRANTED
            } else {
                State.DENIED
            }
        }
        return State.UNKNOWN
    }

    /**
     * Prevents cold-start Application.onCreate() prewarm from silently triggering
     * OEM GET_INSTALLED_APPS prompts before the user opens Per-App Proxy.
     */
    fun canPrewarmSilently(context: Context): Boolean {
        if (InstalledAppsCache.hasDiskCache(context)) return true
        return when (checkState(context)) {
            State.GRANTED -> true
            State.DENIED -> false
            State.UNKNOWN -> {
                val brand = (Build.BRAND ?: "").lowercase()
                val mfr = (Build.MANUFACTURER ?: "").lowercase()
                brand !in RESTRICTIVE_OEM_BRANDS && mfr !in RESTRICTIVE_OEM_BRANDS
            }
        }
    }

    fun openAppPermissionSettings(context: Context) {
        val intent = Intent(
            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
            Uri.fromParts("package", context.packageName, null),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching { context.startActivity(intent) }
    }
}

internal data class InstalledAppsRefreshResult(
    val apps: List<InstalledAppItem>,
    val likelyRestricted: Boolean,
)

internal data class AppListRefreshRequest(
    val seq: Int = 0,
    val forceFullRelabel: Boolean = false,
)

internal data class InstalledPackageSnapshot(
    val packageName: String,
    val isSystem: Boolean,
    val lastUpdateTime: Long,
    val hasInternet: Boolean = true,
    val installerPackage: String? = null,
)

/**
 * Multi-tier installed-app cache designed for instant (<10ms) cold-start opens matching system App Manager:
 *  1) RAM cache + reactive StateFlow for 0ms re-opens and cross-screen synchronization.
 *  2) Persistent JSON disk cache in cacheDir keyed by (packageName, lastUpdateTime) so cold starts
 *     display the full list immediately without calling PackageManager.getApplicationLabel() on 400+ APKs.
 *  3) Incremental diff refresh: reuses cached labels & installer metadata whenever PackageInfo.lastUpdateTime
 *     is unchanged, and resolves only newly installed / updated packages in parallel (user apps prioritized first).
 *  4) Background prewarm triggered from HacBoxApp.onCreate() ONLY when permission is already granted.
 */
internal object InstalledAppsCache {
    private const val LEGACY_CACHE_FILE = "installed_apps_cache_v1.json"
    private const val CACHE_FILE = "installed_apps_cache_v2.json"
    private const val ICON_SIZE_PX = 72
    private const val ICON_CACHE_MAX_KB = 1536
    private val json = Json { ignoreUnknownKeys = true }
    private val refreshMutex = Mutex()
    private val cacheStateLock = Any()
    private val iconStateLock = Any()
    private val trimGeneration = AtomicLong(0L)
    private val iconGeneration = AtomicLong(0L)

    private val _appsFlow = MutableStateFlow<List<InstalledAppItem>?>(null)
    val appsFlow: StateFlow<List<InstalledAppItem>?> = _appsFlow.asStateFlow()

    val apps: List<InstalledAppItem>?
        get() = _appsFlow.value

    private val iconsLazy = lazy {
        object : LruCache<String, ImageBitmap>(ICON_CACHE_MAX_KB) {
            override fun sizeOf(key: String, value: ImageBitmap): Int =
                ((value.width.toLong() * value.height.toLong() * 4L) / 1024L).toInt().coerceAtLeast(1)
        }
    }
    val icons: LruCache<String, ImageBitmap>
        get() = iconsLazy.value

    private val iconDecodeSemaphore = Semaphore(6)

    internal fun currentIconGeneration(): Long = iconGeneration.get()

    internal fun currentTrimGeneration(): Long = trimGeneration.get()

    fun trimMemory(clearAppList: Boolean) {
        synchronized(iconStateLock) {
            iconGeneration.incrementAndGet()
            if (iconsLazy.isInitialized()) {
                icons.evictAll()
            }
        }
        if (clearAppList) {
            synchronized(cacheStateLock) {
                trimGeneration.incrementAndGet()
                _appsFlow.value = null
            }
        }
    }

    internal fun evictIcons(staleIconPackages: Collection<String>) {
        if (staleIconPackages.isEmpty()) return
        synchronized(iconStateLock) {
            iconGeneration.incrementAndGet()
            if (iconsLazy.isInitialized()) {
                for (pkg in staleIconPackages) {
                    icons.remove(pkg)
                }
            }
        }
    }

    internal fun hydrateIfEmpty(
        items: List<InstalledAppItem>,
        expectedTrimGen: Long = trimGeneration.get(),
    ): List<InstalledAppItem> {
        if (items.isNotEmpty()) {
            synchronized(cacheStateLock) {
                if (trimGeneration.get() == expectedTrimGen && _appsFlow.value == null) {
                    _appsFlow.value = items
                }
            }
        }
        return _appsFlow.value ?: items
    }

    internal fun publishSnapshot(
        items: List<InstalledAppItem>,
        staleIconPackages: Collection<String> = emptyList(),
        expectedTrimGen: Long = trimGeneration.get(),
        onEvictStaleIcons: ((Collection<String>) -> Unit)? = null,
    ): Boolean {
        if (staleIconPackages.isNotEmpty()) {
            evictIcons(staleIconPackages)
            onEvictStaleIcons?.invoke(staleIconPackages)
        }
        synchronized(cacheStateLock) {
            if (trimGeneration.get() != expectedTrimGen) {
                return false
            }
            _appsFlow.value = items
            return true
        }
    }

    private fun cacheFile(context: Context): File = File(context.cacheDir, CACHE_FILE)

    fun hasDiskCache(context: Context): Boolean = cacheFile(context).let { it.exists() && it.length() > 16L }

    fun readDiskCache(
        context: Context,
        expectedTrimGen: Long = trimGeneration.get(),
    ): List<InstalledAppItem>? {
        _appsFlow.value?.let { return it }
        val file = cacheFile(context)
        if (!file.exists()) return null
        val parsed = runCatching {
            json.decodeFromString<List<InstalledAppItem>>(file.readText())
        }.getOrNull()?.takeIf { it.isNotEmpty() } ?: return null
        return hydrateIfEmpty(parsed, expectedTrimGen = expectedTrimGen)
    }

    private fun writeDiskCache(context: Context, items: List<InstalledAppItem>) {
        runCatching {
            val file = cacheFile(context)
            val tmp = File(context.cacheDir, "$CACHE_FILE.tmp")
            tmp.writeText(json.encodeToString(items))
            if (file.exists()) file.delete()
            tmp.renameTo(file)
            File(context.cacheDir, LEGACY_CACHE_FILE).takeIf { it.exists() }?.delete()
        }
    }

    private fun resolveInstallerPackage(pm: PackageManager, packageName: String): String? =
        runCatching {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                pm.getInstallSourceInfo(packageName).installingPackageName
            } else {
                @Suppress("DEPRECATION")
                pm.getInstallerPackageName(packageName)
            }
        }.getOrNull()?.trim()?.takeIf { it.isNotEmpty() }

    suspend fun prewarm(context: Context) {
        withContext(Dispatchers.IO) {
            readDiskCache(context)
            refreshIncremental(context, forceFullRelabel = false, onProgressiveUpdate = null)
        }
    }

    suspend fun resolvePackageLabels(
        context: Context,
        packageNames: Collection<String>,
        knownLabels: Map<String, String> = emptyMap(),
    ): Map<String, String> {
        val missing = packageNames.asSequence()
            .map { it.trim() }
            .filter { it.isNotBlank() && it !in knownLabels }
            .distinct()
            .toList()
        if (missing.isEmpty()) return emptyMap()
        return withContext(Dispatchers.IO) {
            val pm = context.packageManager
            val resolved = HashMap<String, String>(missing.size)
            for (pkg in missing) {
                val label = runCatching {
                    val info = pm.getApplicationInfo(pkg, 0)
                    info.nonLocalizedLabel?.toString()?.takeIf { it.isNotBlank() }
                        ?: pm.getApplicationLabel(info)?.toString()?.takeIf { it.isNotBlank() }
                }.getOrNull()
                if (label != null) resolved[pkg] = label
            }
            resolved
        }
    }

    internal suspend fun refreshWithPackages(
        priorList: List<InstalledAppItem>,
        packages: List<InstalledPackageSnapshot>,
        permDenied: Boolean,
        forceFullRelabel: Boolean,
        resolveLabel: (InstalledPackageSnapshot) -> String,
        resolveInstaller: (InstalledPackageSnapshot) -> String? = { it.installerPackage },
        onProgressiveUpdate: ((List<InstalledAppItem>) -> Unit)? = null,
        onPersist: ((List<InstalledAppItem>) -> Unit)? = null,
        onEvictStaleIcons: ((Collection<String>) -> Unit)? = null,
        expectedTrimGen: Long = trimGeneration.get(),
    ): InstalledAppsRefreshResult = coroutineScope {
        val existingByPkg = if (forceFullRelabel) {
            emptyMap()
        } else {
            priorList.associateBy { it.packageName }
        }
        val (userPkgs, systemPkgs) = packages.partition { !it.isSystem }
        val likelyRestricted = permDenied || userPkgs.isEmpty()

        suspend fun resolveBucket(bucket: List<InstalledPackageSnapshot>): List<InstalledAppItem> = coroutineScope {
            if (bucket.isEmpty()) return@coroutineScope emptyList()
            val workers = 6.coerceAtMost(bucket.size)
            val chunkSize = (bucket.size + workers - 1) / workers
            bucket.chunked(chunkSize).map { chunk ->
                async(Dispatchers.IO) {
                    chunk.map { pkg ->
                        val cached = existingByPkg[pkg.packageName]
                        if (cached != null &&
                            cached.lastUpdateTime == pkg.lastUpdateTime &&
                            cached.isSystem == pkg.isSystem &&
                            cached.hasInternet == pkg.hasInternet
                        ) {
                            cached
                        } else {
                            InstalledAppItem(
                                label = resolveLabel(pkg).ifBlank { pkg.packageName },
                                packageName = pkg.packageName,
                                isSystem = pkg.isSystem,
                                lastUpdateTime = pkg.lastUpdateTime,
                                hasInternet = pkg.hasInternet,
                                installerPackage = resolveInstaller(pkg),
                            )
                        }
                    }
                }
            }.awaitAll().flatten()
        }

        // Fast path: emit partial user apps ONLY to the active screen callback on true cold start.
        // Never publish partial user-only results into shared _appsFlow so mid-scan cancellation
        // cannot leave the global cache missing system apps.
        val userItems = resolveBucket(userPkgs).sortedBy { it.label.lowercase() }
        if (!likelyRestricted && priorList.isEmpty() && userItems.isNotEmpty()) {
            onProgressiveUpdate?.invoke(userItems)
        }

        // Resolve system apps (near-instant when cached via lastUpdateTime match)
        val systemItems = resolveBucket(systemPkgs)
        val merged = (userItems + systemItems).sortedBy { it.label.lowercase() }
        // Never overwrite cache with a permission-blocked / 0-user-apps snapshot
        if (!likelyRestricted && userItems.isNotEmpty()) {
            val currentUpdateByPkg = HashMap<String, Long>(packages.size)
            for (pkg in packages) {
                currentUpdateByPkg[pkg.packageName] = pkg.lastUpdateTime
            }
            val staleIcons = ArrayList<String>()
            for (old in priorList) {
                val curUpdated = currentUpdateByPkg[old.packageName]
                if (curUpdated == null || curUpdated != old.lastUpdateTime) {
                    staleIcons.add(old.packageName)
                }
            }
            publishSnapshot(
                items = merged,
                staleIconPackages = staleIcons,
                expectedTrimGen = expectedTrimGen,
                onEvictStaleIcons = onEvictStaleIcons,
            )
            onPersist?.invoke(merged)
        }
        InstalledAppsRefreshResult(
            apps = merged,
            likelyRestricted = likelyRestricted,
        )
    }

    suspend fun refreshIncremental(
        context: Context,
        forceFullRelabel: Boolean = false,
        onProgressiveUpdate: ((List<InstalledAppItem>) -> Unit)? = null,
    ): InstalledAppsRefreshResult {
        // Capture trim generation at the very entry BEFORE switching dispatchers, waiting on
        // refreshMutex, reading disk cache, or enumerating PackageManager so a background
        // trimMemory(true) at any point prevents this pre-trim refresh from refilling RAM.
        val startTrimGen = trimGeneration.get()
        return withContext(Dispatchers.IO) {
            refreshMutex.withLock {
                val priorList = (_appsFlow.value ?: readDiskCache(context, expectedTrimGen = startTrimGen)).orEmpty()
                val pm = context.packageManager
                var permissionsQueried = true
                val rawPackages: List<PackageInfo> = runCatching {
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                        pm.getInstalledPackages(PackageManager.PackageInfoFlags.of(PackageManager.GET_PERMISSIONS.toLong()))
                    } else {
                        @Suppress("DEPRECATION")
                        pm.getInstalledPackages(PackageManager.GET_PERMISSIONS)
                    }
                }.recoverCatching {
                    // Fallback when GET_PERMISSIONS exceeds Binder transaction size on large app lists.
                    permissionsQueried = false
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                        pm.getInstalledPackages(PackageManager.PackageInfoFlags.of(0L))
                    } else {
                        @Suppress("DEPRECATION")
                        pm.getInstalledPackages(0)
                    }
                }.getOrDefault(emptyList())
                    .filter { it.packageName != context.packageName && it.applicationInfo != null }

                val appInfoByPkg = HashMap<String, ApplicationInfo>(rawPackages.size)
                val snapshots = ArrayList<InstalledPackageSnapshot>(rawPackages.size)
                for (pkg in rawPackages) {
                    val info = pkg.applicationInfo!!
                    appInfoByPkg[pkg.packageName] = info
                    val hasInternet = if (permissionsQueried) {
                        pkg.requestedPermissions?.contains(Manifest.permission.INTERNET) == true
                    } else {
                        true
                    }
                    snapshots.add(
                        InstalledPackageSnapshot(
                            packageName = pkg.packageName,
                            isSystem = (info.flags and ApplicationInfo.FLAG_SYSTEM) != 0,
                            lastUpdateTime = pkg.lastUpdateTime,
                            hasInternet = hasInternet,
                        ),
                    )
                }

                val permDenied = InstalledAppsPermission.checkState(context) == InstalledAppsPermission.State.DENIED
                refreshWithPackages(
                    priorList = priorList,
                    packages = snapshots,
                    permDenied = permDenied,
                    forceFullRelabel = forceFullRelabel,
                    resolveLabel = { snap ->
                        val info = appInfoByPkg[snap.packageName]
                        info?.nonLocalizedLabel?.toString()?.takeIf { it.isNotBlank() }
                            ?: info?.let { runCatching { pm.getApplicationLabel(it).toString() }.getOrNull() }
                            ?: snap.packageName
                    },
                    resolveInstaller = { snap ->
                        resolveInstallerPackage(pm, snap.packageName)
                    },
                    onProgressiveUpdate = onProgressiveUpdate,
                    onPersist = { merged -> writeDiskCache(context, merged) },
                    expectedTrimGen = startTrimGen,
                )
            }
        }
    }

    suspend fun loadIcon(context: Context, packageName: String): ImageBitmap? {
        icons.get(packageName)?.let { return it }
        val startIconGen = iconGeneration.get()
        return iconDecodeSemaphore.withPermit {
            icons.get(packageName)?.let { return@withPermit it }
            withContext(Dispatchers.IO) {
                runCatching {
                    context.packageManager
                        .getApplicationIcon(packageName)
                        .toBitmap(ICON_SIZE_PX, ICON_SIZE_PX)
                        .asImageBitmap()
                }.getOrNull()?.also { bmp ->
                    synchronized(iconStateLock) {
                        if (iconGeneration.get() == startIconGen) {
                            icons.put(packageName, bmp)
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AppProxyScreen(
    settings: AppSettings,
    onUpdateSettingsOnly: ((AppSettings) -> AppSettings) -> Unit,
    onReloadCoreIfRunning: () -> Unit,
    onBack: () -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val imeVisible = WindowInsets.isImeVisible

    val initialCached = remember { InstalledAppsCache.apps }
    val sharedApps by InstalledAppsCache.appsFlow.collectAsStateWithLifecycle()
    var apps by remember { mutableStateOf(initialCached ?: emptyList()) }
    var loading by remember { mutableStateOf(initialCached == null) }
    var refreshing by remember { mutableStateOf(false) }
    var refreshRequest by remember { mutableStateOf(AppListRefreshRequest()) }
    var showSystem by remember { mutableStateOf(false) }
    var showNoInternet by remember { mutableStateOf(false) }
    var showSmartSelectSheet by remember { mutableStateOf(false) }
    var moreMenuOpen by remember { mutableStateOf(false) }
    var query by remember { mutableStateOf("") }
    var settingsDirty by remember { mutableStateOf(false) }
    val latestSettings by androidx.compose.runtime.rememberUpdatedState(settings)
    fun effectivePerAppKey(s: AppSettings): Triple<Boolean, Boolean, Set<String>> {
        if (!s.perAppEnabled) return Triple(false, false, emptySet())
        val activeSet = if (s.perAppBypassMode) s.perAppBypassPackages else s.perAppProxyPackages
        return Triple(true, s.perAppBypassMode, activeSet)
    }
    var lastFlushedPerApp by remember { mutableStateOf(effectivePerAppKey(settings)) }

    // Per-visit permission state (deliberately NOT persisted once per app lifetime so re-opening
    // this screen without permission prompts again on ROMs enforcing GET_INSTALLED_APPS)
    var permissionDenied by remember { mutableStateOf(false) }
    var showPermissionDialog by remember { mutableStateOf(false) }
    var promptedThisEntry by remember { mutableStateOf(false) }
    var pendingSettingsReturn by remember { mutableStateOf(false) }
    var pausedSinceEnter by remember { mutableStateOf(false) }
    var lastRuntimeRequestAtMs by remember { mutableLongStateOf(0L) }

    LaunchedEffect(sharedApps, permissionDenied) {
        val latest = sharedApps
        if (latest != null && !permissionDenied) {
            apps = latest
            loading = false
        }
    }

    val permissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission(),
    ) { granted ->
        if (granted) {
            permissionDenied = false
            showPermissionDialog = false
            refreshRequest = AppListRefreshRequest(
                seq = refreshRequest.seq + 1,
                forceFullRelabel = true,
            )
        } else {
            permissionDenied = true
            val elapsed = SystemClock.elapsedRealtime() - lastRuntimeRequestAtMs
            // If the system suppressed the runtime prompt (previously denied / "don't ask again" / AppOp-only),
            // immediately present our in-app guidance dialog with one-tap navigation to App Permission Settings.
            if (elapsed < 450L || apps.none { !it.isSystem }) {
                showPermissionDialog = true
            }
        }
    }

    fun requestAppListPermissionNow() {
        if (InstalledAppsPermission.isRomRuntimePermissionDeclared(context)) {
            lastRuntimeRequestAtMs = SystemClock.elapsedRealtime()
            runCatching {
                permissionLauncher.launch(InstalledAppsPermission.PERMISSION_GET_INSTALLED_APPS)
            }.onFailure {
                showPermissionDialog = true
            }
        } else {
            // Some OEM ROMs enforce GET_INSTALLED_APPS via AppOps without registering a standard
            // runtime permission; show the prompt dialog so the user can grant it in System Settings.
            showPermissionDialog = true
        }
    }

    // Freeze selection ordering per mode so checking an app doesn't jump under the finger,
    // while switching Bypass <-> Allowlist cleanly re-sorts the newly active mode's apps to top.
    val initialSelectedPackages = remember(settings.perAppBypassMode) { settings.perAppPackages }

    // Reload VPN tunnel both on screen exit (Back) AND when backgrounded (Home / Recents switch to WeChat/Douyin)
    // ONLY when VPN mode is active and effective per-app settings actually differ from the last applied snapshot.
    fun flushReloadIfDirty() {
        if (settingsDirty) {
            settingsDirty = false
            val cur = latestSettings
            val nextEffective = effectivePerAppKey(cur)
            if (cur.serviceMode == com.hacrubin.hacbox.data.model.ServiceMode.VPN && nextEffective != lastFlushedPerApp) {
                lastFlushedPerApp = nextEffective
                onReloadCoreIfRunning()
            } else {
                lastFlushedPerApp = nextEffective
            }
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            flushReloadIfDirty()
        }
    }

    // Auto-recheck app list on foreground return (including new installs & permission grant) + flush VPN reload on ON_STOP
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_PAUSE -> {
                    pausedSinceEnter = true
                }
                Lifecycle.Event.ON_RESUME -> {
                    if (pendingSettingsReturn || permissionDenied) {
                        pendingSettingsReturn = false
                        pausedSinceEnter = false
                        refreshRequest = AppListRefreshRequest(
                            seq = refreshRequest.seq + 1,
                            forceFullRelabel = true,
                        )
                    } else if (pausedSinceEnter) {
                        pausedSinceEnter = false
                        refreshRequest = AppListRefreshRequest(
                            seq = refreshRequest.seq + 1,
                            forceFullRelabel = false,
                        )
                    }
                }
                Lifecycle.Event.ON_STOP -> {
                    flushReloadIfDirty()
                }
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    LaunchedEffect(refreshRequest) {
        val force = refreshRequest.forceFullRelabel
        val isInitialLoad = refreshRequest.seq == 0
        if (isInitialLoad && apps.isEmpty()) {
            // Instant (<5ms) disk cache read before touching PackageManager IPC
            val disk = withContext(Dispatchers.IO) { InstalledAppsCache.readDiskCache(context) }
            if (!disk.isNullOrEmpty()) {
                apps = disk
                loading = false
            }
        }

        if (force) {
            refreshing = true
            if (apps.isEmpty()) loading = true
        } else if (isInitialLoad && apps.isNotEmpty()) {
            // Let the page push transition finish cleanly at 120fps before background diffing
            delay(PrismMotion.PageSettleBufferMs)
        } else if (!isInitialLoad) {
            refreshing = true
        }

        try {
            val result = InstalledAppsCache.refreshIncremental(
                context = context,
                forceFullRelabel = force,
                onProgressiveUpdate = { partial ->
                    apps = partial
                    loading = false
                },
            )
            apps = result.apps

            if (result.likelyRestricted) {
                permissionDenied = true
                if (!promptedThisEntry) {
                    promptedThisEntry = true
                    requestAppListPermissionNow()
                }
            } else {
                permissionDenied = false
                showPermissionDialog = false
            }
        } finally {
            loading = false
            refreshing = false
        }
    }

    if (showPermissionDialog) {
        PrismDialog(
            title = strings.appListPermTitle,
            onDismiss = { showPermissionDialog = false },
            confirmText = strings.appListPermSettingsBtn,
            cancelText = strings.appListPermLaterBtn,
            actionMode = com.hacrubin.hacbox.ui.components.PrismDialogActionMode.FOOTER_CONFIRM,
            onConfirm = {
                showPermissionDialog = false
                pendingSettingsReturn = true
                InstalledAppsPermission.openAppPermissionSettings(context)
            },
        ) {
            Text(
                text = strings.appListPermDesc,
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }

    val sortedApps = remember(apps, initialSelectedPackages) {
        apps.sortedWith(
            compareByDescending<InstalledAppItem> { initialSelectedPackages.contains(it.packageName) }
                .thenBy { it.label.lowercase() },
        )
    }

    val filtered = remember(sortedApps, showSystem, showNoInternet, query, settings.perAppPackages) {
        val q = query.trim().lowercase()
        sortedApps.filter { app ->
            (showSystem || !app.isSystem) &&
                (showNoInternet || app.hasInternet || app.packageName in settings.perAppPackages) &&
                (
                    q.isEmpty() ||
                        app.label.lowercase().contains(q) ||
                        app.packageName.lowercase().contains(q)
                    )
        }
    }

    val singleRowShape = remember { RoundedCornerShape(22.dp) }
    val topRowShape = remember { RoundedCornerShape(topStart = 22.dp, topEnd = 22.dp) }
    val middleRowShape = remember { RoundedCornerShape(0.dp) }
    val bottomRowShape = remember { RoundedCornerShape(bottomStart = 22.dp, bottomEnd = 22.dp) }
    val iconShape = remember { RoundedCornerShape(11.dp) }

    val headerHazeState = remember { HazeState() }
    val statusBarTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()

    val listState = rememberLazyListState()
    val headerNeedsBlur by remember(listState) { derivedStateOf { listState.canScrollBackward } }
    val selectionEnabled = settings.perAppEnabled
    val selectionAlpha by animateFloatAsState(
        targetValue = if (selectionEnabled) 1f else 0.38f,
        animationSpec = tween(200),
        label = "perAppSelectionAlpha",
    )

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(surfaces.page),
    ) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(surfaces.page)
                .hazeSource(state = headerHazeState),
        ) {
            LazyColumn(
                state = listState,
                modifier = Modifier
                    .fillMaxSize()
                    .prismImeAndNavPadding()
                    .prismVerticalOverscroll(),
                contentPadding = PaddingValues(
                    start = 16.dp,
                    end = 16.dp,
                    top = statusBarTop + PrismHeaderDefaults.ContentHeight + 6.dp,
                    bottom = 28.dp,
                ),
            ) {
                item(key = "per_app_control") {
                    var modeMenuOpen by remember { mutableStateOf(false) }
                    PrismGroupedCard(
                        modifier = Modifier.padding(bottom = 12.dp),
                    ) {
                        PrismSwitchRow(
                            title = strings.enablePerAppRouting,
                            checked = settings.perAppEnabled,
                            onCheckedChange = { enabled ->
                                settingsDirty = true
                                onUpdateSettingsOnly { it.copy(perAppEnabled = enabled) }
                            },
                        )
                        PrismHairlineDivider()
                        PrismDropdownRow(
                            title = strings.perAppModeLabel,
                            valueText = if (settings.perAppBypassMode) strings.bypassSelected else strings.proxySelectedOnly,
                            expanded = modeMenuOpen,
                            onExpandedChange = { open ->
                                modeMenuOpen = selectionEnabled && open
                            },
                            actions = {
                                listOf(
                                    PrismMenuAction(
                                        title = strings.bypassSelected,
                                        selected = settings.perAppBypassMode,
                                        onClick = {
                                            if (selectionEnabled && !settings.perAppBypassMode) {
                                                settingsDirty = true
                                                onUpdateSettingsOnly { cur -> cur.withPerAppBypassMode(true) }
                                            }
                                        },
                                    ),
                                    PrismMenuAction(
                                        title = strings.proxySelectedOnly,
                                        selected = !settings.perAppBypassMode,
                                        onClick = {
                                            if (selectionEnabled && settings.perAppBypassMode) {
                                                settingsDirty = true
                                                onUpdateSettingsOnly { cur -> cur.withPerAppBypassMode(false) }
                                            }
                                        },
                                    ),
                                )
                            },
                            modifier = Modifier.graphicsLayer { alpha = selectionAlpha },
                        )
                    }
                }

                item(key = "app_search") {
                    val primary = MaterialTheme.colorScheme.primary
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(bottom = 8.dp)
                            .graphicsLayer { alpha = selectionAlpha },
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        PrismSearchBar(
                            value = query,
                            onValueChange = { query = it },
                            placeholder = strings.searchAppsPlaceholder,
                            enabled = selectionEnabled,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 4.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = strings.appsSelectedCount(settings.perAppPackages.size),
                                style = MaterialTheme.typography.labelMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            Row(
                                modifier = Modifier
                                    .clip(RoundedCornerShape(10.dp))
                                    .prismPressable(enabled = selectionEnabled, scaleDown = 0.94f) {
                                        showSystem = !showSystem
                                    }
                                    .padding(horizontal = 6.dp, vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(5.dp),
                            ) {
                                if (showSystem) {
                                    HacIcon(
                                        glyph = HacGlyph.Check,
                                        size = 13.dp,
                                        tint = primary,
                                    )
                                }
                                Text(
                                    text = strings.showSystemApps,
                                    style = MaterialTheme.typography.labelMedium,
                                    fontWeight = if (showSystem) FontWeight.SemiBold else FontWeight.Medium,
                                    color = if (showSystem) primary else MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                )
                            }
                        }
                    }
                }

                if (permissionDenied && !loading) {
                    item(key = "permission_card") {
                        PrismGroupedCard(
                            modifier = Modifier.padding(bottom = 12.dp),
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(16.dp),
                            ) {
                                Text(
                                    text = strings.appListPermTitle,
                                    style = MaterialTheme.typography.titleSmall,
                                    fontWeight = FontWeight.SemiBold,
                                    color = MaterialTheme.colorScheme.onSurface,
                                )
                                Spacer(Modifier.height(6.dp))
                                Text(
                                    text = strings.appListPermDesc,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                                Spacer(Modifier.height(12.dp))
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Surface(
                                        shape = RoundedCornerShape(14.dp),
                                        color = surfaces.block,
                                        modifier = Modifier
                                            .weight(1f)
                                            .height(44.dp)
                                            .clip(RoundedCornerShape(14.dp))
                                            .prismPressable(onClick = { requestAppListPermissionNow() }),
                                    ) {
                                        Box(contentAlignment = Alignment.Center, modifier = Modifier.padding(horizontal = 12.dp)) {
                                            Text(
                                                text = strings.appListPermRequestBtn,
                                                style = MaterialTheme.typography.labelLarge,
                                                color = MaterialTheme.colorScheme.onSurface,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                    Surface(
                                        shape = RoundedCornerShape(14.dp),
                                        color = MaterialTheme.colorScheme.primary,
                                        modifier = Modifier
                                            .weight(1f)
                                            .height(44.dp)
                                            .clip(RoundedCornerShape(14.dp))
                                            .prismPressable(onClick = {
                                                pendingSettingsReturn = true
                                                InstalledAppsPermission.openAppPermissionSettings(context)
                                            }),
                                    ) {
                                        Box(contentAlignment = Alignment.Center, modifier = Modifier.padding(horizontal = 12.dp)) {
                                            Text(
                                                text = strings.appListPermSettingsBtn,
                                                style = MaterialTheme.typography.labelLarge,
                                                fontWeight = FontWeight.SemiBold,
                                                color = MaterialTheme.colorScheme.onPrimary,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                if (loading) {
                    item(key = "loading") {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .height(220.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            CircularProgressIndicator(strokeWidth = 2.4.dp)
                        }
                    }
                } else {
                    itemsIndexed(
                        items = filtered,
                        key = { _, app -> app.packageName },
                        contentType = { _, _ -> "app_row" },
                    ) { idx, app ->
                        val checked = settings.perAppPackages.contains(app.packageName)
                        val isFirst = idx == 0
                        val isLast = idx == filtered.lastIndex
                        val itemShape = when {
                            isFirst && isLast -> singleRowShape
                            isFirst -> topRowShape
                            isLast -> bottomRowShape
                            else -> middleRowShape
                        }

                        var appIcon by remember(app.packageName) {
                            mutableStateOf(InstalledAppsCache.icons.get(app.packageName))
                        }
                        LaunchedEffect(app.packageName, app.lastUpdateTime) {
                            appIcon = InstalledAppsCache.icons.get(app.packageName)
                                ?: InstalledAppsCache.loadIcon(context, app.packageName)
                        }

                        Surface(
                            shape = itemShape,
                            color = surfaces.card,
                            modifier = Modifier
                                .fillMaxWidth()
                                .graphicsLayer { alpha = selectionAlpha },
                        ) {
                            Column {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .prismRowClickable(enabled = selectionEnabled) {
                                            settingsDirty = true
                                            val willCheck = !checked
                                            onUpdateSettingsOnly { cur ->
                                                val next = if (willCheck) cur.perAppPackages + app.packageName else cur.perAppPackages - app.packageName
                                                cur.withPerAppPackages(cur.perAppBypassMode, next)
                                            }
                                        }
                                        .padding(horizontal = 16.dp, vertical = 11.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        if (appIcon != null) {
                                            Image(
                                                bitmap = appIcon!!,
                                                contentDescription = app.label,
                                                modifier = Modifier
                                                    .size(40.dp)
                                                    .clip(iconShape),
                                            )
                                        } else {
                                            Box(
                                                modifier = Modifier
                                                    .size(40.dp)
                                                    .clip(iconShape)
                                                    .background(surfaces.block),
                                                contentAlignment = Alignment.Center,
                                            ) {
                                                HacIcon(
                                                    glyph = HacGlyph.Apps,
                                                    size = 18.dp,
                                                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                                )
                                            }
                                        }
                                        Spacer(Modifier.width(13.dp))
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(
                                                text = app.label,
                                                style = MaterialTheme.typography.titleSmall,
                                                fontWeight = FontWeight.Medium,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            Spacer(Modifier.height(2.dp))
                                            Text(
                                                text = app.packageName,
                                                style = MaterialTheme.typography.labelSmall,
                                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                    Spacer(Modifier.width(12.dp))
                                    PrismCheckbox(
                                        checked = checked,
                                        enabled = selectionEnabled,
                                        onCheckedChange = { isChecked ->
                                            settingsDirty = true
                                            onUpdateSettingsOnly { cur ->
                                                val next = if (isChecked) cur.perAppPackages + app.packageName else cur.perAppPackages - app.packageName
                                                cur.withPerAppPackages(cur.perAppBypassMode, next)
                                            }
                                        },
                                    )
                                }
                                if (!isLast) {
                                    PrismHairlineDivider(startIndent = 69.dp)
                                }
                            }
                        }
                    }
                }
            }
        }

        PrismSecondaryHeader(
            title = strings.perAppPageTitle,
            hazeState = headerHazeState,
            blurAllowed = headerNeedsBlur,
            onBack = onBack,
            modifier = Modifier.align(Alignment.TopCenter),
            actions = {
                PrismTopIconButton(
                    glyph = HacGlyph.Sync,
                    contentDescription = null,
                    enabled = !loading && !refreshing,
                    loading = refreshing,
                    onClick = {
                        refreshRequest = AppListRefreshRequest(
                            seq = refreshRequest.seq + 1,
                            forceFullRelabel = true,
                        )
                    },
                )
                Box {
                    PrismTopIconButton(
                        glyph = HacGlyph.More,
                        contentDescription = null,
                        enabled = !loading,
                        onClick = { moreMenuOpen = true },
                    )
                    if (moreMenuOpen) {
                        PrismPopoverMenu(
                            expanded = true,
                            onDismissRequest = { moreMenuOpen = false },
                            offset = IntOffset(-12, 120),
                            actions = buildList {
                                if (selectionEnabled) {
                                    add(
                                        PrismMenuAction(
                                            title = strings.smartSelectBtn,
                                            onClick = { showSmartSelectSheet = true },
                                        ),
                                    )
                                }
                                if (selectionEnabled && filtered.isNotEmpty()) {
                                    add(
                                        PrismMenuAction(
                                            title = strings.appProxySelectAllVisible,
                                            onClick = {
                                                val visiblePkgs = filtered.map { it.packageName }
                                                settingsDirty = true
                                                onUpdateSettingsOnly { cur ->
                                                    cur.withPerAppPackages(cur.perAppBypassMode, cur.perAppPackages + visiblePkgs)
                                                }
                                            },
                                        ),
                                    )
                                    add(
                                        PrismMenuAction(
                                            title = strings.appProxyInvertVisible,
                                            onClick = {
                                                val visibleSet = filtered.mapTo(HashSet()) { it.packageName }
                                                settingsDirty = true
                                                onUpdateSettingsOnly { cur ->
                                                    val next = cur.perAppPackages.toMutableSet()
                                                    for (pkg in visibleSet) {
                                                        if (!next.add(pkg)) next.remove(pkg)
                                                    }
                                                    cur.withPerAppPackages(cur.perAppBypassMode, next)
                                                }
                                            },
                                        ),
                                    )
                                }
                                if (selectionEnabled && settings.perAppPackages.isNotEmpty()) {
                                    add(
                                        PrismMenuAction(
                                            title = strings.appProxyClearSelection,
                                            destructive = true,
                                            onClick = {
                                                settingsDirty = true
                                                onUpdateSettingsOnly { cur ->
                                                    cur.withPerAppPackages(cur.perAppBypassMode, emptySet())
                                                }
                                            },
                                        ),
                                    )
                                }
                                if (selectionEnabled) {
                                    add(
                                        PrismMenuAction(
                                            title = strings.appProxyImportClipboard,
                                            onClick = {
                                                val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                                                val raw = cm?.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty()
                                                val parsed = parsePackageNamesClipboard(raw, context.packageName)
                                                if (parsed.isEmpty()) {
                                                    Toast.makeText(context, strings.appProxyNoValidPackages, Toast.LENGTH_SHORT).show()
                                                } else {
                                                    settingsDirty = true
                                                    onUpdateSettingsOnly { cur ->
                                                        cur.withPerAppPackages(cur.perAppBypassMode, cur.perAppPackages + parsed)
                                                    }
                                                    Toast.makeText(context, strings.appProxyImportedCount(parsed.size), Toast.LENGTH_SHORT).show()
                                                }
                                            },
                                        ),
                                    )
                                }
                                add(
                                    PrismMenuAction(
                                        title = strings.appProxyExportClipboard,
                                        onClick = {
                                            val pkgs = settings.perAppPackages.sorted()
                                            if (pkgs.isEmpty()) {
                                                Toast.makeText(context, strings.appProxyExportEmpty, Toast.LENGTH_SHORT).show()
                                            } else {
                                                val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                                                cm?.setPrimaryClip(ClipData.newPlainText("Per-App Packages", pkgs.joinToString("\n")))
                                                Toast.makeText(context, strings.copiedToClipboard, Toast.LENGTH_SHORT).show()
                                            }
                                        },
                                    ),
                                )
                                add(
                                    PrismMenuAction(
                                        title = strings.appProxyShowNoInternet,
                                        selected = showNoInternet,
                                        onClick = { showNoInternet = !showNoInternet },
                                    ),
                                )
                            },
                        )
                    }
                }
            },
        )
    }

    if (showSmartSelectSheet) {
        SmartSelectAppsSheet(
            apps = apps,
            bypassMode = settings.perAppBypassMode,
            selfPackageName = context.packageName,
            onApply = { matchedPackages, replaceMode ->
                settingsDirty = true
                onUpdateSettingsOnly { cur ->
                    val next = if (replaceMode) matchedPackages else (cur.perAppPackages + matchedPackages)
                    cur.withPerAppPackages(cur.perAppBypassMode, next)
                }
                showSmartSelectSheet = false
                Toast.makeText(context, strings.smartAppliedToast(matchedPackages.size), Toast.LENGTH_SHORT).show()
            },
            onDismiss = { showSmartSelectSheet = false },
        )
    }
}

private fun smartPresetLabel(preset: SmartAppPreset, strings: HacBoxStrings): String = when (preset) {
    SmartAppPreset.BYPASS_CHINA_USER -> strings.smartPresetChinaUser
    SmartAppPreset.BYPASS_CHINA_ALL -> strings.smartPresetChinaAll
    SmartAppPreset.PROXY_OVERSEAS -> strings.smartPresetOverseas
    SmartAppPreset.PROXY_GOOGLE_ONLY -> strings.smartPresetGoogleOnly
}

private fun smartReasonLabel(reason: SmartMatchReason, strings: HacBoxStrings): String = when (reason) {
    SmartMatchReason.CN_PREFIX -> strings.smartReasonPrefix
    SmartMatchReason.CN_OEM -> strings.smartReasonOem
    SmartMatchReason.CN_STORE -> strings.smartReasonCnStore
    SmartMatchReason.CN_LABEL -> strings.smartReasonCnLabel
    SmartMatchReason.CAPTIVE_PORTAL -> strings.smartReasonCaptive
    SmartMatchReason.OVERSEAS_GUARD -> strings.smartReasonOverseas
    SmartMatchReason.PLAY_STORE -> strings.smartReasonPlayStore
    SmartMatchReason.GOOGLE_SERVICE -> strings.smartReasonGoogle
}

@Composable
private fun SmartSelectAppsSheet(
    apps: List<InstalledAppItem>,
    bypassMode: Boolean,
    selfPackageName: String,
    onApply: (Set<String>, Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    val strings = LocalStrings.current
    val surfaces = LocalPrismSurfaces.current
    val primary = MaterialTheme.colorScheme.primary
    val presets = remember(bypassMode) { SmartAppClassifier.presetsForMode(bypassMode) }
    var selectedPreset by remember(bypassMode) { mutableStateOf(presets.first()) }
    var replaceMode by remember { mutableStateOf(false) }

    val inputs = remember(apps) {
        apps.map {
            SmartAppInput(
                packageName = it.packageName,
                label = it.label,
                isSystem = it.isSystem,
                hasInternet = it.hasInternet,
                installerPackage = it.installerPackage,
            )
        }
    }
    val matches = remember(inputs, selectedPreset, selfPackageName) {
        SmartAppClassifier.classify(inputs, selectedPreset, selfPackageName)
    }

    val context = LocalContext.current
    val previewListState = rememberLazyListState()
    val singleRowShape = remember { RoundedCornerShape(20.dp) }
    val topRowShape = remember { RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp) }
    val bottomRowShape = remember { RoundedCornerShape(bottomStart = 20.dp, bottomEnd = 20.dp) }
    val iconShape = remember { RoundedCornerShape(9.dp) }
    val ctaShape = remember { RoundedCornerShape(16.dp) }
    val canApply = matches.isNotEmpty() || replaceMode

    PrismBottomSheet(
        onDismiss = onDismiss,
        containerColor = surfaces.page,
        maxHeightFraction = 0.85f,
        canScrollBackward = { previewListState.canScrollBackward },
        header = { requestDismiss ->
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 20.dp, end = 16.dp, top = 4.dp, bottom = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    text = strings.smartSelectTitle,
                    style = MaterialTheme.typography.titleLarge,
                    fontWeight = FontWeight.SemiBold,
                    color = MaterialTheme.colorScheme.onSurface,
                )
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .size(32.dp)
                        .clip(CircleShape)
                        .background(surfaces.block)
                        .prismPressable(scaleDown = 0.88f, onClick = requestDismiss),
                ) {
                    HacIcon(
                        glyph = HacGlyph.Close,
                        size = 15.dp,
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        },
        floatingFooter = {
            Surface(
                shape = ctaShape,
                color = if (canApply) primary else surfaces.block,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 12.dp)
                    .height(48.dp)
                    .then(
                        if (canApply) {
                            Modifier.shadow(
                                elevation = if (surfaces.isDark) 8.dp else 10.dp,
                                shape = ctaShape,
                                clip = false,
                                ambientColor = primary.copy(alpha = 0.22f),
                                spotColor = primary.copy(alpha = 0.34f),
                            )
                        } else {
                            Modifier
                        },
                    )
                    .clip(ctaShape)
                    .prismPressable(enabled = canApply) {
                        onApply(matches.mapTo(LinkedHashSet()) { it.packageName }, replaceMode)
                    },
            ) {
                Box(contentAlignment = Alignment.Center) {
                    Text(
                        text = strings.smartApplyBtn,
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.SemiBold,
                        color = if (canApply) {
                            MaterialTheme.colorScheme.onPrimary
                        } else {
                            MaterialTheme.colorScheme.onSurfaceVariant
                        },
                    )
                }
            }
        },
    ) { headerPadding, bottomPadding, allowTopOverscroll ->
        LazyColumn(
            state = previewListState,
            modifier = Modifier
                .fillMaxWidth()
                .prismVerticalOverscroll(
                    style = PrismOverscrollStyle.SHEET,
                    allowTopOverscrollProvider = allowTopOverscroll,
                ),
            contentPadding = PaddingValues(
                start = 16.dp,
                end = 16.dp,
                top = headerPadding + 2.dp,
                bottom = bottomPadding,
            ),
        ) {
                item(key = "smart_presets") {
                    var applyModeMenuOpen by remember { mutableStateOf(false) }
                    PrismGroupedCard(modifier = Modifier.padding(bottom = 12.dp)) {
                        presets.forEachIndexed { idx, preset ->
                            val active = preset == selectedPreset
                            if (idx > 0) PrismHairlineDivider()
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .prismRowClickable { selectedPreset = preset }
                                    .padding(horizontal = 16.dp, vertical = 14.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text(
                                    text = smartPresetLabel(preset, strings),
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                    color = if (active) primary else MaterialTheme.colorScheme.onSurface,
                                )
                                if (active) {
                                    HacIcon(
                                        glyph = HacGlyph.Check,
                                        size = 16.dp,
                                        tint = primary,
                                    )
                                }
                            }
                        }
                        PrismHairlineDivider()
                        PrismDropdownRow(
                            title = strings.smartApplyModeLabel,
                            valueText = if (replaceMode) strings.smartModeReplace else strings.smartModeMerge,
                            expanded = applyModeMenuOpen,
                            onExpandedChange = { applyModeMenuOpen = it },
                            actions = {
                                listOf(
                                    PrismMenuAction(
                                        title = strings.smartModeMerge,
                                        selected = !replaceMode,
                                        onClick = { replaceMode = false },
                                    ),
                                    PrismMenuAction(
                                        title = strings.smartModeReplace,
                                        selected = replaceMode,
                                        onClick = { replaceMode = true },
                                    ),
                                )
                            },
                        )
                    }
                }

                item(key = "smart_preview_header") {
                    PrismGroupLabel(strings.smartMatchedCount(matches.size))
                }

                if (matches.isEmpty()) {
                    item(key = "smart_empty") {
                        PrismGroupedCard {
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(100.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(
                                    text = strings.smartNoMatches,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                } else {
                    itemsIndexed(matches, key = { _, item -> item.packageName }, contentType = { _, _ -> "smart_match" }) { index, item ->
                        val isFirst = index == 0
                        val isLast = index == matches.lastIndex
                        val rowShape = when {
                            isFirst && isLast -> singleRowShape
                            isFirst -> topRowShape
                            isLast -> bottomRowShape
                            else -> RectangleShape
                        }
                        var appIcon by remember(item.packageName) {
                            mutableStateOf(InstalledAppsCache.icons.get(item.packageName))
                        }
                        LaunchedEffect(item.packageName) {
                            if (appIcon == null) {
                                appIcon = InstalledAppsCache.loadIcon(context, item.packageName)
                            }
                        }
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(rowShape)
                                .background(surfaces.card),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 14.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                if (appIcon != null) {
                                    Image(
                                        bitmap = appIcon!!,
                                        contentDescription = item.label,
                                        modifier = Modifier
                                            .size(34.dp)
                                            .clip(iconShape),
                                    )
                                } else {
                                    Box(
                                        modifier = Modifier
                                            .size(34.dp)
                                            .clip(iconShape)
                                            .background(surfaces.block),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        HacIcon(
                                            glyph = HacGlyph.Apps,
                                            size = 16.dp,
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                }
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = item.label,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = MaterialTheme.colorScheme.onSurface,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        text = item.packageName,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                Text(
                                    text = smartReasonLabel(item.reason, strings),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.72f),
                                    maxLines = 1,
                                )
                            }
                            if (!isLast) {
                                PrismHairlineDivider(startIndent = 60.dp, endIndent = 16.dp)
                            }
                        }
                    }
                }
            }
    }
}
