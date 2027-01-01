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
        self.canonicals = []

    def handle_starttag(self, tag, attrs):
        if tag in ('script', 'style', 'head', 'template'):
            self.hidden.append(tag)
        if not self.hidden and tag == 'a':
            href = dict(attrs).get('href')
            if href:
                self.links.add(href)
        if tag == 'link':
            attrs = dict(attrs)
            if attrs.get('rel') == 'canonical' and attrs.get('href'):
                self.canonicals.append(attrs['href'])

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
        assert 'synthetic-review-v1' in legal.text
        assert 'Синтетический тестовый документ' in legal.text
        assert 'Черновик для юридической проверки' not in legal.text
    print('PASS HTTP: public catalog, prices, digital delivery, synthetic active legal docs, unpublished seller')


def approved():
    requisites, raw = page('/legal/requisites')
    for value in ('Тестовый Продавец', '990000000041', 'seller@example.test', '+10000000000', 'Тестовый почтовый адрес, 1'):
        assert value in requisites.text, 'Missing approved synthetic seller detail'
    assert 'tel:+10000000000' in requisites.links
    assert 'SYNTHETIC_DO_NOT_RENDER' not in raw
    assert 'Реквизиты продавца пока не опубликованы.' not in requisites.text
    print('PASS HTTP: approved synthetic seller, linked phone/address, no private field')


def moderation():
    home, home_raw = page('/')
    assert 'Регистрация и оплата закрыты' in home.text
    assert home.canonicals == ['https://app.ai-business-store.com'], f'Unexpected home canonical: {home.canonicals}'
    assert '/pricing' in home.links
    assert not any(href.startswith(('/register', '/login', '/dashboard', '/api/', '/features', '/solutions', '/resources')) for href in home.links)
    pricing, pricing_raw = page('/pricing')
    assert pricing.canonicals == ['https://app.ai-business-store.com/pricing'], f'Unexpected pricing canonical: {pricing.canonicals}'
    assert 'Эта страница открыта для проверки тарифов. Регистрация, личный кабинет и онлайн-оплата закрыты.' in pricing.text
    assert not any(href.startswith(('/register', '/dashboard')) for href in pricing.links)
    for path in ('/legal/terms', '/legal/offer', '/legal/requisites'):
        assert path in pricing.links
    print('PASS HTTP: moderation mode has prices/legal links and no account, registration or checkout links')


if __name__ == '__main__':
    if sys.argv[1:] == ['closed']:
        closed()
    elif sys.argv[1:] == ['approved']:
        approved()
    elif sys.argv[1:] == ['moderation']:
        moderation()
    else:
        raise SystemExit('Specify closed or approved')
