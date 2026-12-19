#!/usr/bin/env python3
"""The repository's symlinks as git records them, also in a checkout that has none (#32941).

Git records a symlink as mode 120000 with its target as the blob. Where core.symlinks is false (Git for Windows'
default: making a symlink there needs Developer Mode or an administrator), checkout writes a plain file holding the
target instead, so os.readlink fails and Path.is_symlink() is false although the repository holds a symlink. A check
about what the repository holds asks this module:

    checkout_stand_ins(root)   {repository path: target} for each tracked symlink the work tree holds as git's stand-in
    is_stand_in(path)          whether `path` is such a stand-in
    readlink(path)             os.readlink for a real symlink, the recorded target for a stand-in (OSError otherwise)

A plain file counts as a stand-in only where git writes them (core.symlinks is false), the index records its path as a
symlink, and the file still holds exactly the recorded target, so git sees no change. A file that replaced the symlink,
a symlink that was never staged, and every checkout where git makes real symlinks (macOS, Linux) stay what the work
tree says: a check through this module catches what it caught before.
"""
import errno
import os
from pathlib import Path
import subprocess

SYMLINK_MODE = b"120000"


def _git(root, *args, data=None):
    return subprocess.run(["git", "-C", str(root), *args], input=data, capture_output=True, check=True,
                          timeout=60).stdout


def _blobs(root, names):
    """The contents of the blobs `names` (object names), read with one `git cat-file --batch`."""
    output = _git(root, "cat-file", "--batch", data=b"".join(name + b"\n" for name in names))
    contents, offset = [], 0
    for name in names:
        end = output.index(b"\n", offset)
        header = output[offset:end].split(b" ")
        if len(header) != 3 or header[0] != name or header[1] != b"blob":
            raise RuntimeError("git cat-file --batch: unexpected answer for %s" % name.decode())
        size = int(header[2])
        contents.append(output[end + 1:end + 1 + size])
        offset = end + 1 + size + 1  # the content is followed by a newline
    return contents


def checkout_stand_ins(root):
    """{repository path ("/" separated): target} for the tracked symlinks the work tree at `root` (the top of a
    repository) holds as the plain files git writes where core.symlinks is false. Empty where git makes symlinks."""
    root = Path(root)
    try:
        if _git(root, "config", "--bool", "core.symlinks").strip() != b"false":
            return {}
        listed = _git(root, "ls-files", "--stage", "-z")
    except subprocess.CalledProcessError:  # unset (git makes symlinks), or not a repository: nothing recorded here
        return {}
    entries = []
    for record in filter(None, listed.split(b"\0")):
        info, _, name = record.partition(b"\t")
        mode, blob, _stage = info.split(b" ")
        if mode == SYMLINK_MODE:
            entries.append((os.fsdecode(name), blob))
    if not entries:
        return {}
    stand_ins = {}
    for (name, _), target in zip(entries, _blobs(root, [blob for _, blob in entries])):
        file = root / name
        if not file.is_symlink() and file.is_file() and file.read_bytes() == target:
            stand_ins[name] = os.fsdecode(target)
    return stand_ins


def _top_and_name(path):
    path = Path(os.path.abspath(path))
    try:
        top = Path(os.fsdecode(_git(path.parent, "rev-parse", "--show-toplevel").strip()))
    except (subprocess.CalledProcessError, FileNotFoundError, NotADirectoryError):
        return None, None
    return top, Path(os.path.relpath(path, top)).as_posix()


def is_stand_in(path):
    """Whether `path` is the plain file git wrote for a tracked symlink (core.symlinks false)."""
    if Path(path).is_symlink() or not Path(path).is_file():
        return False
    top, name = _top_and_name(path)
    return top is not None and name in checkout_stand_ins(top)


def readlink(path):
    """The target of the symlink at `path`: os.readlink for a real one, the target git records for a stand-in."""
    if Path(path).is_symlink():
        return os.readlink(path)
    top, name = _top_and_name(path)
    stand_ins = checkout_stand_ins(top) if top is not None else {}
    if name not in stand_ins:
        raise OSError(errno.EINVAL, "not a symlink in the work tree or in the repository", str(path))
    return stand_ins[name]
