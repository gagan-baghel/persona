"""Validate and atomically publish immutable node packages beside a confirmed Hub."""
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess

PLATFORMS = {'linux-amd64', 'darwin-arm64'}
_BUILDINFO_MAGIC = b'\xff Go buildinf:'
_BUILDINFO_START = bytes.fromhex('3077af0c9274080241e1c107e6d618e6')
_BUILDINFO_END = bytes.fromhex('f932433186182072008242104116d8f2')


def node_files(manifest):
    """Yield each program, platform and descriptor, including legacy personad-only releases."""
    for platform, artifact in manifest['files'].items():
        yield 'personad', platform, artifact
    for program, files in manifest.get('nodes', {}).items():
        for platform, artifact in files.items():
            yield program, platform, artifact


def validate_node_manifest(manifest):
    if not isinstance(manifest, dict):
        raise ValueError('Invalid node release identity')
    version = manifest.get('version', '')
    commit = manifest.get('commit', '')
    build = manifest.get('build')
    if (not isinstance(version, str) or not re.fullmatch(r'master-[0-9a-f]{12}-[0-9]{12}', version)
            or not isinstance(commit, str) or not re.fullmatch(r'[0-9a-f]{40}', commit)
            or type(build) is not int or version != f"master-{commit[:12]}-{build}"):
        raise ValueError('Invalid node release identity')
    files = manifest.get('files')
    if not isinstance(files, dict) or set(files) != PLATFORMS or manifest.get('programs'):
        raise ValueError('Unexpected node platform or program')
    if 'nodes' in manifest:
        nodes = manifest['nodes']
        if (not isinstance(nodes, dict) or set(nodes) != {'persona-node'}
                or not isinstance(nodes['persona-node'], dict) or set(nodes['persona-node']) != PLATFORMS):
            raise ValueError('Unexpected node platform or program')


def _stream_sha256(stream):
    hasher = hashlib.sha256()
    while True:
        chunk = stream.read(1024 * 1024)
        if not chunk:
            return hasher.hexdigest()
        hasher.update(chunk)


def digest(path):
    with Path(path).open('rb') as stream:
        return _stream_sha256(stream)


def node_manifest(artifact_dir, hub_manifest):
    path = Path(artifact_dir) / 'node-manifest.json'
    if not path.exists():
        return None
    manifest = json.loads(path.read_text())
    if not isinstance(manifest, dict) or not isinstance(hub_manifest, dict):
        raise ValueError('Invalid node release identity')
    for key in ('version', 'build', 'commit'):
        if manifest.get(key) != hub_manifest.get(key) or type(manifest.get(key)) is not type(hub_manifest.get(key)):
            raise ValueError('Node source differs from the Hub release')
    validate_node_manifest(manifest)
    hub_files = hub_manifest.get('files')
    if not isinstance(hub_files, dict) or manifest['files']['linux-amd64'] != hub_files.get('linux-amd64'):
        raise ValueError('Linux node must be the verified Hub binary')
    return manifest


def verify_archive(directory, artifact):
    if not isinstance(artifact, dict):
        raise ValueError('Invalid node artifact descriptor')
    name = artifact.get('name')
    size = artifact.get('size')
    sha256 = artifact.get('sha256')
    binary_sha256 = artifact.get('binary_sha256')
    if (not isinstance(name, str) or Path(name).name != name or not name.endswith('.gz')
            or type(size) is not int or size < 0
            or not isinstance(sha256, str) or not isinstance(binary_sha256, str)):
        raise ValueError('Invalid node artifact name')
    source = Path(directory) / name
    if not stat.S_ISREG(source.lstat().st_mode):
        raise ValueError('Node archive must be a regular non-symlink file')
    if source.stat().st_size != size or digest(source) != sha256:
        raise ValueError('Node compressed checksum mismatch')
    with gzip.open(source, 'rb') as stream:
        if _stream_sha256(stream) != binary_sha256:
            raise ValueError('Node binary checksum mismatch')
    return source


