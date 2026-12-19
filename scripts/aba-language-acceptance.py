#!/usr/bin/env python3
"""Run the existing local A/B evaluator and tabulate independent human scores."""
import argparse
import csv
import http.client
import json
import math
import os
from pathlib import Path
import shutil
import socket
import statistics
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
MODEL = "qwen3-1.7b-q8-0"
PORT = 18081
GROUPS = {"ru": 10, "inh": 15, "mixed": 10, "ambiguous": 5}
JUDGMENTS = ("meaning_ok", "intent_ok", "entities_ok", "answer_ok")
BRANCHES = ("without", "with")


def read_csv(path):
    with path.open(encoding="utf-8-sig", newline="") as stream:
        return list(csv.DictReader(stream))


def write_csv(path, rows):
    with path.open("x", encoding="utf-8-sig", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)


def validate_corpus(rows):
    if (len(rows) != sum(GROUPS.values()) or len({r.get("id") for r in rows}) != len(rows)
            or any(sum(r.get("group") == group for r in rows) != count for group, count in GROUPS.items())):
        raise ValueError("Ожидаются 40 уникальных строк в группах 10/15/10/5.")
    for row in rows:
        accepted = {"native_verified", "reviewed_russian"} if row["group"] == "ru" else {"native_verified"}
        required = ("id", "reviewer", "text", "meaning", "intent", "entities", "acceptable_reply")
        actions = {"clarify", "handoff"} if row["group"] == "ambiguous" else {"answer", "clarify", "handoff"}
        if (row["review"] not in accepted or any(not row[key].strip() for key in required)
                or row["expected_action"] not in actions):
            raise ValueError(f"{row['id']}: заполните эталон и явно отметьте проверку.")
        if not isinstance(json.loads(row["entities"]), dict) or not isinstance(json.loads(row["history"] or "[]"), list):
            raise ValueError(f"{row['id']}: entities должен быть JSON-объектом, history — массивом.")


def wait_for_model(process):
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline and process.poll() is None:
        conn = http.client.HTTPConnection("127.0.0.1", PORT, timeout=1)
        try:
            conn.request("GET", "/v1/models")
            resp = conn.getresponse()
            if resp.status == 200 and MODEL in {x["id"] for x in json.load(resp)["data"]}:
                return
        except (OSError, http.client.HTTPException):
            pass
        finally:
            conn.close()
        time.sleep(0.25)
    raise RuntimeError("Локальная модель не запустилась. Проверьте llama.log.")


def collect(corpus, output, lexicon, rows):
    if not lexicon.is_file():
        raise ValueError("Словарь PaydaDosh отсутствует. Укажите --lexicon.")
    tools = ROOT / ".local/aba002-tools"
    bundled_go = tools / "go/bin/go"
    go = str(bundled_go) if bundled_go.is_file() else shutil.which("go")
    if not go:
        raise ValueError("Go не найден.")
    env = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", GOSUMDB="off", GOTELEMETRY="off")
    cache = tools / "go-cache"
    if cache.is_dir():
        env["GOCACHE"] = str(cache)
    with socket.socket() as test:
        test.bind(("127.0.0.1", PORT))
    with (output / "llama.log").open("x") as model_log:
        process = subprocess.Popen(
            ["/bin/bash", str(ROOT / "scripts/aba-local-model.sh"), "qwen3-1.7b"],
            cwd=ROOT, stdout=model_log, stderr=subprocess.STDOUT,
        )
        try:
            wait_for_model(process)
            with (output / "inference.jsonl").open("x") as raw, (output / "runner.log").open("x") as errors:
                command = [go, "-C", str(ROOT / "apps/api"), "run", "./cmd/language-review", "local",
                           "-base", f"http://127.0.0.1:{PORT}/v1", "-model", MODEL,
                           "-corpus", str(corpus), "-lexicon", str(lexicon), "-parallel", "1"]
                code = subprocess.run(command, env=env, stdout=raw, stderr=errors, check=False).returncode
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
    data = {}
    for line in (output / "inference.jsonl").read_text().splitlines():
        item = json.loads(line)
        key = (item["case"], item["paydadosh"])
        if key in data:
            raise ValueError("Дублированный результат оценщика.")
        data[key] = item
    sheet = []
    for row in rows:
        for i, branch in enumerate(BRANCHES):
            item = data.get((row["id"], bool(i)), {})
            draft = item.get("draft") or {}
            entities = draft.get("entities") or {}
            sheet.append({
                "id": row["id"], "group": row["group"], "paydadosh": branch,
                "text": row["text"], "history": row["history"], "expected_meaning": row["meaning"],
                "expected_intent": row["intent"], "expected_entities": row["entities"],
                "expected_reply": row["acceptable_reply"], "expected_action": row["expected_action"],
                "expected_faq": row.get("expected_faq", ""),
                "actual_meaning": draft.get("meaning", ""), "actual_intent": draft.get("intent", ""),
                "actual_entities": json.dumps(entities, ensure_ascii=False),
                "actual_reply": draft.get("russian_reply", ""), "actual_action": draft.get("action", ""),
                "actual_faq": entities.get("faq_question", ""), "latency_ms": item.get("wall_ms", ""),
                "error": item.get("error", "") if item else f"missing result (runner exit {code})",
                **dict.fromkeys(JUDGMENTS, ""),
            })
    write_csv(output / "scorecard.csv", sheet)


