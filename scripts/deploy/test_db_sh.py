import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402


SCRIPTS = Path(__file__).resolve().parent

# A fake docker. $TEST_CONTAINERS lists the containers there as name=user (the POSTGRES_USER each was made with, what
# `inspect … .Config.Env` answers), $TEST_VOLUMES the volumes. `inspect` answers a network mode ($TEST_NETWORK) for
# anything else, and `exec … pg_isready` answers like the real one for a Postgres listening on $TEST_LISTEN_PORT inside
# the container: ready when the port it asks (PGPORT, else 5432) is that one. `run` fails when $TEST_RUN_FAILS is set
# (an image that cannot be pulled, a port taken). Every call is logged to $TEST_LOG.
FAKE_DOCKER = r'''#!/bin/bash
printf '%s\n' "$*" >> "$TEST_LOG"
user_of() { for e in $TEST_CONTAINERS; do [ "${e%%=*}" = "$1" ] && { echo "${e#*=}"; return 0; }; done; return 1; }
case "$1" in
  ps) for e in $TEST_CONTAINERS; do echo "${e%%=*}"; done
      if [ -n "${TEST_EXTRA_CONTAINERS:-}" ]; then
        i=0; while [ "$i" -lt "$TEST_EXTRA_CONTAINERS" ]; do echo "other-container-padding-name-$i"; i=$((i + 1)); done
      fi ;;
  start) ;;
  run) [ -z "$TEST_RUN_FAILS" ] || exit 125 ;;
  volume)
    case "$2" in
      inspect) for v in $TEST_VOLUMES; do [ "$v" = "$3" ] && exit 0; done; exit 1 ;;
    esac ;;
  inspect)
    case "$3" in
      *Config.Env*) u=$(user_of "$4") || exit 1; echo "POSTGRES_USER=$u"; echo "POSTGRES_PASSWORD=pw"
        if [ -n "${TEST_EXTRA_ENV:-}" ]; then
          i=0; while [ "$i" -lt "$TEST_EXTRA_ENV" ]; do echo "EXTRA_ENV_PADDING_$i=value-$i"; i=$((i + 1)); done
        fi ;;
      *) echo "$TEST_NETWORK" ;;
    esac ;;
  exec)
    shift; port=5432
    while [ "$1" = -e ]; do case "$2" in PGPORT=*) port=${2#PGPORT=} ;; esac; shift 2; done
    shift # the container
    case "$1" in
      pg_isready)
        if [ "$port" = "$TEST_LISTEN_PORT" ]; then echo "/var/run/postgresql:$port - accepting connections"
        else echo "/var/run/postgresql:$port - no response"; exit 2; fi ;;
      psql) echo "$TEST_TEST_DB" ;;
    esac ;;
esac
'''
# The host's pg_isready, for a database_url no container serves: logged, and it answers.
FAKE_PG_ISREADY = '#!/bin/sh\nprintf "host pg_isready %s\\n" "$*" >> "$TEST_LOG"\n'

LEGACY_URL = "postgres://jarvis:pw@127.0.0.1:18661/jarvis?sslmode=disable"
NEW_URL = "postgres://persona:pw@127.0.0.1:18661/persona?sslmode=disable"


