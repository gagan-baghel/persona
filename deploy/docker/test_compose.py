from pathlib import Path
import re
import unittest


DOCKER = Path(__file__).resolve().parent
COMPOSE = DOCKER / "compose.yaml"
APPARMOR = DOCKER / "compose.apparmor.yaml"


def _strip_comment(line):
    in_single = False
    in_double = False
    for index, ch in enumerate(line):
        if ch == "'" and not in_double:
            in_single = not in_single
        elif ch == '"' and not in_single:
            in_double = not in_double
        elif ch == "#" and not in_single and not in_double:
            if index == 0 or line[index - 1].isspace():
                return line[:index]
    return line


def _parse_security_opts(text):
    """Extract effective security_opt entries per service from compose.yaml / compose.apparmor.yaml.

    Handles top-level extension anchors (`x-*: &anchor`) merged into a service via `<<: *anchor`.
    """
    anchors = {}
    services = {}
    section = None  # ("anchor", name) | ("service", name) | None
    in_services = False
    in_security_opt = False
    security_indent = 0
    service_merges = {}

    for raw in text.splitlines():
        line = _strip_comment(raw).rstrip()
        if not line.strip():
            continue
        indent = len(line) - len(line.lstrip(" "))
        stripped = line.lstrip(" ")

        if indent == 0:
            in_security_opt = False
            in_services = stripped == "services:"
            match = re.match(r"^(x-[A-Za-z0-9_-]+):\s*&([A-Za-z0-9_-]+)\s*$", stripped)
            if match:
                anchor_name = match.group(2)
                anchors.setdefault(anchor_name, [])
                section = ("anchor", anchor_name)
            else:
                section = None
            continue

        if in_services and indent == 2 and stripped.endswith(":"):
            service_name = stripped[:-1].strip()
            services.setdefault(service_name, [])
            service_merges.setdefault(service_name, [])
            section = ("service", service_name)
            in_security_opt = False
            continue

        if section is None:
            continue

        kind, name = section
        target_indent = 2 if kind == "anchor" else 4

        if in_security_opt:
            if indent > security_indent and stripped.startswith("- "):
                value = stripped[2:].strip().strip("'\"")
                if kind == "anchor":
                    anchors[name].append(value)
                else:
                    services[name].append(value)
                continue
            in_security_opt = False

        if indent == target_indent:
            if stripped == "security_opt:":
                in_security_opt = True
                security_indent = indent
                continue
            if kind == "service":
                merge = re.match(r"^<<:\s*\*([A-Za-z0-9_-]+)\s*$", stripped)
                if merge:
                    service_merges[name].append(merge.group(1))

    resolved = {}
    for service_name, direct_opts in services.items():
        merged = []
        for anchor_name in service_merges.get(service_name, ()):
            merged.extend(anchors.get(anchor_name, ()))
        merged.extend(direct_opts)
        resolved[service_name] = merged
    return resolved


class ComposeSecurityOptTests(unittest.TestCase):
    def test_manager_and_apparmor_services_have_extension_sandbox_security_opts(self):
        compose_opts = _parse_security_opts(COMPOSE.read_text(encoding="utf-8"))
        apparmor_opts = _parse_security_opts(APPARMOR.read_text(encoding="utf-8"))

        self.assertIn("manager", compose_opts)
        self.assertTrue((DOCKER / "extension-seccomp.json").is_file())

        expected_extension_services = {"hub-blue", "hub-green", "manager"}
        self.assertEqual(set(apparmor_opts), expected_extension_services)

        for service in sorted(expected_extension_services):
            with self.subTest(service=service):
                opts = compose_opts.get(service, [])
                self.assertIn("no-new-privileges:true", opts)
                self.assertIn("seccomp=./extension-seccomp.json", opts)

        # Edge fronts TCP traffic only and must not receive the wider extension seccomp profile.
        self.assertIn("no-new-privileges:true", compose_opts.get("edge", []))
        self.assertNotIn("seccomp=./extension-seccomp.json", compose_opts.get("edge", []))


if __name__ == "__main__":
    unittest.main()
