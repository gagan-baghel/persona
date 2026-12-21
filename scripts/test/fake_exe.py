#!/usr/bin/env python3
"""Fake tools for tests that start on every OS (#32687): write() makes a fake `gh`, `go` or `xcodebuild` a program.

A test puts a fake tool first on PATH, or names it in a variable, so the code under test runs it instead of the real
one. On macOS and Linux a fake is a script with a #! line and the executable bit. Windows can't start that file.
Python's subprocess uses CreateProcess, which runs only programs: a script's path is WinError 193, and a bare name is
looked up as <name>.exe only, so it is WinError 2 or, worse, the real tool further down PATH. And Git Bash can't start
a #! line that names a Windows program whose path has a space in it (this Python, Git Bash itself). So a test writes
its fake with

    import fake_exe
    gh = fake_exe.write(bin_dir / "gh", "#!/bin/sh\\necho fake gh\\n")      # the path to run: bin/gh, or bin\\gh.exe
    go = fake_exe.write(bin_dir / "go", fake_exe.PYTHON + "import sys\\n...")   # a fake in this Python

- macOS and Linux: `<name>` is the script itself with mode 0o755, as the tests wrote it by hand before.
- Windows: `<name>.exe` is a launcher (LAUNCHER_SOURCE, compiled once per computer with the C# compiler of the .NET
  Framework that Windows ships) and `<name>.fake` the script, its #! line replaced by the Windows command that runs
  it: Git Bash's sh or bash (host_bash) for a shell script, this Python for a Python one. The launcher runs that
  command with the script's path and its own arguments as it got them, passes on its standard streams and the
  script's exit status, and ends the script's processes when it is killed (a test's timeout). Python finds
  `<name>.exe` by name and by path, and Git Bash runs it for `name` and `dir/name` alike, so the code under test needs
  no change. `$0` and `__file__` are `<dir>/<name>.fake`, in the same directory as on the other systems.

The script keeps "\\n" line ends on every OS: Path.write_text writes "\\r\\n" on Windows, which bash refuses.
`scripts/test/test_fake_exe.py` holds both forms and keeps new tests from writing #! fakes by hand.
"""
import functools
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

WINDOWS = os.name == "nt"
# The #! line of a fake written in this Python: the interpreter running the tests, not whichever python3 PATH has
# (#30153).
PYTHON = "#!" + sys.executable + "\n"
# How Windows runs a Python fake: as `python <script>` would, but with "\n" line ends on stdout and stderr as on
# macOS and Linux (Python writes "\r\n" on Windows, and bash keeps the "\r" of a line it reads).
PYTHON_START = ("import os, runpy, sys; sys.stdout.reconfigure(newline='\\n'); sys.stderr.reconfigure(newline='\\n'); "
                "sys.argv.pop(0); sys.path[0] = os.path.dirname(os.path.abspath(sys.argv[0])); "
                "runpy.run_path(sys.argv[0], run_name='__main__')")


class FakeExeUnavailable(RuntimeError):
    """Windows without the C# compiler of the .NET Framework, which builds the launcher."""


def write(path, script, mode=0o755):
    """Write the fake tool `path` (bin/gh) running `script` (text or bytes, starting with #!) and return the path that
    starts it: `path` itself on macOS and Linux, `<path>.exe` on Windows."""
    path = Path(path)
    data = script.encode("utf-8") if isinstance(script, str) else bytes(script)
    if not data.startswith(b"#!"):
        raise ValueError("a fake tool starts with a #! line naming what runs it: %s" % path)
    if not WINDOWS:
        path.write_bytes(data)
        path.chmod(mode)
        return path
    first, _, body = data.partition(b"\n")
    command = windows_command(first[2:].decode("utf-8").strip())
    stem = path.name[:-4] if path.name.lower().endswith(".exe") else path.name
    path.with_name(stem + ".fake").write_bytes(b"#!" + subprocess.list2cmdline(command).encode("utf-8") + b"\n" + body)
    program = path.with_name(stem + ".exe")
    shutil.copyfile(launcher(), program)
    return program


