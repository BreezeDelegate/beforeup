#!/usr/bin/env python3
"""Compare BeforeUp with the real docker compose up.

For each scenario: start a project, change it, ask BeforeUp what "up" would do,
run "up" for real, and look at which containers were replaced. BeforeUp must then
say that nothing is left to do. Uses throwaway projects named bu-oracle-*.
"""
import argparse, json, os, re, shutil, socket, subprocess, sys, tempfile, threading, time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
ap.add_argument("--binary", required=True)
ap.add_argument("--jobs", type=int, default=8)
ap.add_argument("--only", default="")
ap.add_argument("--part", default="1/1", help="run one part of the scenarios, such as 2/3")
ap.add_argument("--keep", action="store_true", help="do not clean up, for a disposable Docker Engine")
ap.add_argument("--verbose", action="store_true")
args = ap.parse_args()
BIN = str(Path(args.binary).resolve())
TAG = f"bu-oracle-{os.getpid()}"
# SIGKILL avoids the ten-second stop of a shell that ignores SIGTERM.
FAST = "stop_signal: SIGKILL, "


def svc(extra="", image="alpine:3.22", command="sleep 900"):
    return "{" + f"image: '{image}', command: '{command}', {FAST}{extra}" + "}"


def project(services, rest=""):
    return "services:\n" + "".join(f"  {k}: {v}\n" for k, v in services.items()) + rest


one = lambda extra="", **k: project({"app": svc(extra, **k)})
VOLS = "volumes: {va: {}, vb: {}}\n"
NETS = "networks: {n1: {}, n2: {}}\n"

