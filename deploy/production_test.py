import gzip
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from check_data_targets import parse_compose_config
from release_manifest import manifest, read_manifest, run_info


SCRIPT = Path(__file__).with_name("production.sh").resolve()
MANIFEST_SCRIPT = SCRIPT.with_name("release_manifest.py")
RELEASE = "a" * 40
DIGESTS = {name: "sha256:" + char * 64 for name, char in zip(("app", "ui", "docreader"), "123")}
COMMAND = f"deploy {RELEASE} {' '.join(DIGESTS.values())}"
IMAGES = {service: f"ghcr.io/a1364702/weknora-{package}@{DIGESTS[package]}"
          for service, package in (("app", "app"), ("frontend", "ui"), ("docreader", "docreader"))}
DOCKER = r'''#!/usr/bin/env python3
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys

args = sys.argv[1:]
mode = os.environ["TEST_MODE"]
with open("commands", "a", encoding="utf-8") as log:
    log.write("|".join(args) + "\n")
auth = args[0] == "--config"
if auth:
    assert Path(args[1]).is_dir() and args[1] != os.environ.get("DOCKER_CONFIG")
    assert json.loads((Path(args[1]) / "config.json").read_text()) == {"auths": {"ghcr.io": {}}}
    args = args[2:]

pgdata = "/var/lib/postgresql/data"
db = {"DB_DRIVER": "postgres", "DB_HOST": "postgres", "DB_PORT": "5432", "DB_USER": "dbuser",
      "DB_NAME": "weknora", "DB_PASSWORD": "secret", "STORAGE_TYPE": "local", "LOCAL_STORAGE_BASE_DIR": "/data/files"}
pg = {"POSTGRES_USER": "dbuser", "POSTGRES_DB": "weknora", "POSTGRES_PASSWORD": "secret", "PGDATA": pgdata}
pg_image = "paradedb/paradedb:v0.25.11-pg17"
targets = {"app": ("files", "/data/files"), "postgres": ("db", pgdata)}
bind = mode in ("same_bind", "changed_bind", "dollar_bind")
bind_source = Path("payload$$data" if mode == "dollar_bind" else "payload").resolve()
file_options, file_labels = None, {}
network = {"name": "test_net", "driver": "bridge", "ipam": {}}
network_id = "1" * 64
live_network = {"Name": "test_net", "Id": network_id, "Driver": "bridge", "Internal": False,
                "Attachable": False, "EnableIPv4": True, "EnableIPv6": False, "Options": {},
                "IPAM": {"Driver": "default", "Config": [{"Subnet": "172.20.0.0/24", "Gateway": "172.20.0.1"}]},
                "Labels": {"com.docker.compose.project": "test", "com.docker.compose.network": "net"}}
if mode in ("same_ipam", "removed_ipam"):
    network["ipam"] = {"config": [{"subnet": "172.20.0.0/24"}]}
if mode == "same_network_options":
    options = {"com.docker.network.driver.mtu": "1400"}
    network = {"name": "test_net", "driver": "bridge", "driver_opts": options, "ipam": {}, "internal": True}
    live_network.update(Options=options, Internal=True)
if mode.startswith("dollar_"):
    db.update(DB_PASSWORD="secret$one$$two${literal}", SYSTEM_AES_KEY="key$$suffix",
              LOCAL_STORAGE_PATH_PREFIX="files$prefix")
    pg["POSTGRES_PASSWORD"] = db["DB_PASSWORD"]
    network["labels"] = {"example$$label": "network$$value", "example$label": "network$value"}
    live_network["Labels"].update(network["labels"])
    file_options = {"type": "none", "o": "bind", "device": str(bind_source.with_name("files$$live"))}
    file_labels = {"example$label": "volume$$value"}
live_network["Labels"]["com.docker.compose.config-hash"] = hashlib.sha256(
    json.dumps(network, separators=(",", ":")).encode()).hexdigest()

if args[0] == "compose":
    if "ps" in args:
        print(args[-1] + "-container")
    elif "config" in args:
        options = args[1:args.index("config")]
        files = [Path(value).resolve() for option, value in zip(options, options[1:]) if option == "-f"]
        base_files = [Path("docker-compose.yml").resolve()]
        if override := os.environ.get("WEKNORA_COMPOSE_OVERRIDE"):
            base_files.append(Path(override).resolve())
        assert files and files[:-1] == base_files, args
        candidate = files[-1]
        assert (candidate.name == "candidate.yml" and candidate.parent.name.startswith("backup-")
                and candidate.parent.parent == Path(".production-deploy").resolve()), args

        images = {}
        service = None
        for name, image in re.findall(r"^  ([\w-]+):[ \t]*$|^    image:[ \t]*(\S+)[ \t]*$",
                                      candidate.read_text(encoding="utf-8"), re.MULTILINE):
            if name:
                service = name
            else:
                assert service is not None and service not in images, candidate
                images[service] = image.strip("'\"")
        assert images == json.loads(os.environ["TEST_IMAGES"]), images

        if mode == "config_failure":
            print("DB_PASSWORD=mock-secret", file=sys.stderr)
            sys.exit(1)

        services = {name: {"environment": env.copy(), "networks": {"net": None},
                           "volumes": [{"type": "volume", "source": source, "target": target}]}
                    for (name, env), (source, target) in zip((("app", db), ("postgres", pg)), targets.values())}
        volumes = {"files": {"name": "live_files"}, "db": {"name": "live_db"}}
        services.update(frontend={"networks": {"net": None},
                                  "environment": {"APP_HOST": "app", "APP_PORT": "8080", "APP_SCHEME": "http"}},
                        docreader={"networks": {"net": None}})
        for name, image in images.items():
            services[name]["image"] = image
        services["postgres"]["image"] = pg_image
        if file_options:
            volumes["files"].update(driver_opts=file_options, labels=file_labels)
        if mode in ("db_name", "db_host"):
            services["app"]["environment"][mode.upper()] = "another"
        elif mode == "postgres_name":
            services["postgres"]["environment"]["POSTGRES_DB"] = "another"
        elif mode == "dollar_password_drift":
            services["app"]["environment"]["DB_PASSWORD"] = "secret$one$two${literal}"
        elif mode == "dollar_network_drift":
            network["labels"]["example$$label"] = "network$value"
        elif mode in ("files", "db"):
            volumes[mode]["name"] = "changed_volume"
        elif mode == "late_drift" and Path("pulled").exists():
            volumes["db"]["name"] = "changed_volume"
        elif mode == "volume_opts":
            volumes["files"]["driver_opts"] = {"device": "/another"}
        elif mode == "volume_subpath":
            services["app"]["volumes"][0]["volume"] = {"subpath": "unbacked"}
        elif mode == "nested_mount":
            services["app"]["volumes"].append({"type": "bind", "source": "/another", "target": "/data/files/subdir"})
        elif mode == "dns_override_map":
            services["app"]["extra_hosts"] = {"postgres": ["192.0.2.33"]}
        elif mode == "dns_override_list":
            services["app"]["extra_hosts"] = ["postgres=192.0.2.33"]
        elif mode == "dns_alias":
            services["docreader"]["networks"] = {"net": {"aliases": ["postgres"]}}
        elif bind:
            services["app"]["volumes"][0].update(type="bind", source=str(bind_source))
        elif mode in ("network_internal", "late_network_drift"):
            if mode == "network_internal" or Path("pulled").exists():
                network["internal"] = True
        elif mode == "network_driver_options":
            network["driver_opts"] = {"com.docker.network.driver.mtu": "1400"}
        elif mode == "network_ipam":
            network["ipam"] = {"config": [{"subnet": "172.21.0.0/24"}]}
        elif mode == "removed_ipam":
            network["ipam"] = {}
        elif mode == "external_network":
            network = {"name": "test_net", "external": True}
        elif mode in ("remote_proxy", "wrong_proxy_port", "wrong_proxy_scheme"):
            key, value = {"remote_proxy": ("APP_HOST", "another-backend.example.test"),
                          "wrong_proxy_port": ("APP_PORT", "8081"), "wrong_proxy_scheme": ("APP_SCHEME", "https")}[mode]
            services["frontend"]["environment"][key] = value
        elif mode == "proxy_extra_hosts":
            services["frontend"]["extra_hosts"] = {"app": ["192.0.2.33"]}
        elif mode == "proxy_app_alias":
            services["docreader"]["networks"] = {"net": {"aliases": ["app"]}}
        elif mode == "proxy_config_override":
            services["frontend"]["volumes"] = [{"type": "bind", "source": "/custom.conf",
                                                "target": "/etc/nginx/conf.d/default.conf"}]
        elif mode == "proxy_no_shared_network":
            services["frontend"]["networks"] = {"other_net": None}
        print(json.dumps({"name": "test", "services": services, "volumes": volumes,
                          "networks": {"net": network}}).replace("$", "$$"))
    elif "exec" in args:
        assert "wget" in args
        if args[-1].endswith("auth/config"):
            print("<html>SPA fallback</html>" if mode == "bad_proxy" else '{"success":true}')
    elif "start" in args:
        assert "--wait" in args
        if mode == "restart_unhealthy":
            sys.exit(1)
    elif "up" in args and args[-1] == "docreader":
        if mode == "docreader_failure" and any(arg.endswith("/candidate.yml") for arg in args):
            sys.exit(1)
    elif "up" in args and args[-1] == "app":
        if mode not in ("same_schema_failure", "upgrade_start_failure"):
            Path("schema").write_text("139:true" if mode == "dirty_schema" else "139:false")
        if mode in ("same_schema_failure", "upgrade_start_failure"):
            sys.exit(1)
    else:
        assert "stop" in args or ("up" in args and args[-1] == "frontend")
elif args[0] == "exec":
    if args[1:3] == ["-i", "postgres-container"]:
        assert args[3:] == ["pg_restore", "--list"] and sys.stdin.read() == "PGDMP\n"
        if mode == "invalid_dump":
            sys.exit(1)
    elif args[2:4] == ["getent", "hosts"]:
        assert args[1] == "app-container"
        if args[-1] == "postgres":
            print("192.0.2.33 postgres" if mode == "wrong_dns" else "172.20.0.2 postgres")
        else:
            assert args[-1] == "app"
            print("172.20.0.3 app")
            if mode == "proxy_live_alias":
                print("192.0.2.33 app")
    elif args[2] == "stat":
        host = bind_source.stat()
        print(f"{host.st_dev}:{host.st_ino + (mode == 'changed_bind')}")
    else:
        assert args[1:4] == ["postgres-container", "sh", "-ec"], args
        program, *options = args[6:]
        if program == "pg_dump":
            invocation, = (shlex.split(line) for line in args[4].splitlines() if line.strip().startswith("exec "))
            assert invocation[1] == "$program" and "--no-password" in invocation and "$@" in invocation, args
            connection = set(zip(invocation, invocation[1:]))
            assert {("-h", "127.0.0.1"), ("-p", "5432"), ("-U", "$POSTGRES_USER"),
                    ("-d", "$POSTGRES_DB")} <= connection, args
            formats = set(zip(options, options[1:]))
            assert ("--format=custom" in options or ("--format", "custom") in formats
                    or "-Fc" in options or ("-F", "c") in formats), args
            if mode in ("backup_failure", "restart_unhealthy"):
                sys.exit(1)
            print("PGDMP")
        else:
            assert program == "psql", args
            print(pgdata if options[-1] == "SHOW data_directory" else Path("schema").read_text())
elif args[:2] == ["inspect", "--format"]:
    print("sha256:" + "0" * 64)
elif args[0] == "inspect":
    assert args[1:] == ["app-container", "postgres-container"]
    inspections = []
    for (name, env), (source, target) in zip((("app", db), ("postgres", pg)), targets.values()):
        mount = {"Type": "volume", "Name": "live_" + source, "Destination": target, "RW": True}
        if name == "app" and bind:
            mount.update(Type="bind", Source=str(bind_source))
        inspections.append({"Id": name + "-container", "State": {"Running": True},
                            "Config": {"Env": [f"{key}={value}" for key, value in env.items()],
                                       "Image": pg_image if name == "postgres" else "app:old",
                                       "Labels": {"com.docker.compose.project": "test", "com.docker.compose.service": name}},
                            "HostConfig": {}, "Mounts": [mount],
                             "NetworkSettings": {"Networks": {"test_net": {"NetworkID": network_id,
                                                 "IPAddress": "172.20.0.2" if name == "postgres" else "172.20.0.3"}}}})
    print(json.dumps(inspections))
elif args[:2] == ["network", "inspect"]:
    assert args[2:] == ["test_net"]
    if mode == "external_network":
        live_network.update(Labels={}, Internal=True)
    if mode == "different_network_id":
        live_network["Id"] = "2" * 64
    if mode in ("network_internal", "network_driver_options", "network_ipam", "late_network_drift"):
        del live_network["Labels"]["com.docker.compose.config-hash"]
    print(json.dumps([live_network]))
elif args[:2] == ["volume", "inspect"]:
    assert args[-1] in ("live_files", "live_db")
    options, labels = (file_options, file_labels) if args[-1] == "live_files" else (None, {})
    print(json.dumps([{"Driver": "local", "Options": options,
                       "Labels": {"com.docker.compose.project": "test", **labels}}]))
elif args[:2] == ["image", "inspect"]:
    assert not auth and "@sha256:" in args[-1]
    if "revision" in args[3]:
        print(("b" if mode == "revision_mismatch" else "a") * 40)
    elif "postgres-schema" in args[3]:
        print("138" if mode == "same_schema_failure" else "139")
    else:
        sys.exit(1)
elif args[0] == "cp":
    assert args[-2:] == ["app-container:/data/files/.", "-"], args
    subprocess.run(["tar", "-cf", "-", bind_source.name], check=True)
elif args[0] == "login":
    assert auth and sys.stdin.read() == "temporary-token\n"
elif args[:2] == ["context", "show"]:
    print("other" if mode == "wrong_context" else "default")
elif args[0] == "pull":
    Path("pulled").touch()
else:
    assert args[0] == "tag", args
'''
MV = r'''#!/usr/bin/env python3
import os
import signal
import subprocess
import sys

subprocess.run(["/usr/bin/mv", *sys.argv[1:]], check=True)
if os.environ["TEST_MODE"] == "interrupt_commit" and sys.argv[-1] == ".production-deploy/compose.yml":
    os.kill(os.getppid(), signal.SIGTERM)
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
        for name, contents in (("docker", DOCKER), ("mv", MV)):
            path = self.root / name
            path.write_text(contents, encoding="utf-8")
            path.chmod(0o755)
        self.state = self.root / ".production-deploy"

    def deploy(self, mode, command=COMMAND, stdin=None, **settings):
        env = {
            **os.environ,
            "PATH": f"{self.root}:{os.environ['PATH']}",
            "SSH_ORIGINAL_COMMAND": command,
            "WEKNORA_DEPLOY_DIR": str(self.root),
            "TEST_MODE": mode,
            "TEST_IMAGES": json.dumps(IMAGES),
            **settings,
        }
        return subprocess.run(["bash", SCRIPT], env=env, input=stdin, capture_output=True, text=True, check=False)

    def commands(self):
        return (self.root / "commands").read_text(encoding="utf-8")

    def test_success_persists_digests_and_backups(self):
        result = self.deploy("success")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.state / "interrupted").exists())
        overlay = (self.state / "compose.yml").read_text()
        self.assertIn("AUTO_MIGRATE: 'true'", overlay)
        self.assertIn("AUTO_RECOVER_DIRTY: 'false'", overlay)
        backup, = self.state.glob("backup-*")
        candidate = backup / "candidate.yml"
        self.assertEqual(overlay, candidate.read_text())
        self.assertTrue((backup / "config/config.yaml").is_file())
        self.assertTrue((backup / "postgres.dump").read_bytes().startswith(b"PGDMP"))
        self.assertIn(b"file data", gzip.decompress((backup / "files.tar.gz").read_bytes()))
        commands = self.commands().splitlines()
        pull_indices = [index for index, command in enumerate(commands) if command.startswith("pull|")]
        self.assertEqual([commands[index] for index in pull_indices], [
            f"pull|--platform|linux/amd64|{image}" for image in IMAGES.values()
        ])
        stop_index = next(index for index, command in enumerate(commands) if command.endswith("|stop|frontend|app"))
        renders = [index for index, command in enumerate(commands) if command.endswith("|config|--format|json")]
        self.assertEqual(len(renders), 2)
        for index in renders:
            options = commands[index].split("|")
            files = [self.root / value for option, value in zip(options, options[1:]) if option == "-f"]
            self.assertEqual(files[-1].resolve(), candidate.resolve())
        self.assertLess(renders[0], min(pull_indices))
        self.assertLess(max(pull_indices), renders[1])
        self.assertLess(renders[1], stop_index)
        network_checks = [index for index, command in enumerate(commands) if command == "network|inspect|test_net"]
        self.assertEqual(len(network_checks), 2)
        self.assertLess(network_checks[0], min(pull_indices))
        self.assertLess(max(pull_indices), network_checks[1])
        self.assertLess(network_checks[1], stop_index)

    def test_backup_failure_restarts_without_recreating(self):
        result = self.deploy("backup_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Deployment failed during backup", result.stderr)
        self.assertIn("start|--wait|--wait-timeout|180|app|frontend", self.commands())
        self.assertNotIn("|up|", self.commands())
        self.assertFalse((self.state / "interrupted").exists())

    def test_backup_failure_keeps_marker_when_restart_unhealthy(self):
        result = self.deploy("restart_unhealthy")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.state / "interrupted").exists())

    def test_invalid_dump_restarts_old_services_without_starting_candidate(self):
        result = self.deploy("invalid_dump")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("pg_restore|--list", self.commands())
        self.assertNotIn("|up|", self.commands())
        self.assertFalse((self.state / "interrupted").exists())

    def test_docreader_failure_restores_before_attempting_app(self):
        result = self.deploy("docreader_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored previous containers", result.stderr)
        self.assertIn("previous.yml|up", self.commands())
        self.assertFalse((self.state / "interrupted").exists())

    def test_same_schema_app_failure_does_not_roll_back(self):
        result = self.deploy("same_schema_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.state / "interrupted").exists())
        self.assertNotIn("previous.yml|up", self.commands())

    def test_dirty_schema_requires_manual_recovery(self):
        result = self.deploy("dirty_schema")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.state / "interrupted").exists())
        self.assertIn("no automatic rollback", result.stderr)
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
        for command in (f"deploy {RELEASE}", f"{COMMAND}; exit 0", COMMAND.replace("sha256", "latest", 1)):
            with self.subTest(command=command):
                self.assertNotEqual(self.deploy("success", command).returncode, 0)
                self.assertFalse((self.root / "commands").exists())

    def test_target_drift_does_not_stop_or_pull(self):
        for mode in ("db_name", "db_host", "postgres_name", "files", "db", "volume_opts", "volume_subpath",
                     "nested_mount", "dns_override_map", "dns_override_list", "dns_alias", "wrong_dns", "changed_bind"):
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Preflight failed", result.stderr)
                self.assertNotIn("|stop|", self.commands())
                self.assertNotIn("pull|", self.commands())
                self.assertFalse((self.state / "interrupted").exists())

    def test_matched_bind_is_supported(self):
        result = self.deploy("same_bind")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_failed_config_reports_operation_without_leaking_output(self):
        result = self.deploy("config_failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Could not render the candidate Compose configuration", result.stderr)
        self.assertNotIn("mock-secret", result.stderr)
        self.assertNotIn("|stop|", self.commands())

    def test_matching_literal_dollars_are_supported(self):
        (self.root / "payload$$data").write_text("file data", encoding="utf-8")
        for mode in ("dollar_volume", "dollar_bind"):
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertEqual(result.returncode, 0, result.stderr)

    def test_literal_dollar_drift_does_not_stop_or_pull(self):
        for mode, reason in (("dollar_password_drift", "Candidate app DB_PASSWORD differs"),
                             ("dollar_network_drift", "Candidate network net differs")):
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(f"Preflight failed: {reason}", result.stderr)
                self.assertNotIn("|stop|", self.commands())
                self.assertNotIn("pull|", self.commands())

    def test_same_name_network_drift_does_not_stop_or_pull(self):
        for mode in ("network_internal", "network_driver_options", "network_ipam", "removed_ipam", "different_network_id"):
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Candidate network net differs", result.stderr)
                self.assertNotIn("|stop|", self.commands())
                self.assertNotIn("pull|", self.commands())
                self.assertFalse((self.state / "interrupted").exists())

    def test_unchanged_managed_and_external_networks_are_supported(self):
        for mode in ("same_ipam", "same_network_options", "external_network"):
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertEqual(result.returncode, 0, result.stderr)

    def test_wrong_proxy_is_rejected_even_if_its_api_would_succeed(self):
        upstream = "Candidate frontend must proxy to http://app:8080"
        failures = {"remote_proxy": upstream, "wrong_proxy_port": upstream, "wrong_proxy_scheme": upstream,
                    "proxy_extra_hosts": "overrides app name resolution",
                    "proxy_app_alias": "would advertise a conflicting app or PostgreSQL hostname",
                    "proxy_config_override": "must use the bundled proxy configuration and entrypoint",
                    "proxy_no_shared_network": "must share its networks with the bundled app",
                    "proxy_live_alias": "does not resolve app to the bundled container"}
        for mode, reason in failures.items():
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Preflight failed:", result.stderr)
                self.assertIn(reason, result.stderr)
                self.assertNotIn("another-backend.example.test", result.stderr)
                self.assertNotIn("|stop|", self.commands())
                self.assertNotIn("pull|", self.commands())
                self.assertNotIn("auth/config", self.commands())
                self.assertFalse((self.state / "compose.yml").exists())

    def test_late_target_drift_does_not_stop(self):
        for mode in ("late_drift", "late_network_drift"):
            with self.subTest(mode=mode):
                result = self.deploy(mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Preflight failed", result.stderr)
                self.assertIn("pull|", self.commands())
                self.assertNotIn("|stop|", self.commands())
                self.assertFalse((self.state / "interrupted").exists())

    def test_revision_mismatch_does_not_stop(self):
        result = self.deploy("revision_mismatch")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Image revision mismatch", result.stderr)
        self.assertNotIn("|stop|", self.commands())

    def test_frontend_api_must_not_return_spa_fallback(self):
        result = self.deploy("bad_proxy")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.state / "interrupted").exists())
        self.assertFalse((self.state / "compose.yml").exists())

    def test_interruption_after_active_switch_preserves_recovery_state(self):
        self.state.mkdir()
        (self.state / "compose.yml").write_text("old active override", encoding="utf-8")
        result = self.deploy("interrupt_commit")
        self.assertEqual(result.returncode, 143, result.stderr)
        backup = self.root / (self.state / "interrupted").read_text().strip()
        self.assertEqual((backup / "active-before.yml").read_text(), "old active override")
        self.assertEqual((self.state / "compose.yml").read_text(), (backup / "candidate.yml").read_text())
        self.assertNotIn("previous.yml|up", self.commands())
        self.assertEqual(self.commands().count("|stop|"), 1)

    def test_temporary_registry_credential_and_compose_override(self):
        (self.root / "compose.override.yaml").touch()
        result = self.deploy(
            "success", stdin="temporary-token\n", WEKNORA_GHCR_AUTH="true",
            WEKNORA_COMPOSE_OVERRIDE="compose.override.yaml", DOCKER_CONFIG="/original/config",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("login|ghcr.io|", self.commands())
        self.assertIn("|-f|compose.override.yaml|", self.commands())
        backup, = self.state.glob("backup-*")
        self.assertTrue((backup / "override.yml").is_file())

    def test_registry_auth_rejects_other_docker_contexts(self):
        result = self.deploy("wrong_context", stdin="temporary-token\n", WEKNORA_GHCR_AUTH="true")
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("login|", self.commands())
        self.assertNotIn("|stop|", self.commands())


class ComposeConfigTest(unittest.TestCase):
    def test_duplicate_keys_are_rejected_after_decoding(self):
        for repeated in ("net$$key", "net$key"):
            with self.subTest(repeated=repeated), self.assertRaisesRegex(ValueError, "duplicate keys"):
                parse_compose_config('{"networks":{"net$$key":{},"' + repeated + '":{}}}')


class ReleaseManifestTest(unittest.TestCase):
    def test_assembler_never_uses_digest_from_another_attempt(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name, digest in DIGESTS.items():
                attempt = 1 if name == "docreader" else 2
                row = root / f"weknora-digest-{attempt}-{name}"
                row.mkdir()
                (row / "digest").write_text(digest + "\n")
            args = ["python3", MANIFEST_SCRIPT, "write", "123", "2", RELEASE, root]
            rejected = subprocess.run(args, capture_output=True, text=True, check=False)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertFalse(rejected.stdout)
            (root / "weknora-digest-1-docreader").rename(root / "weknora-digest-2-docreader")
            accepted = subprocess.run(args, capture_output=True, text=True, check=True)
            self.assertEqual(json.loads(accepted.stdout), manifest("123", "2", RELEASE, DIGESTS))

    def test_gate_requires_exact_successful_publish_attempt(self):
        run = {"id": 123, "workflow_id": 456, "head_repository": {"full_name": "a1364702/WeKnora"},
               "head_branch": "main", "event": "push", "status": "completed", "conclusion": "success",
               "run_attempt": 2, "head_sha": RELEASE}
        self.assertEqual(run_info(run, "123", "456"), ("2", RELEASE))
        for change in ({"conclusion": "failure"}, {"status": "in_progress"}, {"workflow_id": 789},
                       {"head_branch": "other"}, {"head_repository": {"full_name": "other/WeKnora"}},
                       {"event": "pull_request"}, {"id": 789}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                run_info({**run, **change}, "123", "456")

    def test_manifest_rejects_wrong_run_attempt_commit_or_digests(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "release.json"
            release = manifest("123", "2", RELEASE, DIGESTS)
            path.write_text(json.dumps(release))
            self.assertEqual(read_manifest(path, "123", "2", RELEASE), DIGESTS)
            for change in ({"run_id": "124"}, {"run_attempt": "1"}, {"commit": "b" * 40},
                           {"images": {"app": DIGESTS["app"]}}, {"images": {**DIGESTS, "ui": "main"}}):
                with self.subTest(change=change), self.assertRaises(ValueError):
                    path.write_text(json.dumps({**release, **change}))
                    read_manifest(path, "123", "2", RELEASE)


if __name__ == "__main__":
    unittest.main()
