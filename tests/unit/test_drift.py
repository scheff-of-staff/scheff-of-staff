"""make drift: running containers vs what compose would start now.

2026-11-29: a pinned writer 0.5.0 sat unused for hours (the container
still ran 0.4.3) and forager ran under its pre-release image name for a
week, because a deploy changes .env but nothing restarts the service.
"""
from __future__ import annotations

import importlib.util
import json
import pathlib

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def drift():
    spec = importlib.util.spec_from_file_location("drift", ROOT / "scripts" / "drift.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


CONFIG = json.dumps({"services": {
    "scheff-writer": {"image": "ghcr.io/scheff-of-staff/scheff-writer:0.5.0", "container_name": "scheff-writer"},
    "forager": {"image": "ghcr.io/scheff-of-staff/scheff-forager:0.5.1", "container_name": "scheff-forager"},
    "spa": {"image": "scheff-spa:local", "container_name": "scheff-spa"},
    "postgres": {"image": "postgres:16-alpine", "container_name": "scheff-postgres"},
    "scheff-intake": {"image": "ghcr.io/scheff-of-staff/scheff-intake:0.2.1", "container_name": "scheff-intake"},
}})

PS = "\n".join(json.dumps(r) for r in [
    {"Names": "scheff-writer", "Image": "ghcr.io/scheff-of-staff/scheff-writer:0.4.3", "State": "running"},
    {"Names": "scheff-forager", "Image": "ghcr.io/scheff-of-staff/forager:0.5.1", "State": "running"},
    {"Names": "scheff-spa", "Image": "3f2a9c1b8d7e", "State": "running"},
    {"Names": "scheff-postgres", "Image": "postgres:16-alpine", "State": "running"},
    {"Names": "unrelated", "Image": "busybox", "State": "running"},
])


def test_reports_each_kind_of_drift(drift) -> None:
    rows = drift.compare(drift.parse_config(CONFIG), drift.parse_ps(PS))
    by = {r.service: r for r in rows}
    assert by["scheff-writer"].kind == "stale" and by["scheff-writer"].fix == "make writer-up"
    assert "0.4.3" in by["scheff-writer"].running and "0.5.0" in by["scheff-writer"].pinned
    assert by["forager"].kind == "stale" and by["forager"].fix == "make research-up"
    assert by["spa"].kind == "rebuilt" and by["spa"].fix == "make build-spa"
    assert by["scheff-intake"].kind == "not-running" and by["scheff-intake"].fix == "make intake-up"
    assert "postgres" not in by, "a matching container isn't drift"
    assert "unrelated" not in by, "containers compose doesn't define are ignored"


def test_clean_when_everything_matches(drift) -> None:
    ps = "\n".join(json.dumps({"Names": s["container_name"], "Image": s["image"], "State": "running"})
                   for s in json.loads(CONFIG)["services"].values())
    assert drift.compare(drift.parse_config(CONFIG), drift.parse_ps(ps)) == []


def test_stopped_container_counts_as_not_running(drift) -> None:
    ps = json.dumps({"Names": "scheff-postgres", "Image": "postgres:16-alpine", "State": "exited"})
    rows = drift.compare(drift.parse_config(CONFIG), drift.parse_ps(ps))
    assert any(r.service == "postgres" and r.kind == "not-running" and r.fix == "make up" for r in rows)


def test_report_text(drift) -> None:
    rows = drift.compare(drift.parse_config(CONFIG), drift.parse_ps(PS))
    out = drift.report(rows)
    assert "scheff-writer" in out and "make writer-up" in out
    assert drift.report([]).startswith("✓")


NOT_RUNNING_HINT = "show as not running"


def test_not_running_hint_only_with_not_running_rows(drift) -> None:
    """2026-11-29: the hint about unused profiles followed a report whose
    only row was a stale image, where it explained nothing."""
    stale = [drift.Row("scheff-intake", "stale", "x:0.2.1", "x:0.2.2", "make intake-up")]
    assert NOT_RUNNING_HINT not in drift.report(stale)
    stopped = stale + [drift.Row("scheff-reader", "not-running", "", "x:0.3.0", "make reader-up")]
    assert NOT_RUNNING_HINT in drift.report(stopped)
