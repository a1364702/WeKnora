"""Verify a Compose candidate can reuse the live data, networks and local API route."""

import hashlib
import json
import os
import posixpath
import subprocess
import sys


def require(condition, message):
    if not condition:
        raise ValueError(message)


def output(operation, *args):
    try:
        return subprocess.check_output(args, text=True, stderr=subprocess.DEVNULL).strip()
    except (OSError, subprocess.CalledProcessError) as exc:
        # Compose 配置和 inspect 输出可能含凭据，不打印命令或子进程输出。
        raise ValueError(f"Could not {operation}") from exc


def parse_compose_config(config):
    # Compose 序列化 JSON 时会转义美元符号，键和值都需要还原后才能与运行态比较。
    def unique_object(pairs):
        obj = dict(pairs)
        require(len(obj) == len(pairs), "Resolved Compose configuration contains duplicate keys")
        return obj

    return json.loads(config.replace("$$", "$"), object_pairs_hook=unique_object)


def check_networks(model, containers):
    """Compare effective settings and Compose's hash, which also detects changes to implicit defaults."""
    seen = set()
    for key, network in model["networks"].items():
        name = network["name"]
        message = f"Candidate network {key} differs from the live network; apply network changes separately"
        require(name not in seen, message)
        seen.add(name)
        live, = json.loads(output("inspect the live Docker network", "docker", "network", "inspect", name))
        require(live["Name"] == name, message)
        for container in containers:
            endpoint = container["NetworkSettings"]["Networks"].get(name)
            require(endpoint is None or endpoint["NetworkID"] == live["Id"], message)

        if network.get("external"):
            continue

        labels = live.get("Labels") or {}
        require(labels.get("com.docker.compose.project") == model["name"]
                and labels.get("com.docker.compose.network") == key, message)
        user_labels = {label: value for label, value in labels.items() if not label.startswith("com.docker.compose.")}
        require(live["Driver"] == (network.get("driver") or "bridge")
                and (live.get("Options") or {}) == (network.get("driver_opts") or {})
                and user_labels == (network.get("labels") or {}), message)
        for candidate_key, live_key, default in (
            ("internal", "Internal", False),
            ("attachable", "Attachable", False),
            ("enable_ipv4", "EnableIPv4", True),
            ("enable_ipv6", "EnableIPv6", False),
        ):
            require(network.get(candidate_key, default) == live.get(live_key, default), message)

        planned_ipam, live_ipam = network.get("ipam") or {}, live["IPAM"]
        require((planned_ipam.get("driver") or "default") == live_ipam["Driver"]
                and (planned_ipam.get("options") or {}) == (live_ipam.get("Options") or {}), message)
        planned_pools, live_pools = planned_ipam.get("config") or [], live_ipam.get("Config") or []
        if planned_pools:
            require(len(planned_pools) == len(live_pools), message)
            for planned, actual in zip(planned_pools, live_pools):
                require(all(not planned.get(field) or planned[field] == actual.get(live_field)
                            for field, live_field in (("subnet", "Subnet"), ("gateway", "Gateway")))
                        and (planned.get("ip_range") or "") == (actual.get("IPRange") or "")
                        and (planned.get("aux_addresses") or {}) == (actual.get("AuxiliaryAddresses") or {}), message)
        else:
            require(not any(pool.get("IPRange") or pool.get("AuxiliaryAddresses") for pool in live_pools), message)

        live_hash = labels.get("com.docker.compose.config-hash")
        if live_hash:
            # Docker Compose 使用 Go 的 JSON 编码计算哈希，包括这几个字符的转义。
            canonical = json.dumps(network, ensure_ascii=False, separators=(",", ":"))
            for char in "<>&\u2028\u2029":
                canonical = canonical.replace(char, f"\\u{ord(char):04x}")
            require(hashlib.sha256(canonical.encode()).hexdigest() == live_hash, message)


def check_name_resolution(service, target, message):
    extra_hosts = service.get("extra_hosts", {})
    if isinstance(extra_hosts, list):
        extra_hosts = [entry.split("=", 1)[0].split(":", 1)[0] for entry in extra_hosts]
    require(not any(service.get(key) for key in ("dns", "dns_search", "dns_opt", "links", "external_links"))
            and not any(host.lower().rstrip(".") == target for host in extra_hosts), message)


