#!/usr/bin/env python3
"""Fail when a built Apple binary omits required Swift protocol conformances.

    scripts/release/check_swift_conformances.py <Persona.app/Persona | Persona.app | .xcarchive | .ipa>

Static archives linked without `-force_load` can drop object files containing only a cross-file conformance extension,
such as `MarkdownUI`'s `BlockNode+View.swift` (`extension BlockNode: View`), omitting its `__TEXT,__swift5_proto`
record while still linking `Markdown.body`. At runtime SwiftUI then aborts inside `swift_getAssociatedTypeWitnessSlow`
when decoding `Markdown.Body` (#17178).

This check parses `__TEXT,__swift5_proto` and Swift context descriptors directly from Mach-O executables (working on
fully stripped Release binaries with no symbol table or dSYM required) and resolves external protocol/indirect type
slots via `xcrun dyld_info -fixups`. Any missing conformance, unreadable binary, or tool failure exits non-zero.
"""
from __future__ import annotations

import argparse
from dataclasses import dataclass
import os
from pathlib import Path
import plistlib
import re
import struct
import subprocess
import sys
import tempfile
import zipfile

TIMEOUT = 120

MH_MAGIC_64 = 0xFEEDFACF
FAT_MAGIC = 0xCAFEBABE
FAT_CIGAM = 0xBEBAFECA
FAT_MAGIC_64 = 0xCAFEBABF
FAT_CIGAM_64 = 0xBFBAFECA
LC_SEGMENT_64 = 0x19

CPUTYPE_NAMES = {
    0x0100000C: "arm64",
    0x0200000C: "arm64_32",
    0x01000007: "x86_64",
}

# Swift context descriptor kinds (`ContextDescriptorKind` in Swift ABI).
KIND_MODULE = 0
KIND_EXTENSION = 1
KIND_ANONYMOUS = 2
KIND_PROTOCOL = 3
KIND_OPAQUE_TYPE = 4
KIND_CLASS = 16
KIND_STRUCT = 17
KIND_ENUM = 18
NAMED_KINDS = {KIND_MODULE, KIND_PROTOCOL, KIND_CLASS, KIND_STRUCT, KIND_ENUM}

# `TypeReferenceKind` stored in bits 3..5 of `ProtocolConformanceDescriptor.Flags`.
TYPE_REF_DIRECT = 0
TYPE_REF_INDIRECT = 1

# Minimal set of required conformances checked by default; each entry is (full type name, full protocol name).
REQUIRED_CONFORMANCES = (
    ("MarkdownUI.BlockNode", "SwiftUI.View"),
    ("MarkdownUI.Markdown", "SwiftUI.View"),
    ("MarkdownUI.BlockSequence", "SwiftUI.View"),
)

FIXUP_LINE = re.compile(r"^\s+\S+\s+\S+\s+(0x[0-9A-Fa-f]+)\s+(bind|rebase)\s+(.+)$")
HEX_ADDR = re.compile(r"^(0x[0-9A-Fa-f]+)\b")


class CheckError(Exception):
    """A binary could not be inspected or an inspection tool failed."""


@dataclass(frozen=True)
class Segment64:
    name: str
    vmaddr: int
    vmsize: int
    fileoff: int
    filesize: int


@dataclass(frozen=True)
class Section64:
    segname: str
    sectname: str
    addr: int
    size: int
    fileoff: int


def is_macho(head: bytes) -> bool:
    if len(head) < 4:
        return False
    le = struct.unpack_from("<I", head, 0)[0]
    if le == MH_MAGIC_64:
        return True
    be = struct.unpack_from(">I", head, 0)[0]
    if be in (FAT_MAGIC, FAT_MAGIC_64) and len(head) >= 8:
        nfat = struct.unpack_from(">I", head, 4)[0]
        return 0 < nfat < 0x20
    return False


def _arch_name(cputype: int) -> str:
    return CPUTYPE_NAMES.get(cputype, hex(cputype))


