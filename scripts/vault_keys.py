#!/usr/bin/env python3
"""Create or top up the encrypted Ansible vault: `make vault-init`,
`make vault-fill`.

    python3 scripts/vault_keys.py init
        No vault.yml yet. Works from vault.yml.example:
        - generates every random key (webhook and API tokens, database
          passwords, the gateway master key, n8n's encryption key);
        - asks for the setup values (sudo user, timezone, tailnet, host
          name, SSH public key) and checks each one;
        - asks for provider keys with hidden typing (Enter skips; the
          feature stays off);
        - leaves the keys made in other tools as placeholders and says
          where to get them.
        Then it encrypts the file with a new vault password.

    python3 scripts/vault_keys.py fill [--keys vault_a,vault_b]
        An existing vault.yml. Generates keys that are missing or still
        placeholders, including keys a new release adds and keys the
        Ansible templates use. Asks only for setup values that are still
        placeholders. Never changes a value that is set. --keys
        generates named optional tokens (e.g. vault_writer_api_token,
        which is empty, and so off, until you ask for it).

Values are never printed, and never written to disk unencrypted: the
plain text passes between ansible-vault and this script through pipes,
and the vault password reaches ansible-vault through a pipe too. A new
vault file replaces the old one only after it decrypts back to the
intended text. Standard library only; needs ansible-vault on PATH.
"""
from __future__ import annotations

import getpass
import importlib.util
import os
import re
import secrets
import shutil
import subprocess
import sys
from pathlib import Path
from typing import Callable

ROOT = Path(__file__).resolve().parent.parent
VAULT_DIR = ROOT / "ansible" / "group_vars" / "control_plane"
EXAMPLE = VAULT_DIR / "vault.yml.example"
VAULT = VAULT_DIR / "vault.yml"


class UsageError(Exception):
    pass


class VaultError(Exception):
    pass


SETUP = {
    "vault_scheff_user": "Sudo user on the server",
    "vault_scheff_timezone": "Timezone (IANA, e.g. Europe/London)",
    "vault_tailnet_name": "Tailnet name (e.g. tail1234.ts.net)",
    "vault_scheff_hostname": "Server's Tailscale host name",
    "vault_ssh_public_keys": "Your SSH public key (one line)",
}
PROVIDER = {
    "vault_openai_api_key": "OpenAI API key",
    "vault_anthropic_api_key": "Anthropic API key",
    "vault_gemini_api_key": "Gemini API key",
    "vault_huggingface_api_key": "Hugging Face API key",
    "vault_tavily_api_key": "Tavily API key (web search for research)",
    "vault_intake_gmail_client_id": "Gmail OAuth client ID (mail intake)",
    "vault_intake_gmail_client_secret": "Gmail OAuth client secret (mail intake)",
}
LATER = {
    "vault_tailscale_authkey": "Tailscale admin console → Settings → Keys (only for an unattended join)",
    "vault_n8n_api_key": "n8n → Settings → n8n API, after the first deploy",
    "vault_openwebui_api_key": "Open WebUI → Settings → Account → API keys, after the first deploy",
    "vault_intake_gmail_refresh_token": "`make auth` in the scheff-intake repository",
}
# Tokens that switch an optional API on. Empty means off, so they are
# generated only when asked for by name (least privilege).
OPTIONAL = {"vault_writer_api_token"}

GENERATED_NAME = re.compile(r"(token|password|master_key|encryption_key|secret_key)$")


def classify(key: str) -> str:
    if key in SETUP:
        return "setup"
    if key in PROVIDER:
        return "provider"
    if key in LATER:
        return "later"
    if key in OPTIONAL:
        return "optional"
    if GENERATED_NAME.search(key):
        return "generate"
    return "other"


def generate_value() -> str:
    """48 hex characters (192 bits): safe in URLs, YAML and shells."""
    return secrets.token_hex(24)


def is_placeholder(value: str | list) -> bool:
    if isinstance(value, list):
        return not value or any(is_placeholder(v) for v in value)
    return (value == "change-me" or "REPLACE-WITH" in value or "replace-me" in value.lower()
            or bool(re.fullmatch(r"(tskey-auth-)?your-[a-z0-9-]+-here", value)))


# ── reading and writing the YAML text (keeps comments and order) ──────

KEY_LINE = re.compile(r"^(vault_[a-z0-9_]+):[ \t]*(.*)$")
ITEM_LINE = re.compile(r"^\s+-\s+(.*)$")


def unquote(raw: str) -> str:
    raw = raw.strip()
    if len(raw) >= 2 and raw[0] == raw[-1] == '"':
        return re.sub(r'\\(["\\])', r"\1", raw[1:-1])
    if len(raw) >= 2 and raw[0] == raw[-1] == "'":
        return raw[1:-1].replace("''", "'")
    return raw


def quote(value: str) -> str:
    return '"' + value.replace("\\", "\\\\").replace('"', '\\"') + '"'


