#!/usr/bin/env python3
"""Plugged.host entry point: build and supervise the native Go distribution server.

The panel starts this file with its Python generic runtime. Python is only the
bootstrap/supervisor; all HTTP requests are handled by cmd/nebula-server.
"""

from __future__ import annotations

import hashlib
import json
import os
import platform
import re
import shutil
import signal
import subprocess
import sys
import tarfile
import threading
import time
import urllib.request
from pathlib import Path, PurePosixPath
from typing import Any

ROOT = Path(__file__).resolve().parent
RUNTIME = ROOT / ".nebula-runtime"
GO_ROOT = RUNTIME / "go"
BIN_DIR = RUNTIME / "bin"
SERVER_BIN = BIN_DIR / "nebula-server"
MIN_GO = (1, 22)


def log(message: str) -> None:
    print(f"[nebula-bootstrap] {message}", flush=True)


def load_dotenv() -> None:
    """Load a local .env without overriding panel-provided environment values."""
    path = ROOT / ".env"
    if not path.is_file():
        return

    for raw_line in path.read_text(encoding="utf-8-sig").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[7:].lstrip()
        key, separator, value = line.partition("=")
        key = key.strip()
        if not separator or not key or key in os.environ:
            continue
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"'):
            value = value[1:-1]
        os.environ[key] = value


def version_tuple(output: str) -> tuple[int, int, int] | None:
    match = re.search(r"\bgo(\d+)\.(\d+)(?:\.(\d+))?", output)
    if not match:
        return None
    return tuple(int(part or 0) for part in match.groups())


def supported_arch() -> str:
    machine = platform.machine().lower()
    mapping = {
        "x86_64": "amd64",
        "amd64": "amd64",
        "aarch64": "arm64",
        "arm64": "arm64",
    }
    if platform.system().lower() != "linux" or machine not in mapping:
        raise RuntimeError(
            f"Unsupported platform: {platform.system()} {machine}; "
            "the Plugged.host container must be Linux amd64 or arm64."
        )
    return mapping[machine]


def run_checked(command: list[str], *, env: dict[str, str] | None = None) -> None:
    subprocess.run(command, cwd=ROOT, env=env, check=True)


def usable_go(path: str) -> bool:
    try:
        result = subprocess.run(
            [path, "version"],
            cwd=ROOT,
            check=True,
            capture_output=True,
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.SubprocessError):
        return False
    version = version_tuple(result.stdout + result.stderr)
    return version is not None and version[:2] >= MIN_GO


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def download(url: str, destination: Path) -> None:
    destination.parent.mkdir(parents=True, exist_ok=True)
    request = urllib.request.Request(
        url,
        headers={"User-Agent": "Nebula-Distribution-Server/1.0"},
    )
    temporary = destination.with_suffix(destination.suffix + ".part")
    try:
        with urllib.request.urlopen(request, timeout=60) as response:
            with temporary.open("wb") as output:
                shutil.copyfileobj(response, output, length=1024 * 1024)
        temporary.replace(destination)
    finally:
        if temporary.exists():
            temporary.unlink()


