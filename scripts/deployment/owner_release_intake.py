#!/usr/bin/env python3
"""Collect ABA-032 owner inputs locally without echoing or persisting secrets."""
import getpass
import json
import os
from pathlib import Path
import re
import sys
import warnings

from public_seller import valid_inn

DESTINATION = Path.home() / ".config" / "ai-business-assistant" / "owner-release-intake.json"
APPROVALS = (
    "qwen_seven_agents_closed_acceptance",
    "brevo_single_test_delivery",
    "yookassa_sandbox_payment",
    "legal_offer_approved",
    "legal_terms_approved",
    "legal_privacy_approved",
    "legal_consent_approved",
    "legal_marketing_approved",
    "legal_cookies_approved",
    "legal_dpa_approved",
    "telegram_synthetic_or_test_delivery",
    "whatsapp_synthetic_or_test_delivery",
    "publish_yookassa_review_pages_after_legal_review",
)


def yes_no(value):
    return value in ("yes", "no")


def validate(value):
    if value.get("seller_status") != "self_employed_natural_person_no_ip":
        raise ValueError("seller_status")
    if not isinstance(value.get("full_name"), str) or not re.fullmatch(r"[^\W\d_][\w’' .-]{1,178}", value["full_name"], re.UNICODE):
        raise ValueError("full_name")
    if not isinstance(value.get("inn"), str) or not valid_inn(value["inn"]):
        raise ValueError("inn")
    for field in ("business_email", "privacy_email", "support_email"):
        if not isinstance(value.get(field), str) or len(value[field]) > 254 or not re.fullmatch(r"[^\s@]+@[^\s@]+\.[^\s@]+", value[field]):
            raise ValueError(field)
    phone = value.get("business_phone", "")
    if phone and not re.fullmatch(r"\+[1-9][0-9]{7,14}", phone):
        raise ValueError("business_phone")
    if value.get("seller_status_evidence_verified") not in ("yes", "no"):
        raise ValueError("seller_status_evidence_verified")
    if value.get("public_address_decision") not in ("approved_address", "ask_yookassa", "not_provided"):
        raise ValueError("public_address_decision")
    address = value.get("public_contact_address", "")
    if not isinstance(address, str) or len(address) > 400 or any(ord(char) < 32 for char in address):
        raise ValueError("public_contact_address")
    if (value["public_address_decision"] == "approved_address") != bool(address.strip()):
        raise ValueError("public_contact_address")
    approvals = value.get("approvals")
    if not isinstance(approvals, dict) or set(approvals) != set(APPROVALS) or any(v not in ("yes", "no") for v in approvals.values()):
        raise ValueError("approvals")
    return value


def private_directory(path):
    if path.resolve() != path.absolute():
        raise ValueError("symlinked configuration path")
    home = Path.home()
    parent = path.absolute()
    while parent == home or home in parent.parents:
        if parent.exists() and parent.is_symlink():
            raise ValueError("symlinked configuration path")
        if parent == home:
            break
        parent = parent.parent
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    if path.is_symlink() or path.resolve() != path.absolute() or path.stat().st_uid != os.getuid() or path.stat().st_mode & 0o077:
        raise ValueError("private directory required")
    parent = path.parent
    while parent == home or home in parent.parents:
        if parent.is_symlink() or parent.stat().st_uid != os.getuid() or parent.stat().st_mode & 0o022:
            raise ValueError("unsafe configuration parent")
        if parent == home:
            break
        parent = parent.parent
    if any((parent / ".git").exists() for parent in (path, *path.parents)):
        raise ValueError("Git directory")


def save(path, value):
    validate(value)
    private_directory(path.parent)
    wants_publication = (
        value["seller_status_evidence_verified"] == "yes"
        and all(value["approvals"][field] == "yes" for field in (
            "legal_offer_approved", "legal_terms_approved", "legal_privacy_approved",
            "legal_consent_approved", "legal_marketing_approved", "legal_cookies_approved", "legal_dpa_approved",
        ))
        and value["approvals"]["publish_yookassa_review_pages_after_legal_review"] == "yes"
    )
    public_path = path.parent / "public-seller.json"
    if path.exists() or (wants_publication and public_path.exists()):
        raise FileExistsError("existing owner record; explicit review required")
    public_record = {
        "ownerApproved": True,
        "fullName": value["full_name"],
        "inn": value["inn"],
        "status": "self_employed",
        "email": value["business_email"],
    }
    if value["business_phone"]:
        public_record["phone"] = value["business_phone"]
    if value["public_address_decision"] == "approved_address":
        public_record["publicAddress"] = value["public_contact_address"].strip()
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL
    if hasattr(os, "O_NOFOLLOW"):
        flags |= os.O_NOFOLLOW
    def write_private(target, payload):
        fd = os.open(target, flags, 0o600)
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as handle:
                json.dump(payload, handle, ensure_ascii=False, separators=(",", ":"))
                handle.write("\n")
                handle.flush()
                os.fsync(handle.fileno())
        except Exception:
            try:
                os.close(fd)
            except OSError:
                pass
            raise

    write_private(path, value)
    if wants_publication:
        write_private(public_path, public_record)
        return path, public_path
    return (path,)


def prompt(label):
    return getpass.getpass(label + " (ввод скрыт) · ").strip()


def main():
    if not sys.stdin.isatty() or not sys.stderr.isatty():
        raise ValueError("interactive terminal required")
    os.umask(0o077)
    warnings.simplefilter("error", getpass.GetPassWarning)
    print("ABA-032: локальная форма. Значения не отправляются на сервер; ключи/API-токены здесь не вводить.")
    print("ОГРНИП для НПД-физлица без ИП не запрашивается. Сохранение не публикует данные.")
    value = {
        "seller_status": "self_employed_natural_person_no_ip",
        "seller_status_evidence_verified": prompt("Подтверждение регистрации НПД проверено локально (yes/no)"),
        "full_name": prompt("ФИО для договора"),
        "inn": prompt("ИНН (12 цифр)"),
        "business_email": prompt("Рабочий email продавца"),
        "support_email": prompt("Email поддержки"),
        "privacy_email": prompt("Email по персональным данным"),
        "business_phone": prompt("Публичный рабочий телефон +... (пусто, если не утверждён)"),
        "public_address_decision": prompt("Адрес: approved_address / ask_yookassa / not_provided"),
        "public_contact_address": prompt("Публичный почтовый/контактный адрес (вводите только если approved_address; иначе пусто)"),
        "approvals": {item: prompt(item + " (yes/no)") for item in APPROVALS},
    }
    validate(value)
    print("Сохранить локально в закрытый файл? Введите SAVE; значение файла не будет показано.")
    if input("Подтверждение · ") != "SAVE":
        print("Отменено; файл не создан.")
        return
    saved = save(DESTINATION, value)
    print(f"Сохранено локально: {', '.join(str(path) for path in saved)} (режим 0600). Секреты интеграций сюда не включены.")
    if len(saved) == 1:
        print("Публичная запись не создана: для неё нужны проверенный НПД, утверждённые документы и явный Owner GO.")


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit("Форма остановлена безопасно (прервано владельцем); значения не выводились.")
    except (OSError, EOFError, ValueError, getpass.GetPassWarning) as error:
        sys.exit(f"Форма остановлена безопасно (тип ошибки: {type(error).__name__}); значения и пути реквизитов не выводились.")
