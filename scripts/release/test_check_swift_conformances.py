"""Tests for scripts/release/check_swift_conformances.py (#17178).

Synthesizes thin and universal 64-bit Mach-O images containing `__TEXT,__swift5_proto`, context descriptors, and
`xcrun dyld_info -fixups` outputs so the conformance checker runs hermetically without Xcode or built archives.
"""
from __future__ import annotations

import contextlib
import io
from pathlib import Path
import plistlib
import struct
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(HERE))
import check_swift_conformances as csc  # noqa: E402

PAGE_VM = 0x100000000


def _pad4(buf: bytearray):
    while len(buf) % 4 != 0:
        buf.append(0)


def _pad8(buf: bytearray):
    while len(buf) % 8 != 0:
        buf.append(0)


def build_macho64(
    conformances,
    *,
    cputype: int = 0x0100000C,
    include_proto_section: bool = True,
    corrupt_proto_size: bool = False,
):
    """Build a synthetic stripped 64-bit Mach-O binary and matching `dyld_info -fixups` text.

    Each conformance tuple is:
        (module_name, type_kind, type_name, protocol_spec, type_ref_kind, proto_indirect)
    where `protocol_spec` is either `(proto_module, proto_name)` for a local descriptor or
    a string bind target such as `"SwiftUI/_$s7SwiftUI4ViewMp"`.
    """
    text_body = bytearray()
    cstrings: dict[str, int] = {}

    def add_cstr(value: str) -> int:
        if value in cstrings:
            return cstrings[value]
        off = len(text_body)
        text_body.extend(value.encode("utf-8") + b"\x00")
        cstrings[value] = off
        return off

    modules: dict[str, int] = {}

    def add_module(name: str) -> int:
        if name in modules:
            return modules[name]
        name_off = add_cstr(name)
        _pad4(text_body)
        off = len(text_body)
        # ModuleContextDescriptor: flags (kind=0), parent=0, name_rel
        text_body.extend(struct.pack("<Iii", csc.KIND_MODULE, 0, name_off - (off + 8)))
        modules[name] = off
        return off

    types: dict[tuple[str, int, str], int] = {}

    def add_nominal(mod: str, kind: int, name: str) -> int:
        key = (mod, kind, name)
        if key in types:
            return types[key]
        mod_off = add_module(mod)
        name_off = add_cstr(name)
        _pad4(text_body)
        off = len(text_body)
        # TypeContextDescriptor: flags, parent_rel, name_rel, access_rel, fields_rel
        text_body.extend(struct.pack("<Iiiii", kind, mod_off - (off + 4), name_off - (off + 8), 0, 0))
        types[key] = off
        return off

    local_protocols: dict[tuple[str, str], int] = {}

    def add_protocol(mod: str, name: str) -> int:
        key = (mod, name)
        if key in local_protocols:
            return local_protocols[key]
        mod_off = add_module(mod)
        name_off = add_cstr(name)
        _pad4(text_body)
        off = len(text_body)
        text_body.extend(struct.pack("<Iii", csc.KIND_PROTOCOL, mod_off - (off + 4), name_off - (off + 8)))
        local_protocols[key] = off
        return off

    got_entries: list[tuple[str, object]] = []

    def add_got_bind(target: str) -> int:
        idx = len(got_entries)
        got_entries.append(("bind", target))
        return idx

    def add_got_rebase(text_off: int, raw_fallback: bool = False) -> int:
        idx = len(got_entries)
        got_entries.append(("raw" if raw_fallback else "rebase", text_off))
        return idx

    descriptors: list[tuple[int, int, int, int]] = []
    for item in conformances:
        mod, type_kind, type_name, proto_spec, type_ref_kind, proto_indirect = item
        raw_fallback = False
        if isinstance(type_ref_kind, tuple):
            type_ref_kind, raw_fallback = type_ref_kind
        type_off = add_nominal(mod, type_kind, type_name)
        if isinstance(proto_spec, tuple):
            proto_off = add_protocol(*proto_spec)
            proto_ref = ("got_rebase", add_got_rebase(proto_off)) if proto_indirect else ("direct", proto_off)
        else:
            proto_ref = ("got_bind", add_got_bind(proto_spec))
        descriptors.append((proto_ref, type_off, type_ref_kind, raw_fallback))

    # Reserve exact space before laying out __TEXT and __DATA_CONST segments:
    # mach_header_64 (32) + 2 * LC_SEGMENT_64 (72 each) + up to 2 sections in __TEXT + 1 in __DATA_CONST (80 each).
    n_text_sects = 2 if include_proto_section else 1
    cmd_size_text = 72 + n_text_sects * 80
    cmd_size_data = 72 + 80
    sizeofcmds = cmd_size_text + cmd_size_data
    text_fileoff = 32 + sizeofcmds

    # Wait until we know descriptors + proto_entries size, then place data_const right after text_segment.
    _pad4(text_body)
    desc_start = len(text_body)
    desc_bytes = bytearray()
    desc_offsets = []
    # Temporary placeholders; we patch exact offsets once data_const_vm is fixed.
    for _ in descriptors:
        desc_offsets.append(desc_start + len(desc_bytes))
        desc_bytes.extend(b"\x00" * 16)

    proto_sec_off_in_text = desc_start + len(desc_bytes)
    proto_bytes = bytearray(b"\x00" * (len(descriptors) * 4))
    if corrupt_proto_size:
        proto_bytes.extend(b"\x00\x00")

    text_total = proto_sec_off_in_text + len(proto_bytes)
    while (text_fileoff + text_total) % 8 != 0:
        proto_bytes.append(0)
        text_total += 1
    data_fileoff = text_fileoff + text_total
    data_vm = PAGE_VM + data_fileoff

    # Patch ProtocolConformanceDescriptors and __swift5_proto relative offsets.
    for idx, (proto_ref, type_off, type_ref_kind, raw_fallback) in enumerate(descriptors):
        d_off = desc_offsets[idx]
        d_vm = PAGE_VM + text_fileoff + d_off
        if proto_ref[0] == "direct":
            proto_vm = PAGE_VM + text_fileoff + proto_ref[1]
            proto_rel = proto_vm - d_vm
        else:
            slot_vm = data_vm + proto_ref[1] * 8
            proto_rel = (slot_vm - d_vm) | 1

        if type_ref_kind == csc.TYPE_REF_DIRECT:
            type_vm = PAGE_VM + text_fileoff + type_off
            type_rel = type_vm - (d_vm + 4)
        else:
            got_idx = add_got_rebase(type_off, raw_fallback=raw_fallback)
            slot_vm = data_vm + got_idx * 8
            type_rel = slot_vm - (d_vm + 4)

        flags = (type_ref_kind & 0x7) << 3
        struct.pack_into("<iiiI", desc_bytes, d_off - desc_start, proto_rel, type_rel, 0, flags)

        p_entry_vm = PAGE_VM + text_fileoff + proto_sec_off_in_text + idx * 4
        struct.pack_into("<i", proto_bytes, idx * 4, d_vm - p_entry_vm)

    got_bytes = bytearray()
    fixup_lines = [f"fixture [{csc._arch_name(cputype)}]:", "    -fixups:"]
    for idx, (kind, payload) in enumerate(got_entries):
        slot_vm = data_vm + idx * 8
        if kind == "bind":
            got_bytes.extend(b"\x00" * 8)
            fixup_lines.append(f"        __DATA_CONST    __got            0x{slot_vm:08X}           bind  {payload}")
        elif kind == "rebase":
            target_vm = PAGE_VM + text_fileoff + payload
            got_bytes.extend(b"\x00" * 8)
            fixup_lines.append(f"        __DATA_CONST    __got            0x{slot_vm:08X}         rebase  0x{target_vm:08X}")
        else:
            target_vm = PAGE_VM + text_fileoff + payload
            got_bytes.extend(struct.pack("<Q", target_vm))

    text_seg_size = text_fileoff + text_total
    data_seg_size = len(got_bytes)

    buf = bytearray()
    buf.extend(struct.pack("<IIIIIIII", csc.MH_MAGIC_64, cputype, 0, 2, 2, sizeofcmds, 0, 0))
    # __TEXT segment (covers fileoff 0..text_seg_size)
    buf.extend(struct.pack(
        "<II16sQQQQIIII",
        csc.LC_SEGMENT_64,
        cmd_size_text,
        b"__TEXT",
        PAGE_VM,
        text_seg_size,
        0,
        text_seg_size,
        5,
        5,
        n_text_sects,
        0,
    ))
    buf.extend(struct.pack(
        "<16s16sQQIIIIIIII",
        b"__text",
        b"__TEXT",
        PAGE_VM + text_fileoff,
        desc_start + len(desc_bytes),
        text_fileoff,
        2,
        0,
        0,
        0,
        0,
        0,
        0,
    ))
    if include_proto_section:
        proto_len = (len(descriptors) * 4) + (2 if corrupt_proto_size else 0)
        buf.extend(struct.pack(
            "<16s16sQQIIIIIIII",
            b"__swift5_proto",
            b"__TEXT",
            PAGE_VM + text_fileoff + proto_sec_off_in_text,
            proto_len,
            text_fileoff + proto_sec_off_in_text,
            2,
            0,
            0,
            0,
            0,
            0,
            0,
        ))

    buf.extend(struct.pack(
        "<II16sQQQQIIII",
        csc.LC_SEGMENT_64,
        cmd_size_data,
        b"__DATA_CONST",
        data_vm,
        data_seg_size,
        data_fileoff,
        data_seg_size,
        3,
        3,
        1,
        0,
    ))
    buf.extend(struct.pack(
        "<16s16sQQIIIIIIII",
        b"__got",
        b"__DATA_CONST",
        data_vm,
        data_seg_size,
        data_fileoff,
        3,
        0,
        0,
        0,
        0,
        0,
        0,
    ))
    assert len(buf) == text_fileoff
    buf.extend(text_body)
    buf.extend(desc_bytes)
    buf.extend(proto_bytes)
    assert len(buf) == data_fileoff
    buf.extend(got_bytes)
    return bytes(buf), "\n".join(fixup_lines) + "\n"