def verify_binary(path, platform, manifest, program='personad'):
    """Read the executable header and inline Go build info without executing foreign code."""
    data = Path(path).read_bytes()
    if platform == 'linux-amd64':
        if data[:6] != b'\x7fELF\x02\x01' or data[18:20] != b'\x3e\x00':
            raise ValueError('Node executable platform mismatch')
    elif platform == 'darwin-arm64':
        if data[:8] != b'\xcf\xfa\xed\xfe\x0c\x00\x00\x01':
            raise ValueError('Node executable platform mismatch')
    else:
        raise ValueError('Unexpected node platform')
    def read_string(position):
        size = 0
        for shift in range(0, 70, 7):
            if position >= len(data):
                raise ValueError('Truncated Go build info')
            value = data[position]
            position += 1
            size |= (value & 127) << shift
            if value < 128:
                end = position + size
                if end > len(data):
                    raise ValueError('Truncated Go build info')
                return data[position:end], end
        raise ValueError('Invalid Go build info length')

    modules = []
    search = 0
    while True:
        start = data.find(_BUILDINFO_MAGIC, search)
        if start < 0:
            break
        search = start + 1
        if start % 16 or data[start + 14:start + 16] != b'\x08\x02':
            continue
        try:
            _, position = read_string(start + 32)
            module, _ = read_string(position)
        except ValueError:
            continue
        # Go surrounds the module text with fixed 16-byte framing markers.
        if len(module) < 32 or not module.startswith(_BUILDINFO_START) or not module.endswith(_BUILDINFO_END):
            continue
        try:
            modules.append(module[16:-16].decode('utf-8'))
        except UnicodeDecodeError:
            continue
    if len(modules) != 1:
        raise ValueError('Unsupported Go build info')
    lines = modules[0].splitlines()
    settings = dict(line[6:].split('=', 1) for line in lines if line.startswith('build\t') and '=' in line[6:])
    system, architecture = platform.split('-')
    expected = {'GOOS': system, 'GOARCH': architecture, 'CGO_ENABLED': '0',
                'vcs.revision': manifest['commit'], 'vcs.modified': 'false'}
    if (not lines or lines[0] != f'path\tgithub.com/nwverse/persona/server/cmd/{program}'
            or any(settings.get(key) != value for key, value in expected.items())):
        raise ValueError('Node source or build platform mismatch')


def verify_installed_nodes(directory, manifest):
    if not stat.S_ISDIR(directory.lstat().st_mode):
        raise ValueError('Node release must be a non-symlink directory')
    expected = {'manifest.json'}
    for program, platform, artifact in node_files(manifest):
        binary = directory / f'{program}-{platform}'
        sidecar = binary.with_suffix('.version')
        expected.update((binary.name, sidecar.name))
        if not stat.S_ISREG(binary.lstat().st_mode) or not stat.S_ISREG(sidecar.lstat().st_mode):
            raise ValueError('Node binary and version must be regular non-symlink files')
        if sidecar.read_text().strip() != manifest['version']:
            raise ValueError('Node version sidecar changed')
        if digest(binary) != artifact['binary_sha256']:
            raise ValueError('Node binary checksum changed')
        verify_binary(binary, platform, manifest, program)
    if ({entry.name for entry in directory.iterdir()} != expected
            or not stat.S_ISREG((directory / 'manifest.json').lstat().st_mode)):
        raise ValueError('Unexpected immutable node release contents')


def managed_nodes(root):
    """An existing package pointer is trusted only with its exact immutable manifest."""
    root = Path(root)
    pointer = root / 'bin/nodes'
    if not pointer.exists() and not pointer.is_symlink():
        return True
    if not pointer.is_symlink():
        return False
    try:
        directory = pointer.resolve(strict=True)
        if directory.parent != (root / 'releases/nodes').resolve():
            return False
        manifest = json.loads((directory / 'manifest.json').read_text())
        validate_node_manifest(manifest)
        if manifest['version'] != directory.name:
            return False
        verify_installed_nodes(directory, manifest)
    except (OSError, ValueError, KeyError):
        return False
    return True


