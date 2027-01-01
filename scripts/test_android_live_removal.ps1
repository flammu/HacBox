# Build :app:assembleDebug and :app:assembleDebugAndroidTest first.
# No installation, instrumentation of the installed app, or VPN permission is needed.
param([Parameter(Mandatory = $true)][string]$Serial, [switch]$SmartMcp)

$ErrorActionPreference = 'Stop'
function Invoke-RemovalTestAdb {
    $result = & adb -s $Serial @args
    if ($LASTEXITCODE -ne 0) { throw "adb $($args[0]) failed" }
    $result
}

$artifacts = Join-Path $PSScriptRoot '../app/build/outputs/apk'
$apk = (Resolve-Path -LiteralPath "$artifacts/debug/app-debug.apk").Path
$test = (Resolve-Path -LiteralPath "$artifacts/androidTest/debug/app-debug-androidTest.apk").Path
if ((Invoke-RemovalTestAdb shell am get-current-user).Trim() -ne '0') { throw 'Expected Android user 0.' }
$remote = (Invoke-RemovalTestAdb shell mktemp -d /data/local/tmp/hacbox-regression.XXXXXXXX).Trim()
if ($remote -cnotmatch '^/data/local/tmp/hacbox-regression\.[a-zA-Z0-9]{8}$') { throw 'Unexpected temporary path.' }
$soPath = [System.IO.Path]::GetTempFileName()
try {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [IO.Compression.ZipFile]::OpenRead($apk)
    try {
        $entry = $zip.GetEntry('lib/arm64-v8a/libhacboxcore.so')
        if ($null -eq $entry) { throw "Missing lib/arm64-v8a/libhacboxcore.so in $apk" }
        [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $soPath, $true)
    } finally {
        $zip.Dispose()
    }
    Invoke-RemovalTestAdb push $apk "$remote/app.apk" | Out-Null
    Invoke-RemovalTestAdb push $test "$remote/test.apk" | Out-Null
    Invoke-RemovalTestAdb push $soPath "$remote/libhacboxcore.so" | Out-Null
    Invoke-RemovalTestAdb shell chmod 444 "$remote/app.apk" "$remote/test.apk"
    Invoke-RemovalTestAdb shell chmod 555 "$remote/libhacboxcore.so"
    $envArgs = "CLASSPATH=$remote/test.apk:$remote/app.apk LD_LIBRARY_PATH=$remote"
    $runner = "/system/bin/app_process64 -Djava.library.path=$remote /system/bin com.hacrubin.hacbox.LiveRemovalTest"
    $mode = if ($SmartMcp) { 'smart' } else { '' }
    $expected = if ($SmartMcp) { 'PASS Smart MCP' } else { 'PASS live removal' }
    $limit = if ($SmartMcp) { 'timeout 70' } else { '' }
    & adb -s $Serial shell "cd $remote && $envArgs $limit $runner $remote $mode" | Tee-Object -Variable log
    if ($LASTEXITCODE -ne 0) { throw "Isolated test failed ($LASTEXITCODE)" }
    if ($log -notcontains $expected) { throw 'Missing live regression result.' }
} finally {
    Remove-Item -LiteralPath $soPath -Force
    if ((Invoke-RemovalTestAdb shell readlink -f $remote).Trim() -ceq $remote) {
        Invoke-RemovalTestAdb shell rm -r $remote
    }
}
