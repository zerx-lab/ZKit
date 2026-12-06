#!/usr/bin/env python3
"""Cold backups of ZKit's Compose-managed PostgreSQL and local uploads."""

import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import uuid


PGDATA = "/var/lib/postgresql/data"
UPLOADS = "/home/nonroot/data/uploads"
ARCHIVES = {"pgdata": "postgres.tar", "uploads": "uploads.tar"}
MANIFEST = "manifest.json"
OWNER_LABEL = "io.zkit.restore"


def project_name(value):
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,47}", value):
        raise argparse.ArgumentTypeError("use 1–48 lowercase letters, digits, hyphens or underscores")
    return value


def docker(*args, stdin=None, stdout=subprocess.PIPE):
    return subprocess.run(["docker", *args], stdin=stdin, stdout=stdout, check=True).stdout


def inspect(kind, name):
    return json.loads(docker(kind, "inspect", name))[0]


def containers(*filters, all_states=False):
    args = ["container", "ls", "--quiet", "--no-trunc"]
    if all_states:
        args.append("--all")
    for value in filters:
        args += ["--filter", value]
    return docker(*args).decode().splitlines()


def service(project, name):
    ids = containers(f"label=com.docker.compose.project={project}",
                     f"label=com.docker.compose.service={name}", all_states=True)
    if len(ids) != 1:
        raise ValueError(f"expected one {name} container in Compose project {project}")
    container = inspect("container", ids[0])
    state = container["State"]
    if state["Status"] != "exited" or state["ExitCode"] != 0:
        raise ValueError(f"stop {name} cleanly before taking a backup")
    return container


def environment(container):
    return dict(entry.split("=", 1) for entry in container["Config"]["Env"])


def local_volume(container, path):
    mounts = [m for m in container["Mounts"] if m["Destination"] == path]
    if len(mounts) != 1 or mounts[0]["Type"] != "volume":
        raise ValueError(f"{path} must use a named Docker volume")
    if any(m["Destination"].startswith(path + "/") for m in container["Mounts"]):
        raise ValueError(f"nested mounts inside {path} are unsupported")
    name = mounts[0]["Name"]
    volume = inspect("volume", name)
    if volume["Driver"] != "local" or volume["Options"]:
        raise ValueError(f"volume {name} must use Docker's local driver without options")
    return name


def require_idle(volumes):
    for volume in volumes:
        if containers(f"volume={volume}"):
            raise ValueError(f"a running container still has {volume} mounted")


def volume_command(image, volume, *command, readonly=True, stdin=None, stdout=subprocess.PIPE):
    args = ["run", "--rm", "--network", "none", "--read-only", "--user", "0:0"]
    if stdin is not None:
        args.append("--interactive")
    mount = f"type=volume,source={volume},target={PGDATA},volume-nocopy"
    if readonly:
        mount += ",readonly"
    return docker(*args, "--mount", mount, "--env", "LC_ALL=C", "--entrypoint", command[0],
                  image, *command[1:], stdin=stdin, stdout=stdout)


def require_clean_cluster(image, volume):
    control = volume_command(image, volume, "pg_controldata", PGDATA)
    if not re.search(rb"^Database cluster state:\s+shut down\s*$", control, re.MULTILINE):
        raise ValueError("PostgreSQL cluster did not shut down cleanly")


def digest(stream):
    stream.seek(0)
    checksum = hashlib.sha256()
    buffer = memoryview(bytearray(256 * 1024))
    while (length := stream.readinto(buffer)):
        checksum.update(buffer[:length])
    stream.seek(0)
    return checksum.hexdigest()


def check_archive(stream, pgdata):
    names = set()
    version = None
    with tarfile.open(fileobj=stream, mode="r:") as archive:
        for entry in archive:
            name = entry.name.removeprefix("./").rstrip("/")
            if name == ".":
                name = ""
            if (entry.name.startswith("/") or name in names
                    or (name and any(part in {"", ".", ".."} for part in name.split("/")))
                    or entry.type not in {tarfile.DIRTYPE, tarfile.REGTYPE, tarfile.AREGTYPE}
                    or (not name and not entry.isdir())):
                raise ValueError(f"unsupported archive entry {entry.name!r}")
            names.add(name)
            if pgdata and name == "PG_VERSION" and entry.isfile():
                with archive.extractfile(entry) as marker:
                    version = marker.read(4)
    if "" not in names:
        raise ValueError("archive lacks the volume root directory")
    if pgdata and version != b"17\n":
        raise ValueError("only PostgreSQL 17 clusters are supported")
    stream.seek(0)


