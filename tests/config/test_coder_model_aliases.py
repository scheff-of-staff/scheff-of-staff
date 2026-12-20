"""The coding agent's model aliases in the gateway. A task may run on any
`coding-*` alias the coder's settings list; each run's key carries a
dollar budget, which holds only if the gateway can price the model: an
unpriced model counts $0 and the budget never stops it.

The pinned LiteLLM's own price map is the better source where it knows
the model (it has the long-prompt and one-hour-cache tiers a custom price
can't state), so an alias states its prices here only for a model that
map lacks. Which models the map prices is checked against the pin: a new
LiteLLM tag fails this test until someone looks again."""
import pathlib
import re

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
PRICE_KEYS = ("input_cost_per_token", "output_cost_per_token",
              "cache_read_input_token_cost", "cache_creation_input_token_cost")

# The coding models each LiteLLM tag prices in its
# model_prices_and_context_window.json (provider "anthropic").
PRICED_BY_THE_PIN = {
    "v1.108.26": {"anthropic/claude-haiku-5-5", "anthropic/claude-sonnet-5-5", "anthropic/claude-opus-5-5"},
}


def coding_aliases() -> dict[str, dict]:
    cfg = yaml.safe_load((ROOT / "config/litellm/config.yaml").read_text())
    return {m["model_name"]: m["litellm_params"] for m in cfg["model_list"] if m["model_name"].startswith("coding-")}


def pinned_tag() -> str:
    image = yaml.safe_load((ROOT / "compose/docker-compose.yml").read_text())["services"]["litellm"]["image"]
    return re.sub(r"-lts$", "", image.rsplit(":", 1)[1])


def test_the_coding_aliases_are_the_four_claude_tiers():
    aliases = coding_aliases()
    assert set(aliases) == {"coding-fast", "coding-best", "coding-deep", "coding-prototype"}
    for name, params in aliases.items():
        assert params["model"].startswith("anthropic/claude-"), name
        assert params["litellm_credential_name"] == "anthropic", name


def test_every_coding_alias_is_priced():
    tag = pinned_tag()
    assert tag in PRICED_BY_THE_PIN, (
        f"LiteLLM {tag}: look up which coding models its price map has and add them to PRICED_BY_THE_PIN")
    for name, params in coding_aliases().items():
        stated = [k for k in PRICE_KEYS if k in params]
        if params["model"] in PRICED_BY_THE_PIN[tag]:
            assert not stated, f"{name}: the pinned map prices {params['model']}; a custom price would hide its tiers"
            continue
        for key in PRICE_KEYS:
            assert isinstance(params.get(key), float) and params[key] > 0, f"{name}: {key}"
        assert params["cache_read_input_token_cost"] < params["input_cost_per_token"] < params["output_cost_per_token"], name
        assert params["input_cost_per_token"] < params["cache_creation_input_token_cost"], name


def test_the_engine_defaults_are_still_there():
    """The coder's default model and the engine's small model."""
    assert {"coding-best", "coding-fast"} <= set(coding_aliases())
