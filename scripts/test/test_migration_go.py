"""Migration fixtures select module Go before locking their isolated build to local."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import fake_exe
from migration_go import fixture_toolchain, server_imports


class MigrationGoTests(unittest.TestCase):
    def test_old_system_go_selects_new_module_compiler_with_isolated_home(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            home, cache, server, selected = [base / name for name in ('home', 'cache', 'server', 'selected')]
            for path in (home, cache, server, selected / 'bin'):
                path.mkdir(parents=True)
            module = server / 'go.mod'
            original = 'module example.invalid/fixture\n\ngo 1.27.1\ntoolchain go1.27.2\n'
            module.write_text(original)
            bootstrap = fake_exe.write(base / 'old-go', fake_exe.PYTHON +
                'import json,os,pathlib,sys\n'
                'assert os.environ["GOENV"] == "off"\n'
                'assert "PERSONA_TOKEN" not in os.environ\n'
                'if sys.argv[1:] == ["env", "GOMODCACHE"]:\n'
                ' assert os.environ["GOTOOLCHAIN"] == "local"\n'
                f' print({str(cache)!r})\n'
                'else:\n'
                ' assert sys.argv[1:] == ["env", "-json", "GOROOT"]\n'
                ' assert os.environ["GOTOOLCHAIN"] == "auto"\n'
                # The same directory: getcwd reports it resolved (on macOS /var links to /private/var).
                f' assert pathlib.Path.cwd().samefile({str(server)!r})\n'
                f' assert os.environ["HOME"] == {str(home)!r}\n'
                f' assert os.environ["GOMODCACHE"] == {str(cache)!r}\n'
                ' assert "go 1.27.1" in pathlib.Path("go.mod").read_text()\n'
                f' print(json.dumps({{"GOROOT": {str(selected)!r}}}))\n')
            compiler = fake_exe.write(selected / 'bin/go', fake_exe.PYTHON +
                'import json,os,sys\n'
                'assert sys.argv[1:] == ["mod", "edit", "-json"]\n'
                'assert os.environ["GOTOOLCHAIN"] == "local"\n'
                f'assert os.environ["HOME"] == {str(home)!r}\n'
                'print(json.dumps({"Go":"1.27.1", "Toolchain":"go1.27.2"}))\n')
            isolated = {'HOME': str(home), 'PATH': os.environ['PATH'], 'GOENV': 'off',
                        'GOTOOLCHAIN': 'local', 'GOPATH': str(home / 'go')}
            with patch.dict(os.environ, {'PERSONA_TOKEN': 'synthetic-not-for-compiler'}):
                go, directives = fixture_toolchain(str(bootstrap), server, isolated)
            self.assertEqual(go, str(compiler))
            self.assertEqual(directives, 'go 1.27.1\ntoolchain go1.27.2\n')
            self.assertEqual(module.read_text(), original)
            self.assertEqual(isolated['GOTOOLCHAIN'], 'local')

    def test_failed_selection_does_not_fall_back_to_system_compiler(self):
        with tempfile.TemporaryDirectory() as directory:
            bootstrap = fake_exe.write(Path(directory) / 'go', fake_exe.PYTHON + 'import sys\n'
                                       'if sys.argv[1:] == ["env", "GOMODCACHE"]: '
                                       f'print({str(Path(directory) / "unused-cache")!r})\n'
                                       'else: sys.exit(19)\n')
            with self.assertRaises(subprocess.CalledProcessError) as error:
                fixture_toolchain(str(bootstrap), Path(directory),
                                  {'HOME': directory, 'GOENV': 'off'})
            self.assertEqual(error.exception.returncode, 19)


class ServerImportsTests(unittest.TestCase):
    def write(self, root, rel, text):
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        return path

    def test_follows_imports_through_packages_and_reads_only_import_declarations(self):
        with tempfile.TemporaryDirectory() as directory:
            server = Path(directory) / 'server'
            mod = 'github.com/nwverse/persona/server/internal/'
            entry = self.write(server, 'internal/identity/paths.go',
                               f'package identity\n\nimport (\n\t"os"\n\t"{mod}a" // the first hop\n)\n')
            self.write(server, 'internal/a/a.go', f'package a\n\nimport x "{mod}b"\n\nvar _ = x.B\n')
            self.write(server, 'internal/b/b.go',
                       f'package b\n\nimport (\n\t"{mod}c"\n\t"github.com/nwverse/persona/sdk/go/sdk"\n)\n\n'
                       f'const B = "{mod}notapackage" // a string, not an import\n')
            self.write(server, 'internal/b/b_test.go', f'package b\n\nimport "{mod}d"\n')
            self.write(server, 'internal/c/c.go', f'package c\n\nimport "{mod}a"\n')
            self.write(server, 'internal/d/d.go', 'package d\n')
            self.assertEqual(server_imports(server, [entry]), ['internal/a', 'internal/b', 'internal/c'])

    def test_an_import_with_no_package_directory_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            server = Path(directory) / 'server'
            entry = self.write(server, 'main.go',
                               'package main\n\nimport "github.com/nwverse/persona/server/internal/gone"\n')
            with self.assertRaises(ValueError):
                server_imports(server, [entry])


if __name__ == '__main__':
    unittest.main()