def windows_command(line):
    """The Windows command (a list) for a script whose first line is `#!<line>`: this Python for a Python script, Git
    Bash's sh or bash for a shell script, and any other Windows program named whole (spaces and all) as it is."""
    if line == sys.executable or line.startswith(sys.executable + " "):
        return [sys.executable, *line[len(sys.executable):].split(), "-c", PYTHON_START]
    whole = not line.startswith("/") and os.path.isfile(line)  # #!C:\Program Files\Git\bin\bash.exe, never /bin/sh
    program, *arguments = [line] if whole else line.split() or [""]
    name = re.split(r"[\\/]", program)[-1]
    name = name[:-4] if name.lower().endswith(".exe") else name
    if name == "env" and not whole:
        arguments = [argument for argument in arguments if argument != "-S"]
        name, arguments = (arguments[0], arguments[1:]) if arguments else ("", [])
    if re.fullmatch(r"python[0-9.]*", name):
        return [sys.executable, *arguments, "-c", PYTHON_START]
    if name in ("sh", "bash"):
        bash = host_bash.bash()
        sh = os.path.join(os.path.dirname(bash), "sh.exe")
        return [sh if name == "sh" and os.path.isfile(sh) else bash, *arguments]
    if whole:
        return [program]
    raise ValueError("fake_exe knows no Windows program for #!%s: write the fake for sh, bash or python" % line)


def csc(environ=None):
    """The C# compiler of the .NET Framework 4, part of every Windows since 8."""
    environ = os.environ if environ is None else environ
    windows = environ.get("SystemRoot") or environ.get("windir") or r"C:\Windows"
    for framework in ("Framework64", "FrameworkArm64", "Framework"):
        compiler = Path(windows, "Microsoft.NET", framework, "v4.0.30319", "csc.exe")
        if compiler.is_file():
            return compiler
    raise FakeExeUnavailable("fake_exe builds its Windows launcher with the .NET Framework's csc.exe, which is not "
                             "in %s" % Path(windows, "Microsoft.NET"))


@functools.lru_cache(maxsize=None)
def launcher():
    """The launcher program, compiled from LAUNCHER_SOURCE once into the temporary directory and reused after that."""
    digest = hashlib.sha256(LAUNCHER_SOURCE.encode("utf-8")).hexdigest()[:16]
    built = Path(tempfile.gettempdir(), "persona-fake-exe", "launcher-%s.exe" % digest)
    if built.is_file():
        return built
    built.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=built.parent) as work:
        source, output = Path(work, "launcher.cs"), Path(work, "launcher.exe")
        source.write_text(LAUNCHER_SOURCE, encoding="utf-8")
        result = subprocess.run([str(csc()), "-nologo", "-target:exe", "-optimize", "-out:" + str(output), str(source)],
                                capture_output=True, text=True, errors="replace", timeout=300)
        if result.returncode != 0:
            raise FakeExeUnavailable("csc.exe could not build the fake tool launcher:\n%s%s" % (result.stdout,
                                                                                         result.stderr))
        try:
            os.replace(output, built)
        except OSError:
            if not built.is_file():  # another test process built it at the same time and is running it: use theirs
                raise
    return built


