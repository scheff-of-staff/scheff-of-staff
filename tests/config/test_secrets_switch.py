"""S2c: the stack reads its secrets from secrets.env, rendered on the
server from the secrets store; .env holds settings only; the deploy no
longer needs the Ansible vault or its password (docs/secrets.md)."""
from __future__ import annotations

import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parents[2]
GV = ROOT / "ansible/group_vars/control_plane"


def read(rel: str) -> str:
    return (ROOT / rel).read_text()


def recipe(makefile: str, target: str) -> str:
    m = re.search(rf"^{re.escape(target)}:.*\n((?:\t.*\n|\n)*?)(?=^\S|\Z)", makefile, re.M)
    assert m, f"no make target {target}"
    return m.group(1)


def server_only(makefile: str) -> set[str]:
    m = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", makefile, re.M)
    return set(m.group(1).replace("\\\n", " ").split())


# ── compose reads both files, everywhere ──────────────────────────────

def test_every_compose_call_reads_secrets_env():
    files = [ROOT / "Makefile", ROOT / "ansible/roles/scheff_layout/templates/scheff-stack.service.j2"]
    files += sorted((ROOT / "scripts").glob("*.sh")) + sorted((ROOT / "scripts").glob("*.py"))
    files += sorted((ROOT / "workflows/_loader").glob("*.sh"))
    callers = []
    for f in files:
        text = f.read_text()
        if f.name == "demo.py" or "--env-file" not in text:
            continue  # the demo has its own compose file and env file
        callers.append(f.name)
        uses_shared = "stack_env" in text and f.suffix == ".py"
        assert "secrets.env" in text or uses_shared, f"{f.relative_to(ROOT)} runs compose without secrets.env"
    for must in ["Makefile", "scheff-stack.service.j2", "backup.sh", "healthcheck.sh"]:
        assert must in callers, f"{must} no longer runs compose?"


def test_scripts_read_secret_values_from_secrets_env():
    for rel in ["scripts/litellm_keys.py", "scripts/pg_passwords.py"]:
        assert "stack_env" in read(rel), f"{rel} must read secrets through scripts/stack_env.py"
    for rel in ["scripts/morning-brief-cron.sh", "scripts/intake-switch.sh",
                "workflows/_loader/activate.sh", "workflows/_loader/retire.sh"]:
        assert "secrets.env" in read(rel), f"{rel} reads a token that now lives in secrets.env"
    assert "secrets.env" in read("scripts/check_secrets.py")


# ── the deploy needs no vault ─────────────────────────────────────────

def test_deploy_needs_no_vault_password_and_refuses_an_unswitched_vault():
    mk = read("Makefile")
    deploy = recipe(mk, "deploy")
    assert "--ask-vault-pass" not in deploy
    assert "vault.yml" in deploy and "secrets-switch" in deploy, "deploy must point an unswitched vault at make secrets-switch"
    assert "settings.yml" in deploy and "settings-init" in deploy, "deploy must point a missing settings file at make settings-init"


def test_no_vault_variable_in_the_deploy():
    """Only the one-time switch and import playbooks still read the vault."""
    for path in sorted((ROOT / "ansible").rglob("*")):
        if not path.is_file() or path.suffix not in {".yml", ".j2"}:
            continue
        rel = str(path.relative_to(ROOT))
        if rel.endswith(("secrets-import.yml", "secrets-switch.yml", "tasks/secrets_check.yml")) or ".example" in rel:
            continue
        refs = re.findall(r"\bvault_[a-z0-9_]+", path.read_text())
        assert not refs, f"{rel} still reads {sorted(set(refs))}"


def test_site_no_longer_checks_the_vault():
    site = read("ansible/site.yml")
    assert "secrets_check.yml" not in site, "the deploy has no vault to check; the render checks the store"
    for name in ["scheff_user", "scheff_timezone", "tailnet_name", "scheff_hostname"]:
        assert f"- {name} is defined" in site, f"site.yml must check the setting {name}"


