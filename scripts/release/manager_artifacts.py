"""Validate fixed manager packages without publishing any Hub or node pointer."""
import json
from pathlib import Path
import re
import stat

from node_artifacts import PLATFORMS, verify_archive


def _is_valid_build(value):
    return (type(value) is int or isinstance(value, str)) and bool(re.fullmatch(r'[0-9]{12}', str(value)))


def manager_manifest(directory, source=None, build=None):
    """Return checked metadata, None if absent; archives must retain their exact bytes."""
    directory = Path(directory)
    path = directory / 'manager-manifest.json'
    if not path.exists() and not path.is_symlink():
        return None
    if not stat.S_ISREG(path.lstat().st_mode):
        raise ValueError('Manager manifest must be a regular non-symlink file')
    latest_path = directory / 'latest.json'
    if not stat.S_ISREG(latest_path.lstat().st_mode):
        raise ValueError('Validated release manifest must be a regular non-symlink file')
    manifest = json.loads(path.read_text())
    latest = json.loads(latest_path.read_text())
    if not isinstance(manifest, dict) or not isinstance(latest, dict):
        raise ValueError('Manager artifacts differ from the validated release')
    manifest_files = manifest.get('files')
    latest_files = latest.get('files')
    if (not isinstance(manifest_files, dict) or not isinstance(latest_files, dict)
            or any(manifest.get(key) != latest.get(key) or type(manifest.get(key)) is not type(latest.get(key))
                   for key in ('version', 'build', 'commit'))
            or set(manifest_files) != PLATFORMS
            or manifest.get('programs') or manifest.get('nodes')
            or set(latest_files) != {'linux-amd64'}
            or manifest_files['linux-amd64'] != latest_files['linux-amd64']):
        raise ValueError('Manager artifacts differ from the validated release')
    commit = manifest.get('commit')
    manifest_build = manifest.get('build')
    if (not isinstance(commit, str) or not re.fullmatch(r'[0-9a-f]{40}', commit)
            or not _is_valid_build(manifest_build)
            or manifest.get('version') != f"master-{commit[:12]}-{manifest_build}"):
        raise ValueError('Manager version is not bound to its source and build')
    if ((source is not None and commit != source)
            or (build is not None and (not _is_valid_build(build) or str(manifest_build) != str(build)))):
        raise ValueError('Manager cache differs from the pinned source and build')
    for artifact in manifest_files.values():
        verify_archive(directory, artifact)
    return manifest
