#!/usr/bin/env python3
"""Supplementary HTTP/HTML acceptance against the loopback-only synthetic fixture."""
from html.parser import HTMLParser
import re
import sys
from urllib.request import urlopen

ORIGIN = 'http://127.0.0.1:13000'


class Page(HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.hidden = []
        self.parts = []
        self.links = set()

    def handle_starttag(self, tag, attrs):
        if tag in ('script', 'style', 'head', 'template'):
            self.hidden.append(tag)
        if not self.hidden and tag == 'a':
            href = dict(attrs).get('href')
            if href:
                self.links.add(href)

    def handle_endtag(self, tag):
        if self.hidden and tag == self.hidden[-1]:
            self.hidden.pop()

    def handle_data(self, data):
        if not self.hidden:
            self.parts.append(data)

    @property
    def text(self):
        return re.sub(r'\s+', ' ', ' '.join(self.parts)).strip()


def page(path):
    with urlopen(ORIGIN + path, timeout=10) as response:
        assert response.status == 200 and response.url == ORIGIN + path, f'Unexpected HTTP result: {path}'
        body = response.read().decode('utf-8')
    parsed = Page()
    parsed.feed(body)
    return parsed, body


def closed():
    pricing, _ = page('/pricing')
    for value in ('2 990', '18 000', 'Как предоставляется услуга', 'оплата не принимается', 'Поддержка клиентов', 'Управление бизнесом'):
        assert value in pricing.text, f'Missing displayed price/service text: {value}'
    for path in ('/legal/terms', '/legal/offer', '/legal/requisites'):
        assert path in pricing.links, f'Missing linked document: {path}'
    requisites, _ = page('/legal/requisites')
    assert 'Реквизиты продавца пока не опубликованы.' in requisites.text
    for path in ('/legal/terms', '/legal/offer'):
        legal, _ = page(path)
        assert 'Черновик для юридической проверки. Документ не действует.' in legal.text
    print('PASS HTTP: public catalog, actual prices, delivery, linked legal drafts, unpublished seller')


def approved():
    requisites, raw = page('/legal/requisites')
    for value in ('Тестовый Продавец', '990000000041', 'seller@example.test', '+10000000000'):
        assert value in requisites.text, 'Missing approved synthetic seller detail'
    assert 'tel:+10000000000' in requisites.links
    assert 'SYNTHETIC_DO_NOT_RENDER' not in raw
    assert 'Реквизиты продавца пока не опубликованы.' not in requisites.text
    print('PASS HTTP: approved synthetic seller, linked phone, no private field')


if __name__ == '__main__':
    if sys.argv[1:] == ['closed']:
        closed()
    elif sys.argv[1:] == ['approved']:
        approved()
    else:
        raise SystemExit('Specify closed or approved')
