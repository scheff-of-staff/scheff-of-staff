#!/usr/bin/env python3
"""Report whether the intake secrets are set, without printing them.

For each expected key: missing, empty, still "change-me", or set (with
its length). Also lists keys that look related but aren't expected
(a typo'd name), and checks the tokens that must differ do differ.
With --vault it also compares the vault with ansible/ (the role
templates and tasks): keys nothing uses any more (safe to delete), and
keys ansible/ uses that the vault lacks (they render empty, or fail the
deploy). Both are listed by name, for information. Values are never
printed.

  controller (the vault):
    ansible-vault view ansible/group_vars/control_plane/vault.yml | python3 scripts/check_secrets.py --vault
  server (the rendered .env):
    python3 scripts/check_secrets.py --env .env
"""
import pathlib
import re
import sys

KEYS = [  # (.env name, vault name, minimum length)
    ("INTAKE_API_TOKEN", "vault_intake_api_token", 16),
    ("READER_INTAKE_TOKEN", "vault_reader_intake_token", 16),
    ("INTAKE_GMAIL_CLIENT_ID", "vault_intake_gmail_client_id", 1),
    ("INTAKE_GMAIL_CLIENT_SECRET", "vault_intake_gmail_client_secret", 1),
    ("INTAKE_GMAIL_REFRESH_TOKEN", "vault_intake_gmail_refresh_token", 1),
    ("SCHEFF_N8N_API_KEY", "vault_n8n_api_key", 1),
    ("N8N_CAPTURE_WEBHOOK_TOKEN", "vault_n8n_capture_webhook_token", 1),
    ("N8N_RESEARCH_CREATE_WEBHOOK_TOKEN", "vault_n8n_research_create_webhook_token", 1),
]
MUST_DIFFER = [("READER_INTAKE_TOKEN", "READER_TOKEN"), ("READER_INTAKE_TOKEN", "READER_API_TOKEN")]
RELATED = re.compile(r"intake|gmail", re.I)
VAULT_REF = re.compile(r"\bvault_[a-z0-9_]*[a-z0-9]\b")
ANSIBLE_DIR = pathlib.Path(__file__).resolve().parent.parent / "ansible"


def ansible_refs(root):
    """Every vault_* name used under root, except in the vault files
    themselves (vault.yml, vault.yml.example), which declare keys."""
    refs = set()
    for p in pathlib.Path(root).rglob("*"):
        if not p.is_file() or p.name.startswith("vault.yml"):
            continue
        try:
            text = p.read_text(encoding="utf-8")
        except (UnicodeDecodeError, OSError):
            continue
        refs.update(VAULT_REF.findall(text))
    return refs


def vault_usage(vault_keys, refs):
    """(unused, missing): vault keys nothing uses; used keys the vault lacks."""
    keys = {k for k in vault_keys if k.startswith("vault_")}
    return sorted(keys - refs), sorted(refs - keys)


def parse(text, vault):
    out = {}
    pat = re.compile(r"^([A-Za-z_][A-Za-z0-9_]*)\s*:\s*(.*)$" if vault else r"^([A-Za-z_][A-Za-z0-9_]*)=(.*)$")
    for line in text.splitlines():
        m = pat.match(line)
        if not m:
            continue
        v = m.group(2).strip()
        if vault:
            v = re.sub(r"\s+#.*$", "", v) if not v[:1] in "'\"" else v
            if len(v) >= 2 and v[0] == v[-1] and v[0] in "'\"":
                v = v[1:-1]
        out[m.group(1)] = v
    return out


def main():
    if len(sys.argv) < 2 or sys.argv[1] not in ("--vault", "--env"):
        print(__doc__)
        return 2
    vault = sys.argv[1] == "--vault"
    refs_dir = ANSIBLE_DIR
    if "--refs" in sys.argv:
        refs_dir = pathlib.Path(sys.argv[sys.argv.index("--refs") + 1])
    if vault:
        text = sys.stdin.read()
    else:
        text = open(sys.argv[2] if len(sys.argv) > 2 else ".env", encoding="utf-8").read()
    vals = parse(text, vault)
    if not vals:
        print("✗ no keys found (wrong file, or the vault didn't decrypt?)")
        return 1
    bad = 0
    expected = set()
    for env_key, vault_key, minimum in KEYS:
        k = vault_key if vault else env_key
        expected.add(k)
        if k not in vals:
            state, ok = "MISSING", False
        elif vals[k] == "":
            state, ok = "empty", False
        elif vals[k] == "change-me":
            state, ok = "still change-me", False
        elif len(vals[k]) < minimum:
            state, ok = f"too short ({len(vals[k])} chars, need {minimum}+)", False
        else:
            state, ok = f"set ({len(vals[k])} chars)", True
        bad += not ok
        print(f"{'✓' if ok else '✗'} {k}: {state}")
    if not vault:
        for a, b in MUST_DIFFER:
            if vals.get(a) and vals.get(a) == vals.get(b):
                print(f"✗ {a} equals {b}; they must differ")
                bad += 1
    else:
        for a, b in MUST_DIFFER:
            va, vb = "vault_" + a.lower(), "vault_" + b.lower()
            if vals.get(va) and vals.get(va) == vals.get(vb):
                print(f"✗ {va} equals {vb}; they must differ")
                bad += 1
    others = sorted(k for k in vals if RELATED.search(k) and k not in expected)
    if others:
        print("· other intake/gmail-looking keys (a typo'd name?): " + ", ".join(others))
    if vault and refs_dir.is_dir():
        unused, missing = vault_usage(vals, ansible_refs(refs_dir))
        if unused:
            print("· unused vault keys (nothing in ansible/ uses them; safe to delete): " + ", ".join(unused))
        if missing:
            print("· used by ansible/ but not in the vault (render empty, or fail the deploy; a typo?): " + ", ".join(missing))
    print("all set" if not bad else f"{bad} problem(s)")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
