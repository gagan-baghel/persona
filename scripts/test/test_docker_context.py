"""What the hub image's build reads from outside its stage's own folder reaches it: the Dockerfile copies it into that
stage and .dockerignore lets it into the context (#9626). Every integrations/<dir> that server/internal/runtimepkg embeds
(its Packages and Assets, read by `go generate` in the build stage), and every file the web app imports from outside
web/ (read by tsc -b and vite in the web stage). A missing line broke only the image build, after the change merged:
the runtimepkg package added for the Claude Code plugin, the desktop bridge's types, and four times before (#5197)."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
RUNTIMEPKG = ROOT / "server/internal/runtimepkg/runtimepkg.go"
WEB = ROOT / "web"
# import x from "…", import "…", import("…"), export … from "…": the specifier up to a query (?raw)
IMPORT = re.compile(r"""(?<!['"`])(?:\bfrom\s+|\bimport\s*\(\s*|\bimport\s+)["'](\.\.?/[^"'?]+)""")
TYPE_REFERENCE = re.compile(r'''<reference\s+path\s*=\s*["']([^"']+)["']''')


def map_block(source, name):
    """The body of `var <name> = map[string][]string{ ... }`."""
    match = re.search(r"^var " + name + r" = map\[string\]\[\]string\{\n(.*?)^\}", source, re.M | re.S)
    if not match:
        raise AssertionError("runtimepkg.go has no " + name + " map")
    return match.group(1)


def runtimepkg_paths():
    """integrations/<dir>/ for every top-level directory runtimepkg's Packages and Assets patterns read."""
    source = RUNTIMEPKG.read_text()
    dirs = set()
    for name in ("Packages", "Assets"):
        body = re.sub(r"//[^\n]*", "", map_block(source, name))
        for pattern in re.findall(r'"([^"]+)"', body):
            if "/" in pattern:  # a pattern is <dir>/<path>; the map's keys (package names) have no slash
                dirs.add("integrations/" + pattern.split("/", 1)[0] + "/")
    return dirs


def web_outside_paths():
    """Repo-relative paths the web app's sources import or reference from outside web/."""
    paths = set()
    for source in (WEB / "src").rglob("*"):
        if source.suffix not in (".ts", ".tsx", ".mts", ".d.ts") or "node_modules" in source.parts:
            continue
        text = source.read_text(errors="replace")
        for specifier in IMPORT.findall(text) + TYPE_REFERENCE.findall(text):
            target = (source.parent / specifier).resolve()
            # TypeScript permits importing a `foo.d.ts` declaration as `foo`.
            if target.suffix == "" and target.with_suffix(".d.ts").is_file():
                target = target.with_suffix(".d.ts")
            if not target.is_relative_to(WEB):
                paths.add(target.relative_to(ROOT).as_posix())
    return paths


def stage_text(name):
    """The Dockerfile stage `name`, from after its FROM up to the next FROM, with continued lines joined."""
    stages = re.split(r"(?m)^FROM ", (ROOT / "Dockerfile").read_text().replace("\\\n", " "))
    stage = next((s for s in stages if re.match(r"\S+(?: \S+)* AS " + name + r"\n", s)), None)
    if stage is None:
        raise AssertionError("the Dockerfile has no stage " + name)
    return stage


def stage_copies(name, before=None):
    """The repo paths `COPY <path> /src/<path>` brings into the Dockerfile stage `name`."""
    text = stage_text(name)
    if before:
        text = text[:text.index(before)]
    return re.findall(r"(?m)^COPY (\S+) /src/(\S+)$", text)


def covered(path, prefixes):
    """Whether one of `prefixes` (a folder ending in / or a file) holds `path`."""
    return any(path == p or path.startswith(p if p.endswith("/") else p + "/") for p in prefixes)


class DockerContextTests(unittest.TestCase):
    def setUp(self):
        self.let_in = [line[1:] for line in (ROOT / ".dockerignore").read_text().splitlines() if line.startswith("!")]

    def assert_reaches(self, paths, stage, before=None):
        copies = stage_copies(stage, before)
        for source, destination in copies:
            self.assertEqual(source, destination, "COPY keeps the repo path under /src")
        for path in sorted(paths):
            with self.subTest(path=path, stage=stage):
                self.assertTrue((ROOT / path).exists(), path)
                self.assertTrue(covered(path, [s for s, _ in copies]), path + " is not copied into the " + stage + " stage")
                self.assertTrue(covered(path, self.let_in), path + " is not let in by .dockerignore")

    def test_finds_what_it_checks(self):
        self.assertIn("integrations/runtime-sdk/", runtimepkg_paths())
        self.assertIn("integrations/claude-code-plugin/", runtimepkg_paths())
        self.assertIn("spec/desktop-bridge.d.ts", web_outside_paths())

    def test_runtimepkg_sources_reach_the_build_stage(self):
        self.assert_reaches(runtimepkg_paths(), "build")

    def test_local_replacements_reach_both_stages_before_go_resolves_modules(self):
        # Both single-line replacements and entries inside replace (...) use =>.
        server = ROOT / "server"
        manifest = re.sub(r"//[^\n]*", "", (server / "go.mod").read_text())
        targets = re.findall(r'=>\s*"?(\.{1,2}/[^"\s]+)', manifest)
        modules = {(server / target).resolve().relative_to(ROOT).as_posix() + "/" for target in targets}
        self.assertTrue(modules)
        for module in modules:
            self.assertTrue((ROOT / module / "go.mod").is_file(), module)
        self.assert_reaches(modules, "web", before="RUN npm run pake:build")
        self.assert_reaches(modules, "build", before="RUN go mod download")

    def test_web_imports_from_outside_web_reach_the_web_stage(self):
        self.assert_reaches(web_outside_paths(), "web")

    def test_build_limits_are_optional_build_args(self):
        """Builds on small machines pass these with --build-arg instead of patching the Dockerfile; each is empty by
        default (an empty value is the same as unset to Go and Node) and reaches the stage's environment."""
        for stage, names in (("go-toolchain", ("GOFLAGS", "GOMAXPROCS", "GOMEMLIMIT")),
                             ("web", ("NODE_OPTIONS", "UV_THREADPOOL_SIZE"))):
            text = stage_text(stage)
            for name in names:
                with self.subTest(stage=stage, arg=name):
                    self.assertRegex(text, r"(?m)^ARG " + name + r"=$")
                    self.assertRegex(text, r"(?m)^ENV .*\b" + name + r"=\$\{" + name + r"\}")
        self.assertRegex((ROOT / "Dockerfile").read_text(), r"(?m)^FROM go-toolchain AS build$")

    def test_dockerfile_bundles_persona_node_with_version_sidecar(self):
        """Images built without UPDATE_URL bundle persona-node alongside personad with matching .version sidecars."""
        build = stage_text("build")
        self.assertIn("./cmd/persona-node", build)
        self.assertIn("persona-node-${os}-${arch}${ext}.version", build)
        dockerfile = (ROOT / "Dockerfile").read_text()
        self.assertIn("/opt/persona/nodes/persona-node-linux-$TARGETARCH", dockerfile)
        self.assertIn("/opt/persona/nodes/persona-node-linux-$TARGETARCH.version", dockerfile)


if __name__ == "__main__":
    unittest.main()
