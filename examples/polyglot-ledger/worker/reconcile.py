"""Reconcile posted transfers against a daily limit."""

import json
import os
from pathlib import Path


def load_transfers(path: Path):
    if not path.exists():
        return []
    return json.loads(path.read_text())


def reconcile(transfers, limit):
    total = 0.0
    rejected = []
    for item in transfers:
        amount = float(item.get("amount", 0))
        if amount <= 0 or total + amount > limit:
            rejected.append(item)
            continue
        total += amount
    return {"accepted_total": total, "rejected": rejected}


def main():
    source = Path(os.environ.get("LEDGER_EXPORT", "transfers.json"))
    limit = float(os.environ.get("LEDGER_DAILY_LIMIT", "10000"))
    result = reconcile(load_transfers(source), limit)
    print(json.dumps(result))


if __name__ == "__main__":
    main()
