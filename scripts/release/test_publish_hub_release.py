"""SSH publication setup fails closed without leaking proxy connections."""
import copy
import gzip
import hashlib
import http.client
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import MagicMock, Mock, patch

# These setup tests never establish SSH; deployment installs the real dependency.
with patch.dict(sys.modules, {'paramiko': Mock()}):
    import publish_hub_release as publisher
import promote_hub_release as promoter
from promote_hub_release import validate_next
from test_node_artifacts import release


class PublisherSetupTests(unittest.TestCase):
    def test_promotion_declares_protocol_without_assuming_confirmation(self):
        with tempfile.TemporaryDirectory() as directory, patch('urllib.request.urlopen') as open_url:
            root = Path(directory)
            (root / 'hub.json').write_text(json.dumps({'token': 'fixture'}))
            open_url.return_value.__enter__.return_value.read.return_value = b'{}'
            for path, method in [('hub/update/check', 'POST'), ('hub/update/settings', 'PUT')]:
                promoter.api(root, path, method, {})
                req = open_url.call_args.args[0]
                self.assertEqual(req.get_header('X-persona-client-protocol'), '2')
                self.assertEqual(req.get_header('X-persona-min-hub-protocol'), '1')
                self.assertEqual(json.loads(req.data), {})
            promoter.api(root, 'health')
            self.assertFalse(open_url.call_args.args[0].has_header('X-persona-client-protocol'))

    def test_item_custom_labels_and_builtin_ids(self):
        fields = [{'id': 'random-host', 'label': 'host', 'value': 'example.invalid'},
                  {'id': 'random-port', 'label': 'port', 'value': '2222'},
                  {'id': 'username', 'label': 'User', 'value': 'fixture'},
                  {'id': 'password', 'label': 'Password', 'value': 'test-secret'}]
        self.assertEqual(publisher.credential_fields({'fields': fields}),
                         {'host': 'example.invalid', 'port': '2222',
                          'username': 'fixture', 'password': 'test-secret'})
        fields.append({'id': 'duplicate', 'label': 'host', 'value': 'other.invalid'})
        with self.assertRaises(ValueError):
            publisher.credential_fields({'fields': fields})

    def test_proxy_timeout_closes_every_socket(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            config = root / 'config.json'
            config.write_text(json.dumps({'credentials_command': ['credentials'],
                                         'remote_root': '/example',
                                         'ssh_proxy': 'http://proxy.invalid:8080'}))
            (root / 'latest.json').write_text(json.dumps({'build': 1}))
            sockets = [Mock() for _ in range(3)]
            for sock in sockets:
                sock.recv.side_effect = TimeoutError('fixture timeout')
            credentials = json.dumps({'host': 'example.invalid', 'username': 'fixture',
                                      'password': 'test-secret'}).encode()
            with patch('sys.argv', ['publisher', '--config', str(config), '--artifact-dir', directory]), \
                    patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                    patch.object(publisher.paramiko, 'SSHClient'), \
                    patch.object(publisher.socket, 'create_connection', side_effect=sockets), \
                    patch.object(publisher.time, 'sleep'):
                with self.assertRaises(TimeoutError):
                    publisher.main()
            for sock in sockets:
                sock.close.assert_called()

    def test_connected_publisher_enables_existing_transport_keepalive(self):
        credentials = json.dumps({'host': 'example.invalid', 'username': 'fixture',
                                  'password': 'test-secret'}).encode()
        client = Mock()
        with patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client):
            connected, sock = publisher.connect_publisher({'credentials_command': ['credentials']})
        self.assertIs(connected, client)
        self.assertIsNone(sock)
        client.get_transport.return_value.set_keepalive.assert_called_once_with(30)

    def test_key_file_login_offers_only_the_configured_key(self):
        fields = [{'id': 'host', 'value': 'example.invalid'},
                  {'id': 'username', 'value': 'fixture'},
                  {'id': 'key_filename', 'label': 'Key file', 'value': '~/keys/publisher'}]
        client = Mock()
        with patch.object(publisher.subprocess, 'check_output',
                          return_value=json.dumps({'fields': fields}).encode()), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client):
            publisher.connect_publisher({'credentials_command': ['credentials']})
        client.connect.assert_called_once_with(
            'example.invalid', port=22, username='fixture', password=None,
            key_filename=str(Path('~/keys/publisher').expanduser()),
            look_for_keys=False, allow_agent=False, timeout=20, sock=None)

    def test_password_login_is_unchanged(self):
        credentials = json.dumps({'host': 'example.invalid', 'port': '2222', 'username': 'fixture',
                                  'password': 'test-secret'}).encode()
        client = Mock()
        with patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client):
            publisher.connect_publisher({'credentials_command': ['credentials']})
        client.connect.assert_called_once_with(
            'example.invalid', port=2222, username='fixture', password='test-secret',
            look_for_keys=False, allow_agent=False, timeout=20, sock=None)

    def test_login_needs_exactly_one_method_before_connecting(self):
        for extra in ({}, {'password': ''}, {'password': 'test-secret', 'key_filename': '/keys/publisher'}):
            with self.subTest(extra=extra):
                credentials = json.dumps({'host': 'example.invalid', 'username': 'fixture', **extra}).encode()
                with patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                        patch.object(publisher.paramiko, 'SSHClient') as client, \
                        patch.object(publisher.socket, 'create_connection') as connection:
                    with self.assertRaisesRegex(ValueError, 'exactly one of password or key_filename'):
                        publisher.connect_publisher({'credentials_command': ['credentials'],
                                                     'ssh_proxy': 'http://proxy.invalid:8080'})
                client.assert_not_called()
                connection.assert_not_called()

    def test_reconciliation_still_rejects_other_platforms(self):
        manifest = {'files': {'darwin-arm64': {}}, 'build': 1}
        with self.assertRaises(ValueError):
            validate_next(manifest, manifest)

    def test_rolled_back_build_is_rejected_before_publication(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            staged = root / 'releases/hub/.upload-test'
            staged.mkdir(parents=True)
            (root / 'hub.json').write_text('{}')
            (staged / 'latest.json').write_text(json.dumps({'build': 42}))
            state = {'auto': True, 'can_update': True,
                     'latest': {'build': 42, 'bad': True}}
            with patch.object(promoter, 'api', return_value=state) as api, \
                    patch.object(promoter, 'nodes', return_value={}):
                with self.assertRaisesRegex(RuntimeError, 'already rolled back'):
                    promoter.promote({'root': directory, 'staged': str(staged)})
            api.assert_called_once_with(root, 'hub/update')
            self.assertTrue((staged / 'latest.json').exists())
            self.assertFalse((root / 'releases/hub/latest.json').exists())



    def test_unsafe_remote_directory_is_rejected_before_any_put_or_promotion(self):
        for linked in ['releases', 'releases/hub', 'releases/hub-main']:
            with self.subTest(linked=linked), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                runtime = root / 'runtime'
                feed = runtime / 'releases/hub-main'
                feed.mkdir(parents=True)
                (runtime / 'releases/hub').mkdir()
                path = runtime / linked
                moved = path.with_name(path.name + '-real')
                path.rename(moved)
                path.symlink_to(moved, target_is_directory=True)
                config = root / 'config.json'
                config.write_text(json.dumps({'credentials_command': ['credentials'],
                                             'remote_root': str(runtime),
                                             'release_namespace': 'hub-main'}))
                (root / 'latest.json').write_text(json.dumps({
                    'build': 1, 'files': {'linux-amd64': {'name': 'artifact.gz'}}}))
                sftp = Mock()
                sftp.lstat.side_effect = lambda path: Path(path).lstat()
                sftp.normalize.side_effect = lambda path: str(Path(path).resolve(strict=True))
                client = MagicMock()
                client.open_sftp.return_value.__enter__.return_value = sftp
                credentials = json.dumps({'host': 'example.invalid', 'username': 'fixture',
                                          'password': 'test-secret'}).encode()
                with patch('sys.argv', ['publisher', '--config', str(config), '--artifact-dir', directory]), \
                        patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                        patch.object(publisher.paramiko, 'SSHClient', return_value=client):
                    with self.assertRaisesRegex(ValueError, 'non-symlink'):
                        publisher.main()
                sftp.put.assert_not_called()
                client.exec_command.assert_not_called()

    def test_remote_upload_rechecks_paths_before_every_put(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            runtime = root / 'runtime'
            runtime.mkdir()
            config = root / 'config.json'
            config.write_text(json.dumps({'credentials_command': ['credentials'],
                                         'remote_root': str(runtime)}))
            (root / 'latest.json').write_text(json.dumps({
                'build': 1, 'files': {'linux-amd64': {'name': 'artifact.gz'}}}))
            sftp = Mock()
            sftp.lstat.side_effect = lambda path: Path(path).lstat()
            sftp.normalize.side_effect = lambda path: str(Path(path).resolve(strict=True))
            sftp.mkdir.side_effect = lambda path, mode: Path(path).mkdir(mode=mode)
            def replace_staged(local, remote):
                staged = Path(remote).parent
                moved = staged.with_name('.upload-moved')
                staged.rename(moved)
                staged.symlink_to(moved, target_is_directory=True)
            sftp.put.side_effect = replace_staged
            client = MagicMock()
            client.open_sftp.return_value.__enter__.return_value = sftp
            credentials = json.dumps({'host': 'example.invalid', 'username': 'fixture',
                                      'password': 'test-secret'}).encode()
            with patch('sys.argv', ['publisher', '--config', str(config), '--artifact-dir', directory]), \
                    patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                    patch.object(publisher.paramiko, 'SSHClient', return_value=client):
                with self.assertRaisesRegex(ValueError, 'non-symlink'):
                    publisher.main()
            self.assertEqual(sftp.put.call_count, 1)
            client.exec_command.assert_not_called()


    def publish_with(self, extra):
        """Run the hub publisher up to its remote command with SFTP and SSH fakes; return (connect, client)."""
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            runtime = root / 'runtime'
            runtime.mkdir()
            config = root / 'config.json'
            config.write_text(json.dumps({'credentials_command': ['credentials'],
                                         'remote_root': str(runtime), **extra}))
            if extra.get('publish_nodes'):
                packages = release(root, nodes=True)
                hub = copy.deepcopy(packages)
                hub.pop('nodes')
                hub['files'].pop('darwin-arm64')
            else:
                hub = {'build': 1, 'files': {'linux-amd64': {'name': 'artifact.gz'}}}
                (root / 'artifact.gz').write_bytes(b'fixture')
            (root / 'latest.json').write_text(json.dumps(hub))
            sftp = Mock()
            sftp.lstat.side_effect = lambda path: Path(path).lstat()
            sftp.normalize.side_effect = lambda path: str(Path(path).resolve(strict=True))
            sftp.mkdir.side_effect = lambda path, mode: Path(path).mkdir(mode=mode)
            client = MagicMock()
            client.open_sftp.return_value.__enter__.return_value = sftp
            stdout, stderr = MagicMock(), Mock()
            channel = Mock()
            channel.recv_ready.return_value = False
            channel.recv_stderr_ready.return_value = False
            channel.eof_received = True
            channel.closed = True
            channel.exit_status_ready.return_value = True
            channel.recv_exit_status.return_value = 0
            stdout.channel = channel
            stderr.channel = channel
            stdout.__iter__.return_value = iter(())
            stderr.read.return_value = b''
            client.exec_command.return_value = Mock(), stdout, stderr
            connect = Mock(return_value=(client, None))
            with patch('sys.argv', ['publisher', '--config', str(config), '--artifact-dir', directory]), \
                    patch.object(publisher, 'connect_publisher', connect):
                try:
                    publisher.main()
                finally:
                    self.last = (connect, client)
            return client.exec_command.call_args.args[0]

    def test_node_publication_uploads_both_programs_once(self):
        self.publish_with({'publish_nodes': True})
        _, client = self.last
        sftp = client.open_sftp.return_value.__enter__.return_value
        names = [Path(call.args[0]).name for call in sftp.put.call_args_list]
        self.assertCountEqual(names, ['latest.json', 'node-manifest.json'] + [
            f'{program}-{platform}-aaaaaaaaaaaa.gz'
            for program in ('personad', 'persona-node') for platform in ('linux-amd64', 'darwin-arm64')])

    def test_remote_program_runs_under_python3_by_default(self):
        self.assertEqual(self.publish_with({}), 'python3 -')

    def test_configured_remote_python_runs_the_program(self):
        self.assertEqual(self.publish_with({'remote_python': '/opt/python3.13/bin/python3'}),
                         '/opt/python3.13/bin/python3 -')

    def test_invalid_remote_python_fails_before_connecting(self):
        for value in ('', 'python3 -c evil', ['python3'], 'py\tthon'):
            with self.subTest(value=value):
                with self.assertRaisesRegex(ValueError, 'remote_python'):
                    self.publish_with({'remote_python': value})
                connect, client = self.last
                connect.assert_not_called()
                client.exec_command.assert_not_called()

    def test_main_drains_ssh_streams_with_collect_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            runtime = root / 'runtime'
            runtime.mkdir()
            config = root / 'config.json'
            config.write_text(json.dumps({'credentials_command': ['credentials'],
                                          'remote_root': str(runtime), 'timeout': 30}))
            (root / 'artifact.gz').write_bytes(b'fixture')
            (root / 'latest.json').write_text(json.dumps({
                'build': 1, 'files': {'linux-amd64': {'name': 'artifact.gz'}}}))
            sftp = Mock()
            sftp.lstat.side_effect = lambda path: Path(path).lstat()
            sftp.normalize.side_effect = lambda path: str(Path(path).resolve(strict=True))
            sftp.mkdir.side_effect = lambda path, mode: Path(path).mkdir(mode=mode)

            class FakeChannel:
                def __init__(self, out_chunks, err_chunks, code):
                    self._out = list(out_chunks)
                    self._err = list(err_chunks)
                    self._code = code
                    self.eof_received = True
                    self.closed = True

                def recv_ready(self):
                    return bool(self._out)

                def recv(self, _n):
                    return self._out.pop(0)

                def recv_stderr_ready(self):
                    return bool(self._err)

                def recv_stderr(self, _n):
                    return self._err.pop(0)

                def exit_status_ready(self):
                    return True

                def recv_exit_status(self):
                    return self._code

            def run_with_channel(channel):
                client = MagicMock()
                client.open_sftp.return_value.__enter__.return_value = sftp
                stdout, stderr = MagicMock(), Mock()
                stdout.channel = channel
                stderr.channel = channel
                stdout.__iter__.side_effect = AssertionError('must use collect_output instead of blocking on stdout')
                stderr.read.side_effect = AssertionError('must use collect_output instead of blocking on stderr')
                client.exec_command.return_value = Mock(), stdout, stderr
                with patch('sys.argv', ['publisher', '--config', str(config), '--artifact-dir', directory]), \
                        patch.object(publisher, 'connect_publisher', return_value=(client, None)):
                    publisher.main()

            run_with_channel(FakeChannel([b'{"phase":"confirmed"}\n'], [b'diagnostic\n'], 0))
            with self.assertRaisesRegex(RuntimeError, 'exited 7'):
                run_with_channel(FakeChannel([], [b'remote error\n'], 7))

    def test_http_connect_status_line_validation(self):
        credentials = json.dumps({'host': 'example.invalid', 'username': 'fixture',
                                  'password': 'test-secret'}).encode()

        def make_socket(response_bytes):
            stream = iter(bytes([b]) for b in response_bytes)
            sock = Mock()
            sock.recv.side_effect = lambda _n: next(stream, b'')
            return sock

        # Valid RFC 9110 response with empty reason phrase must be accepted.
        sock_ok = make_socket(b'HTTP/1.1 200\r\n\r\n')
        client = Mock()
        with patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client), \
                patch.object(publisher.socket, 'create_connection', return_value=sock_ok), \
                patch.object(publisher.time, 'sleep'):
            connected, used_sock = publisher.connect_publisher({
                'credentials_command': ['credentials'], 'ssh_proxy': 'http://proxy.invalid:8080'})
        self.assertIs(connected, client)
        self.assertIs(used_sock, sock_ok)

        # Non-200 status whose reason phrase contains " 200 " must be rejected.
        socks_bad = [make_socket(b'HTTP/1.1 502 Upstream 200 error\r\n\r\n') for _ in range(3)]
        client_bad = Mock()
        with patch.object(publisher.subprocess, 'check_output', return_value=credentials), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client_bad), \
                patch.object(publisher.socket, 'create_connection', side_effect=socks_bad), \
                patch.object(publisher.time, 'sleep'):
            with self.assertRaisesRegex(OSError, 'refused CONNECT'):
                publisher.connect_publisher({
                    'credentials_command': ['credentials'], 'ssh_proxy': 'http://proxy.invalid:8080'})
        client_bad.connect.assert_not_called()
        for sock in socks_bad:
            sock.close.assert_called()

    def test_empty_port_defaults_to_22_and_ipv6_host_is_bracketed(self):
        def make_socket():
            stream = iter(bytes([b]) for b in b'HTTP/1.1 200 Connection Established\r\n\r\n')
            sock = Mock()
            sock.recv.side_effect = lambda _n: next(stream, b'')
            return sock

        fields = [{'id': 'host', 'value': 'example.invalid'},
                  {'id': 'port', 'value': ''},
                  {'id': 'username', 'value': 'fixture'},
                  {'id': 'password', 'value': 'test-secret'}]
        sock = make_socket()
        client = Mock()
        with patch.object(publisher.subprocess, 'check_output',
                          return_value=json.dumps({'fields': fields}).encode()), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client), \
                patch.object(publisher.socket, 'create_connection', return_value=sock):
            publisher.connect_publisher({
                'credentials_command': ['credentials'], 'ssh_proxy': 'http://proxy.invalid:8080'})
        sock.sendall.assert_called_once_with(b'CONNECT example.invalid:22 HTTP/1.1\r\nHost: example.invalid:22\r\n\r\n')
        self.assertEqual(client.connect.call_args.kwargs['port'], 22)

        sock6 = make_socket()
        client6 = Mock()
        ipv6_creds = json.dumps({'host': '::1', 'username': 'fixture', 'password': 'test-secret'}).encode()
        with patch.object(publisher.subprocess, 'check_output', return_value=ipv6_creds), \
                patch.object(publisher.paramiko, 'SSHClient', return_value=client6), \
                patch.object(publisher.socket, 'create_connection', return_value=sock6):
            publisher.connect_publisher({
                'credentials_command': ['credentials'], 'ssh_proxy': 'http://proxy.invalid:8080'})
        sock6.sendall.assert_called_once_with(b'CONNECT [::1]:22 HTTP/1.1\r\nHost: [::1]:22\r\n\r\n')

    def test_invalid_host_port_and_json_shapes_fail_before_connecting(self):
        bad_creds = (
            [],
            {'host': 'example.invalid\r\nX-Injected: 1', 'username': 'fixture', 'password': 'secret'},
            {'host': 'bad host', 'username': 'fixture', 'password': 'secret'},
            {'host': '', 'username': 'fixture', 'password': 'secret'},
            {'host': 'example.invalid', 'port': 0, 'username': 'fixture', 'password': 'secret'},
            {'host': 'example.invalid', 'port': 70000, 'username': 'fixture', 'password': 'secret'},
            {'host': 'example.invalid', 'port': True, 'username': 'fixture', 'password': 'secret'},
            {'host': 'example.invalid', 'username': '', 'password': 'secret'},
        )
        for payload in bad_creds:
            with self.subTest(payload=payload), \
                    patch.object(publisher.subprocess, 'check_output', return_value=json.dumps(payload).encode()), \
                    patch.object(publisher.paramiko, 'SSHClient') as client, \
                    patch.object(publisher.socket, 'create_connection') as conn, \
                    patch.object(publisher.time, 'sleep'):
                with self.assertRaises(ValueError):
                    publisher.connect_publisher({
                        'credentials_command': ['credentials'], 'ssh_proxy': 'http://proxy.invalid:8080'})
                client.assert_not_called()
                conn.assert_not_called()


