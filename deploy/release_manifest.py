"""Assemble and validate the three image digests for one GitHub Actions attempt."""

import json
from pathlib import Path
import re
import sys


IMAGES = ("app", "ui", "docreader")
REPOSITORY = "a1364702/WeKnora"


def run_info(run, run_id, workflow_id):
    attempt = str(run["run_attempt"])
    commit = run["head_sha"]
    if (
        str(run["id"]) != run_id
        or str(run["workflow_id"]) != workflow_id
        or run["head_repository"]["full_name"] != REPOSITORY
        or run["head_branch"] != "main"
        or run["event"] not in ("push", "workflow_dispatch")
        or run["status"] != "completed"
        or run["conclusion"] != "success"
        or not re.fullmatch(r"[1-9][0-9]*", attempt)
        or not re.fullmatch(r"[0-9a-f]{40}", commit)
    ):
        raise ValueError("Expected a successful main image publish run")
    return attempt, commit


def manifest(run_id, attempt, commit, images):
    if (
        set(images) != set(IMAGES)
        or not all(isinstance(digest, str) and re.fullmatch(r"sha256:[0-9a-f]{64}", digest)
                   for digest in images.values())
    ):
        raise ValueError("Expected exactly one sha256 digest per release image")
    return {"run_id": run_id, "run_attempt": attempt, "commit": commit, "images": images}


def read_manifest(path, run_id, attempt, commit):
    release = json.loads(path.read_text(encoding="utf-8"))
    if release != manifest(run_id, attempt, commit, release["images"]):
        raise ValueError("Manifest does not match the approved run attempt and commit")
    return release["images"]


def main():
    mode, *args = sys.argv[1:]
    if mode == "run":
        print(*run_info(json.load(sys.stdin), *args))
        return
    run_id, attempt, commit, directory = args
    directory = Path(directory)
    if mode == "write":
        images = {image: (directory / f"weknora-digest-{attempt}-{image}" / "digest")
                  .read_text(encoding="utf-8").strip() for image in IMAGES}
        print(json.dumps(manifest(run_id, attempt, commit, images), indent=2))
    elif mode == "read":
        for image, digest in read_manifest(directory / "release.json", run_id, attempt, commit).items():
            print(f"{image}={digest}")
    else:
        raise ValueError("Unknown release manifest mode")


if __name__ == "__main__":
    try:
        main()
    except (KeyError, OSError, TypeError, ValueError) as exc:
        sys.exit(f"Invalid release: {exc}")