def backup(project, output):
    app = service(project, "app")
    pg = service(project, "postgres")
    app_env, pg_env = environment(app), environment(pg)
    expected = {"DB_DRIVER": "postgres", "DB_DSN": "connect_timeout=5", "PGHOST": "postgres",
                "STORAGE_DRIVER": "local", "STORAGE_LOCAL_DIR": UPLOADS}
    if (any(app_env.get(key) != value for key, value in expected.items())
            or not pg_env.get("POSTGRES_USER") or not pg_env.get("POSTGRES_DB")
            or app_env.get("PGUSER") != pg_env["POSTGRES_USER"]
            or app_env.get("PGDATABASE") != pg_env["POSTGRES_DB"]
            or pg_env.get("PG_MAJOR") != "17" or pg_env.get("PGDATA") != PGDATA):
        raise ValueError("backup requires the Compose PostgreSQL 17 and local storage configuration")
    volumes = {"pgdata": local_volume(pg, PGDATA), "uploads": local_volume(app, UPLOADS)}
    if len(set(volumes.values())) != len(volumes):
        raise ValueError("PostgreSQL and uploads must use separate volumes")
    require_idle(volumes.values())
    image = inspect("image", pg["Image"])
    require_clean_cluster(image["Id"], volumes["pgdata"])
    output.mkdir(mode=0o700)
    try:
        checksums = {}
        for key, filename in ARCHIVES.items():
            with (output / filename).open("w+b") as stream:
                volume_command(image["Id"], volumes[key], "tar", "-C", PGDATA, "-cf", "-", ".",
                               stdout=stream)
                checksums[filename] = digest(stream)
                check_archive(stream, pgdata=key == "pgdata")
        require_idle(volumes.values())
        for name, original in (("app", app), ("postgres", pg)):
            current = service(project, name)
            if current["Id"] != original["Id"] or current["State"]["FinishedAt"] != original["State"]["FinishedAt"]:
                raise ValueError(f"{name} restarted or was recreated during backup")
        manifest = {"version": 1, "project": project, "postgres_image_id": image["Id"],
                    "postgres_image_digests": image.get("RepoDigests") or [],
                    "postgres_user": pg_env["POSTGRES_USER"], "postgres_db": pg_env["POSTGRES_DB"],
                    "sha256": checksums}
        with (output / MANIFEST).open("x", encoding="utf-8") as stream:
            json.dump(manifest, stream, indent=2)
            stream.write("\n")
    except BaseException:
        shutil.rmtree(output)
        raise
    print(f"Backup saved to {output}")


@contextlib.contextmanager
def verified(source):
    manifest = json.loads((source / MANIFEST).read_text(encoding="utf-8"))
    if (not isinstance(manifest, dict) or manifest.get("version") != 1
            or not isinstance(manifest.get("postgres_image_id"), str)
            or not re.fullmatch(r"sha256:[0-9a-f]{64}", manifest["postgres_image_id"])
            or not isinstance(manifest.get("sha256"), dict)
            or set(manifest["sha256"]) != set(ARCHIVES.values())):
        raise ValueError("invalid backup manifest")
    with contextlib.ExitStack() as stack:
        streams = {}
        for key, filename in ARCHIVES.items():
            stream = stack.enter_context((source / filename).open("rb", buffering=0))
            if digest(stream) != manifest["sha256"][filename]:
                raise ValueError(f"SHA-256 mismatch for {filename}")
            check_archive(stream, pgdata=key == "pgdata")
            streams[key] = stream
        yield manifest, streams


def restore(target, source):
    with verified(source) as (manifest, streams):
        if target == manifest.get("project") or containers(f"label=com.docker.compose.project={target}", all_states=True):
            raise ValueError("restore requires a new Compose project")
        volumes = {key: f"{target}_{key}" for key in ARCHIVES}
        existing = set(docker("volume", "ls", "--quiet").decode().splitlines())
        if existing.intersection(volumes.values()):
            raise ValueError("restore volumes already exist; choose a new target")
        image = inspect("image", manifest["postgres_image_id"])
        native_arch = docker("info", "--format", "{{.Architecture}}").decode().strip()
        native_arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(native_arch, native_arch)
        if image["Os"] != "linux" or image["Architecture"] != native_arch:
            raise ValueError("restore requires a native Linux Docker engine of the original image architecture")

        token = uuid.uuid4().hex
        owned = []
        try:
            for key, volume in volumes.items():
                docker("volume", "create", "--label", f"{OWNER_LABEL}={token}",
                       "--label", f"com.docker.compose.project={target}",
                       "--label", f"com.docker.compose.volume={key}", volume)
                labels = inspect("volume", volume)["Labels"] or {}
                if labels.get(OWNER_LABEL) != token:
                    raise ValueError(f"restore volume {volume} was already created by another operator")
                owned.append(volume)
            for key, stream in streams.items():
                volume_command(image["Id"], volumes[key], "tar", "-C", PGDATA, "-xpf", "-",
                               readonly=False, stdin=stream)
            require_clean_cluster(image["Id"], volumes["pgdata"])
        except BaseException:
            if owned:
                subprocess.run(["docker", "volume", "rm", *owned], check=False)
            raise
    print(f"COMPOSE_PROJECT_NAME={target}\nZKIT_PGDATA_VOLUME={volumes['pgdata']}\n"
          f"ZKIT_UPLOADS_VOLUME={volumes['uploads']}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    backup_cmd = commands.add_parser("backup", help="archive two stopped Compose volumes")
    backup_cmd.add_argument("--project", required=True, type=project_name)
    commands.add_parser("verify", help="check both archives without Docker")
    restore_cmd = commands.add_parser("restore", help="restore into new Docker volumes")
    restore_cmd.add_argument("--target", required=True, type=project_name)
    for command in commands.choices.values():
        command.add_argument("directory", type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    try:
        if args.command == "backup":
            backup(args.project, args.directory)
        elif args.command == "verify":
            with verified(args.directory):
                print("Both backup archives verified")
        else:
            restore(args.target, args.directory)
    except (OSError, ValueError, tarfile.TarError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
