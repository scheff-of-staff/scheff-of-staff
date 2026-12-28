"""The gateway's spend log: what it keeps, and for how long.

The usage pages read LiteLLM's spend log, one row per call. A row holds
labels, counts and cost; it must never hold the prompt or the answer.
LiteLLM stores both when store_prompts_in_spend_logs is on, which can
come from config.yaml, from its admin UI, or from the
STORE_PROMPTS_IN_SPEND_LOGS variable. Set to false in config.yaml, the
setting belongs to the config file and the admin UI can't turn it on;
compose never passes the variable.

Retention (maximum_spend_logs_retention_period) deletes old rows, and
with them the usage pages' totals for those days, so it may not be
shorter than a year.
"""
from __future__ import annotations

import pathlib
import re

import pytest
import yaml


@pytest.fixture(scope="module")
def general_settings(repo_root: pathlib.Path) -> dict:
    doc = yaml.safe_load((repo_root / "config" / "litellm" / "config.yaml").read_text())
    return doc.get("general_settings") or {}


def test_prompts_and_answers_stay_out_of_the_spend_log(general_settings):
    assert general_settings.get("store_prompts_in_spend_logs") is False, (
        "config.yaml must set store_prompts_in_spend_logs: false, so the admin UI can't turn it on")


def test_the_variable_that_stores_prompts_never_reaches_the_gateway(compose_doc):
    litellm = compose_doc["services"]["litellm"]
    env = litellm.get("environment") or {}
    names = set(env) if isinstance(env, dict) else {e.split("=", 1)[0] for e in env}
    assert "STORE_PROMPTS_IN_SPEND_LOGS" not in names
    assert "env_file" not in litellm, "an env_file would pass the gateway variables compose doesn't list"


def test_the_spend_log_stays_on(general_settings):
    assert not general_settings.get("disable_spend_logs"), "the usage pages read the spend log"


def test_spend_rows_are_kept_at_least_a_year(general_settings):
    period = general_settings.get("maximum_spend_logs_retention_period")
    if period is None:
        return  # kept for good
    m = re.fullmatch(r"(\d+)d", str(period))
    assert m, f"retention {period!r}: write it in whole days, like 400d"
    assert int(m.group(1)) >= 365, f"retention {period!r} would cut the usage pages' totals short"