def prepare_nodes(root, staged, manifest):
    root, staged = Path(root), Path(staged)
    validate_node_manifest(manifest)
    if not managed_nodes(root):
        raise RuntimeError('Unmanaged node package directory must remain isolated')
    parent = root / 'releases/nodes'
    parent.mkdir(parents=True, exist_ok=True)
    if not stat.S_ISDIR(parent.lstat().st_mode):
        raise ValueError('Node release parent must be a non-symlink directory')
    destination = parent / manifest['version']
    temporary = parent / ('.stage-' + manifest['version'])
    if destination.is_symlink() or temporary.is_symlink():
        raise ValueError('Node release directories must not be symlinks')
    if destination.exists():
        if json.loads((destination / 'manifest.json').read_text()) != manifest:
            raise ValueError('Immutable node manifest changed')
        verify_installed_nodes(destination, manifest)
    else:
        if temporary.exists():
            shutil.rmtree(temporary)
        temporary.mkdir(mode=0o700)
        try:
            for program, platform, artifact in node_files(manifest):
                source = verify_archive(staged, artifact)
                binary = temporary / f'{program}-{platform}'
                with gzip.open(source, 'rb') as reader, binary.open('wb') as writer:
                    shutil.copyfileobj(reader, writer)
                    writer.flush()
                    os.fsync(writer.fileno())
                if digest(binary) != artifact['binary_sha256']:
                    raise ValueError('Extracted node binary checksum mismatch')
                binary.chmod(0o755)
                verify_binary(binary, platform, manifest, program)
                if platform == 'linux-amd64':
                    checked = json.loads(subprocess.check_output([str(binary), 'node-update-check'], timeout=20))
                    expected = dict(version=manifest['version'], os='linux', arch='amd64', program=program)
                    # The identity must match exactly; capabilities the node announces beside it
                    # (nodeupdate.Self, e.g. resident_handover) may grow from release to release.
                    if not isinstance(checked, dict) or {key: checked.get(key) for key in expected} != expected:
                        raise ValueError('Native node self-check differs from its manifest')
                with (temporary / (binary.name + '.version')).open('w') as sidecar:
                    sidecar.write(manifest['version'] + '\n')
                    sidecar.flush()
                    os.fsync(sidecar.fileno())
            with (temporary / 'manifest.json').open('w') as metadata:
                metadata.write(json.dumps(manifest, indent=2) + '\n')
                metadata.flush()
                os.fsync(metadata.fileno())
            descriptor = os.open(temporary, os.O_RDONLY)
            try:
                os.fsync(descriptor)
            finally:
                os.close(descriptor)
            os.replace(temporary, destination)
            descriptor = os.open(parent, os.O_RDONLY)
            try:
                os.fsync(descriptor)
            finally:
                os.close(descriptor)
        except Exception:
            if temporary.exists():
                shutil.rmtree(temporary)
            raise
    return destination


def activate_nodes(root, destination, manifest, health):
    root, destination = Path(root), Path(destination)
    validate_node_manifest(manifest)
    if (not isinstance(health, dict) or health.get('ok') is not True
            or health.get('version') != manifest['version']
            or type(health.get('build')) is not int or health.get('build') != manifest['build']):
        raise RuntimeError('The matching Hub must be healthy before node publication')
    if not managed_nodes(root):
        raise RuntimeError('Unmanaged node package directory must remain isolated')
    if destination != root / 'releases/nodes' / manifest['version']:
        raise ValueError('Invalid prepared node directory')
    if json.loads((destination / 'manifest.json').read_text()) != manifest:
        raise ValueError('Prepared node manifest changed')
    verify_installed_nodes(destination, manifest)
    pointer = root / 'bin/nodes'
    next_pointer = root / 'bin/.nodes-next'
    next_pointer.unlink(missing_ok=True)
    next_pointer.symlink_to(destination, target_is_directory=True)
    os.replace(next_pointer, pointer)
    descriptor = os.open(pointer.parent, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)
    return destination


def publish_nodes(root, staged, manifest, health):
    destination = prepare_nodes(root, staged, manifest)
    return activate_nodes(root, destination, manifest, health)


def prune_nodes(root, keep=3):
    """Retain recent managed versions and the active pointer for rollback."""
    if type(keep) is not int or keep < 1:
        raise ValueError('keep must be a positive integer')
    root = Path(root)
    parent = root / 'releases/nodes'
    if not parent.exists() and not parent.is_symlink():
        return
    active = (root / 'bin/nodes').resolve()
    versions = sorted((p for p in parent.iterdir() if p.is_dir() and not p.is_symlink()
                       and re.fullmatch(r'master-[0-9a-f]{12}-[0-9]{12}', p.name)
                       and (p / 'manifest.json').is_file()), key=lambda p: p.stat().st_mtime)
    for old in versions[:-keep]:
        # active is resolved: compare the version resolved too, or a root reached through a linked ancestor (allowed by
        # validate_release_paths; /var on macOS) never matches and the version in use is deleted.
        if old.resolve() != active:
            shutil.rmtree(old)