def check_frontend(model):
    frontend = model["services"]["frontend"]
    env = frontend.get("environment") or {}
    upstream = {"APP_SCHEME": "http", "APP_HOST": "app", "APP_PORT": "8080"}
    require(all((env.get(key) or default) == default for key, default in upstream.items()),
            "Candidate frontend must proxy to http://app:8080")
    require(frontend.get("entrypoint") is None and frontend.get("command") is None
            and not any(frontend.get(key) for key in ("volumes", "volumes_from", "configs", "secrets", "tmpfs", "post_start")),
            "Candidate frontend must use the bundled proxy configuration and entrypoint")
    frontend_networks = set(frontend.get("networks", {}))
    app_networks = model["services"]["app"].get("networks", {})
    require(not frontend.get("network_mode") and frontend_networks and frontend_networks <= app_networks.keys(),
            "Candidate frontend must share its networks with the bundled app")
    check_name_resolution(frontend, "app", "Candidate frontend overrides app name resolution")


def check_mount(model, service, container, target):
    def overlaps(path):
        path = posixpath.normpath(path)
        return (path == target or path.startswith(target + "/")
                or target.startswith(path.rstrip("/") + "/"))

    planned = [mount for mount in service.get("volumes", []) if overlaps(mount["target"])]
    running = [mount for mount in container["Mounts"] if overlaps(mount["Destination"])]
    message = f"Data mount at {target} differs or is not a supported writable volume/bind"
    require(len(planned) == len(running) == 1, message)
    new, old = planned[0], running[0]
    require(new["target"] == old["Destination"] == target and old["RW"] and not new.get("read_only"), message)
    require(new["type"] == old["Type"] and not service.get("volumes_from"), message)
    require(not any(overlaps(item.split(":", 1)[0]) for item in service.get("tmpfs", [])), message)

    if new["type"] == "volume":
        require(not new.get("volume", {}).get("subpath"), message)
        require(not any(mount["Target"] == target and (mount.get("VolumeOptions") or {}).get("Subpath")
                        for mount in container["HostConfig"].get("Mounts") or []), message)
        volume = model["volumes"][new["source"]]
        require(volume["name"] == old["Name"], message)
        if not volume.get("external"):
            existing, = json.loads(output("inspect the live Docker volume", "docker", "volume", "inspect", old["Name"]))
            labels = {key: value for key, value in (existing.get("Labels") or {}).items()
                      if not key.startswith("com.docker.compose.")}
            require(existing["Driver"] == (volume.get("driver") or "local")
                    and (existing.get("Options") or {}) == (volume.get("driver_opts") or {})
                    and labels == (volume.get("labels") or {}), message)
    elif new["type"] == "bind":
        require(new["source"] == old["Source"] and os.path.isabs(new["source"]), message)
        host = os.stat(new["source"])
        identity = output("check the bind mount identity", "docker", "exec", container["Id"], "stat", "-Lc", "%d:%i", target)
        require(identity == f"{host.st_dev}:{host.st_ino}", message)
    else:
        raise ValueError(message)


