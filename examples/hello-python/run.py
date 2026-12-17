#!/usr/bin/env python3
import json
import sys

raw = sys.stdin.read().strip()
payload = json.loads(raw) if raw else {}
prev = payload.get("previous_state") or {}
count = int(prev.get("count", 0)) + 1
threshold = int((payload.get("config") or {}).get("threshold", 2))

matched = count >= threshold
print(
    json.dumps(
        {
            "status": "matched" if matched else "not_matched",
            "summary": f"Run #{count} (threshold {threshold})",
            "state": {"count": count},
            "data": {"count": count},
            "fingerprint": f"count-{count}",
        },
        ensure_ascii=False,
    )
)
