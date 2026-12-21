"""Capture commands, parse frame counts, and save Android performance reports."""
import json
from pathlib import Path
import re
import subprocess
from tempfile import NamedTemporaryFile


def select_scenarios(available, only):
    if not only:
        return available
    names = {name.strip() for name in only.split(',')}
    if names.difference(available):
        raise SystemExit(f"ONLY must list available scenarios: {', '.join(available)}")
    return {name: scenario for name, scenario in available.items() if name in names}


def adb_command(serial, *args, timeout, capture=False):
    command = ['adb', '-s', serial, *args]
    try:
        return subprocess.run(command, stdout=subprocess.PIPE if capture else subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL, text=True, timeout=timeout, check=True).stdout
    except subprocess.CalledProcessError as error:
        raise SystemExit(f"adb {' '.join(args[:2])} failed (exit {error.returncode})") from None
    except subprocess.TimeoutExpired:
        raise SystemExit(f"adb {' '.join(args[:2])} timed out after {timeout:g}s") from None
    except FileNotFoundError:
        raise SystemExit("adb not found on PATH") from None


def activity_started(text):
    """Older Android shells may omit status from the launch report."""
    status = re.search(r"^Status:[ \t]*(.*)$", text, re.MULTILINE)
    return status is None or status.group(1).strip() == "ok"


def launch_activity(adb, *args):
    # The shell can exit successfully even when the activity did not start in time.
    if not activity_started(adb("shell", "am", "start", "-W", *args, capture=True)):
        raise SystemExit("adb shell am start did not complete")


def frame_counts(text):
    total = re.search(r'Total frames rendered: (\d+)', text)
    janky = re.search(r'Janky frames: (\d+)', text)
    if total and janky:
        frames, janky_frames = int(total[1]), int(janky[1])
        if 0 < frames and janky_frames <= frames:
            return frames, janky_frames
    raise SystemExit('gfxinfo did not report a usable frame sample')


def write_report(path, report):
    """Keep the previous capture until a complete JSON update has closed."""
    # Follow an existing output symlink, as opening the report directly did.
    path = Path(path).resolve()
    pending = None
    try:
        with NamedTemporaryFile(mode="w", encoding="utf-8", newline="\n", dir=path.parent, prefix=".android-perf-",
                                delete=False) as stream:
            pending = Path(stream.name)
            json.dump(report, stream, ensure_ascii=False, indent=1)
        pending.replace(path)
    finally:
        if pending is not None:
            pending.unlink(missing_ok=True)