# name, before, after, expected actions, text that must appear, options
S = [
    ("first start", None, one(), {"app": "create"}, []),
    ("no change", one(), one(), {"app": "unchanged"}, []),
    ("image tag", one(image="bu-oracle/img:1"), one(image="bu-oracle/img:2"), {"app": "recreate"}, ["bu-oracle/img:1 -> bu-oracle/img:2"]),
    ("same tag, new image", one(image="bu-oracle/@:1"), one(image="bu-oracle/@:1"), {"app": "recreate"}, ["a different"], {"retag": True}),
    ("command", one(), one(command="sleep 901"), {"app": "recreate"}, ["command"]),
    ("entrypoint", one(), one("entrypoint: ['/bin/busybox'], "), {"app": "recreate"}, ["entrypoint"]),
    ("environment", one("environment: {A: '1', B: '1', C: x}, "), one("environment: {A: '2', C: x, D: x}, "), {"app": "recreate"}, ["A changed", "D added", "B removed"]),
    ("environment with dollar, unchanged", one("environment: {A: 'p$$a'}, "), one("environment: {A: 'p$$a'}, "), {"app": "unchanged"}, []),
    ("env_file content", one("env_file: [e.env], "), one("env_file: [e.env], "), {"app": "recreate"}, ["SECRETNAME changed"], {"files": [{"e.env": "SECRETNAME=1"}, {"e.env": "SECRETNAME=2"}]}),
    ("env_file unchanged", one("env_file: [e.env], "), one("env_file: [e.env], "), {"app": "unchanged"}, [], {"files": [{"e.env": "K=a$$b\nL='x y'"}, {}]}),
    ("env_file added", one(), one("env_file: [e.env], "), {"app": "recreate"}, ["K added"], {"files": [{}, {"e.env": "K=1"}]}),
    ("env_file, other change", one("env_file: [e.env], "), one("env_file: [e.env], mem_limit: 64m, "), {"app": "recreate"}, ["mem_limit"], {"files": [{"e.env": "K=1"}, {}]}),
    ("dotenv interpolation", one("environment: {A: '${V}'}, "), one("environment: {A: '${V}'}, "), {"app": "recreate"}, ["A changed"], {"files": [{".env": "V=1"}, {".env": "V=2"}]}),
    ("unset variable", one("environment: {A: '${NOPE}'}, "), one("environment: {A: '${NOPE}'}, "), {"app": "unchanged"}, ["NOPE"]),
    ("labels", one("labels: {x.a: '1'}, "), one("labels: {x.a: '2', x.b: '1'}, "), {"app": "recreate"}, ["x.a changed", "x.b added"]),
    ("port changed", one("ports: ['127.0.0.1:@1:80'], "), one("ports: ['127.0.0.1:@2:80'], "), {"app": "recreate"}, ["->80 added", "->80 removed"]),
    ("port kept, other change", one("ports: ['127.0.0.1:@1:80'], "), one("ports: ['127.0.0.1:@1:80'], environment: {A: '1'}, "), {"app": "recreate"}, ["A added"], {"clean": True}),
    ("udp port kept", one("ports: ['127.0.0.1:@1:80/udp'], "), one("ports: ['127.0.0.1:@1:80/udp'], environment: {A: '1'}, "), {"app": "recreate"}, [], {"clean": True}),
    ("random port", one("ports: ['80'], "), one("ports: ['80'], "), {"app": "unchanged"}, []),
    ("volume added", one(), one("volumes: ['va:/data'], ") + VOLS, {"app": "recreate"}, ["/data added"]),
    ("volume replaced", one("volumes: ['va:/data'], ") + VOLS, one("volumes: ['vb:/data'], ") + VOLS, {"app": "recreate"}, ["_va -> ", "will not see the current files"]),
    ("volume removed", one("volumes: ['va:/data'], ") + VOLS, one() + VOLS, {"app": "recreate"}, ["/data removed", "no longer be mounted"]),
    ("volume read-only", one("volumes: ['va:/data'], ") + VOLS, one("volumes: ['va:/data:ro'], ") + VOLS, {"app": "recreate"}, ["becomes read-only"]),
    ("folder unchanged", one("volumes: ['./d1:/data'], "), one("volumes: ['./d1:/data'], "), {"app": "unchanged"}, []),
    ("folder, other change", one("volumes: ['./d1:/data'], "), one("volumes: ['./d1:/data'], environment: {A: '1'}, "), {"app": "recreate"}, ["A added"], {"clean": True}),
    ("folder changed", one("volumes: ['./d1:/data'], "), one("volumes: ['./d2:/data'], "), {"app": "recreate"}, ["another folder"]),
    ("secret and config", one("secrets: [s], configs: [c], ") + "secrets: {s: {file: ./s.txt}}\nconfigs: {c: {file: ./c.txt}}\n", one("secrets: [s], configs: [c], environment: {A: '1'}, ") + "secrets: {s: {file: ./s.txt}}\nconfigs: {c: {file: ./c.txt}}\n", {"app": "recreate"}, ["A added"], {"clean": True, "files": [{"s.txt": "x", "c.txt": "x"}, {}]}),
    ("network added", one("networks: [n1], ") + NETS, one("networks: [n1, n2], ") + NETS, {"app": "recreate"}, ["_n2 added"]),
    ("network mode", one(), one("network_mode: none, "), {"app": "recreate"}, ["network_mode"]),
    ("restart policy", one("restart: 'no', "), one("restart: unless-stopped, "), {"app": "recreate"}, ["no -> unless-stopped"]),
    ("user and folder", one(), one("user: '1000', working_dir: /tmp, "), {"app": "recreate"}, ["none -> 1000", "/tmp"]),
    ("privileges", one(), one("cap_add: [NET_ADMIN], read_only: true, "), {"app": "recreate"}, ["NET_ADMIN added", "off -> on"]),
    ("healthcheck", one(), one("healthcheck: {test: ['CMD', 'true'], interval: 30s}, "), {"app": "recreate"}, ["healthcheck"]),
    ("memory limit", one(), one("mem_limit: 64m, "), {"app": "recreate"}, ["mem_limit"]),
    ("logging", one(), one("logging: {driver: json-file, options: {max-size: 1m}}, "), {"app": "recreate"}, ["logging"]),
    ("setting removed", one("mem_limit: 64m, "), one(), {"app": "recreate"}, ["other"]),
    ("scale up", one("scale: 1, "), one("scale: 3, "), {"app": "scale"}, ["1 -> 3"]),
    ("scale down", one("scale: 3, "), one("scale: 1, "), {"app": "scale"}, ["3 -> 1"]),
    ("scale to zero", one("scale: 1, "), one("scale: 0, "), {"app": "scale"}, ["1 -> 0"]),
    ("scale to zero with another change", one(), one("scale: 0, environment: {A: '1'}, "), {"app": "scale"}, ["1 -> 0"]),
    ("deploy section added", one(), one("deploy: {replicas: 3}, "), {"app": "recreate"}, ["1 -> 3", "deploy"]),
    ("replicas unchanged", one("deploy: {replicas: 2}, "), one("deploy: {replicas: 2}, "), {"app": "unchanged"}, []),
    ("replicas recreated", one("deploy: {replicas: 2}, "), one("deploy: {replicas: 2}, environment: {A: '1'}, "), {"app": "recreate"}, ["A added"]),
    ("stopped", one(), one(), {"app": "start"}, ["exited"], {"between": ["stop", "app"]}),
    ("removed by hand", one(), one(), {"app": "create"}, [], {"between": ["rm", "-sf", "app"]}),
    ("one-off container", one(), one(), {"app": "unchanged"}, [], {"between": ["run", "-d", "--no-deps", "app", "sleep", "60"]}),
    ("service added", one(), project({"app": svc(), "new": svc()}), {"app": "unchanged", "new": "create"}, []),
    ("service removed", project({"app": svc(), "old": svc()}), one(), {"app": "unchanged", "old": "orphan"}, ["--remove-orphans"]),
    ("shared network, unchanged", project({"app": svc(), "side": svc("network_mode: 'service:app', ")}), project({"app": svc(), "side": svc("network_mode: 'service:app', ")}), {"app": "unchanged", "side": "unchanged"}, []),
    ("shared network, parent changed", project({"app": svc(), "side": svc("network_mode: 'service:app', ")}), project({"app": svc("environment: {A: '1'}, "), "side": svc("network_mode: 'service:app', ")}), {"app": "recreate", "side": "recreate"}, ["attached to app"]),
    ("shared network, child changed", project({"app": svc(), "side": svc("network_mode: 'service:app', ")}), project({"app": svc(), "side": svc("network_mode: 'service:app', environment: {A: '1'}, ")}), {"app": "unchanged", "side": "recreate"}, ["A added"]),
    ("dependency", project({"app": svc(), "web": svc("depends_on: [app], ")}), project({"app": svc("environment: {A: '1'}, "), "web": svc("depends_on: [app], ")}), {"app": "recreate", "web": "unchanged"}, []),
    ("dependency with restart", project({"app": svc(), "web": svc("depends_on: {app: {condition: service_started, restart: true}}, ")}), project({"app": svc("environment: {A: '1'}, "), "web": svc("depends_on: {app: {condition: service_started, restart: true}}, ")}), {"app": "recreate", "web": "restart"}, ["together with app"]),
    ("dependency chain", project({"app": svc(), "web": svc("depends_on: [app], "), "front": svc("depends_on: [web], ")}), project({"app": svc("environment: {A: '1'}, "), "web": svc("depends_on: [app], "), "front": svc("depends_on: [web], ")}), {"app": "recreate", "web": "unchanged", "front": "unchanged"}, []),
    ("profile from .env", one(), project({"app": svc(), "dbg": svc("profiles: [dbg], ")}), {"app": "unchanged", "dbg": "create"}, [], {"files": [{}, {".env": "COMPOSE_PROFILES=dbg"}]}),
    ("files in container", one(command='sh -c "mkdir -p /app/up; echo x > /app/up/a; echo x > /app/up/b; sleep 900"'), one("environment: {A: '1'}, ", command='sh -c "mkdir -p /app/up; echo x > /app/up/a; echo x > /app/up/b; sleep 900"'), {"app": "recreate"}, ["2 files written inside the container will be lost: /app/up (2)"]),
    ("image volume", one(image="bu-oracle/vol:1"), one("environment: {A: '1'}, ", image="bu-oracle/vol:1"), {"app": "recreate"}, ["A added"], {"clean": True}),
    ("build, not built", None, project({"app": "{build: ., " + FAST + "}"}), {"app": "create"}, ["built first"], {"files": [{}, {"Dockerfile": "FROM alpine:3.22\nCMD [\"sleep\",\"900\"]\n"}]}),
    ("build, unchanged", project({"app": "{build: ., " + FAST + "}"}), project({"app": "{build: ., " + FAST + "}"}), {"app": "unchanged"}, [], {"files": [{"Dockerfile": "FROM alpine:3.22\nCMD [\"sleep\",\"900\"]\n"}, {}]}),
    ("build, rebuilt by hand", project({"app": "{build: ., " + FAST + "}"}), project({"app": "{build: ., " + FAST + "}"}), {"app": "recreate"}, ["a different"], {"files": [{"Dockerfile": "FROM alpine:3.22\nCMD [\"sleep\",\"900\"]\n"}, {"Dockerfile": "FROM alpine:3.22\nRUN echo x > /x\nCMD [\"sleep\",\"900\"]\n"}], "between": ["build"]}),
]