def install_go() -> Path:
    """Install the latest stable official Go toolchain locally, checksum-verified."""
    arch = supported_arch()
    request = urllib.request.Request(
        "https://go.dev/dl/?mode=json",
        headers={"User-Agent": "Nebula-Distribution-Server/1.0"},
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        releases: list[dict[str, Any]] = json.load(response)

    release = next((item for item in releases if item.get("stable") is True), None)
    if not release:
        raise RuntimeError("go.dev did not return a stable Go release.")

    archive = next(
        (
            item
            for item in release.get("files", [])
            if item.get("os") == "linux"
            and item.get("arch") == arch
            and item.get("kind") == "archive"
            and item.get("filename", "").endswith(".tar.gz")
        ),
        None,
    )
    if not archive:
        raise RuntimeError(f"No official Go archive for linux/{arch}.")

    version = str(release["version"])
    install_dir = GO_ROOT / version
    go_executable = install_dir / "go" / "bin" / "go"
    if usable_go(str(go_executable)):
        return go_executable

    downloads = RUNTIME / "downloads"
    archive_path = downloads / str(archive["filename"])
    expected_hash = str(archive["sha256"]).lower()

    if archive_path.is_file() and sha256_file(archive_path) != expected_hash:
        archive_path.unlink()

    if not archive_path.is_file():
        log(f"Downloading official Go toolchain {version} for linux/{arch}...")
        download("https://go.dev/dl/" + str(archive["filename"]), archive_path)

    actual_hash = sha256_file(archive_path)
    if actual_hash != expected_hash:
        archive_path.unlink(missing_ok=True)
        raise RuntimeError(
            "Go toolchain checksum mismatch; the archive was discarded."
        )

    temporary_dir = GO_ROOT / (version + ".extracting")
    if temporary_dir.exists():
        shutil.rmtree(temporary_dir)
    temporary_dir.mkdir(parents=True, exist_ok=True)

    try:
        with tarfile.open(archive_path, "r:gz") as bundle:
            members = bundle.getmembers()
            for member in members:
                member_path = PurePosixPath(member.name)
                if member_path.is_absolute() or ".." in member_path.parts:
                    raise RuntimeError("Unsafe path in the official Go archive.")
                if member.issym() or member.islnk():
                    link_path = PurePosixPath(member.linkname)
                    if link_path.is_absolute() or ".." in link_path.parts:
                        raise RuntimeError("Unsafe link in the official Go archive.")
            bundle.extractall(temporary_dir)

        extracted_go = temporary_dir / "go"
        if not (extracted_go / "bin" / "go").is_file():
            raise RuntimeError("The downloaded Go archive has an unexpected layout.")

        if install_dir.exists():
            shutil.rmtree(install_dir)
        temporary_dir.replace(install_dir)
    finally:
        if temporary_dir.exists():
            shutil.rmtree(temporary_dir)

    if not usable_go(str(go_executable)):
        raise RuntimeError("The locally installed Go compiler failed its version check.")

    log(f"Installed verified Go toolchain {version} in the project directory.")
    return go_executable


def find_go() -> Path:
    candidate = shutil.which("go")
    if candidate and usable_go(candidate):
        log("Using the Go compiler already available in the container.")
        return Path(candidate)

    log("No suitable Go compiler found; bootstrapping one inside .nebula-runtime.")
    return install_go()


def build_server() -> Path:
    go = find_go()
    BIN_DIR.mkdir(parents=True, exist_ok=True)
    (RUNTIME / "gocache").mkdir(parents=True, exist_ok=True)
    (RUNTIME / "gomodcache").mkdir(parents=True, exist_ok=True)

    env = os.environ.copy()
    env.update(
        {
            "CGO_ENABLED": "0",
            "GOOS": "linux",
            "GOARCH": supported_arch(),
            "GOTOOLCHAIN": "local",
            "GOCACHE": str(RUNTIME / "gocache"),
            "GOMODCACHE": str(RUNTIME / "gomodcache"),
            "GOPROXY": env.get("GOPROXY", "https://proxy.golang.org,direct"),
        }
    )

    log("Compiling cmd/nebula-server...")
    run_checked(
        [
            str(go),
            "build",
            "-trimpath",
            "-ldflags=-s -w",
            "-o",
            str(SERVER_BIN),
            "./cmd/nebula-server",
        ],
        env=env,
    )
    if not SERVER_BIN.is_file() or SERVER_BIN.stat().st_size < 1024 * 1024:
        raise RuntimeError("Go build did not produce a valid nebula-server executable.")
    SERVER_BIN.chmod(0o755)
    log(f"Go server compiled successfully ({SERVER_BIN.stat().st_size} bytes).")
    return SERVER_BIN


def required_port(name: str, default: str) -> str:
    value = os.environ.get(name, default).strip()
    try:
        port = int(value)
    except ValueError as exc:
        raise RuntimeError(f"{name} must be a TCP port number.") from exc
    if not 1 <= port <= 65535:
        raise RuntimeError(f"{name} is outside the valid TCP port range.")
    if port == 39079:
        raise RuntimeError("Port 39079 is reserved for the existing installer service.")
    return str(port)


def instance_config() -> list[dict[str, str]]:
    client_port = required_port("NEBULA_PORT_CLIENT", "39080")
    launcher_port = required_port("NEBULA_PORT_LAUNCHER", "39081")
    if client_port == launcher_port:
        raise RuntimeError("The client and launcher services need different ports.")

    return [
        {
            "name": "client",
            "port": client_port,
            "base_url": os.environ.get(
                "PUBLIC_BASE_URL_CLIENT", "http://151.115.98.31:" + client_port
            ).rstrip("/"),
        },
        {
            "name": "launcher",
            "port": launcher_port,
            "base_url": os.environ.get(
                "PUBLIC_BASE_URL_LAUNCHER", "http://151.115.98.31:" + launcher_port
            ).rstrip("/"),
        },
    ]


def spawn_instance(binary: Path, config: dict[str, str]) -> subprocess.Popen[bytes]:
    env = os.environ.copy()
    env.update(
        {
            "SERVE_COMPONENT": config["name"],
            "LISTEN": ":" + config["port"],
            "PUBLIC_BASE_URL": config["base_url"],
            "GITHUB_TOKEN": os.environ["GITHUB_TOKEN"].strip(),
            "ASSET_CACHE_TTL": env.get("ASSET_CACHE_TTL", "60s"),
            "GITHUB_TIMEOUT": env.get("GITHUB_TIMEOUT", "30s"),
            "STRICT_MANIFEST_URL": env.get("STRICT_MANIFEST_URL", "0"),
            "NEBULA_LOG": env.get("NEBULA_LOG", "info"),
        }
    )
    log(
        f"Starting {config['name']} service on port {config['port']} "
        f"(public URL: {config['base_url']})."
    )
    return subprocess.Popen([str(binary)], cwd=ROOT, env=env)


def supervise(binary: Path, configs: list[dict[str, str]]) -> int:
    if not os.environ.get("GITHUB_TOKEN", "").strip():
        raise RuntimeError(
            "GITHUB_TOKEN is missing. Add it to the panel environment or to the "
            "untracked .env file; never commit it to Git."
        )

    stopping = threading.Event()

    def request_stop(_signum: int, _frame: Any) -> None:
        stopping.set()

    signal.signal(signal.SIGTERM, request_stop)
    signal.signal(signal.SIGINT, request_stop)

    children: dict[str, subprocess.Popen[bytes]] = {}
    restart_at: dict[str, float] = {item["name"]: 0.0 for item in configs}
    restart_delay = max(2, min(60, int(os.environ.get("NEBULA_RESTART_DELAY", "5"))))

    try:
        for item in configs:
            children[item["name"]] = spawn_instance(binary, item)

        while not stopping.wait(0.5):
            now = time.monotonic()
            for item in configs:
                name = item["name"]
                child = children.get(name)

                if child is not None:
                    code = child.poll()
                    if code is not None:
                        log(
                            f"{name} process exited with code {code}; "
                            f"restart scheduled in {restart_delay}s."
                        )
                        children.pop(name, None)
                        restart_at[name] = now + restart_delay

                if name not in children and now >= restart_at[name]:
                    try:
                        children[name] = spawn_instance(binary, item)
                    except OSError as exc:
                        log(f"Could not start {name}: {exc}")
                        restart_at[name] = now + restart_delay

    finally:
        log("Stopping Nebula services...")
        for child in children.values():
            if child.poll() is None:
                child.terminate()

        deadline = time.monotonic() + 22
        for child in children.values():
            remaining = max(0.1, deadline - time.monotonic())
            try:
                child.wait(timeout=remaining)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()

        log("All Nebula services stopped.")

    return 0


def main() -> int:
    load_dotenv()
    try:
        binary = build_server()
        configs = instance_config()
        log("Bootstrap complete. Node.js is not used.")
        return supervise(binary, configs)
    except subprocess.CalledProcessError as exc:
        log(f"Build failed with exit code {exc.returncode}. Check the Go compiler output above.")
        return int(exc.returncode or 1)
    except Exception as exc:
        log(f"Startup failed: {exc}")
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
