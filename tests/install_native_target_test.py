"""Run with python3 tests/install_native_target_test.py; all releases are temporary."""

import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import unittest


class NativePublisherTest(unittest.TestCase):
    def test_cross_compilation_settings_cannot_mislabel_native_release(self):
        system = {"Darwin": "darwin", "Linux": "linux"}.get(platform.system())
        machine = {
            "arm64": "arm64",
            "aarch64": "arm64",
            "x86_64": "amd64",
            "amd64": "amd64",
        }.get(platform.machine())
        if not system or not machine:
            self.skipTest("publisher supports macOS/Linux ARM64/AMD64 only")
        if not shutil.which("go"):
            self.skipTest("Go is required")
        target = f"{system}-{machine}"
        foreign_os = "linux" if system == "darwin" else "darwin"
        foreign_arch = "amd64" if machine == "arm64" else "arm64"

        with tempfile.TemporaryDirectory(prefix="bdv-native-publisher-") as temp:
            root = Path(temp)
            checkout = root / "checkout"
            source = checkout / "cmd" / "bdv"
            source.mkdir(parents=True)
            shutil.copyfile(
                Path(__file__).resolve().parents[1] / "install.sh",
                checkout / "install.sh",
            )
            (checkout / "go.mod").write_text("module fixture\n\ngo 1.24.2\n")
            (source / "main.go").write_text(
                'package main\nimport ("fmt"; "runtime")\n'
                'func main() { fmt.Print(runtime.GOOS + "-" + runtime.GOARCH) }\n'
            )
            for settings in ("environment", "goenv"):
                with self.subTest(settings=settings):
                    case = root / settings
                    case.mkdir()
                    config = case / "goenv"
                    config.write_text(
                        f"GOOS={foreign_os}\nGOARCH={foreign_arch}\n"
                        if settings == "goenv"
                        else ""
                    )
                    env = dict(os.environ)
                    env.pop("GOOS", None)
                    env.pop("GOARCH", None)
                    env.update(
                        HOME=str(case),
                        XDG_DATA_HOME=str(case / "data"),
                        BDV_RELEASE_DIR=str(case / "releases"),
                        BDV_BIN_DIR=str(case / "bin"),
                        GOENV=str(config),
                        GOCACHE=str(root / "go-cache"),
                        GOMODCACHE=str(root / "go-mod-cache"),
                        GOTOOLCHAIN="local",
                        GOWORK="off",
                        GOFLAGS="",
                        CGO_ENABLED="0",
                    )
                    if settings == "environment":
                        env.update(GOOS=foreign_os, GOARCH=foreign_arch)
                    result = subprocess.run(
                        ["sh", str(checkout / "install.sh"), "--publish"],
                        env=env,
                        capture_output=True,
                        text=True,
                        timeout=120,
                    )
                    self.assertEqual(
                        result.returncode, 0, result.stdout + result.stderr
                    )
                    release = case / "releases"
                    header, version, entry = (
                        (release / "latest.txt").read_text().splitlines()
                    )
                    advertised, artifact, digest = entry.split()
                    self.assertEqual(header, "bdv-release-v1")
                    self.assertEqual(advertised, target)
                    payload = release / artifact
                    self.assertEqual(
                        hashlib.sha256(payload.read_bytes()).hexdigest(), digest
                    )
                    self.assertEqual(version, digest)
                    metadata = subprocess.check_output(
                        ["go", "version", "-m", str(payload)],
                        env=env,
                        text=True,
                        timeout=30,
                    )
                    self.assertIn(f"\tbuild\tGOOS={system}\n", metadata)
                    self.assertIn(f"\tbuild\tGOARCH={machine}\n", metadata)
                    self.assertEqual(
                        subprocess.check_output(
                            [str(payload)], env=env, text=True, timeout=10
                        ),
                        target,
                    )
                    self.assertFalse(
                        (case / "bin").exists(), "publish must not install a launcher"
                    )
                    self.assertFalse(
                        (case / "data").exists(),
                        "publish must not update installed state",
                    )


if __name__ == "__main__":
    unittest.main()
