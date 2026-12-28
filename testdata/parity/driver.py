"""Usage: python3 driver.py <terset repo>. Reads a request on stdin."""
import json
import sys

sys.path.insert(0, sys.argv[1] + "/packages/terset-py/src")
import terset

# Every number is a binary64 number here, as in JavaScript.
req = json.loads(sys.stdin.buffer.read().decode("utf-8"), parse_int=float)


def attempt(run):
    try:
        return run()
    except terset.LogError as error:
        return {"code": error.code}
    except ValueError:
        return {"code": "error"}


FORMATS = ["1.0", "1.1", "1.2", "1.3", "1.4", "1.5", "1.6", "1.7"]
OPTIONS = [{"profile": "compact"}, {"profile": "readable"}, *({"format": f} for f in FORMATS)]


def encoded(value, options):
    text = terset.encode(value, **options)
    return [text, terset.rules_for(text), *terset.encode_with_rules(value, **options)]


def log_options(o):
    return {"trim_trailing_tabs": o["trimTrailingTabs"], "short_booleans": o["shortBooleans"]}


out = {
    "rules": terset.RULES,
    "values": [[encoded(v, o) for o in OPTIONS] for v in req["values"]],
    "texts": [attempt(lambda: {"value": terset.decode(t), "rules": terset.rules_for(t)}) for t in req["texts"]],
    "logs": [
        attempt(lambda: {"value": terset.append_log(
            terset.create_log(c["columns"], log_options(c["options"])), c["records"])})
        for c in req["logs"]
    ],
    "logTexts": [
        attempt(lambda: {"value": list(terset.read_log(t).records), "rules": terset.log_rules_for(t)})
        for t in req["logTexts"]
    ],
    "answers": [
        [
            attempt(lambda: {"value": terset.write_prompt(a["columns"], compact=a["compact"])}),
            attempt(lambda: {"value": terset.read_rows(a["text"], a["columns"], compact=a["compact"])}),
        ]
        for a in req["answers"]
    ],
}
sys.stdout.write(json.dumps(out))
