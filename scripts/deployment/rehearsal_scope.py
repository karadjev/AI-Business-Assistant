"""Pin existing Docker resources and reserve separate migration and rollback projects."""
import json
import re
import uuid

from deploy import invoke

PREFIX = "aba-private-restore-"
PROJECT = "com.docker.compose.project"
SERVICE = "com.docker.compose.service"
ROLES = {"postgres", "migrate", "api", "worker", "web", "mailpit", "proxy"}


def inventory():
    resources = {}
    for kind in ("container", "network", "volume"):
        args = ["docker", kind, "ls", "-q"]
        if kind == "container":
            args.append("-a")
        ids = invoke(args).split()
        if not ids:
            continue
        rows = json.loads(invoke(["docker", kind, "inspect", *ids]))
        for row in rows:
            name = row["Name"].lstrip("/")
            labels = (row["Config"] if kind == "container" else row).get("Labels") or {}
            mounts = row.get("Mounts") or []
            volumes = tuple(sorted(m["Name"] for m in mounts if m["Type"] == "volume"))
            networks = tuple(sorted((row.get("NetworkSettings", {}).get("Networks") or {}).keys()))
            resources[kind, name] = {
                "id": row.get("Id", row.get("ID", row.get("CreatedAt"))),
                "project": labels.get(PROJECT), "service": labels.get(SERVICE),
                "volumes": volumes, "networks": networks,
                "running": row.get("State", {}).get("Running", False),
                "internal": row.get("Internal", False),
                "published": bool(row.get("HostConfig", {}).get("PortBindings")),
            }
    return resources


def describe(resources, active_project, active_volume):
    active = resources.get(("container", active_project + "-postgres-1"))
    if not active or not active["running"] or active["project"] != active_project or active["service"] != "postgres":
        raise ValueError("active PostgreSQL Compose identity missing")
    if active_volume not in active["volumes"] or ("volume", active_volume) not in resources:
        raise ValueError("active PostgreSQL volume identity missing")
    for (kind, name), row in sorted(resources.items()):
        project = row["project"] or ""
        if not (name.startswith(PREFIX) or project.startswith(PREFIX) or name == active_volume):
            continue
        if kind == "volume" and name == active_volume:
            owner = "ACTIVE_DATABASE"
        elif kind == "container" and active_volume in row["volumes"]:
            if row["running"] and name != active_project + "-postgres-1":
                raise ValueError("another running container mounts active database")
            owner = "ACTIVE_VOLUME_REFERENCE"
        elif project == active_project:
            owner = "ACTIVE_PROJECT"
        elif project.startswith(PREFIX) and (
            (kind == "container" and row["service"] in ROLES and name == f"{project}-{row['service']}-1")
            or (kind == "volume" and name == project + "_database")
            or (kind == "network" and name == project + "_private" and row["internal"])
        ):
            owner = "RESTORE_PROJECT"
        else:
            owner = "UNVERIFIED_PRESERVE"
        print("PRESERVE", kind, name, owner, "project", project, "role", row["service"],
              "running", row["running"], "volumes", row["volumes"], "networks", row["networks"], flush=True)


def require_free(resources, project):
    if not re.fullmatch(r"aba-private-restore-[0-9a-f]{12}", project):
        raise ValueError("invalid rehearsal project")
    for (kind, name), row in resources.items():
        if (row["project"] == project or name == project or name.startswith((project + "-", project + "_"))
                or project + "_database" in row["volumes"] or project + "_private" in row["networks"]):
            raise ValueError(f"rehearsal collision: {kind} {name}")


def reserve(active_project, active_volume):
    existing = inventory()
    describe(existing, active_project, active_volume)
    tags = (uuid.uuid4().hex[:12], uuid.uuid4().hex[:12])
    if tags[0] == tags[1]:
        raise ValueError("migration and rollback project collision")
    for tag in tags:
        require_free(existing, PREFIX + tag)
    print("RESERVED", *(PREFIX + tag for tag in tags), flush=True)
    return existing, tags


def verify_preserved(existing, current):
    for key, row in existing.items():
        if current.get(key) != row:
            raise ValueError("existing Docker identity or attachment changed: " + key[1])


def verify_scope(existing, project, current):
    verify_preserved(existing, current)
    for (kind, name), row in current.items():
        if row["project"] != project and not name.startswith((project + "-", project + "_")):
            continue
        valid = row["project"] == project and (kind, name) not in existing
        if kind == "container":
            valid = (valid and row["service"] in ROLES and not row["published"]
                     and set(row["volumes"]) <= {project + "_database"}
                     and set(row["networks"]) <= {project + "_private"})
        elif kind == "network":
            valid = valid and row["internal"] and name == project + "_private"
        else:
            valid = valid and name == project + "_database"
        if not valid:
            raise ValueError("unexpected project attachment: " + name)
    for (kind, name), row in current.items():
        if row["project"] != project and (
            project + "_database" in row["volumes"] or project + "_private" in row["networks"]
        ):
            raise ValueError("external attachment to rehearsal resources: " + name)


def cleanup(existing, base):
    project = base[-1]
    require_free(existing, project)
    verify_scope(existing, project, inventory())
    invoke(base + ["down", "-v"], timeout=120)
    current = inventory()
    verify_preserved(existing, current)
    require_free(current, project)