class DigestCompatibilityTests(unittest.TestCase):
    # #20478: promote_hub_release runs on remote Hub hosts with Python 3.9/3.10,
    # where hashlib.file_digest does not exist. The chunked helpers must not
    # call it and must produce the standard SHA-256 vector for files and
    # gzip streams.
    def test_digest_matches_sha256_without_file_digest(self):
        # Larger than the helpers' 1 MiB read chunk so the loop runs at least
        # two read iterations plus the b'' sentinel (ARK P3 on #20481).
        payload = bytes((i * 37 + 11) % 256 for i in range(2_500_000))
        expected = hashlib.sha256(payload).hexdigest()
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'artifact.gz'
            path.write_bytes(payload)
            with patch.object(hashlib, 'file_digest', create=True,
                               side_effect=AssertionError('Python 3.11+ file_digest used')):
                self.assertEqual(promoter.digest(path), expected)
                self.assertEqual(promoter._sha256_stream(io.BytesIO(payload)), expected)

    def test_gzip_stream_binary_checksum_uses_chunked_helper(self):
        # Raw payload exceeds 1 MiB so the chunked read loop spans iterations
        # through the gzip decompression stream.
        raw = b'persona-manager-binary' * 60_000
        compressed = gzip.compress(raw)
        expected = hashlib.sha256(raw).hexdigest()
        with patch.object(hashlib, 'file_digest', create=True,
                          side_effect=AssertionError('Python 3.11+ file_digest used')):
            with gzip.open(io.BytesIO(compressed), 'rb') as stream:
                self.assertEqual(promoter._sha256_stream(stream), expected)