def test_settings_file_is_gitignored_with_an_example():
    gi = read(".gitignore")
    assert "ansible/group_vars/control_plane/settings.yml" in gi
    assert "/ansible/retired-vault.yml" in gi
    example = (GV / "settings.yml.example").read_text()
    for key in ["scheff_user", "scheff_timezone", "tailnet_name", "scheff_hostname", "ssh_public_keys"]:
        assert re.search(rf"^{key}:", example, re.M), key
    main = (GV / "main.yml").read_text()
    for key in ["scheff_user", "scheff_timezone", "tailnet_name", "scheff_hostname"]:
        assert not re.search(rf"^{key}:", main, re.M), f"main.yml must not set {key}; settings.yml does"


def test_tailscale_key_is_asked_for_when_needed_and_not_kept():
    tasks = read("ansible/roles/tailscale/tasks/main.yml")
    assert "vault_tailscale_authkey" not in tasks
    assert "ansible.builtin.pause" in tasks and "echo: false" in tasks
    assert "no_log: true" in tasks


def test_render_runs_before_the_stack_starts():
    main = read("ansible/roles/scheff_layout/tasks/main.yml")
    assert main.index("import_tasks: secrets_store.yml") < main.index("name: Start scheff-stack systemd unit")
    assert main.index("name: Sync repo subdirectories to host") < main.index("import_tasks: secrets_store.yml"), \
        "render needs the synced catalog and scripts"
    store = read("ansible/roles/scheff_layout/tasks/secrets_store.yml")
    assert "-owner" in store and "-many-out" in store
    assert "make secrets-init" in store, "a server without a store is pointed at make secrets-init"


# ── the one-time switch ───────────────────────────────────────────────

def test_switch_playbook_imports_then_writes_settings_then_retires_the_vault():
    pb = read("ansible/secrets-switch.yml")
    assert "secrets-import.yml" in pb and "scheff_secrets_import_replace: true" in pb
    assert "settings.yml" in pb and "to_json" in pb
    assert "retired-vault.yml" in pb
    assert pb.index("secrets-import.yml") < pb.index("settings.yml") < pb.rindex("retired-vault.yml")


def test_make_targets_for_settings_and_the_switch():
    mk = read("Makefile")
    so = server_only(mk)
    for t in ["settings-init", "secrets-switch"]:
        assert re.search(rf"^{t}:", mk, re.M) and t not in so, f"{t} runs on the controller"
    assert re.search(r"^secrets-fill:", mk, re.M) and "secrets-fill" in so
    for t in ["secrets-init", "secrets-fill", "secrets-set", "secrets-generate"]:
        assert "secrets_setup.py" in recipe(mk, t), f"{t} goes through scripts/secrets_setup.py"


# ── putting the store back on a rebuilt server ───────────────────────

def test_restore_copies_the_controller_copy_and_never_replaces_a_store():
    mk = read("Makefile")
    assert re.search(r"^secrets-restore:", mk, re.M) and "secrets-restore" not in server_only(mk)
    assert "ansible/secrets-restore.yml" in recipe(mk, "secrets-restore")
    pb = read("ansible/secrets-restore.yml")
    assert "secrets-backup" in pb and "store.age" in pb and "recovery.pub" in pb
    assert "not scheff_secrets_restore_live.stat.exists" in pb, "a server that has a store keeps it"
    assert "force: false" in pb and "mode: '0700'" in pb and "mode: '0600'" in pb
    assert "server-key.cred" not in pb, "the sealed server key is never copied"
    assert "make secrets-recover" in pb
    assert "make secrets-restore" in read("ansible/roles/scheff_layout/tasks/secrets_store.yml"), \
        "a deploy that finds no store points at the restore"


def test_switch_keeps_an_existing_settings_file():
    """A settings.yml you already wrote (with your overrides) wins over
    the vault's copy of the five settings."""
    pb = read("ansible/secrets-switch.yml")
    task = pb[pb.index("Write the deploy's settings from the vault"):pb.index("Move the vault out")]
    assert "force: false" in task


def test_secrets_copy_runs_on_the_controller():
    mk = read("Makefile")
    assert "secrets_copy.py" in recipe(mk, "secrets-copy")
    assert "secrets-copy" not in server_only(mk), "it reads the server over SSH from the controller"
