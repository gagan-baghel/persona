"""Build the static terminal VT XCFramework on macOS or Linux."""

import argparse
from dataclasses import dataclass
import fcntl
import json
import os
from pathlib import Path
import platform
import plistlib
import shutil
import subprocess
import sys
import tempfile

from build_support import ROOT, Build, apple_sdk_identity, content_key, sha256


FRAMEWORK = "PersonaTerminalVTC.xcframework"
LIBRARY = "libpersona_terminal_vt.a"
HEADER = "persona_terminal_vt.h"
DEFAULT_OUTPUT = ROOT.parents[1] / "apple/Packages/PersonaTerminalVT/build" / FRAMEWORK


@dataclass(frozen=True)
class Slice:
    platform: str
    sdk: str
    sdk_platform: str
    deployment: str
    variant: str = ""
    arch: str = "arm64"

    @property
    def identifier(self):
        return f"{self.platform}-{self.arch}" + (f"-{self.variant}" if self.variant else "")

    @property
    def zig_target(self):
        zig_arch = "aarch64" if self.arch == "arm64" else self.arch
        target = f"{zig_arch}-{self.platform}.{self.deployment}"
        return target + (f"-{self.variant}" if self.variant else "")

    @property
    def clang_target(self):
        target = f"{self.arch}-apple-{self.platform}{self.deployment}"
        return target + (f"-{self.variant}" if self.variant else "")


def selected_slices(system, simulator_only):
    ios = os.environ.get("IPHONEOS_DEPLOYMENT_TARGET") or "18.0"
    host_arch = "x86_64" if system == "Darwin" and platform.machine() == "x86_64" else "arm64"
    simulator = Slice("ios", "iphonesimulator", "iPhoneSimulator", ios, "simulator", arch=host_arch)
    if simulator_only:
        return [simulator]
    slices = [Slice("ios", "iphoneos", "iPhoneOS", ios), simulator]
    if system == "Darwin":
        macos = os.environ.get("MACOSX_DEPLOYMENT_TARGET") or "15.0"
        slices.append(Slice("macos", "macosx", "MacOSX", macos, arch=host_arch))
    return slices


def output_of(command, env):
    return subprocess.check_output(command, text=True, env=env).strip()


def linux_sdk_root():
    configured = os.environ.get("APPLE_BUILD_SDK_ROOT")
    if not configured:
        config_dir = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
        config = config_dir / "apple-build/config.json"
        if config.is_file():
            configured = json.loads(config.read_bytes()).get("sdk_root")
    if not configured:
        raise RuntimeError("set APPLE_BUILD_SDK_ROOT to the imported Apple SDK root on Linux")
    return Path(configured).expanduser().resolve()


def sdk_details(system, slices, env):
    root = linux_sdk_root() if system == "Linux" else None
    paths = {}
    cache_inputs = []
    for item in slices:
        if system == "Darwin":
            sdk_command = ["xcrun", "--sdk", item.sdk]
            sdk = Path(output_of([*sdk_command, "--show-sdk-path"], env))
        else:
            platform_dir = root / f"Developer/Platforms/{item.sdk_platform}.platform"
            sdk = platform_dir / f"Developer/SDKs/{item.sdk_platform}.sdk"
        if not (sdk / "usr/include").is_dir():
            raise RuntimeError(f"missing headers in {item.sdk} SDK at {sdk}")
        if system == "Darwin":
            version = output_of([*sdk_command, "--show-sdk-build-version"], env)
            cache_inputs.append(f"{item.zig_target} {version}")
        else:
            cache_inputs.extend((item.zig_target, *apple_sdk_identity(sdk)))
        paths[item.sdk] = sdk
    if system == "Darwin":
        clang_version = output_of(["xcrun", "clang", "--version"], env).splitlines()[0]
        cache_inputs += [output_of(["xcodebuild", "-version"], env), clang_version]
    return paths, cache_inputs


