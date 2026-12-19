#!/usr/bin/env python3
"""Deliver a verified release over SSH; optionally publish matching node packages without touching Android artifacts."""
import argparse
import json
from pathlib import Path
import re
import shlex
import subprocess
import sys
import time
import socket
import uuid

from node_artifacts import node_files, node_manifest
from hub_release_paths import prepare_remote_staging, release_directory, validate_remote_upload
from urllib.parse import urlsplit

import paramiko

from publisher_io import KEEPALIVE_SECONDS, collect_output


CONNECT_OK = re.compile(rb'HTTP/1\.[01] 200(?: .*)?\Z')


def _has_space_or_control(value):
    return any(ch.isspace() or ord(ch) < 0x20 or ord(ch) == 0x7f for ch in value)


def credential_fields(credentials):
    if not isinstance(credentials, dict):
        raise ValueError('SSH credentials must be a JSON object')
    if 'fields' not in credentials:
        return credentials
    fields = credentials['fields']
    if not isinstance(fields, list):
        raise ValueError('SSH credential fields must be a list')
    values = {}
    for field in fields:
        if not isinstance(field, dict):
            raise ValueError('SSH credential field must be an object')
        for key in (field.get('id'), field.get('label')):
            if key in {'host', 'port', 'username', 'password', 'key_filename'}:
                value = field.get('value', '')
                if key in values and values[key] != value:
                    raise ValueError(f'Ambiguous SSH credential field: {key}')
                values[key] = value
    return values


def _validate_endpoint(credentials):
    host = credentials.get('host')
    if not isinstance(host, str) or not host or _has_space_or_control(host):
        raise ValueError('SSH credentials require a valid host')
    username = credentials.get('username')
    if not isinstance(username, str) or not username or any(ord(ch) < 0x20 or ord(ch) == 0x7f for ch in username):
        raise ValueError('SSH credentials require a valid username')
    raw_port = credentials.get('port')
    if raw_port in (None, ''):
        port = 22
    elif isinstance(raw_port, bool):
        raise ValueError('SSH port must be between 1 and 65535')
    elif isinstance(raw_port, int):
        port = raw_port
    elif isinstance(raw_port, str) and raw_port.isascii() and raw_port.isdigit():
        port = int(raw_port)
    else:
        raise ValueError('SSH port must be between 1 and 65535')
    if not 1 <= port <= 65535:
        raise ValueError('SSH port must be between 1 and 65535')
    return host, port, username


def authentication(credentials):
    """Exactly one login method: a password, or the path of a private key file on this machine."""
    if not isinstance(credentials, dict):
        raise ValueError('SSH credentials must be a JSON object')
    password, key = credentials.get('password'), credentials.get('key_filename')
    if bool(password) == bool(key):
        raise ValueError('SSH credentials need exactly one of password or key_filename')
    if key:
        return {'password': None, 'key_filename': str(Path(key).expanduser())}
    return {'password': password}


def connect_publisher(cfg):
    """Open the configured publisher connection with existing host-key validation."""
    if not isinstance(cfg, dict):
        raise ValueError('Publisher configuration must be a JSON object')
    credentials = credential_fields(json.loads(subprocess.check_output(cfg['credentials_command'])))
    host, port, username = _validate_endpoint(credentials)
    login = authentication(credentials)
    client = paramiko.SSHClient()
    client.load_system_host_keys()
    sock = None
    try:
        for attempt in range(3):
            try:
                sock = None
                if cfg.get('ssh_proxy'):
                    proxy = urlsplit(cfg['ssh_proxy'])
                    if proxy.scheme != 'http' or not proxy.hostname:
                        raise ValueError('ssh_proxy must be an HTTP CONNECT proxy')
                    sock = socket.create_connection((proxy.hostname, proxy.port or 80), timeout=20)
                    target = f'[{host}]:{port}' if ':' in host and not host.startswith('[') else f'{host}:{port}'
                    sock.sendall(f'CONNECT {target} HTTP/1.1\r\nHost: {target}\r\n\r\n'.encode())
                    response = b''
                    while not response.endswith(b'\r\n\r\n'):
                        chunk = sock.recv(1)
                        if not chunk or len(response) > 16384:
                            sock.close()
                            raise OSError('Invalid proxy response')
                        response += chunk
                    status_line = response.split(b'\r\n', 1)[0]
                    if not CONNECT_OK.fullmatch(status_line):
                        sock.close()
                        raise OSError('SSH proxy refused CONNECT')
                client.connect(host, port=port, username=username, **login,
                               look_for_keys=False, allow_agent=False, timeout=20, sock=sock)
                client.get_transport().set_keepalive(KEEPALIVE_SECONDS)
                break
            except OSError:
                client.close()
                if sock is not None:
                    sock.close()
                if attempt == 2:
                    raise
                time.sleep(3)
        return client, sock
    except BaseException:
        client.close()
        if sock is not None:
            sock.close()
        raise