def build_fat(slices):
    """Wrap [(cputype, slice_bytes)] into a universal FAT_MAGIC Mach-O."""
    header_size = 8 + len(slices) * 20
    offset = header_size
    entries = []
    body = bytearray()
    for cputype, data in slices:
        entries.append(struct.pack(">IIIII", cputype, 0, offset, len(data), 3))
        body.extend(data)
        offset += len(data)
    return struct.pack(">II", csc.FAT_MAGIC, len(slices)) + b"".join(entries) + bytes(body)


class FakeDyldInfo:
    def __init__(self, responses):
        self.responses = responses
        self.calls = []

    def __call__(self, cmd, **kwargs):
        self.calls.append(cmd)
        assert cmd[:3] == ["xcrun", "dyld_info", "-fixups"]
        assert kwargs.get("timeout"), kwargs
        key = cmd[4] if "-arch" in cmd else ""
        answer = self.responses[key]
        if isinstance(answer, Exception):
            raise answer
        if isinstance(answer, subprocess.CompletedProcess):
            return answer
        return subprocess.CompletedProcess(cmd, 0, answer, "")


ALL_REQUIRED = [
    ("MarkdownUI", csc.KIND_ENUM, "BlockNode", "SwiftUI/_$s7SwiftUI4ViewMp", csc.TYPE_REF_INDIRECT, True),
    ("MarkdownUI", csc.KIND_STRUCT, "Markdown", "SwiftUI/_$s7SwiftUI4ViewMp", csc.TYPE_REF_DIRECT, True),
    ("MarkdownUI", csc.KIND_STRUCT, "BlockSequence", "SwiftUI/_$s7SwiftUI4ViewMp", csc.TYPE_REF_DIRECT, True),
]