# Projects that cannot start: BeforeUp must report the blocker, and "up" must fail.
OTHER = project({"other": svc("ports: ['127.0.0.1:@1:80'], container_name: '@name', ")})
P = "ports: ['127.0.0.1:@1:80'], "
DESKTOP = "Docker Desktop" in subprocess.run(["docker", "info", "-f", "{{.OperatingSystem}}"], stdout=subprocess.PIPE, text=True).stdout
F = [
    ("port of another project", one(P), "PORT_USED_BY_OTHER", {"other": OTHER}),
    ("port of a program", one(P), "PORT_IN_USE", {"listen": True}),
    ("port used twice", project({"app": svc(P), "b": svc(P)}), "PORT_COLLISION", {}),
    ("port held by a removed service", one(P), "PORT_HELD_BY_ORPHAN", {"before": project({"old": svc(P)})}),
    ("external network", one("networks: [n], ") + "networks: {n: {external: true, name: bu-oracle-nope}}\n", "EXTERNAL_NETWORK_MISSING", {}),
    ("external volume", one("volumes: ['vx:/d'], ") + "volumes: {vx: {external: true, name: bu-oracle-nope}}\n", "EXTERNAL_VOLUME_MISSING", {}),
    ("container name", one("container_name: '@name', "), "CONTAINER_NAME_TAKEN", {"other": OTHER}),
    ("missing file", one("volumes: [{type: bind, source: ./nope, target: /d, bind: {create_host_path: false}}], "), "BIND_MISSING", {}),
]