def build_slice(build, system, item, sdk, directory, env):
    print(f"persona-terminal-vt-apple: building {item.identifier}", flush=True)
    directory.mkdir()
    ghostty = build.ghostty(item.zig_target, apple_sdk=sdk if system == "Linux" else None)
    wrapper = directory / "persona_terminal_vt.o"
    archive = directory / LIBRARY
    if system == "Darwin":
        compiler = ["xcrun", "--sdk", item.sdk, "clang", "-target", item.clang_target]
    else:
        # Zig's Clang does not search the SDK's include directory automatically.
        compiler = [build.zig, "cc", "-target", item.zig_target, "-isystem", sdk / "usr/include"]
    subprocess.run(
        [*compiler, "-isysroot", sdk, "-std=c11", "-Oz", "-Wall", "-Wextra", "-Werror",
         "-I", build.source / "include", "-c", ROOT / "c/persona_terminal_vt.c", "-o", wrapper],
        env=env, check=True,
    )
    if system == "Darwin":
        subprocess.run(
            ["xcrun", "--sdk", item.sdk, "libtool", "-static", "-D", "-o", archive, wrapper, ghostty],
            env=env, check=True,
        )
    else:
        # The pinned Zig includes LLVM's ar. A Darwin symbol table keeps the archive
        # usable by Apple's linker. Relative names keep MRI independent of path quoting.
        shutil.copyfile(ghostty, directory / "libghostty-vt.a")
        script = f"CREATE {LIBRARY}\nADDLIB libghostty-vt.a\nADDMOD {wrapper.name}\nSAVE\nEND\n"
        subprocess.run(
            [build.zig, "ar", "--format=darwin", "-M"], cwd=directory, env=env, input=script, text=True, check=True,
        )
    return archive


def write_portable(directory, slices, archives, headers):
    """Write the static-library layout used by xcodebuild -create-xcframework."""
    directory.mkdir()
    libraries = []
    for item in slices:
        entry = {
            "BinaryPath": LIBRARY, "HeadersPath": "Headers", "LibraryIdentifier": item.identifier,
            "LibraryPath": LIBRARY, "SupportedArchitectures": [item.arch], "SupportedPlatform": item.platform,
        }
        if item.variant:
            entry["SupportedPlatformVariant"] = item.variant
        libraries.append(entry)
        target = directory / item.identifier
        shutil.copytree(headers, target / "Headers")
        shutil.copyfile(archives[item.identifier], target / LIBRARY)
    (directory / "Info.plist").write_bytes(plistlib.dumps({
        "AvailableLibraries": libraries, "CFBundlePackageType": "XFWK", "XCFrameworkFormatVersion": "1.0",
    }))


def build_framework(build, system, slices, sdk_paths, output, env):
    headers = build.tmp / "Headers"
    headers.mkdir()
    shutil.copyfile(ROOT / "c" / HEADER, headers / HEADER)
    (headers / "module.modulemap").write_text(
        f'module PersonaTerminalVTC {{\n    header "{HEADER}"\n    export *\n}}\n', encoding="utf-8",
    )
    archives = {
        item.identifier: build_slice(build, system, item, sdk_paths[item.sdk], build.tmp / item.identifier, env)
        for item in slices
    }
    if system == "Darwin":
        command = ["xcodebuild", "-create-xcframework"]
        for archive in archives.values():
            command.extend(["-library", archive, "-headers", headers])
        subprocess.run([*command, "-output", output], check=True, env=env)
        verify_libsystem(output, slices, sdk_paths, build.tmp, env)
        verify_portable_parity(output, slices, build.tmp / "portable.xcframework", archives, headers)
    else:
        write_portable(output, slices, archives, headers)


def ios_metadata(framework):
    metadata = plistlib.loads((framework / "Info.plist").read_bytes())
    metadata["AvailableLibraries"] = sorted(
        (entry for entry in metadata["AvailableLibraries"] if entry["SupportedPlatform"] == "ios"),
        key=lambda entry: entry["LibraryIdentifier"],
    )
    return metadata


def file_hashes(directory):
    return {
        str(path.relative_to(directory)): sha256(path)
        for path in directory.rglob("*") if path.is_file()
    }


def verify_portable_parity(framework, slices, directory, archives=None, headers=None):
    ios = [item for item in slices if item.platform == "ios"]
    if archives is None:
        archives = {item.identifier: framework / item.identifier / LIBRARY for item in ios}
    if headers is None:
        headers = framework / ios[0].identifier / "Headers"
    write_portable(directory, ios, archives, headers)
    if ios_metadata(framework) != ios_metadata(directory):
        raise RuntimeError("portable iOS XCFramework plist differs from Xcode")
    for item in ios:
        portable = file_hashes(directory / item.identifier)
        if portable != file_hashes(framework / item.identifier):
            raise RuntimeError(f"portable XCFramework files differ from Xcode for {item.identifier}")
        print(f"persona-terminal-vt-apple: {item.identifier} portable parity PASS ({len(portable)} files, "
              f"archive SHA-256 {portable[LIBRARY]}, plist metadata)")


