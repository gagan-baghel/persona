"""publish.sh verifies the bytes served for current and versioned release archives."""
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402


ROOT = Path(__file__).resolve().parents[2]
PUBLISHER = ROOT / "scripts/release/publish.sh"


def publisher_functions():
    """check_served, node_archives and check_versioned as publish.sh defines them."""
    text = PUBLISHER.read_text()
    begin = text.index("# check_served")
    return text[begin:text.index("same_as_served()", begin)]


FAKE_CURL = r'''
curl() {
  local method=GET output="" url="" relative file
  while [ "$#" -gt 0 ]; do
    case "$1" in
      -o|--output) output="$2"; shift 2 ;;
      -fsSI|-I|--head) method=HEAD; shift ;;
      http://*|https://*) url="$1"; shift ;;
      *) shift ;;
    esac
  done
  [ -n "$url" ] || return 2
  case "$url" in
    "$PERSONA_PUBLISH_URL"/*) relative="${url#"$PERSONA_PUBLISH_URL"/}" ;;
    *) return 2 ;;
  esac
  printf '%s %s\n' "$method" "$relative" >> "$CURL_LOG"
  file="$SERVED/$relative"
  [ -f "$file" ] || return 22
  if [ "$method" = HEAD ]; then
    wc -c < "$file" | awk '{print "Content-Length: " $1}'
    return 0
  fi
  [ "${FAIL_GET:-}" != "$relative" ] || return 22
  if [ -n "$output" ]; then
    cat "$file" > "$output"
  else
    cat "$file"
  fi
}
'''


class PublishDownloadVerificationTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="persona-publish-downloads-")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.downloads = self.root / "downloads"
        self.served = self.root / "served"
        self.downloads.mkdir()
        (self.served / "dl").mkdir(parents=True)
        (self.root / "tmp").mkdir()
        (self.served / "dl/SLOT").write_text("a\n")
        self.version = "1.2.3"
        self.manifest = b'{"version":"1.2.3","files":[]}\n'
        (self.downloads / "latest.json").write_bytes(self.manifest)
        versioned = self.served / "dl" / self.version
        versioned.mkdir()
        (versioned / "manifest.json").write_bytes(self.manifest)

    def archive(self, name, expected, remote, versioned=False):
        local = self.downloads / name
        local.write_bytes(expected)
        destination = self.served / "dl" / self.version / name if versioned else self.served / "dl" / name
        destination.write_bytes(remote)
        return local

    def write_sums(self, *archives):
        lines = [f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n" for path in archives]
        (self.downloads / "SHA256SUMS").write_text("".join(lines))

    def check(self, function, fail_get=None):
        script = "\n".join((
            "set -euo pipefail",
            publisher_functions(),
            FAKE_CURL,
            'check_served "$CHECK_SUMS" a' if function == "served" else 'check_versioned "$CHECK_DIR" "$CHECK_VERSION"',
        ))
        env = {
            **os.environ,
            "PERSONA_PUBLISH_URL": "https://release.invalid",
            "SERVED": str(self.served),
            "CURL_LOG": str(self.root / "curl.log"),
            "CHECK_SUMS": str(self.downloads / "SHA256SUMS"),
            "CHECK_DIR": str(self.downloads),
            "CHECK_VERSION": self.version,
            "TMPDIR": str(self.root / "tmp"),
        }
        if fail_get:
            env["FAIL_GET"] = fail_get
        result = subprocess.run([host_bash.bash(), "-c", script], env=env, capture_output=True, text=True, timeout=10)
        self.assertEqual(list((self.root / "tmp").iterdir()), [], "the check left temporary download files")
        return result

    def requests(self):
        log = self.root / "curl.log"
        return log.read_text() if log.exists() else ""

    def test_served_rejects_stale_equal_length_bytes(self):
        archive = self.archive("personad-linux-amd64.gz", b"new-artifact-bytes", b"old-artifact-bytez")
        self.write_sums(archive)
        result = self.check("served")
        self.assertNotEqual(result.returncode, 0, "stale equal-length served bytes passed")
        self.assertIn("GET dl/personad-linux-amd64.gz", self.requests())

    def test_served_accepts_the_expected_bytes(self):
        archive = self.archive("personad-linux-amd64.gz", b"new-artifact-bytes", b"new-artifact-bytes")
        self.write_sums(archive)
        result = self.check("served")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("GET dl/personad-linux-amd64.gz", self.requests())

    def test_served_verifies_sums_when_the_local_archive_is_absent(self):
        archive = self.archive("personad-linux-amd64.gz", b"new-artifact-bytes", b"new-artifact-bytes")
        self.write_sums(archive)
        archive.unlink()  # SITE_ONLY fetches SHA256SUMS but not the archives themselves.
        result = self.check("served")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("GET dl/personad-linux-amd64.gz", self.requests())

    def test_served_rejects_a_get_failure(self):
        archive = self.archive("personad-linux-amd64.gz", b"new-artifact-bytes", b"new-artifact-bytes")
        self.write_sums(archive)
        result = self.check("served", fail_get="dl/personad-linux-amd64.gz")
        self.assertNotEqual(result.returncode, 0, "a failed archive GET passed")

    def test_versioned_rejects_stale_equal_length_bytes(self):
        archive = self.archive("persona-node-linux-amd64.gz", b"new-artifact-bytes", b"old-artifact-bytez", True)
        result = self.check("versioned")
        self.assertNotEqual(result.returncode, 0, "stale equal-length versioned bytes passed")
        self.assertIn("GET dl/1.2.3/persona-node-linux-amd64.gz", self.requests())

    def test_versioned_accepts_the_expected_bytes(self):
        self.archive("persona-node-linux-amd64.gz", b"new-artifact-bytes", b"new-artifact-bytes", True)
        result = self.check("versioned")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("GET dl/1.2.3/persona-node-linux-amd64.gz", self.requests())

    def test_versioned_rejects_a_get_failure(self):
        self.archive("persona-node-linux-amd64.gz", b"new-artifact-bytes", b"new-artifact-bytes", True)
        result = self.check("versioned", fail_get="dl/1.2.3/persona-node-linux-amd64.gz")
        self.assertNotEqual(result.returncode, 0, "a failed versioned archive GET passed")

    def test_versioned_serves_windows_node_programs_and_the_connector(self):
        # A Windows resident node is downloaded from the hub's immutable version directory, like Linux and macOS.
        for name in ("persona-link-windows-amd64.exe.gz", "personad-windows-amd64.exe.gz", "persona-node-windows-amd64.exe.gz"):
            self.archive(name, b"new-artifact-bytes", b"new-artifact-bytes", True)
        result = self.check("versioned")
        self.assertEqual(result.returncode, 0, result.stderr)
        for name in ("persona-link-windows-amd64.exe.gz", "personad-windows-amd64.exe.gz", "persona-node-windows-amd64.exe.gz"):
            self.assertIn("GET dl/1.2.3/" + name, self.requests())

    def test_versioned_rejects_a_stale_connector(self):
        self.archive("persona-link-linux-amd64.gz", b"new-artifact-bytes", b"old-artifact-bytez", True)
        result = self.check("versioned")
        self.assertNotEqual(result.returncode, 0, "a stale versioned connector passed")
        self.assertIn("served dl/1.2.3/persona-link-linux-amd64.gz has sha256", result.stderr)

    def test_versioned_still_requires_the_exact_manifest(self):
        self.archive("persona-node-linux-amd64.gz", b"new-artifact-bytes", b"new-artifact-bytes", True)
        (self.served / "dl" / self.version / "manifest.json").write_bytes(self.manifest + b"\n")
        result = self.check("versioned")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("served dl/1.2.3/manifest.json differs", result.stderr)
        self.assertNotIn("GET dl/1.2.3/persona-node-linux-amd64.gz", self.requests())


class SiteOnlyCorePreservationTests(unittest.TestCase):
    """SITE_ONLY=1 preserves served core-edition metadata alongside full release metadata."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="persona-publish-site-only-")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.repo = self.root / "repo"
        self.live_public = self.root / "live_public"
        self.r2_slot = self.root / "r2_slot"
        self.tools = self.root / "tools"
        for directory in (self.repo / "site/public", self.live_public / "dl", self.r2_slot, self.tools):
            directory.mkdir(parents=True)
        (self.repo / "site/public/index.html").write_text("<html>updated site</html>\n")
        for rel in ("scripts/release/publish.sh", "scripts/persona_config.py",
                    "scripts/persona_identity.py", "scripts/deploy/check_asset_sizes.py"):
            dest = self.repo / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(ROOT / rel, dest)
        subprocess.run(["git", "-C", str(self.repo), "init", "-q"], check=True, timeout=10)
        subprocess.run(["git", "-C", str(self.repo), "config", "user.email", "test@example.com"], check=True, timeout=10)
        subprocess.run(["git", "-C", str(self.repo), "config", "user.name", "Test"], check=True, timeout=10)
        subprocess.run(["git", "-C", str(self.repo), "add", "site"], check=True, timeout=10)
        subprocess.run(["git", "-C", str(self.repo), "commit", "-q", "-m", "site"], check=True, timeout=10)

        self.deployed_marker = self.root / "deployed"
        self.wrangler = self.root / "wrangler"
        self.wrangler.write_text(
            '#!/bin/sh\n'
            'set -eu\n'
            '[ "$1" = deploy ] || exit 2\n'
            'rm -rf "$TEST_LIVE_PUBLIC"\n'
            'cp -R "$PWD/public" "$TEST_LIVE_PUBLIC"\n'
            ': > "$TEST_DEPLOYED"\n'
        )
        self.wrangler.chmod(0o755)
        (self.tools / "cf").write_text("#!/bin/sh\nexit 0\n")
        (self.tools / "cf").chmod(0o755)
        self.language_check = self.root / "language-check"
        self.language_check.write_text("#!/bin/sh\nexit 0\n")
        self.language_check.chmod(0o755)

        self.status_overrides = {}
        self.requests = []
        self.lock = threading.Lock()
        self._start_server()
        self.config = self.root / "config.json"
        self.config.write_text(json.dumps({
            "publish": {"site_url": self.url, "wrangler": str(self.wrangler)},
        }))

        self.full_archive = b"full-personad-archive-bytes"
        self.core_archive = b"core-personad-archive-bytes"
        self._seed_full_release()

    def _start_server(self):
        test = self

        class Handler(BaseHTTPRequestHandler):
            def _handle(self, head_only):
                with test.lock:
                    test.requests.append((self.command, self.path))
                    override = test.status_overrides.get(self.path)
                if override is not None:
                    body = b"error\n"
                    self.send_response(override)
                    self.send_header("content-length", str(len(body)))
                    self.end_headers()
                    if not head_only:
                        self.wfile.write(body)
                    return
                if self.path == "/relay/v1/health":
                    body = b'{"ok": true, "apns": true}'
                    self.send_response(200)
                    self.send_header("content-type", "application/json")
                    self.send_header("content-length", str(len(body)))
                    self.end_headers()
                    if not head_only:
                        self.wfile.write(body)
                    return
                rel = self.path.lstrip("/")
                if rel.startswith("dl/") and rel.endswith(".gz") and "/" not in rel[3:]:
                    target = test.r2_slot / rel[3:]
                else:
                    target = test.live_public / rel
                if not target.is_file():
                    body = b"not found\n"
                    self.send_response(404)
                    self.send_header("content-length", str(len(body)))
                    self.end_headers()
                    if not head_only:
                        self.wfile.write(body)
                    return
                data = target.read_bytes()
                self.send_response(200)
                self.send_header("content-length", str(len(data)))
                self.end_headers()
                if not head_only:
                    self.wfile.write(data)

            def do_GET(self):
                self._handle(False)

            def do_HEAD(self):
                self._handle(True)

            def log_message(self, *args):
                pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"
        self.addCleanup(self._close_server)

    def _close_server(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(5)

    def _seed_full_release(self):
        (self.r2_slot / "personad-linux-amd64.gz").write_bytes(self.full_archive)
        full_sum = hashlib.sha256(self.full_archive).hexdigest()
        (self.live_public / "dl/VERSION").write_text("v1.2.3-202612010000\n")
        (self.live_public / "dl/SHA256SUMS").write_text(f"{full_sum}  personad-linux-amd64.gz\n")
        (self.live_public / "dl/latest.json").write_text('{"version":"v1.2.3-202612010000"}\n')
        (self.live_public / "dl/SLOT").write_text("a\n")
        (self.live_public / "install.sh").write_text("#!/bin/sh\n")

    def _seed_core_release(self, sums_text=None):
        (self.r2_slot / "core-personad-linux-amd64.gz").write_bytes(self.core_archive)
        core_sum = hashlib.sha256(self.core_archive).hexdigest()
        (self.live_public / "dl/core-VERSION").write_text("v1.2.3-202612010000\n")
        (self.live_public / "dl/core-SHA256SUMS").write_text(
            sums_text if sums_text is not None else f"{core_sum}  core-personad-linux-amd64.gz\n"
        )
        (self.live_public / "dl/core-latest.json").write_text('{"version":"v1.2.3-202612010000","edition":"core"}\n')

    def run_site_only(self):
        env = {
            **os.environ,
            "PATH": str(self.tools) + os.pathsep + os.environ.get("PATH", os.defpath),
            "PERSONA_CONFIG": str(self.config),
            "PERSONA_SITE_LANGUAGE_CHECK": str(self.language_check),
            "SITE_ONLY": "1",
            "TEST_LIVE_PUBLIC": str(self.live_public),
            "TEST_DEPLOYED": str(self.deployed_marker),
        }
        return subprocess.run(
            [host_bash.bash(), str(self.repo / "scripts/release/publish.sh")],
            cwd=self.repo, env=env, capture_output=True, text=True, timeout=30,
        )

    def test_site_only_preserves_and_verifies_served_core_edition_metadata(self):
        self._seed_core_release()
        expected = {
            name: (self.live_public / "dl" / name).read_bytes()
            for name in ("core-VERSION", "core-SHA256SUMS", "core-latest.json")
        }
        result = self.run_site_only()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.deployed_marker.exists())
        for name, content in expected.items():
            target = self.live_public / "dl" / name
            self.assertTrue(target.is_file(), f"SITE_ONLY deploy dropped dl/{name}")
            self.assertEqual(target.read_bytes(), content)
        self.assertIn(("GET", "/dl/core-personad-linux-amd64.gz"), self.requests)

    def test_site_only_succeeds_when_core_edition_is_not_served(self):
        result = self.run_site_only()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.deployed_marker.exists())
        self.assertTrue((self.live_public / "dl/latest.json").is_file())
        for name in ("core-VERSION", "core-SHA256SUMS", "core-latest.json"):
            self.assertFalse((self.live_public / "dl" / name).exists())

    def test_site_only_aborts_on_non_404_core_probe_error_without_deploying(self):
        self._seed_core_release()
        self.status_overrides["/dl/core-latest.json"] = 403
        result = self.run_site_only()
        self.assertNotEqual(result.returncode, 0, "non-404 core-latest.json probe must abort SITE_ONLY deploy")
        self.assertFalse(self.deployed_marker.exists(), "deploy ran despite core-latest.json probe failure")
        self.assertIn("core-latest.json", result.stderr)
        self.assertTrue((self.live_public / "dl/core-latest.json").is_file())

    def test_site_only_rejects_unsafe_name_in_served_core_checksums(self):
        self._seed_core_release(sums_text="deadbeef  ../escape.gz\n")
        result = self.run_site_only()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.deployed_marker.exists())
        self.assertIn("core-SHA256SUMS", result.stderr)


def full_publish_probe_helpers():
    """Helper definitions placed between same_as_served() and # relay_ok: in publish.sh."""
    text = PUBLISHER.read_text()
    start = text.index("\n", text.index("same_as_served()")) + 1
    end = text.index("# relay_ok:", start)
    return text[start:end]


def full_publish_manifest_probe_block():
    """The dl/latest.json probe executed before release check-next in publish.sh."""
    text = PUBLISHER.read_text()
    start = text.index("# Releases only move forward:")
    end = text.index("RETRY_SAME_BUILD=0", start)
    return text[start:end]


def full_publish_slot_probe_block():
    """The dl/SLOT probe executed before writing build-publish/bin/SLOT in publish.sh."""
    text = PUBLISHER.read_text()
    start = text.index("# The slot not served now")
    end = text.index("printf '%s\\n' \"$SLOT\"", start)
    return text[start:end]


class FullPublishServedStateProbeTests(unittest.TestCase):
    """Full publish fails closed when probing served dl/latest.json or dl/SLOT."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="persona-publish-probes-")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.out = self.root / "out"
        self.tmpdir = self.root / "tmp"
        self.out.mkdir()
        self.tmpdir.mkdir()
        self.responses = {}
        self.requests = []
        self.lock = threading.Lock()
        self._start_server()

    def _start_server(self):
        test = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                with test.lock:
                    test.requests.append(self.path)
                    planned = test.responses.get(self.path)
                    if isinstance(planned, list):
                        status, body = planned.pop(0) if len(planned) > 1 else planned[0]
                    elif planned is not None:
                        status, body = planned
                    else:
                        status, body = 404, b"not found\n"
                self.send_response(status)
                self.send_header("content-length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"
        self.addCleanup(self._close_server)

    def _close_server(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(5)

    def _closed_url(self):
        """Return a localhost URL whose TCP port is immediately closed (connection refused)."""
        import socket
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        return f"http://127.0.0.1:{port}"

    def run_manifest_probe(self, url=None):
        script = "\n".join((
            "set -euo pipefail",
            full_publish_probe_helpers(),
            full_publish_manifest_probe_block(),
        ))
        env = {
            **os.environ,
            "PERSONA_PUBLISH_URL": url or self.url,
            "OUT": str(self.out),
            "TMPDIR": str(self.tmpdir),
        }
        return subprocess.run([host_bash.bash(), "-c", script], env=env, capture_output=True, text=True, timeout=30)

    def run_slot_probe(self, url=None, with_exit_trap=False):
        lines = [
            "set -euo pipefail",
            full_publish_probe_helpers(),
        ]
        if with_exit_trap:
            lines.append("trap 'echo caller-exit-trap-preserved' EXIT")
        lines.append(full_publish_slot_probe_block())
        lines.append('printf "SELECTED_SLOT=%s\\n" "$SLOT"')
        env = {
            **os.environ,
            "PERSONA_PUBLISH_URL": url or self.url,
            "OUT": str(self.out),
            "TMPDIR": str(self.tmpdir),
        }
        return subprocess.run([host_bash.bash(), "-c", "\n".join(lines)], env=env, capture_output=True, text=True, timeout=30)

    def test_served_manifest_probe_accepts_200_and_404(self):
        manifest = b'{"build":202612010000,"commit":"abc123"}\n'
        self.responses["/dl/latest.json"] = (200, manifest)
        result = self.run_manifest_probe()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.out / "served.json").read_bytes(), manifest)

        self.responses["/dl/latest.json"] = (404, b"not found\n")
        result = self.run_manifest_probe()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.out / "served.json").read_bytes(), b"")

    def test_served_manifest_probe_aborts_on_non_404_http_error(self):
        self.responses["/dl/latest.json"] = (403, b"forbidden\n")
        result = self.run_manifest_probe()
        self.assertNotEqual(result.returncode, 0, "HTTP 403 must not masquerade as initial release")
        self.assertIn("latest.json", result.stderr)
        self.assertFalse((self.out / "served.json").exists())

    def test_served_manifest_probe_aborts_on_empty_200_body(self):
        self.responses["/dl/latest.json"] = (200, b"")
        result = self.run_manifest_probe()
        self.assertNotEqual(result.returncode, 0, "empty HTTP 200 latest.json must fail closed")
        self.assertIn("latest.json", result.stderr)
        self.assertFalse((self.out / "served.json").exists())

    def test_served_manifest_probe_aborts_on_connection_error(self):
        result = self.run_manifest_probe(url=self._closed_url())
        self.assertNotEqual(result.returncode, 0, "transport failure must not skip release check-next")
        self.assertIn("latest.json", result.stderr)
        self.assertFalse((self.out / "served.json").exists())

    def test_slot_probe_switches_between_a_and_b_and_initializes_a_on_404(self):
        for served, expected in (
            ((200, b"a\n"), "SELECTED_SLOT=b"),
            ((200, b"b\n"), "SELECTED_SLOT=a"),
            ((404, b"not found\n"), "SELECTED_SLOT=a"),
        ):
            with self.subTest(served=served):
                self.responses["/dl/SLOT"] = served
                result = self.run_slot_probe()
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn(expected, result.stdout.splitlines())
                self.assertEqual(list(self.tmpdir.iterdir()), [])

    def test_slot_probe_aborts_on_non_404_http_error(self):
        self.responses["/dl/SLOT"] = (403, b"forbidden\n")
        result = self.run_slot_probe()
        self.assertNotEqual(result.returncode, 0, "HTTP 403 on dl/SLOT must not default to live slot a")
        self.assertIn("dl/SLOT", result.stderr)
        self.assertEqual(list(self.tmpdir.iterdir()), [])

    def test_slot_probe_aborts_on_unexpected_slot_body(self):
        for body in (b"", b"<html>maintenance</html>\n", b"c\n"):
            with self.subTest(body=body):
                self.responses["/dl/SLOT"] = (200, body)
                result = self.run_slot_probe()
                self.assertNotEqual(result.returncode, 0, f"unexpected dl/SLOT body {body!r} must abort")
                self.assertIn("dl/SLOT", result.stderr)
                self.assertEqual(list(self.tmpdir.iterdir()), [])

    def test_slot_probe_aborts_on_connection_error(self):
        result = self.run_slot_probe(url=self._closed_url())
        self.assertNotEqual(result.returncode, 0, "transport failure on dl/SLOT must not default to slot a")
        self.assertIn("dl/SLOT", result.stderr)
        self.assertEqual(list(self.tmpdir.iterdir()), [])

    def test_slot_probe_retries_transient_503_and_preserves_caller_exit_trap(self):
        self.responses["/dl/SLOT"] = [(503, b"retry\n"), (200, b"a\n")]
        result = self.run_slot_probe(with_exit_trap=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = result.stdout.splitlines()
        self.assertIn("SELECTED_SLOT=b", lines)
        self.assertIn("caller-exit-trap-preserved", lines)
        self.assertEqual(self.requests.count("/dl/SLOT"), 2)
        self.assertEqual(list(self.tmpdir.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