port_lock, port = threading.Lock(), [21000 + os.getpid() % 400 * 20]


def next_port():
    with port_lock:
        port[0] += 1
        return port[0]


def docker(*a, cwd=None, check=True):
    p = subprocess.run(["docker", *a], cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, encoding="utf-8", errors="replace")
    if check and p.returncode:
        raise RuntimeError(f"docker {' '.join(a)}: {p.stdout[-600:]}")
    return p.stdout


def snapshot(name):
    ids = docker("ps", "-aq", "--no-trunc", "--filter", f"label=com.docker.compose.project={name}", "--filter", "label=com.docker.compose.oneoff=False").split()
    out = {}
    for c in json.loads(docker("inspect", *ids)) if ids else []:
        out.setdefault(c["Config"]["Labels"]["com.docker.compose.service"], {})[c["Id"]] = (c["State"]["StartedAt"], c["State"]["Status"])
    return out


def observed(before, after, services):
    out = {}
    for s in set(before) | set(after):
        a, b = before.get(s, {}), after.get(s, {})
        if s not in services:
            out[s] = "orphan"
        elif not a:
            out[s] = "create"
        elif set(a) == set(b):
            moved = any(a[i][0] != b[i][0] for i in a)
            out[s] = "unchanged" if not moved else "restart" if all(v[1] == "running" for v in a.values()) else "start"
        elif len(a) != len(b) and (set(a) < set(b) or set(b) < set(a)):
            out[s] = "scale"
        else:
            out[s] = "recreate"
    return out


