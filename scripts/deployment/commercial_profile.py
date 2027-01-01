#!/usr/bin/env python3
"""Read-only admission for the closed ABA-032 project. Never starts containers."""
import argparse
import ipaddress
import json
import re
import stat
from pathlib import Path
from urllib.parse import urlsplit

from common import pin_local_docker
from deploy import check_secrets, invoke, private_directory, private_file, volume_name

PROJECT = 'aba-commercial'
ROOT = Path(__file__).resolve().parents[2]
PROFILE = ROOT / 'infrastructure/deployment/compose.production.yml'


def validate(cfg, public_review=False, local_qwen=False):
    services = cfg['services']
    if cfg['name'] != PROJECT or set(services) != {'postgres', 'api', 'worker', 'migrate', 'web', 'proxy'}:
        raise ValueError('unexpected project or services')
    if set(cfg['volumes']) != {'database'} or volume_name(cfg, PROJECT) != PROJECT + '_database':
        raise ValueError('database volume')
    network = cfg['networks']['private']
    if set(cfg['networks']) != {'private'} or not network['internal'] or network.get('external'):
        raise ValueError('private network required')
    subnet = ipaddress.IPv4Network(network['ipam']['config'][0]['subnet'])
    address = ipaddress.IPv4Address(services['proxy']['networks']['private']['ipv4_address'])
    if not subnet.is_private or address not in subnet or address in (subnet.network_address, subnet.broadcast_address):
        raise ValueError('proxy network')
    for name, service in services.items():
        if (service['pull_policy'] != 'never' or not re.fullmatch(r'sha256:[a-f0-9]{64}', service['image'])
                or set(service['networks']) != {'private'}
                or any(service.get(key) for key in ('ports', 'privileged', 'network_mode', 'build', 'devices'))):
            raise ValueError('unsafe service: ' + name)
        for mount in service.get('volumes', []):
            qwen_socket = (local_qwen and name == 'worker' and mount.get('type') == 'bind'
                           and mount.get('source') == '/run/aba-local-llm'
                           and mount.get('target') == '/run/aba-commercial-llm'
                           and mount.get('read_only') is True)
            if not (name in {'postgres', 'proxy'} or qwen_socket) or (mount['type'] == 'bind' and not mount['read_only']):
                raise ValueError('unexpected mount')
    if services['worker']['image'] != services['api']['image'] or services['migrate']['image'] != services['api']['image']:
        raise ValueError('inconsistent release images')
    if services['postgres']['environment']['POSTGRES_DB'] != 'aba_commercial':
        raise ValueError('wrong database')
    validate_public_review_scope(services, cfg.get('secrets', {}), public_review)
    validate_local_qwen_scope(services, cfg.get('secrets', {}), local_qwen)
    origin = services['web']['environment']['ABA_PUBLIC_ORIGIN']
    url = urlsplit(origin)
    if url.scheme != 'https' or not url.hostname or origin != 'https://' + url.hostname:
        raise ValueError('HTTPS origin required')
    for name in ('api', 'worker'):
        env = services[name]['environment']
        closed = {'ABA_REGISTRATION_ENABLED': 'false', 'ABA_YOOKASSA_ENABLED': 'false',
                  'ABA_DISABLE_EMAIL_ACTIONS': 'true',
                  'TELEGRAM_TRANSPORT': 'disabled', 'WHATSAPP_TRANSPORT': 'disabled',
                  'WHATSAPP_MONETARY_BUDGET_RUB': '0', 'LLM_PLATFORM_BUDGET_MICRORUB': '0',
                  'APP_ENV': 'production', 'ABA_RUNTIME_PROFILE': 'production', 'PUBLIC_ORIGIN': origin}
        provider = 'qwen_local' if local_qwen and name == 'worker' else 'disabled'
        closed['LLM_PROVIDER'] = provider
        if any(env.get(k) != v for k, v in closed.items()):
            raise ValueError('closed profile required')
        if name == 'worker' and local_qwen and (
                env.get('LLM_MODEL') != 'qwen3-1.7b-q8-0' or env.get('ABA_LLM_APPROVED') != 'true'
                or env.get('LLM_ENABLE_LIVE') != 'false'
                or env.get('LLM_EXTERNAL_REQUESTS_AUTHORIZED') != 'false'
                or env.get('LLM_KILL_SWITCH') != 'true'):
            raise ValueError('local Qwen worker admission is not closed and bounded')
    active = [s for name, s in services.items() if name != 'migrate']
    if sum(int(s['mem_limit']) for s in active) > 2304 * 1024**2 or sum(float(s['cpus']) for s in active) > 2:
        raise ValueError('resource envelope exceeded')


def validate_public_review_scope(services, secrets, enabled):
    seller_secret = 'public_seller' in secrets
    web_env = services['web']['environment']
    web_secrets = secret_names(services['web'])
    if enabled:
        if (not seller_secret or web_env.get('ABA_PUBLIC_REVIEW_MODE') != 'true' or
                web_env.get('ABA_PUBLIC_SELLER_FILE') != '/run/secrets/public_seller' or
                'public_seller' not in web_secrets):
            raise ValueError('review pages require the web-only protected seller secret')
    elif seller_secret or web_env.get('ABA_PUBLIC_REVIEW_MODE', 'false') != 'false' or web_env.get('ABA_PUBLIC_SELLER_FILE'):
        raise ValueError('public review override was not explicitly selected')
    for name in ('api', 'worker', 'postgres', 'migrate', 'proxy'):
        if 'public_seller' in secret_names(services[name]):
            raise ValueError('seller secret must be mounted only into web')


