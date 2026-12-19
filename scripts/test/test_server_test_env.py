"""Server-test launcher isolation with synthetic profiles, SSH, resolver and Go."""
import importlib.util
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402
sys.path.insert(0, str(Path(__file__).resolve().parent))
import file_modes  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("server_test_env", ROOT / "scripts/test/server_test_env.py")
ISOLATION = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(ISOLATION)
# test-server.sh runs go test through this runner on the hub; the launcher test derives its split from it (#5666).
RUNNER_SPEC = importlib.util.spec_from_file_location("go_test_partitioned", ROOT / "scripts/test/go_test_partitioned.py")
RUNNER = importlib.util.module_from_spec(RUNNER_SPEC)
RUNNER_SPEC.loader.exec_module(RUNNER)
PARTITIONS = RUNNER.go_partitions
NODE = "./internal/node"  # the fixture module's one partitioned package


class ServerTestEnvironmentTests(unittest.TestCase):
    def test_parent_proxy_routes_are_removed_without_changing_the_parent_or_build_inputs(self):
        proxies = {key: "http://proxy.example.invalid:8080" for key in (
            "HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy",
            "NO_PROXY", "no_proxy")}
        parent = dict(proxies, PATH="/usr/bin", GOPROXY="https://modules.example.invalid",
                      PERSONA_HOME="/example/live", CODEX_HOME="/example/live/codex")
        original = dict(parent)
        child = ISOLATION.clean_environment(parent)
        self.assertEqual(parent, original)
        self.assertFalse(set(proxies) & set(child))
        self.assertEqual(child["PATH"], "/usr/bin")
        self.assertEqual(child["GOPROXY"], parent["GOPROXY"])
        self.assertNotIn("PERSONA_HOME", child)
        self.assertNotIn("CODEX_HOME", child)
        # A fixture's explicit routing is set after launch and must remain usable.
        child["HTTPS_PROXY"] = "http://fixture.example.invalid:8080"
        self.assertEqual(child["HTTPS_PROXY"], "http://fixture.example.invalid:8080")

    def test_the_slow_tests_switch_passes_through_and_nothing_else_with_the_prefix(self):
        parent = {"PATH": "/usr/bin", "PERSONA_SLOW_TESTS": "1", "PERSONA_SLOW_TESTS_EXTRA": "1",
                  "JARVIS_SLOW_TESTS": "1", "PERSONA_HOME": "/example/live", "PERSONA_TOKEN": "synthetic"}
        child = ISOLATION.clean_environment(parent)
        self.assertEqual(child.get("PERSONA_SLOW_TESTS"), "1")
        self.assertEqual(set(child), {"PATH", "PERSONA_SLOW_TESTS"})
        self.assertNotIn("PERSONA_SLOW_TESTS", ISOLATION.clean_environment({"PATH": "/usr/bin"}))

    def test_database_url_targets_only_the_dedicated_test_database(self):
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / "hub.json"
            for source, expected in (
                ("postgres://user:synthetic@localhost:5432/persona?sslmode=disable", "postgres://user:synthetic@localhost:5432/persona_test?sslmode=disable"),
                ("postgresql://user:synthetic@localhost/persona", "postgresql://user:synthetic@localhost/persona_test"),
                ("postgres://user:p%40ss@[::1]:5432/persona?sslmode=require", "postgres://user:p%40ss@[::1]:5432/persona_test?sslmode=require"),
                # a hub set up before the rename keeps its jarvis database (#6149): the tests sit next to it
                ("postgres://user:synthetic@localhost:18661/jarvis?sslmode=disable", "postgres://user:synthetic@localhost:18661/jarvis_test?sslmode=disable"),
            ):
                with self.subTest(source=source):
                    config.write_text(json.dumps({"database_url": source}))
                    expected_parts = urlsplit(expected)
                    query = dict(parse_qsl(expected_parts.query, keep_blank_values=True))
                    for key, value in {"passfile": "", "sslcert": "", "sslkey": "", "sslrootcert": ""}.items():
                        query.setdefault(key, value)
                    self.assertEqual(ISOLATION.test_database_url(config),
                                     urlunsplit(expected_parts._replace(query=urlencode(query))))
                    self.assertNotEqual(source, expected)
            for source in (
                "postgres://user:synthetic@localhost/custom", "postgres://user:synthetic@localhost/persona_test",
                "postgres://user:synthetic@localhost/jarvis_test", "postgres://user:synthetic@localhost/jarvis/",
                "postgres://user:synthetic@localhost/%6aarvis", "postgres://user:synthetic@localhost/persona/",
                "postgres://user:synthetic@localhost/persona#fragment", "https://example.com/persona", "postgres:///persona", 42, None,
            ):
                with self.subTest(source=source):
                    config.write_text(json.dumps({"database_url": source}))
                    with mock.patch.object(ISOLATION.subprocess, "run") as run:
                        with self.assertRaises(ValueError):
                            ISOLATION.run_tests(config, ["go", "test"], {})
                        run.assert_not_called()

    def test_query_overrides_and_ambiguous_queries_stop_before_any_child_process(self):
        queries = (
            "dbname=persona", "database=persona", "db%6Eame=persona", "%64atabase=persona",
            "DBNAME=persona", "Database=persona", "dbname=", "dbname=persona_test",
            "dbname=persona&dbname=persona_test", "dbname=persona_test&db%6Eame=persona",
            "database=persona_test&dbname=persona", "%2564bname=persona",
            "service=fixture", "serv%69ce=fixture", "servicefile=/synthetic/config",
            "service=fixture&service=other", "passfile=/synthetic/passwords",
            "host=example.invalid", "port=5432", "user=other", "password=synthetic", "options=fixture",
            "sslmode=disable&sslmode=require", "sslmode=disable&ssl%6dode=require", "SSLMode=disable",
            "sslmode=%xx", "sslmode=%", "sslmode=%FF", "sslmode=disable;dbname=persona",
            "sslmode", "=fixture", "sslmode=disable&&connect_timeout=3",
        )
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / "hub.json"
            for query in queries:
                with self.subTest(query=query):
                    config.write_text(json.dumps({"database_url": "postgres://fixture:synthetic@127.0.0.1/persona?" + query}))
                    with mock.patch.object(ISOLATION.subprocess, "run") as run:
                        with self.assertRaises(ValueError):
                            ISOLATION.run_tests(config, ["go", "test"], {})
                        run.assert_not_called()

    def test_go_test_environment_has_no_runtime_profile_and_is_cleaned_up(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            profile = root / "live-profile"
            config = root / "hub.json"
            config.write_text(json.dumps({"database_url": "postgres://user:synthetic@localhost/persona"}))
            environment = {
                "HOME": str(root / "real-home"), "PATH": str(profile / "bin") + os.pathsep + "/usr/bin",
                "PERSONA_HOME": str(profile),
                "PERSONA_CONFIG": str(profile / "config.json"),
                "PERSONA_TOKEN": "synthetic-live-token", "PERSONA_DATABASE_URL": "postgres://example.invalid/production",
                "PERSONA_TEST_DATABASE_URL": "postgres://example.invalid/not_test",
                "PERSONA_OTHER_SETTING": "synthetic",
                "PGDATABASE": "persona", "PGUSER": "live-user", "PGPASSWORD": "synthetic-live-password",
                "PGHOST": "example.invalid", "PGPORT": "5432", "PGOPTIONS": "synthetic",
                "PGSERVICE": "live", "PGSERVICEFILE": str(profile / "service"),
                "PGPASSFILE": str(profile / "passwords"), "PGSSLCERT": str(profile / "certificate"),
                "PG_FUTURE_SETTING": "synthetic",
                "CLAUDE_CONFIG_DIR": str(profile / "claude"), "CODEX_HOME": str(profile / "codex"),
                "XDG_CONFIG_HOME": str(profile / "xdg"), "ZDOTDIR": str(profile / "shell"),
                "BASH_ENV": str(profile / "shellrc"), "ENV": str(profile / "envrc"), "GOTOOLCHAIN": "local",
                "HTTPS_PROXY": "http://proxy.example.invalid:8080", "https_proxy": "http://proxy.example.invalid:8080",
            }
            caches = {key: str(root / key.lower()) for key in ("GOCACHE", "GOMODCACHE", "GOPATH")}
            homes = []

            def run(command, **kwargs):
                child = kwargs["env"]
                if command[:2] == ["go", "env"]:
                    self.assertFalse(any(key.startswith(("PERSONA_", "PG")) for key in child))
                    self.assertEqual(child["HTTPS_PROXY"], environment["HTTPS_PROXY"])
                    self.assertEqual(child["https_proxy"], environment["https_proxy"])
                    return subprocess.CompletedProcess(command, 0, json.dumps(caches))
                raise AssertionError(f"the test command must start through Popen, not run: {command}")

            def fake_popen(command, **kwargs):
                child = kwargs["env"]
                homes.append(Path(child["HOME"]))
                self.assertTrue(homes[-1].is_dir())
                self.assertNotEqual(child["HOME"], environment["HOME"])
                self.assertTrue(Path(child["TMPDIR"]).is_dir())
                self.assertEqual(Path(child["HOME"]), Path(child["HOME"]).resolve())
                self.assertEqual({key for key in child if key.startswith(("PERSONA_"))},
                                 {"PERSONA_TEST_DATABASE_URL"})
                self.assertEqual(child['JARVIS_TEST_DATABASE_URL'], child['PERSONA_TEST_DATABASE_URL'])
                self.assertEqual(urlsplit(child["PERSONA_TEST_DATABASE_URL"]).path, "/persona_test")
                self.assertFalse(any(key.startswith("PG") for key in child))
                self.assertNotIn("HTTPS_PROXY", child)
                self.assertNotIn("https_proxy", child)
                self.assertFalse(any(str(profile) in value for value in child.values()))
                self.assertEqual(child["GOTOOLCHAIN"], "local")
                for key, value in caches.items():
                    self.assertEqual(child[key], value)
                if os.name == "posix":
                    self.assertTrue(kwargs.get("start_new_session"))
                return FakeManagedProcess(23)

            with mock.patch.object(ISOLATION.subprocess, "run", side_effect=run), \
                    mock.patch.object(ISOLATION.subprocess, "Popen", side_effect=fake_popen):
                self.assertEqual(ISOLATION.run_tests(config, ["go", "test", "./..."], environment), 23)
            self.assertEqual(len(homes), 1)
            self.assertFalse(homes[0].exists())

    def test_go_test_runs_without_group_write_under_a_permissive_umask(self):
        # A host whose umask is 002 (Ubuntu's default with a user's own group) must not hand it to go test: Go makes
        # t.TempDir()'s directories and the test binary with it, and the external adapter tests refuse them (#10280).
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            config = root / "hub.json"
            config.write_text(json.dumps({"database_url": "postgres://user:synthetic@localhost/persona"}))
            caches = {key: str(root / key.lower()) for key in ("GOCACHE", "GOMODCACHE", "GOPATH")}
            seen = {}

            def run(command, **kwargs):
                if command[:2] == ["go", "env"]:
                    return subprocess.CompletedProcess(command, 0, json.dumps(caches))
                raise AssertionError(f"the test command must start through Popen, not run: {command}")

            def fake_popen(command, **kwargs):
                current = os.umask(0)
                os.umask(current)
                seen["umask"] = current  # what the test command inherits
                for key in ("HOME", "TMPDIR", "GOTMPDIR"):
                    seen[key] = os.stat(kwargs["env"][key]).st_mode & 0o777
                return FakeManagedProcess(0)

            previous = os.umask(0o002)
            try:
                with mock.patch.object(ISOLATION.subprocess, "run", side_effect=run), \
                        mock.patch.object(ISOLATION.subprocess, "Popen", side_effect=fake_popen):
                    self.assertEqual(ISOLATION.run_tests(config, ["go", "test"], {"PATH": "/usr/bin"}), 0)
                after = os.umask(0o002)
            finally:
                os.umask(previous)
            self.assertEqual(seen["umask"], file_modes.umask(0o022))
            for key in ("HOME", "TMPDIR", "GOTMPDIR"):
                if file_modes.POSIX_FILE_MODE:  # Windows folders have no group or other bits to clear
                    self.assertEqual(seen[key] & 0o022, 0, f"{key} is {seen[key]:o}")
            self.assertEqual(after, file_modes.umask(0o002), "the runner's own umask is restored")

    def test_go_flags_keep_the_effective_value_and_add_trimpath(self):
        # The temporary HOME hides a `go env -w GOFLAGS`: the launcher resolves it first and passes it on with
        # -trimpath, so checkouts share compiled packages (#10614).
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            config = root / "hub.json"
            config.write_text(json.dumps({"database_url": "postgres://user:synthetic@localhost/persona"}))
            caches = {key: str(root / key.lower()) for key in ("GOCACHE", "GOMODCACHE", "GOPATH")}
            for effective, expected in ((None, "-trimpath"), ("", "-trimpath"), ("-mod=mod", "-mod=mod -trimpath"),
                                        ("-trimpath=false", "-trimpath=false")):
                seen = {}

                def run(command, **kwargs):
                    if command[:2] == ["go", "env"]:
                        seen["query"] = command
                        values = dict(caches) if effective is None else dict(caches, GOFLAGS=effective)
                        return subprocess.CompletedProcess(command, 0, json.dumps(values))
                    raise AssertionError(f"the test command must start through Popen, not run: {command}")

                def fake_popen(command, **kwargs):
                    seen["GOFLAGS"] = kwargs["env"].get("GOFLAGS")
                    return FakeManagedProcess(0)

                with self.subTest(effective=effective), \
                        mock.patch.object(ISOLATION.subprocess, "run", side_effect=run), \
                        mock.patch.object(ISOLATION.subprocess, "Popen", side_effect=fake_popen):
                    self.assertEqual(ISOLATION.run_tests(config, ["go", "test"], {"PATH": "/usr/bin"}), 0)
                    self.assertIn("GOFLAGS", seen["query"])
                    self.assertEqual(seen["GOFLAGS"], expected)
            result = subprocess.CompletedProcess(["go", "env"], 0, json.dumps(dict(caches, GOFLAGS=["-trimpath"])))
            with mock.patch.object(ISOLATION.subprocess, "run", return_value=result) as run:
                with self.assertRaises(ValueError):
                    ISOLATION.run_tests(config, ["go", "test"], {"PATH": "/usr/bin"})
                self.assertEqual(run.call_count, 1)

    def test_cache_failure_never_starts_the_test_command(self):
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / "hub.json"
            config.write_text(json.dumps({"database_url": "postgres://user:synthetic@localhost/persona"}))
            for result in (subprocess.CompletedProcess(["go", "env"], 1, "synthetic-private-output"),
                           subprocess.CompletedProcess(["go", "env"], 0, "not-json"),
                           subprocess.CompletedProcess(["go", "env"], 0, "{}")):
                with self.subTest(result=result.returncode, output=result.stdout):
                    with mock.patch.object(ISOLATION.subprocess, "run", return_value=result) as run:
                        with self.assertRaises(ValueError):
                            ISOLATION.run_tests(config, ["go", "test"], {"PERSONA_TOKEN": "synthetic-token"})
                        self.assertEqual(run.call_count, 1)
                        self.assertEqual(run.call_args.args[0][:2], ["go", "env"])
                        self.assertNotIn("PERSONA_TOKEN", run.call_args.kwargs["env"])

    def test_actual_shell_launcher_with_fake_remote_and_go(self):
        with tempfile.TemporaryDirectory(prefix="server-launcher-test-") as directory:
            root = Path(directory).resolve()
            checkout = root / "checkout"
            tools = root / "tools"
            remote = root / "remote"
            profile = remote / "live-profile"
            for path in (checkout / "scripts/test", checkout / "scripts/mock", checkout / "server/internal/hub",
                         checkout / "spec", checkout / "apple", checkout / "web/src/i18n/locales/en",
                         checkout / "docs", checkout / "scripts/ci", checkout / "scripts/release",
                         checkout / "sdk/go/ext", checkout / "sdk/go/wire/schema",
                         checkout / "sdk/templates/go", checkout / "sdk/ts/src", checkout / "sdk/ts/node_modules/typescript",
                         checkout / "schema/extension/examples/invalid", tools, profile):
                path.mkdir(parents=True)
            # the extension page tests bundle the TypeScript SDK's sources on the hub; its node_modules stays here (#1947)
            (checkout / "sdk/ts/src/index.ts").write_text("export const fixture = true;\n")
            (checkout / "sdk/ts/node_modules/typescript/package.json").write_text('{"name":"typescript"}\n')
            (checkout / "docs/guide.md").write_text("# Fixture guide\n")
            # kb's minutes tests read the web's locale files (web/src/i18n/locales/<lang>/*.json)
            (checkout / "web/src/i18n/locales/en/fixture.json").write_text('{"locale":true}\n')
            # Domain-layer tests read this baseline from the copied server tree.
            (checkout / "scripts/ci/wire_types_baseline.json").write_text('{"metrics":{},"wide":[],"exceptions":[]}\n')
            (checkout / "scripts/deploy").mkdir()
            (checkout / "scripts/deploy/db.sh").write_text("# synthetic db script\n")
            (checkout / "scripts/release/promote_node_release.py").write_text("# synthetic promotion script\n")
            (checkout / "sdk/templates/go/persona-extension.json").write_text('{"template":true}\n')
            sdk = checkout / "sdk/go"
            (sdk / "go.mod").write_text("module example.invalid/fixture-sdk\n")
            (sdk / "wire/schema/view.schema.json").write_text('{"fixture":true}\n')
            sdk_capture = root / "sdk-sync.json"
            remote_sdk = remote / ".cache/persona-test-checkout/sdk/go"
            schema = checkout / "schema/extension"
            (schema / "examples/View.fixture.json").write_text('{"valid":true}\n')
            (schema / "examples/invalid/View.fixture.json").write_text('{"valid":false}\n')
            schema_capture = root / "schema-sync.json"
            remote_schema = remote / ".cache/persona-test-checkout/schema/extension"
            wire = checkout / "schema/wire"
            wire.mkdir(parents=True)
            (wire / "todo-view.schema.json").write_text('{"wire":true}\n')
            wire_capture = root / "wire-sync.json"
            remote_wire = remote / ".cache/persona-test-checkout/schema/wire"
            configuration = checkout / "schema/configuration"
            configuration.mkdir(parents=True)
            (configuration / "all-types.json").write_text('{"configuration":true}\n')
            configuration_capture = root / "configuration-sync.json"
            remote_configuration = remote / ".cache/persona-test-checkout/schema/configuration"
            # The Antigravity pane tests replay the integration's recorded wake fixtures (#11841).
            agy_fixtures = checkout / "integrations/antigravity/test/fixtures"
            agy_fixtures.mkdir(parents=True)
            (agy_fixtures / "autonomous-wake.jsonl").write_text('{"fixture":true}\n')
            agy_capture = root / "agy-fixtures-sync.json"
            remote_agy = remote / ".cache/persona-test-checkout/integrations/antigravity/test/fixtures"
            # The node's slash-command policy test reads the Claude Code plugin's copy of the policy (#21062).
            plugin_policy = "integrations/claude-code-plugin/hooks/slash-commands.ts"
            (checkout / plugin_policy).parent.mkdir(parents=True)
            (checkout / plugin_policy).write_text("export const safeSlashBuiltins = 'fixture'\n")
            shutil.copy2(ROOT / "scripts/test/test-server.sh", checkout / "scripts/test/test-server.sh")
            shutil.copy2(ROOT / "scripts/test/server_test_env.py", checkout / "scripts/test/server_test_env.py")
            # test-server.sh stages the internal/node partition runner beside server_test_env.py (#5594).
            runner_files = ("go_partitions.py", "go_test_partitioned.py")
            for name in runner_files:
                shutil.copy2(ROOT / "scripts/test" / name, checkout / "scripts/test" / name)
            remote_checkout = remote / ".cache/persona-test-checkout"
            (checkout / "scripts/persona_config.py").write_text("print('export PERSONA_HUB_SSH=fake-hub')\n")
            identity_calls = root / "identity-calls.jsonl"
            (checkout / "scripts/persona_identity.py").write_text(
                "import json,shlex,sys\n"
                f"open({str(identity_calls)!r},'a').write(json.dumps(sys.argv[1:])+'\\n')\n"
                f"root={str(profile)!r}\n"
                "print('export PERSONA_HOME='+shlex.quote(root))\n"
                "if '--prepare' in sys.argv: print('test -f \"$PERSONA_HOME/hub.json\"')\n")
            (profile / "hub.json").write_text(json.dumps({"database_url": "postgres://user:synthetic@localhost/persona"}))
            cache_capture = root / "go-cache-environment.json"
            caches = {key: str(root / key.lower()) for key in ("GOCACHE", "GOMODCACHE", "GOPATH")}

            def tool(name, body):
                path = tools / name
                path.write_text("#!" + sys.executable + "\n" + body)
                path.chmod(0o755)

            tool("ssh", "import os,subprocess,sys\n"
                 f"env=os.environ.copy(); env['HOME']={str(remote)!r}\n"
                 "command=' '.join(sys.argv[2:])\n"
                 # Map the remote toolchain directory to the synthetic tool directory, not the host's real Go.
                 f"command=command.replace('/usr/local/go/bin', {str(tools)!r})\n"
                 f"sys.exit(subprocess.run([{host_bash.bash()!r},'-c',command],env=env).returncode)\n")
            tool("rsync", "import json,os,pathlib,shutil,sys\n"
                 "args=sys.argv[1:]\n"
                 # operands are what is neither an option nor an --include / --exclude pattern
                 "operands=[a for i,a in enumerate(args) if not a.startswith('-') and (not i or args[i-1] not in ('--include','--exclude'))]\n"
                 "*sources,target=operands; target=target.split(':',1)[1]\n"
                 "destination=pathlib.Path(os.environ['HOME'])/target\n"
                 # several files into a directory: rsync a b host:dir/ keeps each name
                 "if len(sources)>1:\n"
                 " assert target.endswith('/') and destination.is_dir(), target\n"
                 " for item in map(pathlib.Path,sources): assert item.is_file(), item; shutil.copy2(item,destination/item.name)\n"
                 " sys.exit(0)\n"
                 "source=pathlib.Path(sources[0])\n"
                 "if source.is_file():\n assert destination.parent.is_dir(); shutil.copy2(source,destination)\n"
                 "else:\n"
                 " assert source.is_dir() and destination.parent.is_dir()\n"
                 " if '--delete' in sys.argv and destination.exists(): shutil.rmtree(destination)\n"
                 # a plain --exclude NAME leaves NAME out; with --include filters (apple/, docs/) the fixture copies all
                 " skip=[a for i,a in enumerate(sys.argv) if i and sys.argv[i-1]=='--exclude'] if '--include' not in sys.argv else []\n"
                 " shutil.copytree(source,destination,dirs_exist_ok=True,ignore=shutil.ignore_patterns(*skip) if skip else None)\n"
                 "if str(source)=='sdk/go':\n"
                 f" pathlib.Path({str(sdk_capture)!r}).write_text(json.dumps(sys.argv[1:]))\n"
                 "if str(source)=='schema/extension':\n"
                 f" pathlib.Path({str(schema_capture)!r}).write_text(json.dumps(sys.argv[1:]))\n"
                 "if str(source)=='schema/wire':\n"
                 f" pathlib.Path({str(wire_capture)!r}).write_text(json.dumps(sys.argv[1:]))\n"
                 "if str(source)=='schema/configuration':\n"
                 f" pathlib.Path({str(configuration_capture)!r}).write_text(json.dumps(sys.argv[1:]))\n"
                 "if str(source)=='integrations/antigravity/test/fixtures':\n"
                 f" pathlib.Path({str(agy_capture)!r}).write_text(json.dumps(sys.argv[1:]))\n")
            packages = ["github.com/example/fixture/server/internal/example",
                        "github.com/example/fixture/server/internal/node"]
            node_tests = ["TestNodeA", "TestNodeB", "TestNodeC", "ExampleNode"]
            node_listing = [*node_tests[:2], "BenchmarkNode", *node_tests[2:], "ok  fixture 0.1s"]
            tool("go", "import json,os,pathlib,sys\n"
                 "if sys.argv[1:2]==['env']:\n"
                 f" pathlib.Path({str(cache_capture)!r}).write_text(json.dumps(dict(os.environ)))\n"
                 f" print(json.dumps({caches!r})); sys.exit(0)\n"
                 "import tempfile\n"
                 "def record(**extra):\n"
                 " handle,path=tempfile.mkstemp(suffix='.json',dir=os.environ['FAKE_GO_RUNS'])\n"
                 " with os.fdopen(handle,'w') as out: json.dump({'args':sys.argv[1:],'env':dict(os.environ),**extra},out)\n"
                 "assert pathlib.Path.cwd().name=='server'\n"
                 # what go_test_partitioned.py lists to split the module and internal/node, whatever -list pattern it uses
                 f"if sys.argv[1:]==['list',{RUNNER.WHOLE_MODULE!r}]:\n"
                 f" record(); print('\\n'.join({packages!r})); sys.exit(0)\n"
                 f"if sys.argv[1:3]==['test','-list'] and sys.argv[-1]=={NODE!r}:\n"
                 f" record(); print('\\n'.join({node_listing!r})); sys.exit(0)\n"
                 "base=pathlib.Path.cwd().parent\n"
                 "sdk=base/'sdk/go'\n"
                 "assert (sdk/'go.mod').read_text()=='module example.invalid/fixture-sdk\\n'\n"
                 "assert (sdk/'wire/schema/view.schema.json').read_text()=='{\"fixture\":true}\\n'\n"
                 "assert not (sdk/'stale.go').exists()\n"
                 "schema=base/'schema/extension'\n"
                 "assert (schema/'examples/View.fixture.json').read_text()=='{\"valid\":true}\\n'\n"
                 "assert (schema/'examples/invalid/View.fixture.json').read_text()=='{\"valid\":false}\\n'\n"
                 "assert not (schema/'stale.json').exists()\n"
                 "wire=base/'schema/wire'\n"
                 "assert (wire/'todo-view.schema.json').read_text()=='{\"wire\":true}\\n'\n"
                 "assert not (wire/'stale.json').exists()\n"
                 "configuration=base/'schema/configuration'\n"
                 "assert (configuration/'all-types.json').read_text()=='{\"configuration\":true}\\n'\n"
                 "assert not (configuration/'stale.json').exists()\n"
                 "agy=base/'integrations/antigravity/test/fixtures'\n"
                 "assert (agy/'autonomous-wake.jsonl').read_text()=='{\"fixture\":true}\\n'\n"
                 "assert not (agy/'stale.jsonl').exists()\n"
                 "assert (base/'docs/guide.md').read_text()=='# Fixture guide\\n'\n"
                 "assert (base/'web/src/i18n/locales/en/fixture.json').read_text()=='{\"locale\":true}\\n'\n"
                 "assert (base/'sdk/templates/go/persona-extension.json').read_text()=='{\"template\":true}\\n'\n"
                 "assert (base/'sdk/ts/src/index.ts').read_text()=='export const fixture = true;\\n'\n"
                 "assert not (base/'sdk/ts/node_modules').exists()\n"
                 # Read from the package directory exactly as the hub's inboxBody test helper does.
                 "inbox_source=(base/'server/internal/hub/../../../scripts/mock/inbox_events.json').read_text()\n"
                 "assert (base/'scripts/deploy/db.sh').read_text()=='# synthetic db script\\n'\n"
                 "record(sdk_source=(sdk/'ext/fixture.go').read_text(),inbox_source=inbox_source)\n"
                 "sys.exit(int(os.environ.get('FAKE_GO_EXIT','0')))\n")
            environment = {
                "PATH": str(tools) + os.pathsep + os.environ["PATH"], "HOME": str(remote),
                "PERSONA_HOME": str(profile),
                "PERSONA_CONFIG": str(profile / "production-config.json"), "PERSONA_TOKEN": "synthetic-live-token",
                "PERSONA_DATABASE_URL": "postgres://example.invalid/production", "PERSONA_SOMETHING_NEW": "synthetic",
                "PERSONA_TEST_DATABASE_URL": "postgres://example.invalid/not_test",
                "CLAUDE_CONFIG_DIR": str(profile / "claude"), "CODEX_HOME": str(profile / "codex"),
                "PGDATABASE": "persona", "PGHOST": "example.invalid", "PGPASSWORD": "synthetic-live-password",
                "PGSERVICE": "live", "PGSERVICEFILE": str(profile / "service"),
                "PGPASSFILE": str(profile / "passwords"), "PGOPTIONS": "synthetic", "PG_FUTURE_SETTING": "synthetic",
            }
            # The whole module runs through the staged go_test_partitioned.py: the other packages in one go test and
            # internal/node in go_partitions.py's -run partitions (as many as this machine's CPUs give, #26368). A -run
            # passes through unchanged.
            flags = ["test", "-count=1", "-p", "1"]
            # A listing call's -list pattern is the runner's choice; compare it by its shape.
            is_listing = lambda call: call[:1] == ["list"] or call[:2] == ["test", "-list"]
            shape = lambda call: ["test", "-list", NODE] if call[:2] == ["test", "-list"] else call
            listing = [["list", RUNNER.WHOLE_MODULE], ["test", "-list", NODE]]
            whole = [[*flags, packages[0]]] + [[*flags, "-run", pattern, NODE]
                                               for pattern in PARTITIONS.patterns(
                                                   node_tests, PARTITIONS.partition_count(NODE, len(node_tests)))]
            for index, (args, expected, expected_listing, extra) in enumerate((
                ([], whole, listing, {}),
                # the slow tests run unless the caller turns them off
                (["-run", "TestFixture", "./internal/example"],
                 [[*flags, "-run", "TestFixture", "./internal/example"]], [], {"PERSONA_SLOW_TESTS": "0"}),
                ([], whole, listing, {"FAKE_GO_EXIT": "19"}),
            )):
                runs = root / f"go-runs-{index}"
                runs.mkdir()
                extra = {**extra, "FAKE_GO_RUNS": str(runs)}
                source = f"package fixture // snapshot {index}\n"
                (sdk / "ext/fixture.go").write_text(source)
                inbox_source = json.dumps({"items": [{"id": f"fixture-{index}"}]}) + "\n"
                (checkout / "scripts/mock/inbox_events.json").write_text(inbox_source)
                if index and remote_sdk.is_dir():
                    (remote_sdk / "stale.go").write_text("package stale\n")
                if index and remote_schema.is_dir():
                    (remote_schema / "stale.json").write_text("{}\n")
                if index and remote_wire.is_dir():
                    (remote_wire / "stale.json").write_text("{}\n")
                if index and remote_configuration.is_dir():
                    (remote_configuration / "stale.json").write_text("{}\n")
                if index and remote_agy.is_dir():
                    (remote_agy / "stale.jsonl").write_text("{}\n")
                with self.subTest(args=args, extra=extra):
                    result = subprocess.run([host_bash.bash(), str(checkout / "scripts/test/test-server.sh"), *args],
                                            env={**environment, **extra}, capture_output=True, text=True, timeout=30)
                    self.assertEqual(result.returncode, int(extra.get("FAKE_GO_EXIT", "0")),
                                     result.stdout + result.stderr)
                    for name in runner_files:
                        self.assertEqual((remote_checkout / name).read_bytes(),
                                         (ROOT / "scripts/test" / name).read_bytes())
                    records = [json.loads(path.read_text()) for path in runs.iterdir()]
                    tests = [record for record in records if not is_listing(record["args"])]
                    self.assertCountEqual([record["args"] for record in tests], expected)
                    self.assertCountEqual([shape(record["args"]) for record in records if is_listing(record["args"])],
                                          expected_listing)
                    for record in tests:
                        self.assertEqual(record["sdk_source"], source)
                        self.assertEqual(record["inbox_source"], inbox_source)
                    self.assertEqual(json.loads(sdk_capture.read_text()),
                                     ["-a", "--delete", "sdk/go/", "fake-hub:.cache/persona-test-checkout/sdk/go/"])
                    self.assertFalse((remote_sdk / "stale.go").exists())
                    self.assertEqual(json.loads(schema_capture.read_text()),
                                     ["-a", "--delete", "schema/extension/",
                                      "fake-hub:.cache/persona-test-checkout/schema/extension/"])
                    self.assertFalse((remote_schema / "stale.json").exists())
                    self.assertEqual(json.loads(wire_capture.read_text()),
                                     ["-a", "--delete", "schema/wire/",
                                      "fake-hub:.cache/persona-test-checkout/schema/wire/"])
                    self.assertFalse((remote_wire / "stale.json").exists())
                    self.assertEqual(json.loads(configuration_capture.read_text()),
                                     ["-a", "--delete", "schema/configuration/",
                                      "fake-hub:.cache/persona-test-checkout/schema/configuration/"])
                    self.assertFalse((remote_configuration / "stale.json").exists())
                    self.assertEqual((remote_checkout / "scripts/ci/wire_types_baseline.json").read_text(),
                                     (checkout / "scripts/ci/wire_types_baseline.json").read_text())
                    self.assertEqual(json.loads(agy_capture.read_text()),
                                     ["-a", "--delete", "integrations/antigravity/test/fixtures/",
                                      "fake-hub:.cache/persona-test-checkout/integrations/antigravity/test/fixtures/"])
                    self.assertFalse((remote_agy / "stale.jsonl").exists())
                    self.assertEqual((remote_checkout / plugin_policy).read_text(),
                                     (checkout / plugin_policy).read_text())
                    for record in records:
                        child = record["env"]
                        # the pinned Bun lives in the hub user's ~/.local/bin, which a non-interactive shell may lack (#1947)
                        self.assertIn(str(remote / ".local/bin"), child["PATH"].split(os.pathsep))
                        self.assertEqual({key for key in child if key.startswith(("PERSONA_"))},
                                         {"PERSONA_TEST_DATABASE_URL", "PERSONA_SLOW_TESTS"})
                        # the hub's whole suite includes the slow tests (testkit.Slow) by default
                        self.assertEqual(child["PERSONA_SLOW_TESTS"], extra.get("PERSONA_SLOW_TESTS", "1"))
                        self.assertEqual(urlsplit(child["PERSONA_TEST_DATABASE_URL"]).path, "/persona_test")
                        self.assertEqual(urlsplit(child["PERSONA_TEST_DATABASE_URL"]).netloc,
                                         "user:synthetic@localhost")
                        self.assertFalse(any(key.startswith("PG") for key in child))
                        self.assertEqual(child['JARVIS_TEST_DATABASE_URL'], child['PERSONA_TEST_DATABASE_URL'])
                        self.assertNotEqual(child["HOME"], str(remote))
                        self.assertFalse(Path(child["HOME"]).exists())
                        self.assertFalse(any(str(profile) in value for value in child.values()))
                    cache_env = json.loads(cache_capture.read_text())
                    self.assertFalse(any(key.startswith(("PERSONA_", "PG")) and key not in ISOLATION.TEST_SWITCHES
                                         for key in cache_env))
                    self.assertNotIn("synthetic-live-token", result.stdout + result.stderr)
                    self.assertNotIn("synthetic-live-password", result.stdout + result.stderr)
                    self.assertNotIn("postgres://", result.stdout + result.stderr)
                    # a test run resolves the hub's state directory and never prepares it (#1424): preparing creates the
                    # directory and its old-name alias
                    calls = [json.loads(line) for line in identity_calls.read_text().splitlines()]
                    self.assertTrue(calls)
                    self.assertFalse([call for call in calls if "--prepare" in call], calls)
            cache_capture.unlink(missing_ok=True)
            # The runs below must stop before Go: any go call would leave a record here.
            blocked = root / "go-runs-blocked"
            blocked.mkdir()
            environment["FAKE_GO_RUNS"] = str(blocked)
            # A missing local fixture must stop staging, even if the remote has an older copy.
            (checkout / "scripts/mock/inbox_events.json").unlink()
            result = subprocess.run([host_bash.bash(), str(checkout / "scripts/test/test-server.sh")], env=environment,
                                    capture_output=True, text=True, timeout=30)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(any(blocked.iterdir()))
            self.assertFalse(cache_capture.exists())
            (checkout / "scripts/mock/inbox_events.json").write_text(inbox_source)
            for source in (
                "postgres://user:synthetic@localhost/custom",
                "postgres://user:synthetic@localhost/persona?dbname=persona",
                "postgres://user:synthetic@localhost/persona?database=persona",
                "postgres://user:synthetic@localhost/persona?db%6Eame=persona",
                "postgres://user:synthetic@localhost/persona?dbname=persona_test&db%6Eame=persona",
                "postgres://user:synthetic@localhost/persona?service=live",
                "postgres://user:synthetic@localhost/persona?servicefile=/synthetic/config",
                "postgres://user:synthetic@localhost/persona?sslmode=%xx",
            ):
                with self.subTest(source=source):
                    (profile / "hub.json").write_text(json.dumps({"database_url": source}))
                    result = subprocess.run([host_bash.bash(), str(checkout / "scripts/test/test-server.sh")], env=environment,
                                            capture_output=True, text=True, timeout=30)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertFalse(any(blocked.iterdir()))
                    self.assertFalse(cache_capture.exists())
                    self.assertNotIn("postgres://", result.stdout + result.stderr)
                    self.assertNotIn("synthetic-live-password", result.stdout + result.stderr)
            (profile / "hub.json").unlink()
            result = subprocess.run([host_bash.bash(), str(checkout / "scripts/test/test-server.sh")], env=environment,
                                    capture_output=True, text=True, timeout=30)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(any(blocked.iterdir()))


class FakeManagedProcess:
    """A Popen stand-in for run_managed_command's wait/poll loop."""

    def __init__(self, returncode, pid=43210):
        self.returncode = returncode
        self.pid = pid

    def poll(self):
        return self.returncode

    def wait(self, timeout=None):
        return self.returncode


# Synthetic go -> compile process tree for the signal-reaping test. The driver stands in for the wrapped `go`
# command (the launcher starts it in a new session); it spawns a `python3 -c` grandchild standing in for the
# compile worker, which writes its pid/pgid and a ready marker and sleeps in short increments.
SYNTH_GRANDCHILD_CODE = """\
import json, os, time
marker = os.environ["REAP_TEST_MARKER_DIR"]
with open(os.path.join(marker, "grandchild.json"), "w") as handle:
    json.dump({"pid": os.getpid(), "pgid": os.getpgid(os.getpid())}, handle)
with open(os.path.join(marker, "grandchild-ready"), "w") as handle:
    handle.write("ready")
deadline = time.monotonic() + 120
while time.monotonic() < deadline:
    time.sleep(0.05)
"""

# Late-orphan variant: the grandchild ignores SIGTERM after signalling ready, so the wrapper's group reap must
# wait for the whole group and escalate to SIGKILL even though the direct driver (`go` stand-in) exits first.
SYNTH_GRANDCHILD_IGNORE_TERM_CODE = """\
import json, os, signal, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
marker = os.environ["REAP_TEST_MARKER_DIR"]
with open(os.path.join(marker, "grandchild.json"), "w") as handle:
    json.dump({"pid": os.getpid(), "pgid": os.getpgid(os.getpid())}, handle)
with open(os.path.join(marker, "grandchild-ready"), "w") as handle:
    handle.write("ready")
deadline = time.monotonic() + 120
while time.monotonic() < deadline:
    time.sleep(0.05)
"""

SYNTH_DRIVER_SOURCE = """\
import json, os, subprocess, sys
marker = os.environ["REAP_TEST_MARKER_DIR"]
os.makedirs(marker, exist_ok=True)
with open(os.path.join(marker, "tree.json"), "w") as handle:
    json.dump({"driver_pid": os.getpid(), "driver_pgid": os.getpgid(os.getpid()),
               "home": os.environ.get("HOME")}, handle)
child = subprocess.Popen([sys.executable, "-c", os.environ["REAP_TEST_GRANDCHILD_CODE"]])
with open(os.path.join(marker, "grandchild.pid"), "w") as handle:
    handle.write(str(child.pid))
try:
    child.wait()
except BaseException:
    pass
"""


def wait_for_file(path, timeout=10.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if path.exists():
            return True
        time.sleep(0.02)
    return False


def pid_is_gone(pid):
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return True
    except PermissionError:
        return False
    return False


def wait_pid_gone(pid, timeout=10.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if pid_is_gone(pid):
            return True
        time.sleep(0.05)
    return False


class ServerTestEnvProcessGroupTests(unittest.TestCase):
    def test_managed_command_returns_the_child_code_and_restores_signal_handlers(self):
        previous_term = signal.getsignal(signal.SIGTERM)
        previous_int = signal.getsignal(signal.SIGINT)
        try:
            code = ISOLATION.run_managed_command(
                [sys.executable, "-c", "import sys; sys.exit(7)"], dict(os.environ))
            self.assertEqual(code, 7)
            self.assertEqual(signal.getsignal(signal.SIGTERM), previous_term)
            self.assertEqual(signal.getsignal(signal.SIGINT), previous_int)
        finally:
            signal.signal(signal.SIGTERM, previous_term)
            signal.signal(signal.SIGINT, previous_int)

    def test_sigterm_to_the_launcher_reaps_the_go_tree_and_removes_the_pst_sandbox(self):
        # End-to-end through the real server_test_env.py CLI with a fake `go env` shim and a synthetic
        # go -> compile tree. Sending SIGTERM to the launcher must forward it to the child group, reap both
        # generations, and let TemporaryDirectory remove the pst-* sandbox before the launcher exits.
        if os.name != "posix":
            self.skipTest("process-group signal forwarding is POSIX-only")
        with tempfile.TemporaryDirectory(prefix="server-env-reap-") as directory:
            root = Path(directory).resolve()
            tools = root / "tools"
            tools.mkdir()
            marker = root / "markers"
            marker.mkdir()
            config = root / "hub.json"
            config.write_text(json.dumps(
                {"database_url": "postgres://user:synthetic@localhost:5432/persona?sslmode=disable"}))
            caches = {key: str(root / key.lower()) for key in ("GOCACHE", "GOMODCACHE", "GOPATH")}
            for cache in caches.values():
                Path(cache).mkdir()
            # The launcher's preparation call is `go env -json ...`; answer with synthetic cache locations so no
            # real Go toolchain is invoked.
            go_shim = tools / "go"
            go_shim.write_text("#!" + sys.executable + "\nimport json\n"
                               f"print(json.dumps({caches!r}))\n")
            go_shim.chmod(0o755)
            driver = root / "tree_driver.py"
            driver.write_text(SYNTH_DRIVER_SOURCE)
            env = dict(os.environ)
            env["PATH"] = str(tools) + os.pathsep + env.get("PATH", "")
            env["REAP_TEST_MARKER_DIR"] = str(marker)
            env["REAP_TEST_GRANDCHILD_CODE"] = SYNTH_GRANDCHILD_CODE
            wrapper = subprocess.Popen(
                [sys.executable, str(ROOT / "scripts/test/server_test_env.py"),
                 "--database-file", str(config), "--", sys.executable, str(driver)],
                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            try:
                self.assertTrue(wait_for_file(marker / "grandchild-ready", timeout=15),
                                "synthetic go -> compile tree did not start")
                tree = json.loads((marker / "tree.json").read_text())
                grandchild = json.loads((marker / "grandchild.json").read_text())
                sandbox = Path(tree["home"])
                self.assertTrue(sandbox.name.startswith("pst-"))
                self.assertTrue(sandbox.is_dir())
                self.assertEqual(tree["driver_pgid"], tree["driver_pid"],
                                 "the wrapped command starts in its own session/group")
                self.assertEqual(grandchild["pgid"], tree["driver_pid"],
                                 "the compile stand-in inherits the wrapped command's group")
                wrapper.send_signal(signal.SIGTERM)
                try:
                    _stdout, stderr = wrapper.communicate(timeout=20)
                except subprocess.TimeoutExpired:
                    wrapper.kill()
                    _stdout, stderr = wrapper.communicate()
                    self.fail("the launcher did not exit after SIGTERM:\n" + stderr)
                self.assertNotEqual(wrapper.returncode, 0,
                                    f"launcher exited {wrapper.returncode}; stderr: {stderr}")
                self.assertTrue(wait_pid_gone(tree["driver_pid"], 10),
                                "the synthetic go driver survived SIGTERM")
                self.assertTrue(wait_pid_gone(grandchild["pid"], 10),
                                "the synthetic compile grandchild survived SIGTERM")
                self.assertFalse(sandbox.exists(),
                                 f"the pst-* sandbox was not removed after SIGTERM: {sandbox}")
                self.assertNotIn(sandbox.name, {path.name for path in Path("/tmp").glob("pst-*")})
                self.assertNotIn("postgres://", stderr)
            finally:
                if wrapper.poll() is None:
                    wrapper.kill()
                    wrapper.wait()

    def test_reap_child_group_kills_a_grandchild_that_outlives_the_direct_child(self):
        # Regression for the launcher's own reaper (fast in-process, short grace): the direct driver
        # dies on SIGTERM while the grandchild ignores it; reap_child_group must escalate to SIGKILL the group.
        if os.name != "posix":
            self.skipTest("process-group reaping is POSIX-only")
        with tempfile.TemporaryDirectory(prefix="server-env-late-orphan-") as directory:
            root = Path(directory)
            marker = root / "markers"
            marker.mkdir()
            driver = root / "tree_driver.py"
            driver.write_text(SYNTH_DRIVER_SOURCE)
            env = dict(os.environ, REAP_TEST_MARKER_DIR=str(marker),
                       REAP_TEST_GRANDCHILD_CODE=SYNTH_GRANDCHILD_IGNORE_TERM_CODE)
            process = subprocess.Popen([sys.executable, str(driver)], env=env,
                                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                       start_new_session=True)
            try:
                self.assertTrue(wait_for_file(marker / "grandchild-ready", timeout=15))
                tree = json.loads((marker / "tree.json").read_text())
                grandchild = json.loads((marker / "grandchild.json").read_text())
                self.assertEqual(tree["driver_pgid"], tree["driver_pid"])
                self.assertEqual(grandchild["pgid"], tree["driver_pid"])
                code = ISOLATION.reap_child_group(process, process.pid, grace=0.5)
                self.assertEqual(code, -signal.SIGTERM)
                self.assertTrue(wait_pid_gone(tree["driver_pid"]))
                self.assertTrue(wait_pid_gone(grandchild["pid"]),
                                "the SIGTERM-ignoring compile stand-in must be SIGKILLed with the group")
                self.assertFalse(ISOLATION.group_has_members(tree["driver_pid"]))
            finally:
                if process.poll() is None:
                    ISOLATION.reap_child_group(process, process.pid, grace=0.5)

    def test_sigterm_to_launcher_with_term_ignoring_grandchild_reaps_group_and_removes_sandbox(self):
        # End-to-end regression through the real CLI with the production 5s grace: the managed driver
        # (`go` stand-in) dies on SIGTERM first while its compile stand-in ignores TERM. The launcher must still
        # SIGKILL the whole group, wait for it to empty, and only then leave the TemporaryDirectory context, so the
        # pst-* sandbox is deleted with no live descendant referencing it.
        if os.name != "posix":
            self.skipTest("process-group signal forwarding is POSIX-only")
        with tempfile.TemporaryDirectory(prefix="server-env-late-e2e-") as directory:
            root = Path(directory).resolve()
            tools = root / "tools"
            tools.mkdir()
            marker = root / "markers"
            marker.mkdir()
            config = root / "hub.json"
            config.write_text(json.dumps(
                {"database_url": "postgres://user:synthetic@localhost:5432/persona?sslmode=disable"}))
            caches = {key: str(root / key.lower()) for key in ("GOCACHE", "GOMODCACHE", "GOPATH")}
            for cache in caches.values():
                Path(cache).mkdir()
            go_shim = tools / "go"
            go_shim.write_text("#!" + sys.executable + "\nimport json\n"
                               f"print(json.dumps({caches!r}))\n")
            go_shim.chmod(0o755)
            driver = root / "tree_driver.py"
            driver.write_text(SYNTH_DRIVER_SOURCE)
            env = dict(os.environ)
            env["PATH"] = str(tools) + os.pathsep + env.get("PATH", "")
            env["REAP_TEST_MARKER_DIR"] = str(marker)
            env["REAP_TEST_GRANDCHILD_CODE"] = SYNTH_GRANDCHILD_IGNORE_TERM_CODE
            wrapper = subprocess.Popen(
                [sys.executable, str(ROOT / "scripts/test/server_test_env.py"),
                 "--database-file", str(config), "--", sys.executable, str(driver)],
                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            try:
                self.assertTrue(wait_for_file(marker / "grandchild-ready", timeout=15),
                                "synthetic go -> compile tree did not start")
                tree = json.loads((marker / "tree.json").read_text())
                grandchild = json.loads((marker / "grandchild.json").read_text())
                sandbox = Path(tree["home"])
                self.assertTrue(sandbox.name.startswith("pst-"))
                wrapper.send_signal(signal.SIGTERM)
                try:
                    _stdout, stderr = wrapper.communicate(timeout=30)
                except subprocess.TimeoutExpired:
                    wrapper.kill()
                    _stdout, stderr = wrapper.communicate()
                    self.fail("the launcher did not exit after SIGTERM:\n" + stderr)
                self.assertNotEqual(wrapper.returncode, 0,
                                    f"launcher exited {wrapper.returncode}; stderr: {stderr}")
                self.assertTrue(wait_pid_gone(tree["driver_pid"], 10))
                self.assertTrue(wait_pid_gone(grandchild["pid"], 10),
                                "the late SIGTERM-ignoring grandchild survived the launcher's group reap")
                self.assertFalse(sandbox.exists(),
                                 f"the pst-* sandbox was not removed after the whole group was reaped: {sandbox}")
                self.assertNotIn(sandbox.name, {path.name for path in Path("/tmp").glob("pst-*")})
            finally:
                if wrapper.poll() is None:
                    wrapper.kill()
                    wrapper.wait()


if __name__ == "__main__":
    unittest.main()