def parse_values(text: str) -> dict[str, str | list[str]]:
    out: dict[str, str | list[str]] = {}
    lines = text.splitlines()
    for i, line in enumerate(lines):
        m = KEY_LINE.match(line)
        if not m:
            continue
        key, rest = m.group(1), m.group(2)
        if rest.strip():
            out[key] = unquote(rest)
            continue
        items = []
        for nxt in lines[i + 1:]:
            im = ITEM_LINE.match(nxt)
            if not im:
                break
            items.append(unquote(im.group(1)))
        out[key] = items
    return out


def set_value(text: str, key: str, value: str | list[str]) -> str:
    rendered = [f"{key}: {quote(value)}"] if isinstance(value, str) else [f"{key}:"] + [f"  - {quote(v)}" for v in value]
    lines = text.splitlines()
    for i, line in enumerate(lines):
        m = KEY_LINE.match(line)
        if m and m.group(1) == key:
            end = i + 1
            if not m.group(2).strip():
                while end < len(lines) and ITEM_LINE.match(lines[end]):
                    end += 1
            lines[i:end] = rendered
            return "\n".join(lines) + "\n"
    return text.rstrip("\n") + "\n" + "\n".join(rendered) + "\n"


# ── validation ────────────────────────────────────────────────────────

def _valid_timezone(tz: str) -> bool:
    try:
        from zoneinfo import available_timezones
        return tz in available_timezones()
    except Exception:  # no tz database: accept the IANA shape
        return bool(re.fullmatch(r"[A-Za-z_]+(/[A-Za-z0-9_+-]+)*", tz))


def validate(key: str, value: str) -> str | None:
    """Returns an error message, or None when the value is acceptable."""
    checks = {
        "vault_scheff_user": (lambda v: re.fullmatch(r"[a-z_][a-z0-9_-]{0,31}", v),
                              "a Linux user name: lowercase letters, digits, - and _"),
        "vault_scheff_timezone": (_valid_timezone, "an IANA timezone such as Europe/London or UTC"),
        "vault_tailnet_name": (lambda v: re.fullmatch(r"[a-z0-9-]+(\.[a-z0-9-]+)*\.ts\.net", v),
                               "your tailnet's DNS name, ending in .ts.net"),
        "vault_scheff_hostname": (lambda v: re.fullmatch(r"[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?", v),
                                  "a host name: lowercase letters, digits and inner dashes"),
        "vault_ssh_public_keys": (lambda v: re.fullmatch(
            r"(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|"
            r"sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/]+=*( \S.*)?", v),
            "one public key line, e.g. the contents of ~/.ssh/id_ed25519.pub"),
    }
    if key not in checks:
        return None
    ok, hint = checks[key]
    return None if ok(value.strip()) else f"expected {hint}"


# ── the plan ──────────────────────────────────────────────────────────

Ask = Callable[[str, bool], str]  # (key, secret) -> answer


def _ask_valid(key: str, ask: Ask) -> str:
    for _ in range(5):
        answer = ask(key, False).strip()
        err = validate(key, answer)
        if err is None:
            return answer
        print(f"  ✗ {err}", file=sys.stderr)
    raise UsageError(f"no valid value for {key}")


def build(example: str, current: str | None, requested: set[str], ask: Ask) -> tuple[str, dict]:
    """Returns the new vault text and a report of key names (no values).
    current=None means a new vault (init)."""
    template = parse_values(example)
    unknown = requested - set(template)
    if unknown:
        raise UsageError(f"not in the vault template: {', '.join(sorted(unknown))}")
    text = example if current is None else current
    have = parse_values(text)
    report: dict[str, list[str]] = {"generated": [], "asked": [], "provider_set": [], "provider_skipped": [], "later": []}

    for key in requested:
        kind = classify(key)
        value = have.get(key, "")
        if kind not in ("generate", "optional"):
            raise UsageError(f"{key} isn't a generated key")
        if value and not is_placeholder(value):
            raise UsageError(f"{key} is already set; this tool never overwrites a value")

    for key, template_value in template.items():
        kind = classify(key)
        missing = key not in have
        value = have.get(key, template_value)
        unset = missing or value in ("", []) or is_placeholder(value) or current is None and kind != "optional"

        if kind == "generate" and unset or key in requested:
            text = set_value(text, key, generate_value())
            report["generated"].append(key)
        elif kind == "setup" and unset:
            answer = _ask_valid(key, ask)
            text = set_value(text, key, [answer] if key == "vault_ssh_public_keys" else answer)
            report["asked"].append(key)
        elif kind == "provider" and (current is None or missing or is_placeholder(value)):
            answer = ask(key, True).strip()
            text = set_value(text, key, answer)
            report["provider_set" if answer else "provider_skipped"].append(key)
        elif kind == "later":
            if missing:
                text = set_value(text, key, template_value if isinstance(template_value, str) else "")
            if missing or value == "" or is_placeholder(value):
                report["later"].append(key)
        elif missing:
            text = set_value(text, key, template_value)
    return text, report


