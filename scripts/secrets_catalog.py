#!/usr/bin/env python3
"""The secrets catalog (config/secrets.toml) and the check that the
deploy (ansible/tasks/secrets_check.yml) and check_secrets.py share.

parse() and load() read the catalog and refuse a malformed one, naming
each bad entry. check() compares the catalog with a set of values (the
vault's, by vault key, or a rendered .env's, by environment name) and
returns findings that name a key and say what's wrong with it. A
finding never carries a value.

Standard library only (tomllib: Python 3.11 or newer).
"""
from __future__ import annotations

import json
import re
import sys
import tomllib
from dataclasses import dataclass
from pathlib import Path

CATALOG = Path(__file__).resolve().parent.parent / "config" / "secrets.toml"

KINDS = ("generated", "entered", "consent")
ROTATE = ("simple", "never", "postgres-role", "confirm")
FIELDS = {"vault", "about", "kind", "used_by", "required", "rotate", "prompt", "where", "unused"}
MIN_GENERATED = 16  # the services refuse shorter tokens

ENV_NAME = re.compile(r"[A-Z][A-Z0-9_]*")
VAULT_KEY = re.compile(r"vault_[a-z0-9_]*[a-z0-9]")
PROFILE = re.compile(r"profile ([a-z0-9-]+)")


class CatalogError(ValueError):
    """The catalog itself is malformed. The message names each entry."""


@dataclass(frozen=True)
class Secret:
    name: str
    vault: str
    about: str
    kind: str
    used_by: tuple[str, ...]
    required: str
    rotate: str | None = None
    prompt: str | None = None
    where: str | None = None
    unused: str | None = None

    @property
    def many(self) -> bool:
        """One entry per item (NAME=value lines), e.g. one per mailbox."""
        return "*" in self.name

    @property
    def profile(self) -> str | None:
        m = PROFILE.fullmatch(self.required)
        return m.group(1) if m else None

    @property
    def in_env(self) -> bool:
        """Rendered into .env: not deploy-only, not one per item."""
        return not self.many and "deploy" not in self.used_by

    @property
    def min_length(self) -> int:
        return MIN_GENERATED if self.kind == "generated" else 1

    def item_pattern(self) -> re.Pattern:
        head, tail = self.name.split("*")
        return re.compile(re.escape(head) + r"[A-Z0-9_]+" + re.escape(tail) + r"=\S+")


@dataclass(frozen=True)
class Catalog:
    secrets: dict[str, Secret]
    settings: dict[str, str]     # vault key -> what vault-init asks
    retired: tuple[str, ...]     # vault keys of removed secrets

    def by_vault(self) -> dict[str, Secret]:
        return {s.vault: s for s in self.secrets.values()}


@dataclass(frozen=True)
class Finding:
    level: str   # ok | info | warn | fail
    key: str     # the name checked: a vault key or an environment name
    text: str    # what's wrong (or right), never the value


def describe(f: Finding) -> str:
    return f"{f.key}: {f.text}"


# ── reading the catalog ───────────────────────────────────────────────

def _text(v) -> bool:
    return isinstance(v, str) and bool(v.strip())


def _secret(name: str, fields) -> tuple[Secret | None, list[str]]:
    errors: list[str] = []

    def err(msg: str) -> None:
        errors.append(f"{name}: {msg}")

    if name.count("*") > 1 or not ENV_NAME.fullmatch(name.replace("*", "X")):
        err("names are environment-style (A_NAME, or A_*_NAME for one per item)")
    if not isinstance(fields, dict):
        err("must be a table")
        return None, errors
    for f in sorted(set(fields) - FIELDS):
        err(f"unknown field {f}")
    vault, about, kind = fields.get("vault"), fields.get("about"), fields.get("kind")
    used_by, required, rotate = fields.get("used_by"), fields.get("required"), fields.get("rotate")
    prompt, where, unused = fields.get("prompt"), fields.get("where"), fields.get("unused")

    if not (isinstance(vault, str) and VAULT_KEY.fullmatch(vault)):
        err("vault must be a vault key (vault_…)")
    if not _text(about):
        err("about is required (one line: what it's for)")
    if kind not in KINDS:
        err(f"kind must be one of {', '.join(KINDS)}")
    if not (isinstance(used_by, list) and all(_text(u) for u in used_by)):
        err("used_by must be a list of service names")
        used_by = []
    if not used_by and not _text(unused):
        err("used_by is empty: say why in unused")
    if unused is not None and used_by:
        err("unused is only for an entry nothing uses (empty used_by)")
    if not (isinstance(required, str) and (required in ("always", "optional") or PROFILE.fullmatch(required))):
        err('required must be always, optional or "profile NAME"')
    if rotate is not None and kind != "generated":
        err("rotate is only for generated values")
    elif rotate is not None and rotate not in ROTATE:
        err(f"rotate must be one of {', '.join(ROTATE)}")
    if prompt is not None and where is not None:
        err("prompt and where can't both be set")
    elif prompt is not None and kind != "entered":
        err("prompt is only for entered values")
    elif where is not None and kind not in ("entered", "consent"):
        err("where is only for entered or consent values")
    for field, v in (("prompt", prompt), ("where", where)):
        if v is not None and not _text(v):
            err(f"{field} must be text")
    if errors:
        return None, errors
    return Secret(name, vault, about.strip(), kind, tuple(used_by), required,
                  rotate or ("simple" if kind == "generated" else None), prompt, where, unused), []


