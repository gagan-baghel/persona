#!/usr/bin/env python3
"""The bash that repository scripts and their tests start (#32453).

macOS and Linux run plain `bash`, exactly as before. On Windows a bare `bash` is WSL's launcher: `CreateProcess` looks in
the system directory before PATH, and outside Git Bash PATH itself lists `System32` before Git, so `shutil.which` finds
`System32\\bash.exe` too. The command then runs inside a WSL distro, against that Linux machine's files, tools and
services. So on Windows it is Git for Windows' `bin\\bash.exe` (it sets up the MSYS tools the scripts use), chosen as the
Android build's `NativeHost.bash()` chooses it (#32380): `PERSONA_BASH` when set, else the one installed with the first
`git.exe` on PATH, else the default install directory. When there is none it raises `BashNotFound`, never falls back to
a bare `bash`.

    import host_bash
    subprocess.run([host_bash.bash(), "-c", script])        # "bash" on macOS and Linux, found on the command's PATH
    subprocess.run([host_bash.bash_path(), script], env={"PATH": stubs})  # absolute: the PATH it runs with has no bash

`scripts/test/test_host_bash.py` holds the choice and rejects a new bare `bash` start under `scripts/`.
"""
import functools
import os
import shutil

WINDOWS = os.name == "nt"
INSTALL_HINT = ("Windows runs the repository's bash scripts in Git Bash, never WSL's bash.exe: install Git for Windows, "
                "or set PERSONA_BASH to its bin\\bash.exe (docs/lessons/windows.md)")


class BashNotFound(RuntimeError):
    """Windows without Git Bash, or a PERSONA_BASH that names no file."""


def find_bash(environ=None, windows=WINDOWS):
    """The bash to start for this environment: "bash" off Windows; Git Bash's absolute path on Windows."""
    if not windows:
        return "bash"
    # Windows names variables without regard to case (Path, ProgramFiles); a plain dict given here does not.
    environment = {key.upper(): value for key, value in (os.environ if environ is None else environ).items()}
    configured = environment.get("PERSONA_BASH", "").strip()
    if configured:
        if not os.path.isfile(configured):
            raise BashNotFound("PERSONA_BASH is '%s', which is not a file" % configured)
        return os.path.abspath(configured)
    candidates = []
    for entry in environment.get("PATH", "").split(";"):
        entry = entry.strip().strip('"')
        if entry and os.path.isfile(os.path.join(entry, "git.exe")):
            # Git for Windows keeps git.exe in cmd\, bin\ or mingw64\bin\ and bash.exe in bin\ of the same install.
            directory = entry
            for _ in range(3):
                candidates.append(os.path.join(directory, "bin", "bash.exe"))
                directory = os.path.dirname(directory)
            break
    for variable in ("PROGRAMW6432", "PROGRAMFILES"):
        if environment.get(variable):
            candidates.append(os.path.join(environment[variable], "Git", "bin", "bash.exe"))
    for candidate in candidates:
        if os.path.isfile(candidate):
            return os.path.abspath(candidate)
    raise BashNotFound(INSTALL_HINT)


@functools.lru_cache(maxsize=None)
def bash():
    """find_bash() for this process: the program to start. Raises BashNotFound on Windows without Git Bash."""
    return find_bash()


def bash_path():
    """bash() as an absolute path, for a command whose PATH may not hold bash: shutil.which's on macOS and Linux (None
    when PATH has none, as before), Git Bash's on Windows (raises BashNotFound when there is none)."""
    return bash() if WINDOWS else shutil.which("bash")


def available():
    """Whether there is a bash to start: on Windows Git Bash, elsewhere a bash on PATH."""
    try:
        return bash_path() is not None
    except BashNotFound:
        return False


# Look once while the process still has its own environment: a test that later clears os.environ would otherwise
# leave Windows with no PATH or Program Files to look in. A failure is raised again where bash is started.
try:
    bash()
except BashNotFound:
    pass