def secret_names(service):
    names = set()
    for item in service.get('secrets', []):
        if isinstance(item, str):
            names.add(item)
        elif isinstance(item, dict) and isinstance(item.get('source'), str):
            names.add(item['source'])
    return names


def validate_local_qwen_scope(services, secrets, enabled):
    worker = services['worker']
    env = worker['environment']
    mounts = worker.get('volumes', [])
    groups = worker.get('group_add', [])
    key_mounted = 'llm_commercial_key' in secret_names(worker)
    if enabled:
        socket_mounts = [m for m in mounts if m.get('target') == '/run/aba-commercial-llm']
        gid = groups[0] if len(groups) == 1 else ''
        if (len(socket_mounts) != 1 or socket_mounts[0].get('type') != 'bind'
                or socket_mounts[0].get('source') != '/run/aba-local-llm'
                or socket_mounts[0].get('read_only') is not True
                or len(mounts) != 1 or not re.fullmatch(r'[1-9][0-9]{0,4}', str(gid))
                or int(gid) > 65535 or not key_mounted
                or 'llm_commercial_key' not in secrets
                or Path(secrets['llm_commercial_key']['file']) != Path('/srv/aba-commercial/secrets/llm_commercial_key')
                or any(env.get(k) for k in ('LLM_API_KEY', 'LLM_LOCAL_BASE_URL', 'LLM_LOCAL_SOCKET',
                                             'LLM_LOCAL_KEY_FILE', 'LLM_PILOT_ORGANIZATION',
                                             'LLM_PILOT_AGENT', 'LLM_PILOT_CHANNEL'))):
            raise ValueError('local Qwen must use the dedicated read-only socket and private key mount')
        for name, service in services.items():
            if name != 'worker' and ('llm_commercial_key' in secret_names(service) or
                                     any(m.get('target') == '/run/aba-commercial-llm' for m in service.get('volumes', []))):
                raise ValueError('Qwen socket and key are worker-only')
    elif (env.get('LLM_PROVIDER') != 'disabled' or key_mounted or
          any(m.get('target') == '/run/aba-commercial-llm' for m in mounts) or groups):
        raise ValueError('local Qwen requires an explicit reviewed override')


def validate_local_qwen_host(cfg):
    worker = cfg['services']['worker']
    gid = int(worker['group_add'][0])
    runtime = Path('/run/aba-local-llm')
    directory = runtime.lstat()
    if (not stat.S_ISDIR(directory.st_mode) or directory.st_mode & 0o022
            or directory.st_gid != gid):
        raise ValueError('local Qwen runtime directory permissions or group mismatch')
    socket = runtime / 'model.sock'
    socket_info = socket.lstat()
    if (not stat.S_ISSOCK(socket_info.st_mode) or socket_info.st_gid != gid
            or socket_info.st_mode & 0o007 or not socket_info.st_mode & 0o020):
        raise ValueError('local Qwen socket is not safely group-accessible')
    lock = runtime / 'inference.lock'
    lock_info = lock.lstat()
    if (not stat.S_ISREG(lock_info.st_mode) or lock_info.st_gid != gid
            or lock_info.st_mode & 0o027 or not lock_info.st_mode & 0o040):
        raise ValueError('local Qwen admission lock is not safely group-readable')
    code = invoke(['/usr/bin/curl', '--noproxy', '*', '--silent', '--show-error',
                   '--max-time', '5', '--unix-socket', str(socket), '-o', '/dev/null',
                   '-w', '%{http_code}', 'http://localhost/health']).strip()
    if code != '200':
        raise ValueError('local Qwen health check failed')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--env', type=Path, required=True)
    parser.add_argument('--public-review-override', type=Path)
    parser.add_argument('--qwen-local-override', type=Path)
    args = parser.parse_args()
    private_file(args.env)
    pin_local_docker()
    compose = ['docker', 'compose', '--env-file', str(args.env.absolute()), '-p', PROJECT,
               '-f', str(PROFILE)]
    if args.public_review_override:
        private_file(args.public_review_override)
        compose += ['-f', str(args.public_review_override.absolute())]
    if args.qwen_local_override:
        private_file(args.qwen_local_override)
        compose += ['-f', str(args.qwen_local_override.absolute())]
    cfg = json.loads(invoke(compose + ['config', '--format', 'json']))
    validate(cfg, public_review=bool(args.public_review_override), local_qwen=bool(args.qwen_local_override))
    if args.qwen_local_override:
        validate_local_qwen_host(cfg)
    for name, secret in cfg['secrets'].items():
        if Path(secret['file']) != Path('/srv/aba-commercial/secrets') / name:
            raise ValueError('commercial secret path required')
    private_directory(Path('/srv/aba-commercial/secrets'))
    check_secrets(cfg, False, commercial=True, local_qwen=bool(args.qwen_local_override))
    for image in {s['image'] for s in cfg['services'].values()}:
        if invoke(['docker', 'image', 'inspect', '--format', '{{.Id}} {{.Os}}/{{.Architecture}}', image]).strip() != image + ' linux/amd64':
            raise ValueError('unverified image')
    print('Commercial profile, local image IDs and secret bindings checked. No containers started.')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError):
        raise SystemExit('Commercial preflight blocked. Check profile, images and private files.')