def parse(text: str) -> Catalog:
    try:
        data = tomllib.loads(text)
    except tomllib.TOMLDecodeError as e:
        raise CatalogError(f"the catalog isn't valid TOML: {e}") from None
    errors = [f"{k}: unknown top-level key" for k in sorted(set(data) - {"retired", "settings", "secrets"})]

    retired = data.get("retired", [])
    if not (isinstance(retired, list) and all(isinstance(r, str) and VAULT_KEY.fullmatch(r) for r in retired)):
        errors.append("retired: must be a list of vault keys")
        retired = []

    settings: dict[str, str] = {}
    for key, fields in data.get("settings", {}).items():
        if not VAULT_KEY.fullmatch(key):
            errors.append(f"{key}: settings are named by their vault key (vault_…)")
        elif not (isinstance(fields, dict) and set(fields) == {"prompt"} and _text(fields["prompt"])):
            errors.append(f"{key}: a setting has one field, prompt")
        else:
            settings[key] = fields["prompt"]

    entries: dict[str, Secret] = {}
    owner: dict[str, str] = {}
    for name, fields in data.get("secrets", {}).items():
        s, errs = _secret(name, fields)
        errors += errs
        if s is None:
            continue
        if s.vault in owner:
            errors.append(f"{s.vault} is the vault key of both {owner[s.vault]} and {name}")
        elif s.vault in settings:
            errors.append(f"{s.vault} is both a setting and the vault key of {name}")
        elif s.vault in retired:
            errors.append(f"{s.vault} is retired, but {name} uses it")
        owner[s.vault] = name
        entries[name] = s
    errors += [f"{r} is both retired and a setting" for r in retired if r in settings]
    if errors:
        raise CatalogError("; ".join(errors))
    return Catalog(entries, settings, tuple(retired))


def load(path: Path | None = None) -> Catalog:
    return parse((path or CATALOG).read_text(encoding="utf-8"))


# ── checking values against it ────────────────────────────────────────

def is_placeholder(value) -> bool:
    """The placeholders vault.yml.example and .env.example ship with."""
    if isinstance(value, list):
        return not value or any(is_placeholder(v) for v in value)
    return (value == "change-me" or "REPLACE-WITH" in value or "replace-me" in value.lower()
            or bool(re.fullmatch(r"(tskey-auth-)?your-[a-z0-9-]+-here", value)))


def _unset(s: Secret, why: str, by: str) -> tuple[str, str]:
    if by == "env":  # the rendered files on the server: the store is the source
        fix = f"make secrets-{'generate' if s.kind == 'generated' else 'set'} NAME={s.name} on the server"
    elif s.kind == "generated":
        fix = "make vault-fill generates it"
    else:
        fix = s.where or "make vault-edit"
    if s.required == "always":
        return "fail", f"{why}, and the stack needs it ({fix})"
    if s.profile:
        return "warn", f"{why}, and the {s.profile} profile needs it ({fix})"
    return "info", f"{why} ({'not used yet' if s.unused else 'that feature stays off'})"


def _state(s: Secret, present: bool, value, by: str) -> tuple[str, str]:
    if s.many:
        if value in (None, "", []):
            return _unset(s, "none set", by)
        if not isinstance(value, list):
            return "fail", f"must be a list of {s.name}=value lines"
        pattern = s.item_pattern()
        bad = sum(1 for item in value if not (isinstance(item, str) and pattern.fullmatch(item)))
        if bad:
            return "fail", f"{bad} of {len(value)} entries aren't {s.name}=value lines"
        return "ok", f"{len(value)} set"
    if not present:
        return _unset(s, "not in the vault" if by == "vault" else "not in secrets.env", by)
    if value in (None, "", []):
        return _unset(s, "empty", by)
    if not isinstance(value, str):
        return "fail", "must be text"
    if is_placeholder(value):
        return _unset(s, "still a placeholder", by)
    if len(value) < s.min_length:
        return "fail", f"too short ({len(value)} characters, needs {s.min_length} or more)"
    return "ok", f"set ({len(value)} characters)"