class PromoteHubResilienceTests(unittest.TestCase):
    def _stage_hub_release(self, root):
        staged = root / ('releases/hub/.upload-202612020001-' + 'a' * 32)
        staged.mkdir(parents=True)
        (root / 'hub.json').write_text('{}')
        (root / 'bin').mkdir()
        raw = b'persona-hub-binary'
        (root / 'bin/personad').write_bytes(raw)
        compressed = gzip.compress(raw)
        name = 'personad-linux-amd64-' + hashlib.sha256(compressed).hexdigest() + '.gz'
        (staged / name).write_bytes(compressed)
        manifest = {
            'version': 'master-aaaaaaaaaaaa-202612020001',
            'build': 202612020001,
            'commit': 'a' * 40,
            'files': {
                'linux-amd64': {
                    'name': name,
                    'size': len(compressed),
                    'sha256': hashlib.sha256(compressed).hexdigest(),
                    'binary_sha256': hashlib.sha256(raw).hexdigest(),
                }
            },
        }
        (staged / 'latest.json').write_text(json.dumps(manifest))
        return staged, name, manifest

    def test_slot_polling_retries_http_exceptions_during_hub_restart(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            staged, _, manifest = self._stage_hub_release(root)
            binary_sha = manifest['files']['linux-amd64']['binary_sha256']
            health_ok = {'ok': True, 'build': manifest['build'], 'version': manifest['version']}
            update_ok = {'auto': True, 'can_update': True, 'state': 'idle', 'confirmed': True}
            responses = iter([
                update_ok,  # initial hub/update check
                {},         # POST hub/update/check
                http.client.IncompleteRead(b'truncated'),
                http.client.BadStatusLine(''),
                health_ok,
                update_ok,
                [],         # hub/update/history
            ])

            def fake_api(_root, path, method='GET', body=None):
                item = next(responses)
                if isinstance(item, BaseException):
                    raise item
                return item

            real_digest = promoter.digest

            def fake_digest(path):
                if str(path) == '/proc/4242/exe':
                    return binary_sha
                return real_digest(path)

            with patch.object(promoter, 'api', side_effect=fake_api), \
                    patch.object(promoter, 'nodes', return_value={}), \
                    patch.object(promoter, 'digest', side_effect=fake_digest), \
                    patch.object(promoter.subprocess, 'check_output', return_value='active pid 4242\n'), \
                    patch.object(promoter.time, 'sleep'):
                promoter.promote({'root': directory, 'staged': str(staged), 'timeout': 30})
            self.assertFalse(staged.exists())

    def test_candidate_block_is_reported_separately_from_missing_update_source(self):
        ready = {'auto': True, 'can_update': True}
        blocked = {'auto': True, 'can_update': False, 'upgrade': {'risk': 'hard_block'},
                   'error': 'The compatibility check could not finish.'}
        recovery = {'auto': True, 'can_update': False, 'upgrade': {'attempt': {'phase': 'recovery_blocked'}}}
        for responses, message, published in (
            ([{'auto': False, 'can_update': False}], 'Bootstrap self-update source', False),
            ([blocked], 'Hub update blocked: The compatibility check could not finish', False),
            ([ready, blocked], 'Hub update blocked: The compatibility check could not finish', True),
            ([recovery], 'The Hub needs local recovery', False),
        ):
            with self.subTest(message=message, published=published), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                staged, _, _ = self._stage_hub_release(root)
                with patch.object(promoter, 'api', side_effect=responses), patch.object(promoter, 'nodes', return_value={}):
                    with self.assertRaisesRegex(RuntimeError, message):
                        promoter.promote({'root': directory, 'staged': str(staged)})
                self.assertEqual((root / 'releases/hub/latest.json').exists(), published)

    def test_failed_hub_artifact_staging_cleans_up_next_temp_file(self):
        for failure_mode in ('copy_error', 'checksum_mismatch'):
            with self.subTest(failure_mode=failure_mode), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                staged, name, _ = self._stage_hub_release(root)
                releases = root / 'releases/hub'
                temp_path = releases / ('.' + name + '.next')
                state = {'auto': True, 'can_update': True}

                def broken_copy(reader, writer):
                    writer.write(b'partial-corrupt-bytes')
                    if failure_mode == 'copy_error':
                        raise OSError('simulated disk full')

                with patch.object(promoter, 'api', return_value=state), \
                        patch.object(promoter, 'nodes', return_value={}), \
                        patch.object(promoter.shutil, 'copyfileobj', side_effect=broken_copy):
                    expected = OSError if failure_mode == 'copy_error' else ValueError
                    with self.assertRaises(expected):
                        promoter.promote({'root': directory, 'staged': str(staged)})
                self.assertFalse(temp_path.exists(), f'leaked temporary artifact {temp_path.name}')
                self.assertFalse((releases / name).exists())


if __name__ == '__main__':
    unittest.main()
