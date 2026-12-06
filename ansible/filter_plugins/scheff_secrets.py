"""Ansible filter for the deploy's secrets check
(ansible/tasks/secrets_check.yml):

    q('ansible.builtin.varnames', '^vault_') | scheff_secrets_check(hostvars[inventory_hostname])

It reads each vault value in process, runs the catalog check from
scripts/secrets_catalog.py and returns {"fail": [...], "warn": [...]}:
one line per finding, naming the key, never its value.
"""
from __future__ import annotations

import importlib.util
import json
import sys
from pathlib import Path

_MODULE = Path(__file__).resolve().parents[2] / "scripts" / "secrets_catalog.py"
_NAME = "scheff_secrets_catalog"


def _catalog_module():
    if _NAME not in sys.modules:
        spec = importlib.util.spec_from_file_location(_NAME, _MODULE)
        mod = importlib.util.module_from_spec(spec)
        sys.modules[_NAME] = mod
        spec.loader.exec_module(mod)
    return sys.modules[_NAME]


def _values(names, variables) -> dict:
    values = {}
    for name in names:
        name = str(name)
        try:
            values[name] = variables[name]
        except KeyError:
            continue
        except Exception:
            # Never let an error message carry the value.
            raise ValueError(f"{name}: couldn't read its value") from None
    return values


def secrets_check(names, variables):
    sc = _catalog_module()
    findings = sc.check(sc.load(), _values(names, variables))
    return {level: [sc.describe(f) for f in findings if f.level == level] for level in ("fail", "warn")}


def secrets_import(names, variables):
    """The vault's secret values as the JSON `scheff-secrets import`
    reads ({NAME: value}). Only for ansible/secrets-import.yml, whose
    tasks are no_log: the result holds values."""
    sc = _catalog_module()
    try:
        return json.dumps(sc.import_values(sc.load(), _values(names, variables)))
    except sc.CatalogError as e:
        raise ValueError(str(e)) from None


class FilterModule:
    def filters(self):
        return {"scheff_secrets_check": secrets_check, "scheff_secrets_import": secrets_import}