def beforeup(folder, *a):
    p = subprocess.run([BIN, *a], cwd=folder, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, encoding="utf-8")
    return p.returncode, p.stdout


def version():
    return tuple(int(n) for n in re.findall(r"\d+", VERSION)[:3])


def dependents(title, expected):
    """Older versions of Compose also touch the services that depend on a recreated one."""
    if version() < (2, 29, 4):
        return {k: "recreate" for k in expected}
    if version() < (2, 35):
        return {**expected, "web": "restart"}
    return expected


def play(index, item):
    title, before, after, expected, texts, *rest = item
    opt = rest[0] if rest else {}
    name = f"{TAG}-{index}"
    folder = Path(tempfile.mkdtemp(prefix=name + "-"))
    ports = {"@1": str(next_port()), "@2": str(next_port()), "@:": f"img{index}-{os.getpid()}:"}
    problems = []
    # Compose 2.24 does not resolve env_file: BeforeUp only warns about it.
    blind = title.startswith("env_file") and version()[:2] == (2, 24)

    def write(yaml, files):
        for k, v in files.items():
            (folder / k).write_text(v)
        for k, v in ports.items():
            yaml = yaml.replace(k, v)
        (folder / "compose.yaml").write_text(f"name: {name}\n" + yaml)

    files = opt.get("files", [{}, {}])
    try:
        for d in ("d1", "d2"):
            (folder / d).mkdir()
        if opt.get("retag"):
            docker("tag", "bu-oracle/img:1", f"bu-oracle/{ports['@:']}1")
        if before:
            write(before, files[0])
            docker("compose", "up", "-d", "--pull", "missing", cwd=folder)
        write(after, files[1])
        if opt.get("retag"):
            docker("tag", "bu-oracle/img:2", f"bu-oracle/{ports['@:']}1")
        if opt.get("between"):
            docker("compose", *opt["between"], cwd=folder)
        if "files in container" in title:
            time.sleep(1)
        old = snapshot(name)
        code, raw = beforeup(folder, "--format", "json")
        report = json.loads(raw)
        said = {s["name"]: s["action"] for s in report.get("services", [])}
        text = beforeup(folder)[1] if texts or args.verbose else raw
        if snapshot(name) != old:
            problems.append("BeforeUp changed the containers")
        up = docker("compose", "up", "-d", cwd=folder)
        real = observed(old, snapshot(name), expected if "old" not in expected else {k: 1 for k in expected if k != "old"})
        if title.startswith("dependency"):
            expected = dependents(title, expected)
        if real != expected and version() >= (2, 30):
            problems.append(f"scenario: Compose did {real}, the test expected {expected}")
        if said != real and not (blind and "ENV_FILE_UNRESOLVED" in raw):
            problems.append(f"PREDICTION: BeforeUp said {said}, Compose did {real}")
        for t in texts:
            if t not in text and version() >= (2, 30):
                problems.append(f"missing text {t!r}")
        if opt.get("clean") and any(f["level"] != "pass" for f in report["findings"]):
            problems.append("unexpected finding")
        if any(f["level"] == "blocker" for f in report["findings"]):
            problems.append("blocker reported, but up worked")
        _, raw = beforeup(folder, "--format", "json")
        again = {s["name"]: s["action"] for s in json.loads(raw)["services"]}
        if any(v not in ("unchanged", "orphan") for v in again.values()):
            problems.append(f"after up, BeforeUp still says {again}")
        if problems or args.verbose:
            problems and problems.append(text)
            if args.verbose:
                print(f"--- {title}\n{text}")
    except Exception as e:
        problems.append(f"{type(e).__name__}: {e}")
    finally:
        if not args.keep:
            docker("compose", "--profile", "*", "down", "-v", "--remove-orphans", "--rmi", "local", cwd=folder, check=False)
            docker("image", "rm", f"bu-oracle/{ports['@:']}1", check=False)
        shutil.rmtree(folder, ignore_errors=True)
    return title, problems