def extract_slices(data: bytes) -> list[tuple[str, bytes, bool]]:
    """Return [(arch_name, slice_bytes, is_fat)] for a thin 64-bit or universal Mach-O file."""
    if len(data) < 8:
        raise CheckError("file is too small to be a Mach-O binary")
    le_magic = struct.unpack_from("<I", data, 0)[0]
    if le_magic == MH_MAGIC_64:
        if len(data) < 32:
            raise CheckError("truncated Mach-O 64 header")
        _, cputype, _, _, _, _, _, _ = struct.unpack_from("<IIIIIIII", data, 0)
        return [(_arch_name(cputype), data, False)]

    be_magic = struct.unpack_from(">I", data, 0)[0]
    if be_magic not in (FAT_MAGIC, FAT_MAGIC_64):
        raise CheckError(f"unsupported Mach-O magic 0x{le_magic:08x}")

    nfat = struct.unpack_from(">I", data, 4)[0]
    if nfat == 0 or nfat >= 0x20:
        raise CheckError(f"invalid fat header slice count {nfat}")
    entry_size = 20 if be_magic == FAT_MAGIC else 32
    header_end = 8 + nfat * entry_size
    if len(data) < header_end:
        raise CheckError("truncated fat header")

    slices = []
    for index in range(nfat):
        pos = 8 + index * entry_size
        if be_magic == FAT_MAGIC:
            cputype, _, offset, size, _ = struct.unpack_from(">IIIII", data, pos)
        else:
            cputype, _, offset, size, _, _ = struct.unpack_from(">IIQQII", data, pos)
        if offset + size > len(data) or size < 32:
            raise CheckError(f"fat slice {index} is out of bounds")
        slice_bytes = data[offset:offset + size]
        slice_magic = struct.unpack_from("<I", slice_bytes, 0)[0]
        if slice_magic != MH_MAGIC_64:
            raise CheckError(f"unsupported slice magic 0x{slice_magic:08x} for {_arch_name(cputype)}")
        slices.append((_arch_name(cputype), slice_bytes, True))
    return slices


def parse_macho64(data: bytes) -> tuple[list[Segment64], dict[tuple[str, str], Section64]]:
    """Parse 64-bit Mach-O segments and sections."""
    if len(data) < 32:
        raise CheckError("truncated Mach-O 64 header")
    magic, _, _, _, ncmds, sizeofcmds, _, _ = struct.unpack_from("<IIIIIIII", data, 0)
    if magic != MH_MAGIC_64:
        raise CheckError(f"unsupported Mach-O magic 0x{magic:08x}")
    if 32 + sizeofcmds > len(data):
        raise CheckError("Mach-O load commands exceed file size")

    segments: list[Segment64] = []
    sections: dict[tuple[str, str], Section64] = {}
    off = 32
    for _ in range(ncmds):
        if off + 8 > 32 + sizeofcmds:
            raise CheckError("truncated Mach-O load command")
        cmd, cmdsize = struct.unpack_from("<II", data, off)
        if cmdsize < 8 or off + cmdsize > 32 + sizeofcmds:
            raise CheckError("invalid Mach-O load command size")
        if cmd == LC_SEGMENT_64:
            if cmdsize < 72:
                raise CheckError("truncated LC_SEGMENT_64 command")
            segname_raw, vmaddr, vmsize, fileoff, filesize, _, _, nsects, _ = struct.unpack_from(
                "<16sQQQQIIII", data, off + 8
            )
            segname = segname_raw.split(b"\0", 1)[0].decode("utf-8", "replace")
            segments.append(Segment64(segname, vmaddr, vmsize, fileoff, filesize))
            sect_off = off + 72
            if sect_off + nsects * 80 > off + cmdsize:
                raise CheckError(f"truncated sections in segment {segname}")
            for _ in range(nsects):
                sect_raw, s_seg_raw, addr, size, foff, _, _, _, _, _, _, _ = struct.unpack_from(
                    "<16s16sQQIIIIIIII", data, sect_off
                )
                sectname = sect_raw.split(b"\0", 1)[0].decode("utf-8", "replace")
                s_seg = s_seg_raw.split(b"\0", 1)[0].decode("utf-8", "replace")
                sections[(s_seg, sectname)] = Section64(s_seg, sectname, addr, size, foff)
                sect_off += 80
        off += cmdsize
    return segments, sections


def parse_fixups(text: str) -> tuple[dict[int, str], dict[int, int]]:
    """Return ({slot_vm: bind_target}, {slot_vm: rebase_vm}) from `xcrun dyld_info -fixups`."""
    binds: dict[int, str] = {}
    rebases: dict[int, int] = {}
    for line in text.splitlines():
        match = FIXUP_LINE.match(line)
        if not match:
            continue
        slot_vm = int(match.group(1), 16)
        kind = match.group(2)
        target = match.group(3).strip()
        if kind == "bind":
            binds[slot_vm] = target
        else:
            addr_match = HEX_ADDR.match(target)
            if addr_match:
                rebases[slot_vm] = int(addr_match.group(1), 16)
    return binds, rebases