def remote_python(cfg):
    """The remote command that reads the publication program: `remote_python` (default `python3`) followed by `-`.

    The remote side needs Python 3.11 or later; hosts whose `python3` is older name another interpreter here."""
    value = cfg.get('remote_python', 'python3')
    if not isinstance(value, str) or not value or any(character.isspace() for character in value):
        raise ValueError('remote_python must be one program name or path without whitespace')
    return shlex.quote(value) + ' -'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', required=True, type=Path)
    parser.add_argument('--artifact-dir', required=True, type=Path)
    args = parser.parse_args()
    cfg = json.loads(args.config.read_text())
    if not isinstance(cfg, dict):
        raise ValueError('Publisher configuration must be a JSON object')
    manifest = json.loads((args.artifact_dir / 'latest.json').read_text())
    if not isinstance(manifest, dict):
        raise ValueError('Hub manifest must be a JSON object')
    timeout = cfg.get('timeout', 1200)
    if isinstance(timeout, bool) or not isinstance(timeout, (int, float)) or timeout <= 0:
        raise ValueError('Publisher timeout must be a positive number')
    packages = node_manifest(args.artifact_dir, manifest) if cfg.get('publish_nodes', False) else None
    if cfg.get('publish_nodes', False) and packages is None:
        raise ValueError('Matching node packages are required by this publisher')
    remote_root = cfg['remote_root']
    release_root = release_directory(remote_root, cfg.get('release_namespace', 'hub'))
    staged = str(release_root / f'.upload-{manifest["build"]}-{uuid.uuid4().hex}')
    interpreter = remote_python(cfg)
    client, sock = connect_publisher(cfg)
    try:
        with client.open_sftp() as sftp:
            namespace = cfg.get('release_namespace', 'hub')
            prepare_remote_staging(sftp, remote_root, namespace, staged)
            names = ['latest.json', manifest['files']['linux-amd64']['name']]
            if packages:
                names += ['node-manifest.json'] + [artifact['name'] for _, _, artifact in node_files(packages)]
            for name in dict.fromkeys(names):
                destination = validate_remote_upload(sftp, remote_root, namespace, staged, name)
                sftp.put(str(args.artifact_dir / name), destination)
        sources = {name: Path(__file__).with_name(name + '.py').read_text()
                   for name in ['hub_release_paths', 'node_artifacts', 'node_package_mirror', 'promote_hub_release']}
        payload = {'root': remote_root, 'staged': staged, 'timeout': timeout,
                   'publish_nodes': cfg.get('publish_nodes', False),
                   'release_namespace': cfg.get('release_namespace', 'hub')}
        script = "import sys, types\n"
        for name, source in sources.items():
            script += f"module = types.ModuleType({name!r}); sys.modules[{name!r}] = module\n"
            script += f"exec({source!r}, module.__dict__)\n"
        script += 'module.promote(' + repr(payload) + ')\n'
        # The remote publisher checks the candidate before its install polling budget starts.
        exec_timeout = timeout + 12 * 60 + 300
        stdin, stdout, stderr = client.exec_command(interpreter, timeout=exec_timeout)
        stdin.write(script)
        stdin.flush()
        stdin.channel.shutdown_write()
        _, errors, code = collect_output(stdout, stderr, exec_timeout)
        if code:
            raise RuntimeError(f'Hub publisher exited {code}: {errors[-2000:]}')
    finally:
        client.close()
        if sock is not None:
            sock.close()


if __name__ == '__main__':
    main()
