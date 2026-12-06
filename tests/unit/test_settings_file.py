"""scripts/settings_file.py: the deploy's settings (sudo user, timezone,
tailnet, host name, SSH keys) in a plain, gitignored settings.yml, since
S2c moved the secrets out of the Ansible vault. `make settings-init`."""
from __future__ import annotations

import importlib.util
import pathlib
import stat
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
GOOD = {
    "scheff_user": "ops",
    "scheff_timezone": "UTC",
    "tailnet_name": "tail1234.ts.net",
    "scheff_hostname": "box",
    "ssh_public_keys": ["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnly test@example"],
}


@pytest.fixture(scope="module")
def sf():
    spec = importlib.util.spec_from_file_location("settings_file", ROOT / "scripts" / "settings_file.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["settings_file"] = mod
    spec.loader.exec_module(mod)
    return mod


def test_keys_come_from_the_catalog_settings(sf):
    assert set(sf.KEYS) == set(GOOD)


def test_render_and_parse_round_trip(sf):
    odd = GOOD | {"scheff_hostname": 'has"quote'}
    assert sf.parse(sf.render(odd)) == odd


def test_the_example_lists_every_key_as_a_placeholder(sf):
    example = sf.parse((ROOT / "ansible/group_vars/control_plane/settings.yml.example").read_text())
    assert set(example) == set(GOOD)
    assert sf.missing(example) == sorted(GOOD)


def test_missing_names_unset_and_placeholder_keys(sf):
    partial = {k: v for k, v in GOOD.items() if k != "tailnet_name"} | {"scheff_user": "REPLACE-WITH-YOUR-SUDO-USER"}
    assert sf.missing(partial) == ["scheff_user", "tailnet_name"]
    assert sf.missing(GOOD) == []


def test_init_asks_only_for_what_is_missing_and_writes_owner_only(sf, tmp_path):
    path = tmp_path / "settings.yml"
    path.write_text(sf.render({k: v for k, v in GOOD.items() if k != "scheff_timezone"}))
    asked = []

    def ask(key):
        asked.append(key)
        return {"scheff_timezone": "Mars/Base"}.get(key) if len(asked) == 1 else "UTC"

    sf.init(path, ask)
    assert asked == ["scheff_timezone", "scheff_timezone"], "an invalid answer is asked again"
    assert sf.parse(path.read_text()) == GOOD
    assert stat.S_IMODE(path.stat().st_mode) == 0o600


def test_init_keeps_your_own_overrides_and_comments(sf, tmp_path):
    """settings.yml is also where personal, non-secret overrides of group
    vars go (gitignored); filling in a setting must not drop them."""
    path = tmp_path / "settings.yml"
    path.write_text(sf.render({k: v for k, v in GOOD.items() if k != "tailnet_name"} | {"scheff_user": "REPLACE-WITH-YOUR-SUDO-USER"})
                    + '# my overrides\nscheff_writer_voice_model: "claude-best"\n')
    answers = iter(["ops", "tail1234.ts.net"])
    sf.init(path, lambda key: next(answers))
    text = path.read_text()
    assert "# my overrides" in text and 'scheff_writer_voice_model: "claude-best"' in text
    assert sf.parse(text) == GOOD | {"scheff_writer_voice_model": "claude-best"}
    assert text.count("scheff_user:") == 1