def verify_libsystem(framework, slices, sdk_paths, tmp, env):
    probe = tmp / "link_probe.c"
    probe.write_text(
        f'#include "{HEADER}"\nint main(void) {{ return persona_terminal_vt_abi_version() != 1; }}\n',
        encoding="utf-8",
    )
    for item in slices:
        directory = framework / item.identifier
        executable = tmp / f"check-{item.identifier}"
        subprocess.run(
            ["xcrun", "--sdk", item.sdk, "clang", "-target", item.clang_target, "-isysroot", sdk_paths[item.sdk],
             "-I", directory / "Headers", probe, "-Wl,-fatal_warnings", "-Xlinker", "-force_load", "-Xlinker",
             directory / LIBRARY, "-o", executable],
            check=True, env=env,
        )
        dylibs = output_of(["xcrun", "otool", "-L", executable], env).splitlines()[1:]
        names = [entry.strip().split(" (", 1)[0] for entry in dylibs]
        if names != ["/usr/lib/libSystem.B.dylib"]:
            raise RuntimeError(f"{item.identifier} force-load link has unexpected dependencies: {names}")
        if item.platform == "macos" and item.arch == platform.machine():
            subprocess.run([executable], check=True, env=env)
        print(f"persona-terminal-vt-apple: {item.identifier} force-load PASS ({names[0]} only)")


def install_framework(framework, destination):
    destination.parent.mkdir(parents=True, exist_ok=True)
    # Stage on the destination volume before replacing a working output.
    with tempfile.TemporaryDirectory(prefix=".terminal-vt-", dir=destination.parent) as tmp:
        stage = Path(tmp) / FRAMEWORK
        shutil.copytree(framework, stage)
        parent_fd = os.open(destination.parent, os.O_RDONLY)
        try:
            fcntl.flock(parent_fd, fcntl.LOCK_EX)
            previous = Path(tmp) / "previous.xcframework"
            if destination.is_symlink() or (destination.exists() and not (destination / "Info.plist").is_file()):
                raise RuntimeError(f"refusing to replace {destination}: expected an XCFramework")
            if destination.exists():
                destination.rename(previous)
            try:
                stage.rename(destination)
            except OSError:
                if previous.exists():
                    previous.rename(destination)
                raise
        finally:
            os.close(parent_fd)


def main():
    parser = argparse.ArgumentParser(prog="build-apple.sh", description=__doc__)
    parser.add_argument("--simulator", action="store_true", help="build only the arm64 iOS simulator slice")
    parser.add_argument("--output", type=Path, default=DEFAULT_OUTPUT, metavar="DIR",
                        help="XCFramework destination or its parent directory")
    args = parser.parse_args()
    output = args.output.expanduser().absolute()
    if output.suffix != ".xcframework":
        output /= FRAMEWORK
    system = platform.system()
    if system not in ("Darwin", "Linux"):
        raise RuntimeError("build on macOS with Xcode or Linux with imported Apple SDKs")
    slices = selected_slices(system, args.simulator)
    with Build() as build:
        env = {**build.environment, "COPYFILE_DISABLE": "1"}
        sdk_paths, sdk_inputs = sdk_details(system, slices, env)
        key = content_key(system, platform.machine(), *sdk_inputs)
        artifact = build.cached_artifact(
            "apple", key, lambda directory: build_framework(build, system, slices, sdk_paths, directory / FRAMEWORK, env),
        )
        framework = artifact / FRAMEWORK
        # A fresh result passed the checks before publication. Check a reused
        # result again before installing it in the worktree.
        if system == "Darwin" and not (build.tmp / "portable.xcframework").exists():
            verify_libsystem(framework, slices, sdk_paths, build.tmp, env)
            verify_portable_parity(framework, slices, build.tmp / "portable.xcframework")
        install_framework(framework, output)
    print(f"persona-terminal-vt-apple: {', '.join(item.identifier for item in slices)} ready at {output}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"persona-terminal-vt-apple: {error}")
