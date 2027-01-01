#!/usr/bin/env python3
"""Prepare a private seller record locally. No network, Git or deployment operations."""
import getpass
import json
import os
from pathlib import Path
import re
import sys
import warnings


def valid_inn(value):
    if not re.fullmatch(r"[0-9]{12}", value):
        return False
    digits = [int(c) for c in value]
    for weights in ((7, 2, 4, 10, 3, 5, 9, 4, 6, 8), (3, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8)):
        if sum(d * w for d, w in zip(digits, weights)) % 11 % 10 != digits[len(weights)]:
            return False
    return True


def record(name, inn, email, phone="", address=""):
    if not 2 <= len(name.split()) <= 5 or len(name) > 180 or not name[0].isalpha() or not all(
        c.isalpha() or c in " .’'-" for c in name
    ):
        raise ValueError("Invalid name")
    if not valid_inn(inn) or not re.fullmatch(r"[^\s@]+@[^\s@]+\.[^\s@]+", email) or len(email) > 254:
        raise ValueError("Invalid INN or email")
    if phone and not re.fullmatch(r"\+[1-9][0-9]{7,14}", phone):
        raise ValueError("Invalid public business phone")
    if not isinstance(address, str) or len(address) > 400 or any(ord(char) < 32 for char in address):
        raise ValueError("Invalid public contact address")
    seller = dict(fullName=name, status="self_employed", inn=inn, email=email, ownerApproved=True)
    if phone:
        seller["phone"] = phone
    if address.strip():
        seller["publicAddress"] = address.strip()
    return seller


def save(directory, seller):
    if any((parent / ".git").exists() for parent in (directory, *directory.parents)):
        raise ValueError("Git directory")
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    if directory.is_symlink() or directory.stat().st_uid != os.getuid() or directory.stat().st_mode & 0o077:
        raise ValueError("Private directory required")
    target = directory / "public-seller.json"
    with target.open("x", encoding="utf-8") as file:
        json.dump(seller, file, ensure_ascii=False)
    return target


def main():
    if not sys.stdin.isatty() or not sys.stderr.isatty():
        raise ValueError("Interactive terminal required")
    os.umask(0o077)
    warnings.simplefilter("error", getpass.GetPassWarning)
    prompts = ("ФИО", "ИНН", "Контактный email", "Публичный рабочий телефон (+..., необязательно)")
    first = [getpass.getpass(label + " · ").strip() for label in prompts]
    second = [getpass.getpass("Повторите " + label + " · ").strip() for label in prompts]
    if first != second:
        raise ValueError("Mismatch")
    seller = record(*first)
    if input("Подтверждаю статус самозанятого и разрешаю публикацию этих данных. Введите ПОДТВЕРЖДАЮ · ") != "ПОДТВЕРЖДАЮ":
        print("Запись отменена.")
        return
    target = save(Path.home() / ".config" / "ai-business-assistant", seller)
    print("Сохранено локально в", target)


if __name__ == "__main__":
    try:
        main()
    except (OSError, EOFError, ValueError, getpass.GetPassWarning, KeyboardInterrupt):
        sys.exit("Запись остановлена. Проверьте ввод, права и наличие предыдущего файла.")
