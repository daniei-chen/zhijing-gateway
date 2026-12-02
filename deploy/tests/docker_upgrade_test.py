#!/usr/bin/env python3
"""Exercise the Unix API and rollout using disposable Docker and Nginx fixtures."""

import hashlib
from http.client import HTTPConnection
import importlib.util
import json
import os
from pathlib import Path
import socket
from socketserver import UnixStreamServer
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
TOOLS = ROOT / 'deploy/zhijing'
COMMAND_FIXTURE = Path(__file__).resolve().with_name('fixtures') / 'docker-upgrade-command.py'
spec = importlib.util.spec_from_file_location('agent', TOOLS / 'docker-upgrade-agent.py')
agent = importlib.util.module_from_spec(spec)
spec.loader.exec_module(agent)

VERSION = '0.2.27'
COMMIT = '2' * 40
DIGEST = 'sha256:' + 'b' * 64
SITE = '''upstream zhijing_api {
    # ---- zhijing-peers-begin ----
    server 127.0.0.1:18833 weight=100 max_fails=1 fail_timeout=10s;
    server 127.0.0.1:18835 backup;
    # ---- zhijing-peers-end ----
}
'''
NEW_SITE = SITE.replace('127.0.0.1:18833 weight=100 max_fails=1 fail_timeout=10s;',
                        '127.0.0.1:19981 weight=100;\n    server 127.0.0.1:18833 backup;')


class UnixConnection(HTTPConnection):
    def __init__(self, socket_path):
        super().__init__('localhost', timeout=3)
        self.socket_path = socket_path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(self.timeout)
        self.sock.connect(str(self.socket_path))


class DockerUpgradeTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix='zhijing-upgrade-test.')
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.state = self.root / 'state'
        self.state.mkdir()
        self.site = self.root / 'site.conf'
        self.active = self.root / 'active-site.conf'
        self.site.write_text(SITE)
        self.active.write_text(SITE)
        site_link = self.root / 'site-enabled.conf'
        site_link.symlink_to(self.site)
        commands = self.root / 'bin'
        commands.mkdir()
        for command in ('docker', 'curl', 'nginx', 'systemctl', 'sleep'):
            (commands / command).symlink_to(COMMAND_FIXTURE)
        self.sock = self.root / 'agent.sock'
        self.env = {
            'PATH': f'{commands}:/usr/bin:/bin',
            'FIXTURE_ROOT': str(self.root),
            'NGINX_SITE': str(site_link),
            'DEPLOY_LOCK': str(self.root / 'host.lock'),
            'TMPDIR': str(self.root),
            'PUBLIC_HOST': 'origin.example.test',
            'OBSERVE_SECONDS': '1',
            'OBSERVE_STEP_SECONDS': '1',
            'FIXTURE_SCENARIO': 'success',
        }
        self.ptr = 'a' * 40
        self.manifest = json.dumps({'version': VERSION, 'commit': COMMIT, 'images': {'amd64': DIGEST}}).encode()
        self.github_release = {
            'tag_name': 'v' + VERSION, 'draft': False, 'prerelease': False,
            'published_at': '2026-12-02T00:00:00Z',
            'assets': [{
                'name': agent.ASSET_NAME, 'state': 'uploaded',
                'digest': 'sha256:' + hashlib.sha256(self.manifest).hexdigest(),
                'browser_download_url': f'https://github.com/{agent.REPOSITORY}/releases/download/v{VERSION}/{agent.ASSET_NAME}',
            }],
        }
        self.release_barrier = threading.Event()
        self.release_barrier.set()

    def download(self, url, _hosts, _limit):
        if url == agent.API + '/releases/latest':
            if not self.release_barrier.wait(timeout=5):
                raise ValueError('test did not release blocked metadata request')
            return json.dumps(self.github_release).encode()
        if url == agent.API + f'/git/ref/tags/v{VERSION}':
            return json.dumps({'ref': f'refs/tags/v{VERSION}', 'object': {'type': 'tag', 'sha': self.ptr}}).encode()
        if url == agent.API + f'/git/tags/{self.ptr}':
            return json.dumps({'object': {'type': 'commit', 'sha': COMMIT}}).encode()
        self.assertEqual(url, self.github_release['assets'][0]['browser_download_url'])
        return self.manifest

    def start_agent(self, scenario='success'):
        self.env['FIXTURE_SCENARIO'] = scenario
        for patcher in (patch.dict(os.environ, self.env, clear=True),
                        patch.object(agent, 'download', side_effect=self.download),
                        patch.object(agent.platform, 'machine', return_value='x86_64')):
            patcher.start()
            self.addCleanup(patcher.stop)
        server = UnixStreamServer(str(self.sock), agent.UpgradeRequest)
        server.agent = agent.UpgradeAgent(self.state, self.sock.parent)
        self.addCleanup(server.server_close)
        thread = threading.Thread(target=server.serve_forever, kwargs={'poll_interval': 0.02})
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.shutdown)

    def request(self, method, body=None):
        connection = UnixConnection(self.sock)
        try:
            connection.request(method, '/', body)
            response = connection.getresponse()
            return response.status, json.load(response)['job']
        finally:
            connection.close()

    def start_job(self, version=VERSION):
        status, job = self.request('POST', json.dumps({'version': version}))
        self.assertEqual(status, 202)
        self.assertEqual(job['state'], 'running')
        return job['id']

    def wait_for_job(self, job_id, state):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            status, job = self.request('GET')
            self.assertEqual(status, 200)
            self.assertEqual(job['id'], job_id)
            if job['state'] != 'running':
                self.assertEqual(job['state'], state)
                self.assertEqual(json.loads((self.state / 'job.json').read_text()), job)
                return
            time.sleep(0.02)
        self.fail(f'job {job_id} timed out waiting for {state}')

    def commands(self):
        path = self.root / 'commands.jsonl'
        return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

    def assert_previous_route(self):
        self.assertEqual(self.site.read_text(), SITE)
        self.assertEqual(self.active.read_text(), SITE)
        self.assertFalse((self.state / 'nginx.pending').exists())

    def test_success_uses_digest_and_preserves_live_rollback_ports(self):
        self.start_agent()
        job = self.start_job()
        self.wait_for_job(job, 'succeeded')
        self.assertEqual(self.active.read_text(), self.site.read_text())
        port = (self.root / 'candidate-port').read_text()
        self.assertIn(f'127.0.0.1:{port} weight=100', self.active.read_text())
        self.assertIn('127.0.0.1:18833 backup;', self.active.read_text())
        self.assertIn('127.0.0.1:18835 backup;', self.active.read_text())
        self.assertTrue(Path(self.env['NGINX_SITE']).is_symlink())
        self.assertFalse((self.state / 'nginx.pending').exists())
        create = next(cmd for cmd in self.commands() if cmd[:2] == ['docker', 'create'])
        self.assertEqual(create[-1], f'{agent.IMAGE}@{DIGEST}')
        self.assertIn('--read-only', create)
        self.assertIn(f'127.0.0.1:{port}:8080', create)
        self.assertIn('type=volume,src=gateway-data,dst=/app/data', create)
        self.assertIn(f'type=bind,src={self.root},dst=/run/zhijing-upgrade,readonly', create)
        self.assertFalse(any('docker.sock' in arg for arg in create))
        self.assertLess(self.commands().index(['docker', 'network', 'connect', 'fixture-internal',
                                              f'zhijing-api-upgrade-{job}']),
                        self.commands().index(['docker', 'start', f'zhijing-api-upgrade-{job}']))

    def test_concurrent_trigger_conflicts_with_running_job(self):
        self.release_barrier.clear()
        self.start_agent()
        job = self.start_job()
        try:
            self.assertEqual(self.request('POST', json.dumps({'version': VERSION})), (409, None))
            self.assertEqual(self.request('GET')[1]['id'], job)
        finally:
            self.release_barrier.set()
        self.wait_for_job(job, 'succeeded')
        self.assertEqual(sum(cmd[:2] == ['docker', 'create'] for cmd in self.commands()), 1)

    def test_candidate_failed_readiness_preserves_old_route(self):
        self.start_agent('bad_candidate')
        job = self.start_job()
        self.wait_for_job(job, 'failed')
        self.assert_previous_route()
        self.assertIn(['docker', 'rm', '-f', f'zhijing-api-upgrade-{job}'], self.commands())
        self.assertFalse((self.root / 'reloads').exists())

    def test_candidate_failed_version_preserves_old_route(self):
        self.start_agent('bad_candidate_version')
        self.wait_for_job(self.start_job(), 'failed')
        self.assert_previous_route()
        self.assertFalse((self.root / 'reloads').exists())

    def test_failed_metrics_after_switch_restore_old_route(self):
        self.start_agent('bad_metrics')
        self.wait_for_job(self.start_job(), 'rolled_back')
        self.assert_previous_route()
        self.assertEqual((self.root / 'reloads').read_text(), '2')
        self.assertFalse(any(cmd[:2] == ['docker', 'rm'] for cmd in self.commands()))

    def test_unverified_public_release_after_switch_rolls_back(self):
        self.start_agent('bad_origin')
        self.wait_for_job(self.start_job(), 'rolled_back')
        self.assert_previous_route()
        self.assertEqual((self.root / 'reloads').read_text(), '2')

    def test_unverified_rollback_keeps_candidate_and_blocks_another_job(self):
        self.start_agent('bad_rollback')
        self.wait_for_job(self.start_job(), 'rollback_failed')
        self.assertEqual(self.site.read_text(), SITE)
        port = (self.root / 'candidate-port').read_text()
        self.assertIn(f'127.0.0.1:{port} weight=100', self.active.read_text())
        self.assertTrue((self.state / 'nginx.pending').exists())
        self.assertEqual(self.request('POST', json.dumps({'version': VERSION})), (409, None))
        self.assertFalse(any(cmd[:2] == ['docker', 'rm'] for cmd in self.commands()))

    def test_agent_recovers_an_interrupted_cutover_before_accepting_jobs(self):
        (self.state / 'nginx.pending').write_text(SITE)
        (self.state / 'job.json').write_text(json.dumps({'id': 'interrupted', 'version': VERSION, 'state': 'running'}))
        self.site.write_text(NEW_SITE)
        self.active.write_text(NEW_SITE)
        self.start_agent()
        self.wait_for_job('interrupted', 'rolled_back')
        self.assert_previous_route()

    def test_mismatched_digest_never_starts_candidate(self):
        self.start_agent('bad_digest')
        self.wait_for_job(self.start_job(), 'failed')
        self.assertFalse(any(cmd[:2] == ['docker', 'create'] for cmd in self.commands()))
        self.assert_previous_route()

    def test_manifest_digest_mismatch_never_contacts_docker(self):
        self.github_release['assets'][0]['digest'] = DIGEST
        self.start_agent()
        self.wait_for_job(self.start_job(), 'failed')
        self.assertFalse(self.commands())

    def test_unofficial_request_and_stale_version_are_rejected(self):
        self.start_agent()
        for payload in ({'version': 'latest'}, {'version': VERSION, 'image': 'anything'},
                        {'version': '0.2.28-rc.1'}, {'version': '00.2.27'}):
            self.assertEqual(self.request('POST', json.dumps(payload)), (400, None))
        self.wait_for_job(self.start_job('0.2.28'), 'failed')
        self.assertFalse(self.commands())


if __name__ == '__main__':
    unittest.main()