class ConformanceDecodingTests(unittest.TestCase):
    def test_valid_macho_passes_with_indirect_blocknode_conformance(self):
        binary_bytes, fixups = build_macho64(ALL_REQUIRED)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp, "Persona")
            path.write_bytes(binary_bytes)
            failures = csc.check_binary(path, run=FakeDyldInfo({"": fixups}))
            self.assertEqual(failures, [])

    def test_missing_blocknode_view_conformance_fails_reproducing_17178(self):
        # Markdown and BlockSequence conform to View and BlockNode conforms to Hashable,
        # but BlockNode+View.o was omitted so BlockNode: SwiftUI.View is absent (#17178).
        broken = [
            ("MarkdownUI", csc.KIND_ENUM, "BlockNode", "libswiftCore/_$sSHMp", csc.TYPE_REF_DIRECT, True),
            ("MarkdownUI", csc.KIND_STRUCT, "Markdown", "SwiftUI/_$s7SwiftUI4ViewMp", csc.TYPE_REF_DIRECT, True),
            ("MarkdownUI", csc.KIND_STRUCT, "BlockSequence", "SwiftUI/_$s7SwiftUI4ViewMp", csc.TYPE_REF_DIRECT, True),
        ]
        binary_bytes, fixups = build_macho64(broken)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp, "Persona")
            path.write_bytes(binary_bytes)
            failures = csc.check_binary(path, run=FakeDyldInfo({"": fixups}))
            self.assertEqual(failures, ["Persona: missing conformance MarkdownUI.BlockNode: SwiftUI.View"])

    def test_direct_and_raw_pointer_indirect_conformances_both_resolve(self):
        conformances = [
            # Raw 64-bit pointer in __got (non-chained fixups rebase fallback) + local direct protocol descriptor
            ("MarkdownUI", csc.KIND_ENUM, "BlockNode", ("SwiftUI", "View"), (csc.TYPE_REF_INDIRECT, True), False),
            # Local indirect GOT protocol descriptor
            ("MarkdownUI", csc.KIND_STRUCT, "Markdown", ("SwiftUI", "View"), csc.TYPE_REF_DIRECT, True),
            ("MarkdownUI", csc.KIND_STRUCT, "BlockSequence", "SwiftUI/_$s7SwiftUI4ViewMp", csc.TYPE_REF_DIRECT, True),
        ]
        binary_bytes, fixups = build_macho64(conformances)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp, "Persona")
            path.write_bytes(binary_bytes)
            self.assertEqual(csc.check_binary(path, run=FakeDyldInfo({"": fixups})), [])

    def test_universal_binary_checks_every_architecture_slice(self):
        good_arm64, fixups_arm64 = build_macho64(ALL_REQUIRED, cputype=0x0100000C)
        bad_x86, fixups_x86 = build_macho64(ALL_REQUIRED[1:], cputype=0x01000007)
        fat = build_fat([(0x0100000C, good_arm64), (0x01000007, bad_x86)])
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp, "Persona")
            path.write_bytes(fat)
            fake = FakeDyldInfo({"arm64": fixups_arm64, "x86_64": fixups_x86})
            failures = csc.check_binary(path, run=fake)
            self.assertEqual(failures, ["Persona [x86_64]: missing conformance MarkdownUI.BlockNode: SwiftUI.View"])
            self.assertEqual(len(fake.calls), 2)

    def test_decode_swift_protocol_descriptor_symbol(self):
        self.assertEqual(csc.decode_swift_protocol_descriptor_symbol("SwiftUI/_$s7SwiftUI4ViewMp"), "SwiftUI.View")
        self.assertEqual(
            csc.decode_swift_protocol_descriptor_symbol("SwiftUI.framework/SwiftUI/_$s7SwiftUI4ViewMp"),
            "SwiftUI.View",
        )
        self.assertEqual(
            csc.decode_swift_protocol_descriptor_symbol("/System/Library/Frameworks/SwiftUI.framework/SwiftUI/_$s7SwiftUI4ViewMp + 0x0"),
            "SwiftUI.View",
        )
        self.assertEqual(
            csc.decode_swift_protocol_descriptor_symbol("SwiftUI/_$s7SwiftUI4ViewMp (0/0)"),
            "SwiftUI.View",
        )
        self.assertEqual(csc.decode_swift_protocol_descriptor_symbol("_$s10MarkdownUI9TextStyleMp"), "MarkdownUI.TextStyle")
        self.assertIsNone(csc.decode_swift_protocol_descriptor_symbol("libswiftCore/_$sSHMp"))
        self.assertIsNone(csc.decode_swift_protocol_descriptor_symbol("_$s7SwiftUI4ViewMn"))
        self.assertIsNone(csc.decode_swift_protocol_descriptor_symbol("_$s\u00b2AB4ViewMp"))