def read_fixups(binary_path: Path, arch: str, is_fat: bool, run=None) -> tuple[dict[int, str], dict[int, int]]:
    """Invoke `xcrun dyld_info -fixups` for a binary (or slice) and parse its fixups."""
    cmd = ["xcrun", "dyld_info", "-fixups"]
    if is_fat and arch:
        cmd.extend(["-arch", arch])
    cmd.append(str(binary_path))
    runner = run or subprocess.run
    try:
        result = runner(cmd, capture_output=True, text=True, timeout=TIMEOUT)
    except (OSError, subprocess.SubprocessError) as error:
        raise CheckError(f"dyld_info -fixups {binary_path}: {error}") from error
    if result.returncode != 0 or (result.stderr or "").strip():
        detail = (result.stderr or result.stdout or "").strip()[:400]
        raise CheckError(f"dyld_info -fixups {binary_path} exited {result.returncode}: {detail}")
    return parse_fixups(result.stdout or "")


def decode_swift_protocol_descriptor_symbol(symbol_or_bind: str) -> str | None:
    """Decode a Swift protocol descriptor mangled symbol such as `SwiftUI/_$s7SwiftUI4ViewMp` -> `SwiftUI.View`."""
    stripped = symbol_or_bind.strip()
    token = stripped.split(None, 1)[0] if stripped else ""
    symbol = token.rsplit("/", 1)[-1]
    if symbol.startswith("_"):
        symbol = symbol[1:]
    if not (symbol.startswith("$s") and symbol.endswith("Mp")):
        return None
    body = symbol[2:-2]
    parts: list[str] = []
    pos = 0
    while pos < len(body):
        if not (body[pos].isascii() and body[pos].isdigit()):
            return None
        num_start = pos
        while pos < len(body) and body[pos].isascii() and body[pos].isdigit():
            pos += 1
        length = int(body[num_start:pos])
        if length <= 0 or pos + length > len(body):
            return None
        parts.append(body[pos:pos + length])
        pos += length
    return ".".join(parts) if len(parts) >= 2 else None


