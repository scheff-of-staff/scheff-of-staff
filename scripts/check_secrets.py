#!/usr/bin/env python3
"""Report on every secret in the catalog (config/secrets.toml) by name,
without printing a value.

Each catalog key is set (with its length), missing, empty, still a
placeholder, or too short. Against the vault it also names keys the
catalog doesn't know (usually a misspelled name; the deploy stops on
those) and retired keys still there (safe to delete). Two secrets with
the same value are a problem too.

  controller (the vault, before make secrets-switch):
    make vault-check
  server (the rendered files: settings in .env, secrets in secrets.env):
    python3 scripts/check_secrets.py --env [FILE ...]

On the server, `make secrets` reports on the store itself.

✗ is a problem (the deploy stops on it), ! needs a look (a profile
needs it), · is for information. Exits 1 if there's a problem.
--catalog PATH reads another catalog (tests).
"""
import importlib.util
import pathlib
import re
import sys

SCRIPTS = pathlib.Path(__file__).resolve().parent
VAULT_REF = re.compile(r"\bvault_[a-z0-9_]*[a-z0-9]\b")
MARKS = {"ok": "✓", "fail": "✗", "warn": "!", "info": "·"}


def _load(name):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, SCRIPTS / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


catalog_mod = _load("secrets_catalog")

# The catalog's secrets as (environment name, vault key, minimum length).
# Empty if the catalog doesn't parse; main() then says why.
try:
    KEYS = [(s.name, s.vault, s.min_length) for s in catalog_mod.load().secrets.values()]
except catalog_mod.CatalogError:
    KEYS = []


def ansible_refs(root):
    """Every vault_* name used under root, except in the vault files
    themselves (vault.yml, vault.yml.example), which declare keys, and
    in documentation (*.md), which only mentions them."""
    refs = set()
    for p in pathlib.Path(root).rglob("*"):
        if not p.is_file() or p.name.startswith("vault.yml") or p.suffix == ".md":
            continue
        try:
            text = p.read_text(encoding="utf-8")
        except (UnicodeDecodeError, OSError):
            continue
        refs.update(VAULT_REF.findall(text))
    return refs


def parse_env(text):
    out = {}
    for line in text.splitlines():
        m = re.match(r"^([A-Za-z_][A-Za-z0-9_]*)=(.*)$", line)
        if m:
            out[m.group(1)] = m.group(2).strip()
    return out


def main():
    args = sys.argv[1:]
    catalog_path = None
    if "--catalog" in args:
        i = args.index("--catalog")
        catalog_path = pathlib.Path(args[i + 1])
        del args[i:i + 2]
    if not args or args[0] not in ("--vault", "--env"):
        print(__doc__)
        return 2
    try:
        catalog = catalog_mod.load(catalog_path)
    except catalog_mod.CatalogError as e:
        print(f"✗ the catalog: {e}")
        return 1
    if args[0] == "--vault":
        by, values = "vault", _load("vault_keys").parse_values(sys.stdin.read())
    else:
        by = "env"
        values = {}
        for path in args[1:] or [".env", "secrets.env"]:
            values |= parse_env(open(path, encoding="utf-8").read())
    if not values:
        print("✗ no keys found (wrong file, or the vault didn't decrypt?)")
        return 1
    findings = catalog_mod.check(catalog, values, by=by)
    for f in findings:
        print(f"{MARKS[f.level]} {catalog_mod.describe(f)}")
    fails = sum(f.level == "fail" for f in findings)
    looks = sum(f.level == "warn" for f in findings)
    if fails:
        print(f"{fails} problem(s)" + (f", {looks} to look at" if looks else ""))
    else:
        print(f"no problems, {looks} to look at" if looks else "all set")
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
