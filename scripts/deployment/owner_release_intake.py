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


def validate_field(field, raw, value=None):
    value = value or {}
    text = raw.strip() if isinstance(raw, str) else raw
    if field == "seller_status_evidence_verified":
        if text not in ("yes", "no"):
            raise ValueError("ответьте yes или no")
    elif field == "full_name":
        if not isinstance(text, str) or not re.fullmatch(r"[^\W\d_][\w’' .-]{1,178}", text, re.UNICODE):
            raise ValueError("укажите ФИО буквами; поле не должно быть пустым")
    elif field == "inn":
        if not isinstance(text, str) or not valid_inn(text):
            raise ValueError("нужен корректный ИНН физлица из 12 цифр")
    elif field in ("business_email", "privacy_email", "support_email"):
        if not isinstance(text, str) or len(text) > 254 or not re.fullmatch(r"[^\s@]+@[^\s@]+\.[^\s@]+", text):
            raise ValueError("укажите email в формате name@example.ru")
    elif field == "business_phone":
        if text and not re.fullmatch(r"\+[1-9][0-9]{7,14}", text):
            raise ValueError("укажите номер в международном формате + и 8–15 цифр или оставьте поле пустым")
    elif field == "public_address_decision":
        if text not in ("approved_address", "ask_yookassa", "not_provided"):
            raise ValueError("допустимы approved_address, ask_yookassa или not_provided")
    elif field == "public_contact_address":
        decision = value.get("public_address_decision")
        if not isinstance(text, str) or len(text) > 400 or any(ord(char) < 32 for char in text):
            raise ValueError("адрес не должен содержать управляющие символы и быть длиннее 400 знаков")
        if decision == "approved_address" and not text.strip():
            raise ValueError("для approved_address укажите публичный адрес либо измените решение в поле public_address_decision")
        if decision != "approved_address" and text.strip():
            raise ValueError("адрес не будет опубликован: оставьте поле пустым или выберите approved_address")
    elif field.startswith("approvals."):
        if text not in ("yes", "no"):
            raise ValueError("ответьте yes или no; yes означает явное подтверждение именно этого пункта")
    else:
        raise ValueError("неизвестное поле формы")
    return text


def validate(value):
    if value.get("seller_status") != "self_employed_natural_person_no_ip":
        raise ValueError("seller_status: должен быть выбран статус физлица на НПД без ИП")
    for field in ("seller_status_evidence_verified", "full_name", "inn", "business_email", "support_email", "privacy_email", "business_phone", "public_address_decision"):
        validate_field(field, value.get(field, ""), value)
    validate_field("public_contact_address", value.get("public_contact_address", ""), value)
    approvals = value.get("approvals")
    if not isinstance(approvals, dict) or set(approvals) != set(APPROVALS):
        raise ValueError("approvals: набор полей подтверждения неполон или содержит неизвестные пункты")
    for field in APPROVALS:
        validate_field("approvals." + field, approvals[field], value)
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


def prompt_validated(field, label, value=None, input_fn=prompt, output=sys.stderr):
    while True:
        raw = input_fn(label)
        try:
            return validate_field(field, raw, value)
        except ValueError as error:
            print(f"Поле «{label}» ({field}): {error}. Повторите ввод этого поля; остальные ответы сохранены в текущем заполнении.", file=output)


def main():
    if not sys.stdin.isatty() or not sys.stderr.isatty():
        raise ValueError("interactive terminal required")
    os.umask(0o077)
    warnings.simplefilter("error", getpass.GetPassWarning)
    print("ABA-032: локальная форма. Значения не отправляются на сервер; ключи/API-токены здесь не вводить.")
    print("ОГРНИП для НПД-физлица без ИП не запрашивается. Сохранение не публикует данные.")
    value = {"seller_status": "self_employed_natural_person_no_ip"}
    fields = (
        ("seller_status_evidence_verified", "Подтверждение регистрации НПД проверено локально (yes/no)"),
        ("full_name", "ФИО для договора"),
        ("inn", "ИНН (12 цифр)"),
        ("business_email", "Рабочий email продавца"),
        ("support_email", "Email поддержки"),
        ("privacy_email", "Email по персональным данным"),
        ("business_phone", "Публичный рабочий телефон +... (пусто, если не утверждён)"),
        ("public_address_decision", "Адрес: approved_address / ask_yookassa / not_provided"),
        ("public_contact_address", "Публичный почтовый/контактный адрес (только если approved_address; иначе пусто)"),
    )
    for field, label in fields:
        value[field] = prompt_validated(field, label, value)
    value["approvals"] = {}
    for item in APPROVALS:
        value["approvals"][item] = prompt_validated("approvals." + item, item + " (yes/no)", value)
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
        field = str(error).split(":", 1)[0] if isinstance(error, ValueError) and ":" in str(error) else "форма/сохранение"
        sys.exit(f"Форма остановлена безопасно; поле/этап: {field}. Значения и пути реквизитов не выводились.")
