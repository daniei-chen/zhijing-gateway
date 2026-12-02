#!/usr/bin/env python3
"""Test doubles for the Docker daemon, origin Nginx and loopback probes."""

import json
import os
from pathlib import Path
import shutil
import sys
from urllib.parse import urlsplit

root = Path(os.environ['FIXTURE_ROOT'])
scenario = os.environ.get('FIXTURE_SCENARIO', 'success')
active_site = root / 'active-site.conf'
reloads = root / 'reloads'
command = Path(sys.argv[0]).name
args = sys.argv[1:]
with (root / 'commands.jsonl').open('a') as log:
    log.write(json.dumps([command, *args]) + '\n')

old_version = '0.2.26'
old_commit = '1' * 40
new_version = '0.2.27'
new_commit = '2' * 40
port_file = root / 'candidate-port'
candidate_port = port_file.read_text() if port_file.exists() else '19981'


def docker():
    if args[0] == 'ps':
        print('old|127.0.0.1:18833->8080/tcp')
        print('fallback|127.0.0.1:18835->8080/tcp')
    elif args[0] == 'inspect':
        if len(args) > 1 and args[1] == '-f':
            template = args[2]
            if '.Config.Env' in template:
                print('SERVER_PORT=8080')
            elif '.Type' in template and '.Source' not in template:
                print('volume')
            elif '.Name' in template and '.Source' in template:
                print('gateway-data')
            elif '.NetworkSettings.Networks' in template:
                print('bridge\nfixture-internal')
            elif '.State.Status' in template:
                print('running 0 false')
            else:
                raise AssertionError(args)
    elif args[:2] == ['container', 'inspect']:
        sys.exit(1)
    elif args[:2] == ['image', 'inspect']:
        if not (root / 'pulled').exists():
            sys.exit(1)
        if len(args) > 4:
            if 'RepoDigests' in args[4]:
                print('wrong-digest' if scenario == 'bad_digest' else args[2])
            else:
                print(f'https://github.com/daniei-chen/zhijing-gateway {new_version} {new_commit}')
    elif args[0] == 'pull':
        assert '@sha256:' in args[1], args
        (root / 'pulled').touch()
    elif args[0] == 'create':
        port_file.write_text(args[args.index('--publish') + 1].split(':')[1])
    elif args[0] == 'port':
        print(f'127.0.0.1:{candidate_port}')
    elif args[0] == 'exec':
        print('1|1|0' if scenario in ('bad_metrics', 'bad_rollback') and 'filter' in args[-1] else '0|0|0')
    else:
        assert args[0] in ('network', 'start', 'logs', 'rm'), args


def curl():
    url = urlsplit(args[-1])
    is_origin = url.scheme == 'https'
    new_route = (f'server 127.0.0.1:{candidate_port} weight=' in active_site.read_text()
                 if is_origin else str(url.port) == candidate_port)
    status = '200'
    body = ''
    if url.path == '/api/release':
        if scenario == 'bad_origin' and is_origin:
            new_route = False
        commit = new_commit if new_route else old_commit
        if scenario == 'bad_candidate_version' and new_route:
            commit = old_commit
        body = json.dumps({'version': new_version if new_route else old_version, 'commit': commit})
    elif url.path == '/readyz':
        if scenario == 'bad_candidate' and new_route and url.query == 'deep=1':
            status = '503'
    elif url.path == '/login':
        body = '<div id="app"></div>'
    else:
        raise AssertionError(args)

    if '--output' not in args:
        print(body, end='')
    if '--write-out' in args:
        print(args[args.index('--write-out') + 1].replace('%{http_code}', status), end='')


if command == 'docker':
    docker()
elif command == 'curl':
    curl()
elif command == 'systemctl':
    assert args == ['reload', 'nginx'], args
    count = int(reloads.read_text()) if reloads.exists() else 0
    reloads.write_text(str(count + 1))
    if not (scenario == 'bad_rollback' and count > 0):
        shutil.copyfile(os.environ['NGINX_SITE'], active_site)
    else:
        sys.exit(1)
elif command == 'nginx':
    assert args == ['-t'], args
elif command != 'sleep':
    raise AssertionError(command)
