"""Stop a mock server that a test started, with everything it started, and remove its temporary log.

On Windows the process that subprocess.Popen returns for `python3` or sys.executable is often a launcher (a venv's
python.exe, a uv or pyenv-win shim) whose child is the interpreter running the mock. terminate() and kill() end only
the launcher, and whether the child ends with it depends on the launcher: one that does not leaves the mock serving,
holding its port and its log (#32412). taskkill /T ends the whole tree, as scripts/ci/run.py's terminate() does. On
POSIX the interpreter is the process itself, so terminate() (SIGTERM, which the mocks handle) and kill() after the
timeout stay as they were.
"""
import os
import subprocess
import time

WINDOWS = os.name == "nt"


def stop(process, timeout=5):
    """End the process, and on Windows the processes it started, then reap it; kill it if it outlives the timeout."""
    if WINDOWS:
        if process.poll() is None:
            subprocess.run(["taskkill", "/T", "/F", "/PID", str(process.pid)], capture_output=True, check=False)
    else:
        process.terminate()
    try:
        process.wait(timeout=timeout)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait(timeout=timeout)


def remove_log(path, timeout=5):
    """Remove a log created with delete=False once the mock that wrote it has stopped.

    Windows refuses to delete a file that a process still has open, and an interpreter that taskkill just ended can
    hold its handle for a moment after its launcher has been reaped, so retry until the timeout. A log still held then
    is left in the temporary directory rather than failing the test."""
    deadline = time.monotonic() + timeout
    while True:
        try:
            os.unlink(path)
            return
        except FileNotFoundError:
            return
        except PermissionError:
            if time.monotonic() >= deadline:
                return
            time.sleep(0.05)
