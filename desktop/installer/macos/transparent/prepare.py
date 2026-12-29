"""Prepare only the staged app, with matching Developer ID profile entitlements."""

from datetime import datetime, timezone
from pathlib import Path
import plistlib
import re
import sys

BASE = Path(__file__).resolve().parent
APP = "com.hacrubin.hacbox"
EXT = APP + ".transparent"
NETWORK = "com.apple.developer.networking.networkextension"
INSTALL = "com.apple.developer.system-extension.install"


def read(path):
    return plistlib.loads(path.read_bytes())


def write(path, value):
    path.write_bytes(plistlib.dumps(value, sort_keys=False))


def validate(profile, bundle):
    expires = profile.get("ExpirationDate")
    if not isinstance(expires, datetime) or expires.replace(tzinfo=timezone.utc) <= datetime.now(timezone.utc):
        raise SystemExit(f"Missing or expired provisioning profile expiration date for {bundle}")
    team = profile["TeamIdentifier"][0]
    if not re.fullmatch("[A-Z0-9]{10}", team):
        raise SystemExit("Invalid Developer ID team")
    permissions = profile["Entitlements"]
    if permissions.get("com.apple.developer.team-identifier", team) != team:
        raise SystemExit(f"Conflicting team identifier for {bundle}")
    identity = permissions.get("com.apple.application-identifier", "")
    if identity != team + "." + bundle:
        raise SystemExit(f"Expected a Developer ID provisioning profile for {bundle}")
    capabilities = permissions.get(NETWORK)
    if not isinstance(capabilities, list) or "app-proxy-provider-systemextension" not in capabilities:
        raise SystemExit(f"Enable the Developer ID App Proxy capability for {bundle}")
    if bundle == APP and not permissions.get(INSTALL):
        raise SystemExit("Enable System Extension installation for the HacBox app")
    return team


def stage(app, extension, work, host_output, check):
    if check:
        team = "TESTTEAM00"
    else:
        team = validate(read(work / "app.plist"), APP)
        if team != validate(read(work / "extension.plist"), EXT):
            raise SystemExit("Host and extension provisioning profiles must use the same team")
    info = read(app / "Info.plist")
    if info["CFBundleIdentifier"] != APP:
        raise SystemExit("Unexpected HacBox app identifier")
    provider = read(BASE / "Info.plist")
    provider["CFBundleShortVersionString"] = info["CFBundleShortVersionString"]
    provider["CFBundleVersion"] = info["CFBundleVersion"]
    settings = provider["NetworkExtension"]
    settings["NEMachServiceName"] = settings["NEMachServiceName"].replace("TEAMID", team)
    info["NSSystemExtensionUsageDescription"] = provider["NSSystemExtensionUsageDescription"]
    write(app / "Info.plist", info)
    write(extension / "Info.plist", provider)

    shared = read(BASE / "Network.entitlements")
    groups = "com.apple.security.application-groups"
    shared[groups] = [group.replace("TEAMID", team) for group in shared[groups]]
    shared["com.apple.developer.team-identifier"] = team
    host = read(BASE.parent / "HacBox.entitlements")
    host.update(shared)
    host[INSTALL] = True
    host["com.apple.application-identifier"] = team + "." + APP
    shared["com.apple.application-identifier"] = team + "." + EXT
    write(host_output, host)
    write(work / "extension.entitlements", shared)


if __name__ == "__main__":
    stage(*(Path(p) for p in sys.argv[1:5]), check=sys.argv[5] == "check")