# C# 5, the language the .NET Framework's own csc.exe takes.
LAUNCHER_SOURCE = r"""
// The Windows launcher of a fake tool for tests (scripts/test/fake_exe.py): <name>.exe runs <name>.fake, whose first
// line is #! and the Windows command that runs it, with the arguments this program got.
using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;

static class FakeTool
{
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct StartupInfo
    {
        public int size;
        public string reserved, desktop, title;
        public int x, y, width, height, columns, rows, fill, flags;
        public short show, reservedSize;
        public IntPtr reservedBytes, input, output, error;
    }

    [StructLayout(LayoutKind.Sequential)]
    struct ProcessInformation
    {
        public IntPtr process, thread;
        public int processId, threadId;
    }

    // JOBOBJECT_EXTENDED_LIMIT_INFORMATION
    [StructLayout(LayoutKind.Sequential)]
    struct JobLimits
    {
        public long processTimeLimit, jobTimeLimit;
        public uint flags;
        public UIntPtr minimumWorkingSet, maximumWorkingSet;
        public uint processLimit;
        public UIntPtr affinity;
        public uint priorityClass, schedulingClass;
        public ulong reads, writes, otherOperations, readBytes, writtenBytes, otherBytes;
        public UIntPtr processMemoryLimit, jobMemoryLimit, peakProcessMemory, peakJobMemory;
    }

    const int ExtendedLimitInformation = 9;
    const uint KillOnJobClose = 0x2000, CreateSuspended = 0x4, UseStdHandles = 0x100, Infinite = 0xFFFFFFFF;

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool CreateProcessW(string application, StringBuilder commandLine, IntPtr processAttributes,
        IntPtr threadAttributes, bool inheritHandles, uint flags, IntPtr environment, string directory,
        ref StartupInfo startup, out ProcessInformation information);
    [DllImport("kernel32.dll")] static extern IntPtr GetStdHandle(int which);
    [DllImport("kernel32.dll")] static extern uint ResumeThread(IntPtr thread);
    [DllImport("kernel32.dll")] static extern uint WaitForSingleObject(IntPtr handle, uint milliseconds);
    [DllImport("kernel32.dll")] static extern bool GetExitCodeProcess(IntPtr process, out uint code);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode)]
    static extern IntPtr CreateJobObjectW(IntPtr attributes, string name);
    [DllImport("kernel32.dll")]
    static extern bool SetInformationJobObject(IntPtr job, int kind, ref JobLimits limits, int size);
    [DllImport("kernel32.dll")] static extern bool AssignProcessToJobObject(IntPtr job, IntPtr process);
    [DllImport("shell32.dll", CharSet = CharSet.Unicode)]
    static extern IntPtr CommandLineToArgvW(string line, out int count);
    [DllImport("kernel32.dll")] static extern IntPtr LocalFree(IntPtr memory);

    static int Main()
    {
        string script = Path.ChangeExtension(System.Reflection.Assembly.GetEntryAssembly().Location, ".fake");
        string first = null;
        try
        {
            using (StreamReader reader = new StreamReader(script, new UTF8Encoding(false))) first = reader.ReadLine();
        }
        catch (IOException error)
        {
            Console.Error.WriteLine("fake tool: cannot read " + script + ": " + error.Message);
            return 127;
        }
        if (first == null || !first.StartsWith("#!"))
        {
            Console.Error.WriteLine("fake tool: " + script + " does not start with #! and the command that runs it");
            return 127;
        }
        // The command, the script's path (with / so that bash's dirname "$0" works), then each argument quoted again:
        // as given, an unquoted * or a \" outside quotes would be globbed or split by Git Bash's own parsing.
        StringBuilder command = new StringBuilder(first.Substring(2).Trim());
        command.Append(' ').Append(Quote(script.Replace('\\', '/')));
        foreach (string argument in Arguments()) command.Append(' ').Append(Quote(argument));

        StartupInfo startup = new StartupInfo();
        startup.size = Marshal.SizeOf(typeof(StartupInfo));
        startup.flags = (int)UseStdHandles;
        startup.input = GetStdHandle(-10);
        startup.output = GetStdHandle(-11);
        startup.error = GetStdHandle(-12);
        // The script's processes go into a job that ends them when this program's handle to it closes: when it is
        // killed.
        IntPtr job = CreateJobObjectW(IntPtr.Zero, null);
        JobLimits limits = new JobLimits();
        limits.flags = KillOnJobClose;
        int size = Marshal.SizeOf(typeof(JobLimits));
        bool contained = job != IntPtr.Zero && SetInformationJobObject(job, ExtendedLimitInformation, ref limits, size);
        ProcessInformation child;
        if (!CreateProcessW(null, command, IntPtr.Zero, IntPtr.Zero, true, CreateSuspended, IntPtr.Zero, null,
                ref startup, out child))
        {
            Console.Error.WriteLine("fake tool: cannot start " + command + ": error " + Marshal.GetLastWin32Error());
            return 127;
        }
        if (contained) AssignProcessToJobObject(job, child.process);
        ResumeThread(child.thread);
        WaitForSingleObject(child.process, Infinite);
        uint code;
        GetExitCodeProcess(child.process, out code);
        if (contained)
        {
            // Ended on its own: whatever it left running in the background keeps running, as it would on Linux.
            limits.flags = 0;
            SetInformationJobObject(job, ExtendedLimitInformation, ref limits, size);
        }
        return (int)code;
    }

    // This program's arguments, split as the C runtime splits them (and Python's subprocess joins them).
    static string[] Arguments()
    {
        int count;
        IntPtr list = CommandLineToArgvW(Environment.CommandLine, out count);
        string[] arguments = new string[Math.Max(count - 1, 0)];
        for (int i = 1; i < count; i++)
            arguments[i - 1] = Marshal.PtrToStringUni(Marshal.ReadIntPtr(list, i * IntPtr.Size));
        LocalFree(list);
        return arguments;
    }

    // One argument in double quotes, backslashes doubled before a quote and at the end: read back the same by the C
    // runtime (Python) and by Git Bash.
    static string Quote(string argument)
    {
        StringBuilder quoted = new StringBuilder("\"");
        int backslashes = 0;
        foreach (char c in argument)
        {
            if (c == '\\') { backslashes++; continue; }
            quoted.Append('\\', c == '"' ? backslashes * 2 + 1 : backslashes).Append(c);
            backslashes = 0;
        }
        return quoted.Append('\\', backslashes * 2).Append('"').ToString();
    }
}
"""