class DbShTestCase(unittest.TestCase):
    """db.sh with an existing container, against the fake docker above (and a sleep that returns at once)."""

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="persona-db-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.state, self.tools = self.root / "state", self.root / "tools"
        self.state.mkdir()
        self.tools.mkdir()
        self.log = self.root / "docker.log"
        for name, text in (("docker", FAKE_DOCKER), ("sleep", "#!/bin/sh\n"), ("pg_isready", FAKE_PG_ISREADY)):
            (self.tools / name).write_text(text)
            (self.tools / name).chmod(0o755)

    def run_db(self, network, listen_port, url_port):
        return self.run_with(
            {"database_url": "postgres://persona:pw@127.0.0.1:%d/persona?sslmode=disable" % url_port},
            containers="persona-postgres=persona", network=network, listen_port=listen_port)

    def run_with(self, config, containers="", volumes="", network="bridge", listen_port=5432, test_db="1", run_fails="",
                 extra_containers="", extra_env=""):
        """db.sh with hub.json holding config (None: no hub.json) and the containers / volumes given."""
        if config is not None:
            (self.state / "hub.json").write_text(json.dumps(config))
        env = {"PATH": str(self.tools) + os.pathsep + os.defpath, "HOME": str(self.root),
               "_PERSONA_STATE_DIR": str(self.state), "TEST_LOG": str(self.log),
               "TEST_NETWORK": network, "TEST_LISTEN_PORT": str(listen_port), "TEST_CONTAINERS": containers,
               "TEST_VOLUMES": volumes, "TEST_TEST_DB": test_db, "TEST_RUN_FAILS": run_fails,
               "TEST_EXTRA_CONTAINERS": str(extra_containers), "TEST_EXTRA_ENV": str(extra_env)}
        return subprocess.run([host_bash.bash(), str(SCRIPTS / "db.sh")], env=env, capture_output=True, text=True, timeout=30)

    def calls(self):
        return self.log.read_text() if self.log.exists() else ""

    def assert_nothing_made(self):
        calls = self.calls()
        self.assertNotIn("\nrun ", "\n" + calls)
        self.assertNotIn("volume create", calls)
        self.assertNotIn("createdb -U persona persona_test", calls)

    def test_a_container_on_the_host_network_is_asked_on_the_port_the_hub_connects_to(self):
        # --network host with postgres -c port=…: inside the container Postgres listens where database_url says
        result = self.run_db("host", 25432, 25432)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("postgres ready", result.stdout)
        self.assertIn("exec -e PGPORT=25432 persona-postgres pg_isready", self.log.read_text())

    def test_the_container_db_sh_creates_is_asked_on_5432_not_the_published_port(self):
        # -p 127.0.0.1:$PORT:5432: database_url has the published port, Postgres in the container listens on 5432
        result = self.run_db("bridge", 5432, 15432)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("exec -e PGPORT=5432 persona-postgres pg_isready", self.log.read_text())
        self.assertIn("exec -e PGPORT=5432 persona-postgres psql", self.log.read_text())

    def test_a_database_that_never_answers_stops_the_deploy_with_the_reason(self):
        result = self.run_db("host", 5432, 25432)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("not ready on port 25432", result.stderr)
        self.assertIn("no response", result.stderr)
        self.assertNotIn("psql", self.log.read_text())

    # #6149: a hub set up before the rename keeps its database.

    def test_a_hub_set_up_before_the_rename_keeps_its_jarvis_postgres(self):
        before = json.dumps({"database_url": LEGACY_URL, "token": "t"})
        (self.state / "hub.json").write_text(before)
        result = self.run_with(None, containers="jarvis-postgres=jarvis", volumes="jarvis-pgdata", test_db="")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("(jarvis-postgres)", result.stdout)
        self.assert_nothing_made()
        calls = self.calls()
        self.assertIn("start jarvis-postgres", calls)
        self.assertIn("exec -e PGPORT=5432 jarvis-postgres pg_isready -U jarvis -d jarvis", calls)
        # the throwaway test database is the configured one's, made as its user
        self.assertIn("exec -e PGPORT=5432 jarvis-postgres createdb -U jarvis jarvis_test", calls)
        self.assertEqual((self.state / "hub.json").read_text(), before)

    def test_with_both_containers_the_one_that_serves_database_url_is_used(self):
        # what a deploy of the renamed db.sh left on such a hub: an empty persona-postgres next to the real one
        before = json.dumps({"database_url": LEGACY_URL})
        (self.state / "hub.json").write_text(before)
        result = self.run_with(None, containers="persona-postgres=persona jarvis-postgres=jarvis",
                               volumes="persona-pgdata jarvis-pgdata")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        # Linux CI differs from the macOS fixture; retain its actual path in a failed assertion without printing
        # successful fixture output. The fake database URL is a constant, not a real credential.
        detail = "stdout:\n" + result.stdout[-4000:] + "\nstderr:\n" + result.stderr[-4000:] + "\nDocker calls:\n" + self.calls()[-8000:]
        self.assertIn("persona-postgres exists but hub.json's database_url is not its database", result.stderr, detail)
        self.assert_nothing_made()
        calls = self.calls()
        self.assertIn("start jarvis-postgres", calls)
        self.assertNotIn("start persona-postgres", calls)
        self.assertNotIn("exec -e PGPORT=5432 persona-postgres", calls)
        self.assertEqual((self.state / "hub.json").read_text(), before)

    def test_with_both_containers_and_large_docker_output_pipefail_keeps_legacy_and_note(self):
        # Regression for #14644: under `set -o pipefail`, early-exiting pipe readers (`grep -qx`, `head -1`)
        # can send SIGPIPE (141) to `docker ps` / `docker inspect` while later lines are still being written.
        # Padding output past the OS pipe buffer (~64 KiB) makes that SIGPIPE deterministic.
        before = json.dumps({"database_url": LEGACY_URL})
        (self.state / "hub.json").write_text(before)
        result = self.run_with(None, containers="persona-postgres=persona jarvis-postgres=jarvis",
                               volumes="persona-pgdata jarvis-pgdata",
                               extra_containers=3000, extra_env=3000)
        detail = "stdout:\n" + result.stdout[-4000:] + "\nstderr:\n" + result.stderr[-4000:] + "\nDocker calls:\n" + self.calls()[-8000:]
        self.assertEqual(result.returncode, 0, detail)
        self.assertIn("persona-postgres exists but hub.json's database_url is not its database", result.stderr, detail)
        self.assert_nothing_made()
        calls = self.calls()
        self.assertIn("start jarvis-postgres", calls)
        self.assertNotIn("start persona-postgres", calls)
        self.assertNotIn("exec -e PGPORT=5432 persona-postgres", calls)
        self.assertEqual((self.state / "hub.json").read_text(), before)

    def test_a_database_url_no_container_serves_is_used_as_it_is(self):
        # database_url's user is persona but only the old container is there: neither is touched nor anything made
        before = json.dumps({"database_url": NEW_URL})
        (self.state / "hub.json").write_text(before)
        result = self.run_with(None, containers="jarvis-postgres=jarvis", volumes="jarvis-pgdata")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("nothing made or changed", result.stdout)
        self.assert_nothing_made()
        calls = self.calls()
        self.assertNotIn("start ", calls)
        self.assertIn("host pg_isready -q -d " + NEW_URL, calls)
        self.assertEqual((self.state / "hub.json").read_text(), before)

    def test_a_database_url_without_any_container_is_never_replaced(self):
        before = json.dumps({"database_url": "postgres://me:pw@db.example.com:5432/hub?sslmode=disable"})
        (self.state / "hub.json").write_text(before)
        result = self.run_with(None)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assert_nothing_made()
        self.assertEqual((self.state / "hub.json").read_text(), before)

    def test_an_old_container_without_database_url_stops_and_makes_nothing(self):
        result = self.run_with({"token": "t"}, containers="jarvis-postgres=jarvis", volumes="jarvis-pgdata")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("container jarvis-postgres exists but hub.json has no database_url", result.stderr)
        self.assert_nothing_made()
        self.assertNotIn("database_url", (self.state / "hub.json").read_text())

    def test_an_old_volume_without_its_container_stops_and_makes_nothing(self):
        result = self.run_with({}, volumes="jarvis-pgdata")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("volume jarvis-pgdata exists", result.stderr)
        self.assert_nothing_made()
        self.assertEqual(json.loads((self.state / "hub.json").read_text()), {})

    def test_a_new_hub_gets_a_persona_postgres_and_its_database_url(self):
        result = self.run_with(None)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        calls = self.calls()
        self.assertIn("volume create persona-pgdata", calls)
        self.assertIn("run -d --name persona-postgres", calls)
        self.assertIn("-v persona-pgdata:/var/lib/postgresql", calls)
        self.assertIn("POSTGRES_DB=persona postgres:18-alpine postgres -c wal_compression=lz4 -c checkpoint_timeout=15min\n", calls)
        url = json.loads((self.state / "hub.json").read_text())["database_url"]
        self.assertRegex(url, r"^postgres://persona:[0-9a-f]{48}@127\.0\.0\.1:18661/persona\?sslmode=disable$")
        self.assertEqual((self.state / "hub.json").stat().st_mode & 0o777, 0o600)
        self.assertIn("exec -e PGPORT=5432 persona-postgres pg_isready -U persona -d persona", calls)


    def test_a_failed_docker_run_takes_back_what_it_made_so_the_next_run_starts_clean(self):
        result = self.run_with(None, run_fails="1")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("docker run failed", result.stderr)
        calls = self.calls()
        self.assertIn("volume create persona-pgdata", calls)
        self.assertIn("rm -f persona-postgres", calls)
        self.assertIn("volume rm persona-pgdata", calls)
        self.assertFalse((self.state / "hub.json").exists() and "database_url" in (self.state / "hub.json").read_text())

    def _install_python_recorder(self):
        """Wrap python3 on PATH to record argv and any pre-existing hub.json mode."""
        argv_log = self.root / "python-argv.jsonl"
        wrapper = self.tools / "python3"
        wrapper.write_text(
            f"#!{sys.executable}\n"
            "import json, os, sys\n"
            "hub = os.path.join(os.environ['_PERSONA_STATE_DIR'], 'hub.json')\n"
            "mode = (os.stat(hub).st_mode & 0o777) if os.path.exists(hub) else None\n"
            f"with open({str(argv_log)!r}, 'a', encoding='utf-8') as log:\n"
            "    log.write(json.dumps({'argv': sys.argv[1:], 'hub_mode': mode}) + '\\n')\n"
            f"os.execv({sys.executable!r}, [{sys.executable!r}, *sys.argv[1:]])\n"
        )
        wrapper.chmod(0o755)
        return argv_log

    def test_new_hub_keeps_database_password_off_python_argv_and_never_creates_world_readable_hub_json(self):
        argv_log = self._install_python_recorder()
        result = self.run_with(None)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        records = [json.loads(line) for line in argv_log.read_text(encoding="utf-8").splitlines()]
        for record in records:
            for arg in record["argv"]:
                self.assertNotIn("postgres://", arg, f"database URL leaked in python3 argv: {record['argv']!r}")
            if record["hub_mode"] is not None:
                self.assertEqual(record["hub_mode"], 0o600,
                                 f"hub.json existed with insecure mode {oct(record['hub_mode'])} before update")
        hub = self.state / "hub.json"
        self.assertEqual(hub.stat().st_mode & 0o777, 0o600)
        self.assertEqual([p.name for p in self.state.iterdir()], ["hub.json"])

    def test_new_hub_replaces_existing_hub_json_atomically_and_preserves_existing_keys(self):
        hub = self.state / "hub.json"
        hub.write_text(json.dumps({"token": "keep-token"}))
        hub.chmod(0o600)
        before_inode = hub.stat().st_ino
        result = self.run_with(None)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        after = hub.stat()
        self.assertNotEqual(after.st_ino, before_inode, "hub.json must be replaced atomically, not truncated in place")
        self.assertEqual(after.st_mode & 0o777, 0o600)
        data = json.loads(hub.read_text(encoding="utf-8"))
        self.assertEqual(data["token"], "keep-token")
        self.assertRegex(data["database_url"], r"^postgres://persona:[0-9a-f]{48}@127\.0\.0\.1:18661/persona\?sslmode=disable$")
        self.assertEqual([p.name for p in self.state.iterdir()], ["hub.json"])

    def test_failed_hub_json_dump_preserves_existing_hub_json_and_removes_temp_files(self):
        hub = self.state / "hub.json"
        original = json.dumps({"token": "must-survive"})
        hub.write_text(original)
        hub.chmod(0o600)
        inject_dir = self.root / "inject"
        inject_dir.mkdir()
        (inject_dir / "sitecustomize.py").write_text(
            "import json\n"
            "_orig_dump = json.dump\n"
            "def _failing_dump(obj, fp, *args, **kwargs):\n"
            "    fp.write('{\"partial\":')\n"
            "    fp.flush()\n"
            "    raise OSError('simulated disk full')\n"
            "json.dump = _failing_dump\n"
        )
        env = {
            "PATH": str(self.tools) + os.pathsep + os.defpath,
            "HOME": str(self.root),
            "PYTHONPATH": str(inject_dir),
            "_PERSONA_STATE_DIR": str(self.state),
            "TEST_LOG": str(self.log),
            "TEST_NETWORK": "bridge",
            "TEST_LISTEN_PORT": "5432",
            "TEST_CONTAINERS": "",
            "TEST_VOLUMES": "",
            "TEST_TEST_DB": "1",
            "TEST_RUN_FAILS": "",
            "TEST_EXTRA_CONTAINERS": "",
            "TEST_EXTRA_ENV": "",
        }
        result = subprocess.run([host_bash.bash(), str(SCRIPTS / "db.sh")], env=env, capture_output=True, text=True, timeout=30)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(hub.read_text(encoding="utf-8"), original,
                         "a failed write must not truncate or corrupt existing hub.json")
        self.assertEqual([p.name for p in self.state.iterdir()], ["hub.json"],
                         "a failed write must not leave temporary files behind")


if __name__ == "__main__":
    unittest.main()
