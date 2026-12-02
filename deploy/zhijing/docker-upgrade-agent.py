#!/usr/bin/env python3
"""Run the host side of a Zhijing gateway upgrade through a Unix socket."""

import argparse
import fcntl
import hashlib
from http.server import BaseHTTPRequestHandler
import json
import logging
import os
from pathlib import Path
import platform
import re
import socketserver
import stat
import subprocess
import threading
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener
from uuid import uuid4

REPOSITORY = 'daniei-chen/zhijing-gateway'
API = f'https://api.github.com/repos/{REPOSITORY}'
IMAGE = f'ghcr.io/{REPOSITORY}'
ASSET_NAME = 'docker-release.json'
VERSION = re.compile(r'(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)')
COMMIT = re.compile(r'[0-9a-f]{40}')
DIGEST = re.compile(r'sha256:[0-9a-f]{64}')
DEPLOY = Path(__file__).with_name('zero-downtime-deploy.sh').resolve()


def stable_version(value):
    return isinstance(value, str) and len(value) <= 32 and VERSION.fullmatch(value)


class ReleaseRedirects(HTTPRedirectHandler):
    def __init__(self, hosts):
        self.hosts = hosts

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        url = urlsplit(newurl)
        if url.scheme != 'https' or url.netloc not in self.hosts:
            raise ValueError('release download redirected outside GitHub')
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def download(url, hosts, limit):
    req = Request(url, headers={'User-Agent': 'zhijing-docker-upgrade', 'Accept': 'application/json'})
    with build_opener(ReleaseRedirects(hosts)).open(req, timeout=10) as response:
        raw = response.read(limit + 1)
    if len(raw) > limit:
        raise ValueError('release metadata exceeded size limit')
    return raw


def github(path):
    return json.loads(download(API + path, {'api.github.com'}, 1024 * 1024))


def tag_commit(tag):
    ref = github(f'/git/ref/tags/{tag}')
    if ref['ref'] != f'refs/tags/{tag}':
        raise ValueError('GitHub returned a different tag ref')
    obj = ref['object']
    for _ in range(5):
        sha = obj['sha']
        if not COMMIT.fullmatch(sha):
            break
        if obj['type'] == 'commit':
            return sha
        if obj['type'] != 'tag':
            break
        obj = github(f'/git/tags/{sha}')['object']
    raise ValueError('release tag did not resolve to a commit')


def resolve_release(version, arch):
    tag = 'v' + version
    release = github('/releases/latest')
    if (release['tag_name'] != tag or release['draft'] is not False
            or release['prerelease'] is not False or not release['published_at']):
        raise ValueError('requested version is no longer the latest stable Zhijing release')

    assets = [asset for asset in release['assets'] if asset['name'] == ASSET_NAME]
    url = f'https://github.com/{REPOSITORY}/releases/download/{tag}/{ASSET_NAME}'
    if (len(assets) != 1 or assets[0]['state'] != 'uploaded'
            or assets[0]['browser_download_url'] != url):
        raise ValueError('official Docker release manifest is missing')
    manifest_bytes = download(url, {'github.com', 'objects.githubusercontent.com',
                                   'release-assets.githubusercontent.com'}, 4096)
    if assets[0].get('digest') != 'sha256:' + hashlib.sha256(manifest_bytes).hexdigest():
        raise ValueError('Docker release manifest digest did not match GitHub')

    manifest = json.loads(manifest_bytes)
    commit = tag_commit(tag)
    if manifest['version'] != version or manifest['commit'] != commit:
        raise ValueError('Docker release manifest did not match the version and tag commit')
    digest = manifest['images'].get(arch, '')
    if not DIGEST.fullmatch(digest):
        raise ValueError(f'no valid image digest published for {arch}')
    return f'{IMAGE}@{digest}', commit