def check_targets(app_id, postgres_id, pgdata, compose):
    model = parse_compose_config(output("render the candidate Compose configuration", *compose, "config", "--format", "json"))
    app, postgres = json.loads(output("inspect the running app and PostgreSQL containers", "docker", "inspect", app_id, postgres_id))

    running_envs = []
    planned_envs = []
    for name, container in (("app", app), ("postgres", postgres)):
        labels = container["Config"]["Labels"]
        require(container["State"]["Running"] and labels["com.docker.compose.project"] == model["name"]
                and labels["com.docker.compose.service"] == name, f"Expected one running Compose {name} container")
        running_envs.append(dict(entry.split("=", 1) for entry in container["Config"]["Env"]))
        service = model["services"][name]
        require(service.get("entrypoint") is None and service.get("command") is None,
                f"Custom {name} entrypoint or command is not supported")
        planned_envs.append(service["environment"])
        planned_networks = {model["networks"][key]["name"] for key in service.get("networks", {})}
        require(not service.get("network_mode") and planned_networks
                and planned_networks == set(container["NetworkSettings"]["Networks"]),
                f"Candidate {name} networks differ from the running container")

    check_frontend(model)
    check_networks(model, (app, postgres))

    old_app, old_pg = running_envs
    new_app, new_pg = planned_envs
    require(model["services"]["postgres"]["image"] == postgres["Config"]["Image"],
            "A PostgreSQL image change must be applied separately")
    for env in (old_app, new_app):
        require((env.get("DB_DRIVER"), env.get("DB_HOST"), env.get("DB_PORT")) == ("postgres", "postgres", "5432"),
                "Only bundled PostgreSQL at postgres:5432 is supported")
        require(env.get("STORAGE_TYPE") == "local"
                and (env.get("LOCAL_STORAGE_BASE_DIR") or "/data/files").strip() == "/data/files",
                "Only local file storage at /data/files is supported")
        require(env.get("AUTO_MIGRATE") != "false", "App migrations must be enabled")

    for key in ("DB_USER", "DB_NAME", "DB_PASSWORD", "LOCAL_STORAGE_PATH_PREFIX", "SYSTEM_AES_KEY"):
        require((old_app.get(key) or "") == (new_app.get(key) or ""), f"Candidate app {key} differs")
    for key in ("POSTGRES_USER", "POSTGRES_DB", "POSTGRES_PASSWORD"):
        require(old_pg.get(key) == new_pg.get(key), f"Candidate PostgreSQL {key} differs")
    require(old_app.get("DB_USER") and old_app.get("DB_NAME")
            and (old_app["DB_USER"], old_app["DB_NAME"]) == (old_pg["POSTGRES_USER"], old_pg["POSTGRES_DB"]),
            "App database does not match the bundled PostgreSQL database")

    pg_mount = "/var/lib/postgresql/data"
    require(pgdata == pg_mount or pgdata.startswith(pg_mount + "/"), "PostgreSQL data directory is outside its backup target")
    require(posixpath.normpath(pgdata) == pgdata and (old_pg.get("PGDATA") or pg_mount) == pgdata
            and new_pg.get("PGDATA", pg_mount) == pgdata,
            "Candidate PostgreSQL data directory differs")

    app_service = model["services"]["app"]
    check_name_resolution(app_service, "postgres", "Candidate app overrides PostgreSQL name resolution")
    for name, service in model["services"].items():
        names = [service.get("hostname", ""), service.get("container_name", "")]
        for endpoint in service.get("networks", {}).values():
            names.extend((endpoint or {}).get("aliases", []))
        require(not ({value.lower().rstrip(".") for value in names} & ({"app", "postgres"} - {name})),
                f"Candidate {name} would advertise a conflicting app or PostgreSQL hostname")
    app_networks = app["NetworkSettings"]["Networks"]
    pg_networks = postgres["NetworkSettings"]["Networks"]
    pg_ips = {endpoint.get(key) for name, endpoint in pg_networks.items() if name in app_networks
              for key in ("IPAddress", "GlobalIPv6Address")}
    pg_hosts = output("resolve postgres in the running app", "docker", "exec", app_id, "getent", "hosts", "postgres")
    live_ips = {line.split()[0] for line in pg_hosts.splitlines()}
    require(live_ips and live_ips <= pg_ips, "Running app does not resolve postgres to the bundled container")
    app_ips = {endpoint.get(key) for endpoint in app_networks.values() for key in ("IPAddress", "GlobalIPv6Address")}
    app_hosts = output("resolve app in the running app", "docker", "exec", app_id, "getent", "hosts", "app")
    live_ips = {line.split()[0] for line in app_hosts.splitlines()}
    require(live_ips and live_ips <= app_ips, "Running app does not resolve app to the bundled container")

    check_mount(model, app_service, app, "/data/files")
    check_mount(model, model["services"]["postgres"], postgres, pg_mount)


if __name__ == "__main__":
    try:
        check_targets(*sys.argv[1:4], sys.argv[4:])
    except (OSError, KeyError, TypeError, ValueError) as exc:
        # 只输出本脚本生成的校验提示，不输出 JSON 解析错误或原始配置。
        reason = str(exc) if type(exc) is ValueError else "could not verify resolved Compose configuration"
        sys.exit(f"Preflight failed: {reason}")
