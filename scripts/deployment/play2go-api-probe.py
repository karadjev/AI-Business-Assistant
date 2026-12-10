#!/usr/bin/env python3
"""Exercise the API and channel worker in the isolated local model rehearsal."""
import http.cookiejar
import json
import os
from pathlib import Path
import subprocess
import time
import urllib.error
import urllib.request
import uuid

BASE = "http://127.0.0.1:31810"
ORIGIN = os.environ.get("PUBLIC_ORIGIN", BASE)
FAQ = "Когда работает тестовый офис?"
ANSWER = "SYNTHETIC: тестовый офис открыт по будням с 09:00 до 17:00."
# The follow-up exercises inference beyond the deterministic generic schedule path.
FOLLOW_UP = "А во сколько закрывается?"


def check(condition, reason):
    if not condition:
        raise RuntimeError(reason)


def main():
    cookies = http.cookiejar.CookieJar()
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(cookies))

    def call(path, body=None, expected=(200,)):
        headers = {"Origin": ORIGIN, "Content-Type": "application/json"}
        headers.update({"X-CSRF-Token": c.value for c in cookies if c.name == "aba_csrf"})
        request = urllib.request.Request(BASE + path, None if body is None else json.dumps(body).encode(), headers)
        try:
            with client.open(request, timeout=30) as response:
                check(response.status in expected, "Unexpected API status")
                data = response.read()
                return json.loads(data) if data else None
        except urllib.error.HTTPError as error:
            check(error.code in expected, f"Unexpected API status on {path.rsplit('/',1)[-1]}: {error.code}")
            return None

    def fixture():
        return json.loads(subprocess.check_output([os.environ["ABA_BROWSER_FIXTURE_BIN"], "demo", str(uuid.uuid4())]))

    own, foreign = fixture(), fixture()
    root = "/api/v1/organizations/" + own["org"]
    login = {key: own["owner"][key] for key in ("email", "password")}
    call("/api/v1/auth/login", login)
    call("/api/v1/organizations/" + foreign["org"] + "/knowledge", expected=(403, 404))
    print("PASS TENANT ISOLATION", flush=True)

    draft = call(root + "/knowledge", {"action": "save", "question": FAQ, "answer": ANSWER, "category": "support"})[0]
    call(root + "/knowledge", {"action": "approve", "id": draft["id"], "version": draft["version"]})
    draft = call(root + "/knowledge", {"action": "save", "question": "Где находится офис?",
                 "answer": "SYNTHETIC: улица Тестовая, дом 1.", "category": "support"})[0]
    call(root + "/knowledge", {"action": "approve", "id": draft["id"], "version": draft["version"]})
    provider = call(root + "/agent/status")
    check(provider["local"] and provider["model"] == "qwen3-1.7b-q8-0", "local model is not selected")
    chat_id = call(root + "/conversations", {}, (201,))["id"]

    def send(text):
        return call(root + f"/conversations/{chat_id}/messages", {"text": text, "idempotency_key": str(uuid.uuid4())})

    first = send("Подскажите, когда у вас открыт офис?")["messages"][-1]
    check(first["content"] == ANSWER, "API FAQ did not recognize the opening-hours question")
    reply = send(FOLLOW_UP)["messages"][-1]
    check(reply["content"] == ANSWER and reply["data"].get("local"), "API FAQ context failed")
    print("PASS API LLM", flush=True)

    number = str(int(own["org"].replace("-", "")[-10:], 16))
    call(root + "/integrations/telegram/connect", {"token": "mock:" + number})
    call(root + "/integrations/whatsapp/connect", {
        "app_id": number, "business_account_id": number, "phone_number_id": number, "graph_api_version": "v0.0",
        "credentials": {"access_token": "mock:synthetic-access", "app_secret": "mock:synthetic-app-secret",
                        "verify_token": "mock:synthetic-verify-token", "allowed_users": ["700"]},
    })
    call(root + "/integrations/whatsapp/control", {"active": True, "sending_enabled": True})

    def push(channel, text, count):
        if channel == "telegram":
            body = {"update_id": count, "message": {"message_id": count, "from": {"id": 700, "is_bot": False},
                    "chat": {"id": 700, "type": "private"}, "text": text}}
        else:
            body = {"user_id": "700", "message_id": f"synthetic-{count}", "text": text, "action": ""}
        call(root + f"/integrations/{channel}/synthetic-updates", body, (200, 202))

    for channel in ("telegram", "whatsapp"):
        event = int(time.time() * 1000)
        push(channel, "По каким дням вы принимаете посетителей?", event)
        for replies in (1, 2):
            end = time.monotonic() + 30
            while time.monotonic() < end:
                items = call(root + "/conversations?channel=" + channel)["items"]
                if items:
                    messages = call(root + "/conversations/" + items[0]["id"])["messages"]
                    found = [m for m in messages if m["role"] == "assistant"]
                    if len(found) >= replies:
                        check(found[-1]["content"] == ANSWER and found[-1]["data"].get("local"), "worker FAQ context failed")
                        break
                time.sleep(0.35)
            else:
                raise RuntimeError("worker queue did not deliver the synthetic reply")
            if replies == 1:
                push(channel, "Кӏант. " + FOLLOW_UP, event + 1)
    # A nonzero measured cycle with a tool selection proves actual provider
    # inference in each process, beyond the deterministic schedule rule.
    for name in ("api", "worker"):
        entries = [json.loads(line) for line in (Path(os.environ["ABA_PROBE_LOG_DIR"]) / (name + ".log")).read_text().splitlines()]
        check(any(e.get("msg") == "agent_cycle_finished" and e.get("local") and e.get("success")
                  and e.get("tool_calls", 0) > 0 and e.get("duration_ms", 0) > 350 for e in entries),
              f"{name} inference was not observed")
    print("PASS WORKER LLM", flush=True)


if __name__ == "__main__":
    main()