def format_report(report: dict) -> str:
    lines = []
    if report["generated"]:
        lines.append(f"✓ generated {len(report['generated'])} key(s): " + ", ".join(report["generated"]))
    if report["asked"]:
        lines.append("✓ set from your answers: " + ", ".join(report["asked"]))
    if report["provider_set"]:
        lines.append("✓ provider keys set: " + ", ".join(report["provider_set"]))
    if report["provider_skipped"]:
        lines.append("· skipped (that feature stays off): " + ", ".join(report["provider_skipped"]))
    if report["later"]:
        lines.append("· still to add by hand (make vault-edit), when you need them:")
        lines += [f"    {k}: {LATER[k]}" for k in report["later"]]
    return "\n".join(lines) if lines else "· nothing to fill: every key is set"


# ── ansible-vault, through pipes ──────────────────────────────────────

def _vault(args: list[str], password: str, data: str | None = None) -> subprocess.CompletedProcess:
    r, w = os.pipe()
    os.write(w, (password + "\n").encode())
    os.close(w)
    try:
        return subprocess.run(["ansible-vault", *args, f"--vault-password-file=/dev/fd/{r}"],
                              input=data.encode() if data is not None else None,
                              capture_output=True, pass_fds=(r,))
    finally:
        os.close(r)


def read_encrypted(path: Path, password: str) -> str:
    p = _vault(["decrypt", "--output", "-", str(path)], password)
    if p.returncode != 0:
        raise VaultError(f"couldn't decrypt {path.name} (wrong vault password?)")
    return p.stdout.decode()


def write_encrypted(path: Path, text: str, password: str) -> None:
    """Encrypts to a new file beside the target, checks it decrypts to
    the same text, then moves it into place."""
    tmp = path.with_name(path.name + ".new")
    tmp.unlink(missing_ok=True)
    try:
        p = _vault(["encrypt", "--output", str(tmp), "-"], password, text)
        if p.returncode != 0:
            raise VaultError("ansible-vault couldn't encrypt the new vault")
        if read_encrypted(tmp, password) != text:
            raise VaultError("the encrypted vault didn't decrypt back to the same text")
        os.chmod(tmp, 0o600)
        os.replace(tmp, path)
    finally:
        tmp.unlink(missing_ok=True)


# ── commands ──────────────────────────────────────────────────────────

def template_text() -> str:
    """The vault template, plus any generated key the Ansible templates
    use that the template lacks (check_secrets.py finds those)."""
    text = EXAMPLE.read_text()
    spec = importlib.util.spec_from_file_location("check_secrets", ROOT / "scripts" / "check_secrets.py")
    cs = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(cs)
    for key in sorted(cs.ansible_refs(ROOT / "ansible") - set(parse_values(text))):
        if classify(key) == "generate":
            text = set_value(text, key, "change-me")
    return text


def interactive_ask(key: str, secret: bool) -> str:
    if secret:
        return getpass.getpass(f"{PROVIDER.get(key, key)} (Enter to skip): ")
    return input(f"{SETUP.get(key, key)}: ")


def need_ansible_vault() -> None:
    if shutil.which("ansible-vault") is None:
        raise UsageError("ansible-vault isn't installed: install ansible-core on this machine first")


def cmd_init() -> None:
    need_ansible_vault()
    if VAULT.exists():
        raise UsageError(f"{VAULT.relative_to(ROOT)} already exists: use `make vault-fill` to top it up")
    print("Setting up a new vault. Generated keys need no input; a few setup values do.")
    text, report = build(template_text(), current=None, requested=set(), ask=interactive_ask)
    while True:
        pw = getpass.getpass("New vault password (at least 12 characters): ")
        if len(pw) < 12:
            print("  ✗ too short", file=sys.stderr)
            continue
        if getpass.getpass("Same password again: ") == pw:
            break
        print("  ✗ the two didn't match", file=sys.stderr)
    write_encrypted(VAULT, text, pw)
    print(f"✓ wrote {VAULT.relative_to(ROOT)} (encrypted)")
    print(format_report(report))
    print("Next: make deploy")


def cmd_fill(requested: set[str]) -> None:
    need_ansible_vault()
    if not VAULT.exists():
        raise UsageError(f"no {VAULT.relative_to(ROOT)} yet: run `make vault-init` first")
    pw = getpass.getpass("Vault password: ")
    current = read_encrypted(VAULT, pw)
    text, report = build(template_text(), current=current, requested=requested, ask=interactive_ask)
    if text != current:
        write_encrypted(VAULT, text, pw)
        print(f"✓ updated {VAULT.relative_to(ROOT)} (encrypted)")
    print(format_report(report))
    if text != current:
        print("Next: make deploy")


def main(argv: list[str]) -> int:
    try:
        if argv[1:] == ["init"]:
            cmd_init()
        elif argv[1:2] == ["fill"]:
            requested: set[str] = set()
            rest = argv[2:]
            if rest[:1] == ["--keys"] and len(rest) == 2:
                requested = {k.strip() for k in rest[1].split(",") if k.strip()}
            elif rest:
                raise UsageError("usage: vault_keys.py fill [--keys vault_a,vault_b]")
            cmd_fill(requested)
        else:
            print(__doc__)
            return 2
    except (UsageError, VaultError) as e:
        print(f"✗ {e}", file=sys.stderr)
        return 1
    except (KeyboardInterrupt, EOFError):
        print("\n✗ stopped; the vault is unchanged", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