def _taken(catalog: Catalog, s: Secret, value) -> list[str]:
    """List entries named like a secret of their own: the main mailbox's
    token fits the extra mailboxes' pattern, and an entry with its name
    would replace it."""
    if not (s.many and isinstance(value, list)):
        return []
    return sorted({item.partition("=")[0] for item in value
                   if isinstance(item, str) and item.partition("=")[0] in catalog.secrets})


def check(catalog: Catalog, values: dict, by: str = "vault") -> list[Finding]:
    """by="vault": values keyed by vault key (the deploy, make vault-check).
    by="env": keyed by environment name (a rendered .env), which holds
    settings too, so names outside the catalog aren't reported there."""
    if by not in ("vault", "env"):
        raise ValueError("by must be vault or env")
    findings: list[Finding] = []
    same: dict[str, list[str]] = {}
    for s in catalog.secrets.values():
        if by == "env" and not s.in_env:
            continue
        key = s.vault if by == "vault" else s.name
        value = values.get(key)
        level, text = _state(s, key in values, value, by)
        taken = _taken(catalog, s, value)
        if taken and level != "fail":
            level, text = "fail", f"{', '.join(taken)} is a secret of its own, not an entry here"
        findings.append(Finding(level, key, text))
        if not s.many and isinstance(value, str) and value and not is_placeholder(value):
            same.setdefault(value, []).append(key)

    if by == "vault":
        known = set(catalog.by_vault()) | set(catalog.settings)
        for key in sorted(k for k in values if k.startswith("vault_") and k not in known):
            if key in catalog.retired:
                findings.append(Finding("warn", key, "retired, safe to delete (make vault-edit)"))
            else:
                findings.append(Finding("fail", key, "not in the catalog, config/secrets.toml "
                                                     "(a misspelled name? rename or delete it with make vault-edit)"))

    for keys in same.values():
        if len(keys) > 1:
            findings.append(Finding("fail", keys[0], f"has the same value as {', '.join(keys[1:])} "
                                                     "(each secret needs its own)"))
    return findings


# --- scheff-secrets (S2b) ---------------------------------------------

def to_json(catalog: Catalog) -> dict:
    """The catalog as the JSON scheff-secrets reads (its README, "The
    catalog as JSON"): this module stays the only TOML parser and
    validator."""
    return {
        "secrets": [{
            "name": s.name, "vault": s.vault, "kind": s.kind, "used_by": list(s.used_by),
            "required": s.required,
            "rotate": s.rotate or ("simple" if s.kind == "generated" else ""),
            "min_length": s.min_length, "unused": s.unused or "",
        } for s in catalog.secrets.values()],
        "retired": list(catalog.retired),
    }


def import_values(catalog: Catalog, values: dict) -> dict[str, str]:
    """The vault's secret values keyed by environment name, for the
    one-time move into the store (make secrets-import). Settings, names
    outside the catalog, and empty or placeholder values are left out;
    a per-item list becomes one entry per item."""
    out: dict[str, str] = {}
    for s in catalog.secrets.values():
        value = values.get(s.vault)
        if value in (None, "", []) or is_placeholder(value):
            continue
        if s.many:
            if not isinstance(value, list):
                raise CatalogError(f"{s.vault}: must be a list of {s.name}=value lines")
            pattern = s.item_pattern()
            for item in value:
                if not (isinstance(item, str) and pattern.fullmatch(item)):
                    raise CatalogError(f"{s.vault}: an entry isn't a {s.name}=value line")
                name, _, v = item.partition("=")
                if name in catalog.secrets:
                    raise CatalogError(f"{s.vault}: {name} is a secret of its own, not an entry here")
                out[name] = v
            continue
        if isinstance(value, str):
            out[s.name] = value
    return out


if __name__ == "__main__":
    # python3 scripts/secrets_catalog.py --json  -> the catalog as JSON
    if sys.argv[1:] != ["--json"]:
        print("usage: secrets_catalog.py --json", file=sys.stderr)
        sys.exit(2)
    try:
        json.dump(to_json(load()), sys.stdout, indent=1)
    except CatalogError as e:
        print(f"the catalog: {e}", file=sys.stderr)
        sys.exit(1)
    print()
