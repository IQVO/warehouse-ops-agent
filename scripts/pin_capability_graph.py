#!/usr/bin/env python3
"""Refresh the pinned capability graph from warehouse-docs main.

The pin (internal/adapters/outbound/mcpclient/testdata/agent-capability-graph.json)
is the Agentic coordination model's routing table, byte-identical to
warehouse-docs docs/architecture/agent-capability-graph.json on main. Run this
after the catalogue regenerates there, in the same PR train as any other pin
refresh (ADR 0036). Needs `gh` (GH_TOKEN) and network access.

A refreshed pin can shrink cmd/agent's exception list: `go test ./cmd/agent`
names the entries to delete from reasonerPendingClassification.
"""
from __future__ import annotations

import hashlib
import subprocess
import sys
from pathlib import Path

REPO = "IQVO/warehouse-docs"
SOURCE = "docs/architecture/agent-capability-graph.json"
PIN = Path(__file__).resolve().parent.parent / "internal/adapters/outbound/mcpclient/testdata/agent-capability-graph.json"


def fetch() -> bytes:
    cp = subprocess.run(
        ["gh", "api", f"repos/{REPO}/contents/{SOURCE}?ref=main", "-H", "Accept: application/vnd.github.raw"],
        capture_output=True,
    )
    if cp.returncode != 0:
        sys.exit(f"reading {REPO} main: {cp.stderr.decode(errors='replace').strip()}")
    return cp.stdout


def main() -> int:
    before = PIN.read_bytes() if PIN.exists() else b""
    data = fetch()
    if data == before:
        print(f"pin is current ({hashlib.sha256(data).hexdigest()[:16]})")
        return 0
    PIN.write_bytes(data)
    print(f"pinned {hashlib.sha256(data).hexdigest()[:16]} ({len(data)} bytes) -> {PIN.relative_to(PIN.parent.parent.parent.parent)}")
    print("next: go test ./cmd/agent ./internal/adapters/outbound/mcpclient (the exception list may have shrunk)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
