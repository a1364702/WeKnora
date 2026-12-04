import gzip
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("production.sh").resolve()
RELEASE = "a" * 40
DOCKER = r'''#!/usr/bin/env python3
import os
from pathlib import Path
import subprocess
import sys

args = sys.argv[1:]
mode = os.environ["TEST_MODE"]
with open("commands", "a", encoding="utf-8") as log:
    log.write("|".join(args) + "\n")
if args[0] == "compose":
    if "ps" in args:
        print(args[-1] + "-container")
    elif "exec" in args:
        if "pg_dump" in args:
            if mode == "backup_failure":
                sys.exit(1)
            print("PGDMP")
        elif "psql" in args:
            print(Path("schema").read_text())
        elif "sh" in args:
            print("dbuser\nweknora")
    elif "up" in args and args[-1] == "app":
        if mode not in ("same_schema_failure", "upgrade_start_failure"):
            Path("schema").write_text("139:true" if mode == "dirty_schema" else "139:false")
        if mode in ("same_schema_failure", "upgrade_start_failure"):
            sys.exit(1)
elif args[0] == "inspect":
    print("sha256:" + "0" * 64)
elif args[:2] == ["image", "inspect"]:
    if "revision" in args[3]:
        print("a" * 40)
    elif "RepoDigests" in args[3]:
        print(args[-1].rsplit(":", 1)[0] + "@sha256:" + "1" * 64)
    elif "postgres-schema" in args[3]:
        print("138" if mode == "same_schema_failure" else "139")
elif args[0] == "cp":
    subprocess.run(["tar", "-cf", "-", "payload"], check=True)
elif args[0] == "login":
    if not os.environ.get("DOCKER_CONFIG") or sys.stdin.read() != "temporary-token\n":
        sys.exit(1)
'''


class ProductionDeploymentTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        (self.root / "config").mkdir()
        for name in (".env", "docker-compose.yml", "config/config.yaml"):
            (self.root / name).touch()
        (self.root / "schema").write_text("138:false", encoding="utf-8")
        (self.root / "payload").write_text("file data", encoding="utf-8")
        docker = self.root / "docker"
        docker.write_text(DOCKER, encoding="utf-8")
        docker.chmod(0o755)
        self.state = self.root / ".production-deploy"

    def deploy(self, mode, command=f"deploy {RELEASE}", stdin=None, **settings):
        env = {
            **os.environ,
            "PATH": f"{self.root}:{os.environ['PATH']}",
            "SSH_ORIGINAL_COMMAND": command,
            "WEKNORA_DEPLOY_DIR": str(self.root),
            "TEST_MODE": mode,
            **settings,
        }
        return subprocess.run(["bash", SCRIPT], env=env, input=stdin, capture_output=True, text=True, check=False)

    def commands(self):
        return (self.root / "commands").read_text(encoding="utf-8")

    def test_success_persists_digests_and_backups(self):
        result = self.deploy("success")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.state / "interrupted").exists())
        self.assertEqual((self.state / "compose.yml").read_text().count("@sha256:"), 3)
        backup, = self.state.glob("backup-*")
        self.assertTrue((backup / "postgres.dump").read_bytes().startswith(b"PGDMP"))
        self.assertIn(b"file data", gzip.decompress((backup / "files.tar.gz").read_bytes()))
        commands = self.commands().splitlines()
        pull_indices = [index for index, command in enumerate(commands) if command.startswith("pull|")]
        self.assertEqual(len(pull_indices), 3)
        stop_index = next(index for index, command in enumerate(commands) if command.endswith("|stop|frontend|app"))
        self.assertLess(max(pull_indices), stop_index)

    def test_backup_failure_restarts_without_recreating(self):
        result = self.deploy("backup_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("start|app|frontend", self.commands())
        self.assertNotIn("|up|", self.commands())
        self.assertFalse((self.state / "interrupted").exists())

    def test_failed_app_rolls_back_only_with_unchanged_schema(self):
        result = self.deploy("same_schema_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored previous containers", result.stderr)
        self.assertFalse((self.state / "interrupted").exists())

    def test_dirty_schema_requires_manual_recovery(self):
        result = self.deploy("dirty_schema")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.state / "interrupted").exists())
        self.assertIn("no automatic database rollback", result.stderr)
        commands = self.commands()
        self.assertNotIn("previous.yml|up", commands)
        self.assertNotEqual(self.deploy("success").returncode, 0)
        self.assertEqual(self.commands(), commands)

    def test_failed_upgrade_does_not_roll_back_automatically(self):
        result = self.deploy("upgrade_start_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.state / "interrupted").exists())
        self.assertNotIn("previous.yml|up", self.commands())

    def test_rejects_unexpected_ssh_command(self):
        result = self.deploy("success", f"deploy {RELEASE}; exit 0")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "commands").exists())

    def test_temporary_registry_credential_and_compose_override(self):
        (self.root / "compose.override.yaml").touch()
        result = self.deploy(
            "success", stdin="temporary-token\n", WEKNORA_GHCR_AUTH="true",
            WEKNORA_COMPOSE_OVERRIDE="compose.override.yaml",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("login|ghcr.io|", self.commands())
        self.assertIn("|-f|compose.override.yaml|", self.commands())
        backup, = self.state.glob("backup-*")
        self.assertTrue((backup / "compose.override.yaml").is_file())


if __name__ == "__main__":
    unittest.main()
