# Embedded in hacbox-core. Invoked only by the macOS administrator dialog.
# Never register a program inside the user's writable app as a system daemon.
set -eu
umask 077
PATH=/usr/bin:/bin:/usr/sbin:/sbin
export PATH
label=com.hacrubin.hacbox.tun
tools=/Library/PrivilegedHelperTools
jobs=/Library/LaunchDaemons
helper=$tools/$label
job=$jobs/$label.plist

fail() { echo "$1" >&2; exit 1; }
[ "$(/usr/bin/id -u)" = 0 ] || fail "Administrator approval is required."
case "$1" in
    install) [ "$#" = 5 ] || exit 2 ;;
    remove) [ "$#" = 1 ] || exit 2 ;;
    *) exit 2 ;;
esac
for dir in "$tools" "$jobs"; do
    [ -d "$dir" ] || /usr/bin/install -d -o root -g wheel -m 0755 "$dir"
    [ ! -L "$dir" ] && [ "$(/usr/bin/stat -f '%u' "$dir")" = 0 ] || fail "Unsafe service directory."
    mode=$(/usr/bin/stat -f '%Lp' "$dir")
    [ $((0$mode & 022)) = 0 ] || fail "Writable service directory."
done
for file in "$helper" "$job"; do
    [ ! -L "$file" ] || fail "Refusing to replace a symbolic link."
    if [ -e "$file" ]; then
        [ -f "$file" ] && [ "$(/usr/bin/stat -f '%u' "$file")" = 0 ] || fail "Unexpected service file."
    fi
done
work=$(/usr/bin/mktemp -d "$tools/.hacbox.XXXXXXXX")
trap '/bin/rm -rf "$work"' EXIT
if [ "$1" = install ]; then
    [ -f "$2" ] && [ ! -L "$2" ] || fail "Missing HacBox TUN helper."
    case "$4" in ''|0|*[!0-9]*) exit 2 ;; esac
    case "$5" in *[!0-9a-f]*) exit 2 ;; esac
    [ "${#5}" = 40 ] || exit 2
    /usr/bin/install -o root -g wheel -m 0755 "$2" "$work/helper"
    digest=$(/usr/bin/shasum -a 256 < "$work/helper")
    [ "${digest%% *}" = "$3" ] || fail "HacBox TUN helper changed during approval."
    /usr/bin/codesign --verify --strict -R='identifier "com.hacrubin.hacbox.tun"' "$work/helper"
    /bin/cat >"$work/manifest" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
    <key>Label</key><string>$label</string>
    <key>ProgramArguments</key>
    <array><string>$helper</string><string>$4</string><string>$5</string></array>
    <key>MachServices</key><dict><key>$label</key><true/></dict>
    <key>ProcessType</key><string>Background</string>
</dict>
</plist>
PLIST
    /usr/bin/install -o root -g wheel -m 0644 "$work/manifest" "$work/job.plist"
    /usr/bin/plutil -lint "$work/job.plist" >/dev/null
fi

# Preserve a working job if replacement fails. Only touch this job's files.
if [ -f "$helper" ]; then /bin/cp -p "$helper" "$work/old-helper"; fi
if [ -f "$job" ]; then /bin/cp -p "$job" "$work/old.plist"; fi
loaded=0
if /bin/launchctl print "system/$label" >/dev/null 2>&1; then
    [ -f "$job" ] || fail "Remove the previous HacBox service using its original app first."
    /bin/launchctl bootout "system/$label"
    loaded=1
fi
if [ "$1" = remove ]; then
    /bin/rm -f "$job" "$helper"
    exit 0
fi
if /bin/mv -f "$work/helper" "$helper" && /bin/mv -f "$work/job.plist" "$job" &&
   /bin/launchctl bootstrap system "$job"; then
    exit 0
fi
/bin/rm -f "$job" "$helper"
if [ -f "$work/old-helper" ]; then /bin/mv "$work/old-helper" "$helper"; fi
if [ -f "$work/old.plist" ]; then /bin/mv "$work/old.plist" "$job"; fi
if [ "$loaded" = 1 ]; then /bin/launchctl bootstrap system "$job"; fi
fail "Could not register the HacBox TUN service. Check Login Items in System Settings."