class _MachOReader:
    def __init__(self, data: bytes, segments: list[Segment64], binds: dict[int, str], rebases: dict[int, int]):
        self.data = data
        self.segments = segments
        self.binds = binds
        self.rebases = rebases

    def vm_to_file(self, vm: int) -> int | None:
        for seg in self.segments:
            if seg.vmaddr <= vm < seg.vmaddr + seg.filesize:
                return seg.fileoff + (vm - seg.vmaddr)
        return None

    def file_to_vm(self, foff: int) -> int | None:
        for seg in self.segments:
            if seg.fileoff <= foff < seg.fileoff + seg.filesize:
                return seg.vmaddr + (foff - seg.fileoff)
        return None

    def read_cstr(self, vm: int) -> str | None:
        foff = self.vm_to_file(vm)
        if foff is None:
            return None
        end = self.data.find(b"\0", foff)
        if end < 0:
            return None
        return self.data[foff:end].decode("utf-8", "replace")

    def resolve_indirect_vm(self, slot_vm: int) -> int | None:
        if slot_vm in self.rebases:
            return self.rebases[slot_vm]
        foff = self.vm_to_file(slot_vm)
        if foff is None or foff + 8 > len(self.data):
            return None
        raw = struct.unpack_from("<Q", self.data, foff)[0]
        if self.vm_to_file(raw) is not None:
            return raw
        return None

    def describe_context(self, ctx_vm: int) -> list[tuple[int, str]]:
        parts: list[tuple[int, str]] = []
        cur = ctx_vm
        for _ in range(16):
            foff = self.vm_to_file(cur)
            if foff is None or foff + 8 > len(self.data):
                break
            flags, parent_rel = struct.unpack_from("<Ii", self.data, foff)
            kind = flags & 0x1F
            name = ""
            if kind in NAMED_KINDS:
                if foff + 12 > len(self.data):
                    break
                name_rel = struct.unpack_from("<i", self.data, foff + 8)[0]
                name = self.read_cstr((cur + 8) + name_rel) or ""
            parts.append((kind, name))
            if parent_rel == 0:
                break
            if parent_rel & 1:
                parent_slot = (cur + 4) + (parent_rel & ~1)
                if parent_slot in self.binds:
                    break
                resolved = self.resolve_indirect_vm(parent_slot)
                if resolved is None:
                    break
                cur = resolved
            else:
                cur = (cur + 4) + parent_rel
        return parts

    @staticmethod
    def format_context(parts: list[tuple[int, str]]) -> str | None:
        names = [name for kind, name in reversed(parts) if kind in NAMED_KINDS and name]
        return ".".join(names) if names else None

    def extract_conformances(self, sections: dict[tuple[str, str], Section64]) -> set[tuple[str, str]]:
        proto_sec = sections.get(("__TEXT", "__swift5_proto"))
        if proto_sec is None or proto_sec.size == 0:
            return set()
        if proto_sec.size % 4 != 0:
            raise CheckError(f"invalid __TEXT,__swift5_proto size {proto_sec.size}")
        if proto_sec.fileoff + proto_sec.size > len(self.data):
            raise CheckError("truncated __TEXT,__swift5_proto section")

        found: set[tuple[str, str]] = set()
        for index in range(proto_sec.size // 4):
            ptr_foff = proto_sec.fileoff + index * 4
            ptr_vm = self.file_to_vm(ptr_foff)
            if ptr_vm is None:
                continue
            rel = struct.unpack_from("<i", self.data, ptr_foff)[0]
            if rel == 0:
                continue
            desc_vm = ptr_vm + rel
            df = self.vm_to_file(desc_vm)
            if df is None or df + 16 > len(self.data):
                continue

            proto_rel, type_rel, _, flags = struct.unpack_from("<iiiI", self.data, df)
            type_ref_kind = (flags >> 3) & 0x7
            if type_ref_kind == TYPE_REF_DIRECT:
                type_name = self.format_context(self.describe_context((desc_vm + 4) + type_rel))
            elif type_ref_kind == TYPE_REF_INDIRECT:
                slot_vm = (desc_vm + 4) + type_rel
                resolved_vm = self.resolve_indirect_vm(slot_vm)
                if resolved_vm is None:
                    continue
                type_name = self.format_context(self.describe_context(resolved_vm))
            else:
                continue
            if not type_name:
                continue

            if proto_rel & 1:
                slot_vm = desc_vm + (proto_rel & ~1)
                if slot_vm in self.binds:
                    proto_name = decode_swift_protocol_descriptor_symbol(self.binds[slot_vm])
                else:
                    resolved_proto_vm = self.resolve_indirect_vm(slot_vm)
                    proto_name = (
                        self.format_context(self.describe_context(resolved_proto_vm))
                        if resolved_proto_vm is not None
                        else None
                    )
            else:
                proto_name = self.format_context(self.describe_context(desc_vm + proto_rel))

            if proto_name:
                found.add((type_name, proto_name))
        return found


def check_binary(
    binary_path: Path,
    required=REQUIRED_CONFORMANCES,
    run=None,
) -> list[str]:
    """Return human-readable failure messages for any missing required Swift conformances in binary_path."""
    try:
        data = Path(binary_path).read_bytes()
    except OSError as error:
        raise CheckError(f"cannot read {binary_path}: {error}") from error

    slices = extract_slices(data)
    failures: list[str] = []
    for arch, slice_bytes, is_fat in slices:
        segments, sections = parse_macho64(slice_bytes)
        binds, rebases = read_fixups(Path(binary_path), arch, is_fat, run=run)
        reader = _MachOReader(slice_bytes, segments, binds, rebases)
        present = reader.extract_conformances(sections)
        for type_name, proto_name in required:
            if (type_name, proto_name) not in present:
                label = f"{binary_path.name} [{arch}]" if is_fat else binary_path.name
                failures.append(f"{label}: missing conformance {type_name}: {proto_name}")
    return failures


def _app_executables(app_dir: Path) -> list[Path]:
    info_path = app_dir / "Contents" / "Info.plist"
    if not info_path.is_file():
        info_path = app_dir / "Info.plist"
    if not info_path.is_file():
        raise CheckError(f"missing Info.plist in {app_dir}")
    try:
        info = plistlib.loads(info_path.read_bytes())
    except (OSError, ValueError, plistlib.InvalidFileException) as error:
        raise CheckError(f"cannot read {info_path}: {error}") from error
    executable_name = info.get("CFBundleExecutable")
    if (
        not isinstance(executable_name, str)
        or not executable_name
        or executable_name in (".", "..")
        or "/" in executable_name
        or "\\" in executable_name
        or Path(executable_name).name != executable_name
    ):
        raise CheckError(f"{info_path}: CFBundleExecutable is missing or invalid")
    exec_dir = app_dir / "Contents" / "MacOS" if (app_dir / "Contents" / "MacOS").is_dir() else app_dir
    main_exec = exec_dir / executable_name
    if not main_exec.is_file():
        raise CheckError(f"{app_dir.name}: executable not found: {main_exec}")
    debug_dylib = exec_dir / f"{executable_name}.debug.dylib"
    # Debug builds with ENABLE_DEBUG_DYLIB=YES compile Swift code into <Executable>.debug.dylib behind a small stub.
    if debug_dylib.is_file():
        try:
            data = main_exec.read_bytes()
            slices = extract_slices(data)
            has_proto = False
            for _, slice_bytes, _ in slices:
                sec = parse_macho64(slice_bytes)[1].get(("__TEXT", "__swift5_proto"))
                if sec is not None and sec.size > 0:
                    has_proto = True
                    break
            if not has_proto:
                return [debug_dylib]
        except CheckError:
            pass
    return [main_exec]


def _extract_ipa_apps(ipa_path: Path, tmp_dir: Path) -> list[Path]:
    with zipfile.ZipFile(ipa_path) as archive:
        for member in archive.infolist():
            if member.is_dir() or ((member.external_attr >> 16) & 0o170000) == 0o120000:
                continue
            parts = Path(member.filename).parts
            if len(parts) < 3 or parts[0] != "Payload" or not parts[1].endswith(".app") or ".." in parts:
                continue
            # Only unpack Info.plist or top-level / MacOS executables inside the app bundle.
            rel = Path(*parts)
            is_plist = parts[2:] in (("Info.plist",), ("Contents", "Info.plist"))
            is_top_entry = len(parts) == 3 or (len(parts) == 5 and parts[2:4] == ("Contents", "MacOS"))
            if not (is_plist or is_top_entry):
                continue
            if not is_plist:
                with archive.open(member) as stream:
                    if not is_macho(stream.read(8)):
                        continue
            target = (tmp_dir / rel).resolve()
            if not str(target).startswith(str(tmp_dir.resolve()) + os.sep):
                continue
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(archive.read(member))
    payload = tmp_dir / "Payload"
    apps = sorted(p for p in payload.glob("*.app") if p.is_dir()) if payload.is_dir() else []
    if not apps:
        raise CheckError(f"no .app bundle found inside {ipa_path}")
    return apps


def check(path: str, required=REQUIRED_CONFORMANCES, run=None) -> tuple[int, list[str]]:
    """Inspect a Mach-O binary, .app bundle, .xcarchive, or .ipa and return (binaries_checked, failures)."""
    target = Path(path.rstrip("/") or path)
    if not target.exists():
        raise CheckError(f"{path} does not exist")

    if target.is_file() and target.suffix == ".ipa":
        with tempfile.TemporaryDirectory(prefix="check-swift-conformances-") as tmp:
            try:
                apps = _extract_ipa_apps(target, Path(tmp))
            except (OSError, zipfile.BadZipFile) as error:
                raise CheckError(f"{path}: {error}") from error
            return _check_apps(apps, required=required, run=run)

    if target.is_dir() and target.suffix == ".xcarchive":
        apps_dir = target / "Products" / "Applications"
        apps = sorted(p for p in apps_dir.glob("*.app") if p.is_dir()) if apps_dir.is_dir() else []
        if not apps:
            raise CheckError(f"no .app bundle found under {apps_dir}")
        return _check_apps(apps, required=required, run=run)

    if target.is_dir() and target.suffix == ".app":
        return _check_apps([target], required=required, run=run)

    if target.is_file():
        return 1, check_binary(target, required=required, run=run)

    raise CheckError(f"unsupported target {path}; pass a Mach-O executable, .app, .xcarchive, or .ipa")


def _check_apps(apps: list[Path], required, run) -> tuple[int, list[str]]:
    checked = 0
    failures: list[str] = []
    for app in apps:
        for exe in _app_executables(app):
            checked += 1
            failures.extend(check_binary(exe, required=required, run=run))
    return checked, failures


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("target", nargs="+", help="Mach-O executable, .app bundle, .xcarchive, or .ipa")
    args = parser.parse_args(argv)

    total_checked = 0
    all_failures: list[str] = []
    for target in args.target:
        try:
            checked, failures = check(target)
        except CheckError as error:
            print(f"check_swift_conformances: FAIL {error}", file=sys.stderr)
            return 1
        total_checked += checked
        all_failures.extend(failures)

    if all_failures:
        for failure in all_failures:
            print(f"check_swift_conformances: FAIL {failure}", file=sys.stderr)
        return 1
    print(
        f"swift conformances OK ({len(REQUIRED_CONFORMANCES)} required conformances verified across "
        f"{total_checked} executable{'s' if total_checked != 1 else ''})"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