class UpgradeAgent:
    def __init__(self, state_dir, socket_dir):
        self.state_file = state_dir / 'job.json'
        self.pending = state_dir / 'nginx.pending'
        self.deploy_env = {
            **os.environ,
            'MANAGED_UPGRADE_STATE_DIR': str(state_dir),
            'UPGRADE_SOCKET_DIR': str(socket_dir),
            'UPGRADE_SOCKET_GID': str(os.getgid()),
        }
        self.lock = threading.Lock()
        self.job = json.loads(self.state_file.read_text()) if self.state_file.exists() else None
        if self.pending.exists():
            state = self.recover()
            if self.job:
                self.save({**self.job, 'state': state})
        elif self.job and self.job['state'] == 'running':
            self.save({**self.job, 'state': 'interrupted'})

    def save(self, job):
        temporary = self.state_file.with_suffix('.tmp')
        temporary.write_text(json.dumps(job) + '\n')
        temporary.replace(self.state_file)
        self.job = job

    def status(self):
        with self.lock:
            return self.job

    def start(self, version):
        with self.lock:
            if self.pending.exists() or (self.job and self.job['state'] in ('running', 'rollback_failed')):
                return None
            job = {'id': uuid4().hex, 'version': version, 'state': 'running'}
            self.save(job)
            threading.Thread(target=self.run, args=(job,), daemon=True).start()
            return job

    def recover(self):
        result = subprocess.run(['timeout', '-k', '45s', '2m', str(DEPLOY), '--recover-managed'],
                                env=self.deploy_env, check=False)
        return 'rolled_back' if result.returncode == 0 else 'rollback_failed'

    def run(self, job):
        state = 'failed'
        version = job['version']
        logging.info('upgrade %s requested for %s', job['id'], version)
        try:
            arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
            image, commit = resolve_release(version, arch)
            logging.info('upgrade %s verified %s at %s', job['id'], image, commit)
            result = subprocess.run(
                ['timeout', '--preserve-status', '-k', '45s', '20m', str(DEPLOY)],
                env={**self.deploy_env, 'IMAGE': image, 'EXPECTED_VERSION': version,
                     'EXPECTED_COMMIT': commit, 'NEW_PORT': 'auto',
                     'NEW_CONTAINER': f'zhijing-api-upgrade-{job["id"]}',
                     'PRUNE_STOPPED': '0'},
                check=False,
            )
            state = {0: 'succeeded', 3: 'rolled_back', 4: 'rollback_failed'}.get(result.returncode, 'failed')
        except (OSError, ValueError, TypeError, KeyError, AttributeError) as exc:
            logging.error('upgrade %s verification/deployment failed: %s', job['id'], exc)
        if self.pending.exists() and state != 'rollback_failed':
            state = self.recover()
        with self.lock:
            self.save({**job, 'state': state})
        logging.info('upgrade %s finished with %s', job['id'], state)


class UpgradeRequest(BaseHTTPRequestHandler):
    def setup(self):
        self.request.settimeout(3)
        super().setup()

    def log_message(self, *_args):
        pass

    def reply(self, status, job=None):
        body = json.dumps({'job': job}).encode()
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path != '/':
            return self.reply(404)
        self.reply(200, self.server.agent.status())

    def do_POST(self):
        if self.path != '/':
            return self.reply(404)
        lengths = self.headers.get_all('Content-Length', [])
        if (len(lengths) != 1 or not re.fullmatch(r'[0-9]{1,3}', lengths[0])
                or not 0 < int(lengths[0]) <= 128 or 'Transfer-Encoding' in self.headers):
            return self.reply(400)
        try:
            payload = json.loads(self.rfile.read(int(lengths[0])))
        except ValueError:
            return self.reply(400)
        if not isinstance(payload, dict) or set(payload) != {'version'} or not stable_version(payload['version']):
            return self.reply(400)
        job = self.server.agent.start(payload['version'])
        self.reply(202 if job else 409, job)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--socket', type=Path, default=Path('/var/lib/zhijing-upgrade/socket/agent.sock'))
    parser.add_argument('--state-dir', type=Path, default=Path('/var/lib/zhijing-upgrade'))
    args = parser.parse_args()

    logging.basicConfig(level=logging.INFO, format='%(levelname)s %(message)s')
    os.umask(0o077)
    # Keep the bind source on disk so Docker can restart containers at boot,
    # before the service has recreated its socket.
    with (args.state_dir / 'agent.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        args.socket.parent.mkdir(exist_ok=True)
        args.socket.parent.chmod(0o750)
        if args.socket.exists():
            if not stat.S_ISSOCK(args.socket.lstat().st_mode):
                raise ValueError('agent socket path is occupied by a non-socket')
            args.socket.unlink()
        with socketserver.UnixStreamServer(str(args.socket), UpgradeRequest) as server:
            server.agent = UpgradeAgent(args.state_dir, args.socket.parent)
            args.socket.chmod(0o660)
            server.serve_forever()


if __name__ == '__main__':
    main()
