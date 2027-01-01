#!/usr/bin/env python3
"""Read-only admission for the closed ABA-032 project. Never starts containers."""
import argparse
import ipaddress
import json
import re
from pathlib import Path
from urllib.parse import urlsplit

from common import pin_local_docker
from deploy import check_secrets, invoke, private_directory, private_file, volume_name

PROJECT = 'aba-commercial'
ROOT = Path(__file__).resolve().parents[2]
PROFILE = ROOT / 'infrastructure/deployment/compose.production.yml'


def validate(cfg, public_review=False):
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
            if name not in {'postgres', 'proxy'} or (mount['type'] == 'bind' and not mount['read_only']):
                raise ValueError('unexpected mount')
    if services['worker']['image'] != services['api']['image'] or services['migrate']['image'] != services['api']['image']:
        raise ValueError('inconsistent release images')
    if services['postgres']['environment']['POSTGRES_DB'] != 'aba_commercial':
        raise ValueError('wrong database')
    validate_public_review_scope(services, cfg.get('secrets', {}), public_review)
    origin = services['web']['environment']['ABA_PUBLIC_ORIGIN']
    url = urlsplit(origin)
    if url.scheme != 'https' or not url.hostname or origin != 'https://' + url.hostname:
        raise ValueError('HTTPS origin required')
    for name in ('api', 'worker'):
        env = services[name]['environment']
        closed = {'ABA_REGISTRATION_ENABLED': 'false', 'ABA_YOOKASSA_ENABLED': 'false',
                  'ABA_DISABLE_EMAIL_ACTIONS': 'true', 'LLM_PROVIDER': 'disabled',
                  'TELEGRAM_TRANSPORT': 'disabled', 'WHATSAPP_TRANSPORT': 'disabled',
                  'WHATSAPP_MONETARY_BUDGET_RUB': '0', 'LLM_PLATFORM_BUDGET_MICRORUB': '0',
                  'APP_ENV': 'production', 'ABA_RUNTIME_PROFILE': 'production', 'PUBLIC_ORIGIN': origin}
        if any(env.get(k) != v for k, v in closed.items()):
            raise ValueError('closed profile required')
    active = [s for name, s in services.items() if name != 'migrate']
    if sum(int(s['mem_limit']) for s in active) > 2304 * 1024**2 or sum(float(s['cpus']) for s in active) > 2:
        raise ValueError('resource envelope exceeded')


def validate_public_review_scope(services, secrets, enabled):
    seller_secret = 'public_seller' in secrets
    web_env = services['web']['environment']
    if enabled:
        if (not seller_secret or web_env.get('ABA_PUBLIC_REVIEW_MODE') != 'true' or
                web_env.get('ABA_PUBLIC_SELLER_FILE') != '/run/secrets/public_seller' or
                'public_seller' not in services['web'].get('secrets', [])):
            raise ValueError('review pages require the web-only protected seller secret')
    elif seller_secret or web_env.get('ABA_PUBLIC_REVIEW_MODE', 'false') != 'false' or web_env.get('ABA_PUBLIC_SELLER_FILE'):
        raise ValueError('public review override was not explicitly selected')
    for name in ('api', 'worker', 'postgres', 'migrate', 'proxy'):
        if 'public_seller' in services[name].get('secrets', []):
            raise ValueError('seller secret must be mounted only into web')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--env', type=Path, required=True)
    parser.add_argument('--public-review-override', type=Path)
    args = parser.parse_args()
    private_file(args.env)
    pin_local_docker()
    compose = ['docker', 'compose', '--env-file', str(args.env.absolute()), '-p', PROJECT,
               '-f', str(PROFILE)]
    if args.public_review_override:
        private_file(args.public_review_override)
        compose += ['-f', str(args.public_review_override.absolute())]
    cfg = json.loads(invoke(compose + ['config', '--format', 'json']))
    validate(cfg, public_review=bool(args.public_review_override))
    for name, secret in cfg['secrets'].items():
        if Path(secret['file']) != Path('/srv/aba-commercial/secrets') / name:
            raise ValueError('commercial secret path required')
    private_directory(Path('/srv/aba-commercial/secrets'))
    check_secrets(cfg, False, commercial=True)
    for image in {s['image'] for s in cfg['services'].values()}:
        if invoke(['docker', 'image', 'inspect', '--format', '{{.Id}} {{.Os}}/{{.Architecture}}', image]).strip() != image + ' linux/amd64':
            raise ValueError('unverified image')
    print('Commercial profile, local image IDs and secret bindings checked. No containers started.')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError):
        raise SystemExit('Commercial preflight blocked. Check profile, images and private files.')