class ContainerAndFailClosedTests(unittest.TestCase):
    def test_app_xcarchive_and_ipa_containers(self):
        good_bytes, fixups = build_macho64(ALL_REQUIRED)
        stub_bytes, stub_fixups = build_macho64([], include_proto_section=False)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            # Release .app
            app = root / "Persona.app"
            app.mkdir()
            (app / "Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": "Persona"}))
            (app / "Persona").write_bytes(good_bytes)
            checked, failures = csc.check(str(app), run=FakeDyldInfo({"": fixups}))
            self.assertEqual((checked, failures), (1, []))

            # Debug .app with stub + Persona.debug.dylib
            debug_app = root / "Debug.app"
            debug_app.mkdir()
            (debug_app / "Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": "Persona"}))
            (debug_app / "Persona").write_bytes(stub_bytes)
            (debug_app / "Persona.debug.dylib").write_bytes(good_bytes)
            checked, failures = csc.check(str(debug_app), run=FakeDyldInfo({"": fixups}))
            self.assertEqual((checked, failures), (1, []))

            # Debug .app whose stub carries a zero-sized __TEXT,__swift5_proto section must still inspect debug.dylib
            empty_sec_stub, _ = build_macho64([], include_proto_section=True)
            empty_sec_app = root / "EmptyProtoDebug.app"
            empty_sec_app.mkdir()
            (empty_sec_app / "Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": "Persona"}))
            (empty_sec_app / "Persona").write_bytes(empty_sec_stub)
            (empty_sec_app / "Persona.debug.dylib").write_bytes(good_bytes)
            checked, failures = csc.check(str(empty_sec_app), run=FakeDyldInfo({"": fixups}))
            self.assertEqual((checked, failures), (1, []))

            # .xcarchive
            xcarchive = root / "Persona.xcarchive"
            archived_app = xcarchive / "Products" / "Applications" / "Persona.app"
            archived_app.mkdir(parents=True)
            (archived_app / "Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": "Persona"}))
            (archived_app / "Persona").write_bytes(good_bytes)
            checked, failures = csc.check(str(xcarchive), run=FakeDyldInfo({"": fixups}))
            self.assertEqual((checked, failures), (1, []))

            # .ipa
            ipa = root / "Persona.ipa"
            with zipfile.ZipFile(ipa, "w") as zf:
                zf.writestr("Payload/Persona.app/Info.plist", plistlib.dumps({"CFBundleExecutable": "Persona"}))
                zf.writestr("Payload/Persona.app/Persona", good_bytes)
            checked, failures = csc.check(str(ipa), run=FakeDyldInfo({"": fixups}))
            self.assertEqual((checked, failures), (1, []))
            self.assertEqual(stub_fixups.count("bind"), 0)

    def test_errors_and_corrupt_inputs_fail_closed(self):
        good_bytes, _ = build_macho64(ALL_REQUIRED)
        corrupt_proto, fixups = build_macho64(ALL_REQUIRED, corrupt_proto_size=True)
        no_proto, no_proto_fixups = build_macho64([], include_proto_section=False)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with self.assertRaises(csc.CheckError):
                csc.check(str(root / "missing"))

            non_macho = root / "text"
            non_macho.write_text("not a binary\n")
            with self.assertRaises(csc.CheckError):
                csc.check(str(non_macho))

            corrupt_path = root / "corrupt"
            corrupt_path.write_bytes(corrupt_proto)
            with self.assertRaises(csc.CheckError):
                csc.check(str(corrupt_path), run=FakeDyldInfo({"": fixups}))

            empty_proto_path = root / "stub"
            empty_proto_path.write_bytes(no_proto)
            _, failures = csc.check(str(empty_proto_path), run=FakeDyldInfo({"": no_proto_fixups}))
            self.assertEqual(len(failures), len(csc.REQUIRED_CONFORMANCES))

            good_path = root / "good"
            good_path.write_bytes(good_bytes)
            for bad in (
                subprocess.CompletedProcess([], 1, "", "dyld_info error"),
                subprocess.CompletedProcess([], 0, fixups, "unexpected warning"),
                FileNotFoundError("xcrun"),
                subprocess.TimeoutExpired(["xcrun"], 120),
            ):
                with self.subTest(bad=bad), self.assertRaises(csc.CheckError):
                    csc.check(str(good_path), run=FakeDyldInfo({"": bad}))

            # CFBundleExecutable must stay within the app's executable directory
            outside = root / "OutsideExec"
            outside.write_bytes(good_bytes)
            for bad_exe in ("../OutsideExec", "sub/Persona", ".."):
                bad_app = root / "BadExe.app"
                bad_app.mkdir(exist_ok=True)
                (bad_app / "Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": bad_exe}))
                with self.subTest(bad_exe=bad_exe), self.assertRaises(csc.CheckError):
                    csc.check(str(bad_app), run=FakeDyldInfo({"": fixups}))

    def test_cli_exits_nonzero_on_failure(self):
        broken, fixups = build_macho64(ALL_REQUIRED[1:])
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp, "Persona")
            path.write_bytes(broken)
            stderr = io.StringIO()
            with patch.object(csc.subprocess, "run", side_effect=FakeDyldInfo({"": fixups})), \
                 contextlib.redirect_stderr(stderr):
                code = csc.main([str(path)])
            self.assertEqual(code, 1)
            self.assertIn("MarkdownUI.BlockNode: SwiftUI.View", stderr.getvalue())


class ReleaseScriptIntegrationTests(unittest.TestCase):
    def test_release_sh_checks_swift_conformances_before_export_and_upload(self):
        release_sh = (ROOT / "scripts" / "release" / "release.sh").read_text(encoding="utf-8")
        check_cmd = 'python3 scripts/release/check_swift_conformances.py "$APP/Persona"\n'
        self.assertIn(check_cmd, release_sh)
        self.assertLess(release_sh.index(check_cmd), release_sh.index("xcodebuild -exportArchive"))


if __name__ == "__main__":
    unittest.main()