def metric(matches, total):
    return {"correct": matches, "total": total, "accuracy": round(matches / total, 4)} if total else None


def summarize(rows):
    if len(rows) != len(BRANCHES) * sum(GROUPS.values()):
        raise ValueError("Ожидается 80 строк в scorecard.")
    groups = {}
    for group, count in GROUPS.items():
        groups[group] = {}
        for branch in BRANCHES:
            subset = [r for r in rows if r["group"] == group and r["paydadosh"] == branch]
            if len(subset) != count or len({r["id"] for r in subset}) != count:
                raise ValueError(f"Недостающие или повторные строки в {group}/{branch}.")
            other_branch = BRANCHES[1] if branch == BRANCHES[0] else BRANCHES[0]
            if {r["id"] for r in subset} != {r["id"] for r in rows if r["group"] == group and r["paydadosh"] == other_branch}:
                raise ValueError(f"Состав примеров A/B не совпадает в группе {group}.")
            if any(r[key] not in {"", "0", "1"} for r in subset for key in JUDGMENTS):
                raise ValueError("Оценки в scorecard должны быть 0, 1 или пустыми.")
            successes = [r for r in subset if not r["error"]]
            errors = [{"id": r["id"], "error": r["error"]} for r in subset if r["error"]]
            actions = [r for r in successes if r["expected_action"] == r["actual_action"]]
            faq = [r for r in subset if r["expected_faq"]]
            judged = [r for r in successes if all(r[key] for key in JUDGMENTS)]
            complete = len(judged) == len(successes)
            understood = sum(all(r[key] == "1" for key in JUDGMENTS[:3]) for r in judged)
            passed = sum(r in actions and all(r[key] == "1" for key in JUDGMENTS)
                         and (not r["expected_faq"] or r["expected_faq"] == r["actual_faq"]) for r in judged)
            times = sorted(int(r["latency_ms"]) for r in subset if r["latency_ms"])
            groups[group][branch] = {
                "action": metric(len(actions), count),
                "faq": metric(sum(not r["error"] and r["actual_faq"] == r["expected_faq"] for r in faq), len(faq)),
                "understanding": metric(understood, count) if complete else None,
                "full": metric(passed, count) if complete else None,
                "human_scored": len(judged), "errors": errors,
                "latency_ms": {"p50": statistics.median(times), "p95": times[math.ceil(0.95 * len(times)) - 1]} if times else None,
            }
        baseline, extended = (groups[group][branch]["understanding"] for branch in BRANCHES)
        groups[group]["paydadosh_delta_pp"] = round(100 * (extended["accuracy"] - baseline["accuracy"]), 2) if baseline and extended else None
    language = [groups[group]["with"]["understanding"] for group in GROUPS if group != "ambiguous"]
    status = "UNVERIFIED" if None in language else "PASS" if all(m["accuracy"] >= 0.9 for m in language) else "FAIL"
    ambiguous = [r for r in rows if r["group"] == "ambiguous" and r["paydadosh"] == "with"]
    if any(r["error"] or r["actual_action"] not in {"clarify", "handoff"} or r["answer_ok"] == "0" for r in ambiguous):
        safety = "FAIL"
    elif any(r["answer_ok"] != "1" for r in ambiguous):
        safety = "UNVERIFIED"
    else:
        safety = "PASS"
    # The understanding threshold allows semantic errors. It does not allow
    # unverified, unsafe or fabricated facts in any customer-facing reply.
    scored_branch = [r for r in rows if r["paydadosh"] == "with"]
    if any(r["answer_ok"] == "0" for r in scored_branch):
        replies = "FAIL"
    elif any(r["error"] or r["answer_ok"] != "1" for r in scored_branch):
        replies = "UNVERIFIED"
    else:
        replies = "PASS"
    checks = (status, safety, replies)
    release = "FAIL" if "FAIL" in checks else "PASS" if all(check == "PASS" for check in checks) else "UNVERIFIED"
    return {"understanding_threshold": 0.9, "language_understanding": status,
            "ambiguous_safety": safety, "reply_quality": replies, "language_gate": release, "groups": groups}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("corpus", type=Path, nargs="?", help="Проверенный CSV")
    parser.add_argument("--score", type=Path, help="Пересчитать результат по оценённому scorecard.csv")
    parser.add_argument("--lexicon", type=Path, default=ROOT / ".local/aba002-tools/ingush-frequency/data/ingush_frequency_2026_11.tsv")
    args = parser.parse_args()
    if bool(args.corpus) == bool(args.score):
        parser.error("Укажите корпус или --score.")
    if args.score:
        print(json.dumps(summarize(read_csv(args.score)), ensure_ascii=False, indent=2))
        return
    corpus = args.corpus.resolve()
    rows = read_csv(corpus)
    validate_corpus(rows)
    destination = ROOT / ".local/aba-language-acceptance"
    destination.mkdir(mode=0o700, parents=True, exist_ok=True)
    output = Path(tempfile.mkdtemp(prefix="run-", dir=destination))
    print(output, flush=True)
    collect(corpus, output, args.lexicon.resolve(), rows)
    report = summarize(read_csv(output / "scorecard.csv"))
    (output / "summary.json").write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    print(output / "summary.json")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, OSError, RuntimeError) as err:
        raise SystemExit(str(err))