def fail(index, item):
    title, yaml, expected, opt = item
    # Docker Desktop creates the missing folder whatever the file says.
    works = DESKTOP and expected == "BIND_MISSING"
    name = f"{TAG}-f{index}"
    folder = Path(tempfile.mkdtemp(prefix=name + "-"))
    (folder / "other").mkdir()
    number, problems, server = next_port(), [], None

    def write(where, project_name, text):
        (where / "compose.yaml").write_text(f"name: {project_name}\n" + text.replace("@1", str(number)).replace("@name", name))

    try:
        if "other" in opt:
            write(folder / "other", name + "o", opt["other"])
            docker("compose", "up", "-d", cwd=folder / "other")
        if "before" in opt:
            write(folder, name, opt["before"])
            docker("compose", "up", "-d", cwd=folder)
        if opt.get("listen"):
            server = socket.create_server(("127.0.0.1", number))
        write(folder, name, yaml)
        code, raw = beforeup(folder, "--format", "json")
        found = [f["id"] for f in json.loads(raw)["findings"] if f["level"] == "blocker"]
        if found != ([] if works else [expected]) or code != (0 if works else 1):
            problems.append(f"PREDICTION: expected {expected}, got {found}, exit code {code}\n{raw}")
        up = subprocess.run(["docker", "compose", "up", "-d"], cwd=folder, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        if (up.returncode == 0) != works:
            problems.append(f"up ended with {up.returncode}")
    except Exception as e:
        problems.append(f"{type(e).__name__}: {e}")
    finally:
        if server:
            server.close()
        if not args.keep:
            docker("compose", "down", "-v", "--remove-orphans", cwd=folder, check=False)
            docker("compose", "down", "-v", cwd=folder / "other", check=False)
        shutil.rmtree(folder, ignore_errors=True)
    return "blocker: " + title, problems


def images():
    for tag, extra in (("img:1", "RUN echo 1 > /v"), ("img:2", "RUN echo 2 > /v"), ("vol:1", "VOLUME /data")):
        p = subprocess.run(["docker", "build", "-q", "-t", f"bu-oracle/{tag}", "-"], input=f"FROM alpine:3.22\n{extra}\n", text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        if p.returncode:
            sys.exit(p.stdout)


VERSION = docker("compose", "version", "--short").strip().lstrip("v")
begin = time.time()
images()
part, parts = map(int, args.part.split("/"))
chosen = [(i, s) for i, s in enumerate(S) if args.only in s[0] and i % parts == part - 1]
with ThreadPoolExecutor(args.jobs) as pool:
    failing = pool.map(lambda x: fail(*x), [(i, f) for i, f in enumerate(F) if args.only in "blocker: " + f[0] and i % parts == part - 1])
    results = list(pool.map(lambda x: play(*x), chosen)) + list(failing)
bad = [r for r in results if r[1]]
for title, problems in bad:
    print(f"FAIL {title}")
    for p in problems:
        print("     " + p.replace("\n", "\n     "))
print(f"{len(results) - len(bad)}/{len(results)} scenarios match Docker Compose {VERSION} ({time.time() - begin:.0f} s)")
sys.exit(1 if bad else 0)
