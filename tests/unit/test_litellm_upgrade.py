"""scripts/litellm_upgrade.py: `make litellm-upgrade` on the server. 1.108
can't migrate the 1.59 database, so the old one is dumped, renamed and
kept (rollback) and LiteLLM starts on a fresh one; the services' own keys
are registered again."""
from __future__ import annotations

import importlib.util
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
ENV = {"POSTGRES_SUPERUSER": "postgres", "POSTGRES_LITELLM_DB": "litellm", "POSTGRES_LITELLM_USER": "litellm",
       "POSTGRES_LITELLM_PASSWORD": "s3cr3t-pw", "LITELLM_MASTER_KEY": "s3cr3t-mk", "OPENWEBUI_LITELLM_KEY": "a" * 48}


@pytest.fixture(scope="module")
def lu():
    spec = importlib.util.spec_from_file_location("litellm_upgrade", ROOT / "scripts" / "litellm_upgrade.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["litellm_upgrade"] = mod
    spec.loader.exec_module(mod)
    return mod


class Server:
    """Stands in for the server: records each command; answers the image
    and database checks."""
    def __init__(self, image="ghcr.io/berriai/litellm-database:v1.108.26-lts", databases=("litellm",)):
        self.image, self.databases, self.calls = image, set(databases), []

    def __call__(self, argv, stdin=None, binary=False):
        self.calls.append((argv, stdin))
        if binary:
            return 0, b"PGDMP-test"
        if "config" in argv and "--images" in argv:
            return 0, self.image + "\npostgres:16-alpine\n"
        if "psql" in argv and "-tAc" in argv:
            name = argv[-1].split("'")[1]
            return 0, "1\n" if name in self.databases else ""
        return 0, ""


def test_upgrade_steps_in_order(lu, tmp_path):
    srv = Server()
    steps = lu.upgrade_steps(ENV, srv, tmp_path)
    kinds = [k for k, _ in steps]
    assert kinds == ["dump", "stop", "sql", "start", "keys"]
    sql = dict(steps)["sql"]
    assert sql == 'ALTER DATABASE "litellm" RENAME TO "litellm_v1_59";\nCREATE DATABASE "litellm" OWNER "litellm";\n'
    dump = dict(steps)["dump"]
    assert dump["file"] == tmp_path / "litellm-1.59-final.dump"
    assert dump["argv"][-6:] == ["pg_dump", "-Fc", "-U", "litellm", "-d", "litellm"]


def test_no_secret_on_any_command_line(lu, tmp_path):
    srv = Server()
    lu.run_upgrade(ENV, srv, tmp_path, register=lambda env: 0, confirm=lambda q: True)
    for argv, stdin in srv.calls:
        text = " ".join(argv) + (stdin or "")
        assert "s3cr3t" not in text


def test_refuses_before_the_new_image_is_deployed(lu, tmp_path):
    with pytest.raises(lu.Refused, match="make deploy"):
        lu.upgrade_steps(ENV, Server(image="ghcr.io/berriai/litellm-database:main-v1.59.0"), tmp_path)


def test_refuses_to_run_twice(lu, tmp_path):
    with pytest.raises(lu.Refused, match="already"):
        lu.upgrade_steps(ENV, Server(databases=("litellm", "litellm_v1_59")), tmp_path)


def test_refuses_a_name_that_isnt_plain(lu, tmp_path):
    with pytest.raises(lu.Refused):
        lu.upgrade_steps(ENV | {"POSTGRES_LITELLM_USER": 'x"; DROP'}, Server(), tmp_path)


def test_nothing_happens_without_a_yes(lu, tmp_path):
    srv = Server()
    assert lu.run_upgrade(ENV, srv, tmp_path, register=lambda env: 0, confirm=lambda q: False) == 1
    assert not any("stop" in argv for argv, _ in srv.calls)


def test_rollback_puts_the_old_database_back(lu):
    steps = dict(lu.rollback_steps(ENV, Server(databases=("litellm", "litellm_v1_59")), stamp="202612061200"))
    assert steps["sql"] == ('ALTER DATABASE "litellm" RENAME TO "litellm_v1_108_202612061200";\n'
                            'ALTER DATABASE "litellm_v1_59" RENAME TO "litellm";\n')
    with pytest.raises(lu.Refused):
        lu.rollback_steps(ENV, Server(), stamp="x")
