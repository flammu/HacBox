"""Test the signing inputs using synthetic dictionaries only."""

from datetime import datetime
from pathlib import Path
from tempfile import TemporaryDirectory
import subprocess
import unittest

from prepare import APP, BASE, EXT, INSTALL, NETWORK, read, stage, validate, write


def profile(bundle, team="HACBOXDEMO"):
    return {
        "TeamIdentifier": [team],
        "ExpirationDate": datetime(2099, 1, 1),
        "Entitlements": {
            "com.apple.application-identifier": f"{team}.{bundle}",
            NETWORK: ["app-proxy-provider-systemextension"],
            INSTALL: bundle == APP,
        },
    }


class ProvisioningTests(unittest.TestCase):
    def test_release_script_rejects_partial_inputs(self):
        # Deliberately omit inherited signing variables. These cases all
        # terminate before any system signing or provisioning tool is called.
        with TemporaryDirectory() as directory:
            work = Path(directory)
            output = work / "out.entitlements"
            command = ["/bin/bash", str(BASE / "build.sh"), str(work / "HacBox.app"), "arm64", str(output)]
            env = {"PATH": "/usr/bin:/bin", "TMPDIR": directory}
            result = subprocess.run(command, env=env, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(output.read_bytes(), (BASE.parent / "HacBox.entitlements").read_bytes())
            output.unlink()
            env["HACBOX_MACOS_APP_PROFILE"] = "/missing-example-profile"
            result = subprocess.run(command, env=env, capture_output=True)
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertFalse(output.exists())
            env["HACBOX_MACOS_TRANSPARENT_PROFILE"] = "/missing-example-extension"
            env["HACBOX_MACOS_SIGN_IDENTITY"] = "-"
            result = subprocess.run(command, env=env, capture_output=True)
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertFalse(output.exists())

    def test_reject_incompatible_profiles(self):
        with self.assertRaises(SystemExit):
            validate(profile(APP), EXT)
        expired = profile(EXT)
        expired["ExpirationDate"] = datetime(2000, 1, 1)
        with self.assertRaises(SystemExit):
            validate(expired, EXT)
        foreign = profile(APP)
        foreign["Entitlements"]["com.apple.developer.team-identifier"] = "OTHERTTEAM"
        with self.assertRaises(SystemExit):
            validate(foreign, APP)
        for key in (INSTALL, NETWORK):
            incomplete = profile(APP)
            del incomplete["Entitlements"][key]
            with self.assertRaises(SystemExit):
                validate(incomplete, APP)

    def test_host_and_provider_credentials(self):
        with TemporaryDirectory() as directory:
            work = Path(directory)
            extension = work / "extension"
            extension.mkdir()
            host = work / "host.entitlements"
            write(work / "Info.plist", read(BASE.parent / "Info.plist"))
            write(work / "app.plist", profile(APP))
            write(work / "extension.plist", profile(EXT, "OTHERTTEAM"))
            with self.assertRaises(SystemExit):
                stage(work, extension, work, host, check=False)
            write(work / "extension.plist", profile(EXT))
            stage(work, extension, work, host, check=False)
            app_permissions = read(host)
            ext_permissions = read(work / "extension.entitlements")
            self.assertTrue(app_permissions[INSTALL])
            self.assertNotIn(INSTALL, ext_permissions)
            self.assertTrue(app_permissions["com.apple.security.device.camera"])
            self.assertNotIn("com.apple.security.device.camera", ext_permissions)
            self.assertEqual(app_permissions[NETWORK], ext_permissions[NETWORK])
            group = ext_permissions["com.apple.security.application-groups"][0]
            self.assertTrue(group.startswith("HACBOXDEMO."))
            settings = read(extension / "Info.plist")["NetworkExtension"]
            self.assertTrue(settings["NEMachServiceName"].startswith(group + "."))
            self.assertEqual(settings["NEProviderClasses"]["com.apple.networkextension.app-proxy"], "HBTransparentProvider")


if __name__ == "__main__":
    unittest.main()
