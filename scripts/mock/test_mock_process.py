"""mock_process.stop ends a mock and, on Windows, the interpreter a launcher started for it; remove_log cleans up (#32412)."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import mock_process  # noqa: E402

# A stand-in for a launcher that does not end its child when it is ended itself: it starts a second interpreter,
# writes that child's pid where the test can read it, and waits for it, as a venv's or a shim's python.exe does.
LAUNCHER = """
import subprocess, sys, time
child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(120)"])
with open(sys.argv[1], "w") as f:
    f.write(str(child.pid))
child.wait()
"""


def running(pid):
    """Whether the Windows process pid is still running, without signalling it (os.kill would end it there)."""
    import ctypes
    from ctypes import wintypes
    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel32.OpenProcess.restype = wintypes.HANDLE
    handle = kernel32.OpenProcess(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
    if not handle:
        return False
    try:
        code = wintypes.DWORD()
        if not kernel32.GetExitCodeProcess(handle, ctypes.byref(code)):
            return False
        return code.value == 259  # STILL_ACTIVE
    finally:
        kernel32.CloseHandle(handle)


class StopTests(unittest.TestCase):
    def test_stop_ends_a_running_process_and_reaps_it(self):
        process = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(120)"])
        mock_process.stop(process)
        self.assertIsNotNone(process.returncode)

    def test_stop_after_the_process_exited_is_harmless(self):
        process = subprocess.Popen([sys.executable, "-c", "pass"])
        process.wait(timeout=30)
        mock_process.stop(process)
        self.assertEqual(process.returncode, 0)

    @unittest.skipUnless(mock_process.WINDOWS, "a POSIX interpreter runs in the process Popen returns; there stop() "
                                                "keeps terminate(), which the mocks handle")
    def test_stop_ends_the_interpreter_a_launcher_started_on_windows(self):
        with tempfile.TemporaryDirectory() as tmp:
            pid_file = Path(tmp) / "child.pid"
            launcher = subprocess.Popen([sys.executable, "-c", LAUNCHER, str(pid_file)])
            deadline = time.monotonic() + 30
            while not (pid_file.exists() and pid_file.read_text(encoding="utf-8")):
                self.assertLess(time.monotonic(), deadline, "the launcher never started its child")
                time.sleep(0.05)
            child = int(pid_file.read_text(encoding="utf-8"))
            self.addCleanup(lambda: running(child) and subprocess.run(["taskkill", "/F", "/PID", str(child)],
                                                                       capture_output=True, check=False))
            self.assertTrue(running(child))
            mock_process.stop(launcher)
            deadline = time.monotonic() + 5
            while running(child) and time.monotonic() < deadline:
                time.sleep(0.05)
            self.assertFalse(running(child), "the launcher's child outlived stop()")


class RemoveLogTests(unittest.TestCase):
    def test_removes_the_log_and_ignores_one_already_gone(self):
        log = tempfile.NamedTemporaryFile(prefix="mock-process-", suffix=".log", delete=False)
        log.close()
        mock_process.remove_log(log.name)
        self.assertFalse(os.path.exists(log.name))
        mock_process.remove_log(log.name)


if __name__ == "__main__":
    unittest.main()
