"""make coder-app: the coding agent's GitHub App through GitHub's
manifest flow (scripts/coder_app.py). The operator clicks Create and
Install; the script turns the answer into an app id, a private key in
the server's store and an installation id in settings.yml. The key goes
over SSH on stdin only: never a command line, a file or the output."""
from __future__ import annotations

import base64
import http.client
import importlib.util
import json
import pathlib
import re
import subprocess
import sys
import threading
import time
from urllib.parse import parse_qs, urlparse

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
PEM = "-----BEGIN RSA PRIVATE KEY-----\nMIIEfakefakefake\n-----END RSA PRIVATE KEY-----\n"


@pytest.fixture(scope="module")
def ca():
    spec = importlib.util.spec_from_file_location("coder_app", ROOT / "scripts" / "coder_app.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["coder_app"] = mod
    spec.loader.exec_module(mod)
    return mod


def conversion(**over):
    d = {"id": 4242, "slug": "acme-coder", "pem": PEM, "owner": {"login": "acme"},
         "client_id": "Iv1.x", "client_secret": "csecret", "webhook_secret": None,
         "html_url": "https://github.com/apps/acme-coder"}
    d.update(over)
    return d


def test_manifest_asks_for_exactly_three_permissions_and_no_webhook(ca):
    m = ca.manifest("acme-coder", "http://127.0.0.1:5555")
    assert m["default_permissions"] == {"contents": "write", "pull_requests": "write", "metadata": "read"}
    assert m["default_events"] == []
    assert m["hook_attributes"]["active"] is False, "no webhook deliveries"
    assert m["public"] is False, "only the owning account may install it"
    assert m["redirect_url"] == "http://127.0.0.1:5555/created"
    assert m["setup_url"] == "http://127.0.0.1:5555/installed"
    assert m["name"] == "acme-coder"


def test_new_app_url_and_names(ca):
    assert ca.new_app_url("acme", "s1") == "https://github.com/organizations/acme/settings/apps/new?state=s1"
    for bad in ("", "-acme", "acme/x", "a b", "a" * 40, "acme?x=1"):
        with pytest.raises(ca.Refused):
            ca.check_org(bad)
    ca.check_org("scheff-of-staff")
    assert ca.default_name("scheff-of-staff") == "scheff-of-staff-coder"
    assert len(ca.default_name("a" * 39)) <= 34
    with pytest.raises(ca.Refused):
        ca.check_name("x" * 35)
    with pytest.raises(ca.Refused):
        ca.check_name('bad"name')


def test_start_page_posts_the_manifest_escaped(ca):
    m = ca.manifest('acme <coder>', "http://127.0.0.1:1")
    page = ca.start_page("https://github.com/organizations/acme/settings/apps/new?state=s1", m)
    assert 'method="post"' in page
    assert 'action="https://github.com/organizations/acme/settings/apps/new?state=s1"' in page
    assert "<coder>" not in page, "the manifest must be escaped into the attribute"
    value = re.search(r'name="manifest" value="([^"]*)"', page).group(1)
    import html
    assert json.loads(html.unescape(value)) == m


def test_convert_checks_github_s_answer(ca):
    calls = []

    def post(url):
        calls.append(url)
        return conversion()

    app = ca.convert("abc123", post)
    assert calls == ["https://api.github.com/app-manifests/abc123/conversions"]
    assert (app.id, app.slug, app.owner, app.pem) == ("4242", "acme-coder", "acme", PEM)
    for bad in (conversion(pem="not a key"), conversion(slug="Bad Slug"), conversion(id="x"), {"message": "Not Found"}):
        with pytest.raises(ca.Refused):
            ca.convert("abc123", lambda url, b=bad: b)
    with pytest.raises(ca.Refused):
        ca.convert("../x", post)


def test_flow_routes(ca):
    f = ca.Flow(state="s3cret", org="acme", name="acme-coder", base="http://127.0.0.1:9", post=lambda url: conversion())
    status, _, body = f.handle("/start", {"s": ["wrong"]})
    assert status == 400
    status, _, body = f.handle("/start", {"s": ["s3cret"]})
    assert status == 200 and "apps/new?state=s3cret" in body
    status, _, _ = f.handle("/installed", {"installation_id": ["77"]})
    assert status == 400, "nothing to install before the App exists"
    status, _, _ = f.handle("/created", {"code": ["abc"], "state": ["nope"]})
    assert status == 400 and f.app is None
    status, headers, _ = f.handle("/created", {"code": ["abc"], "state": ["s3cret"]})
    assert status == 302 and headers["Location"] == "https://github.com/apps/acme-coder/installations/new"
    assert f.app.id == "4242" and f.created.is_set()
    status, _, _ = f.handle("/created", {"code": ["abc"], "state": ["s3cret"]})
    assert status == 400, "one App per run"
    status, _, _ = f.handle("/installed", {"installation_id": ["12x"]})
    assert status == 400 and not f.installed.is_set()
    status, _, body = f.handle("/installed", {"installation_id": ["77"], "setup_action": ["install"]})
    assert status == 200 and f.installation == "77" and f.installed.is_set()
    assert f.handle("/elsewhere", {})[0] == 404


def test_a_failed_conversion_is_reported_not_hung(ca):
    def post(url):
        raise ca.Refused("GitHub answered 404")
    f = ca.Flow(state="s", org="acme", name="n", base="http://127.0.0.1:9", post=post)
    status, _, body = f.handle("/created", {"code": ["abc"], "state": ["s"]})
    assert status == 502 and "404" in body
    assert f.created.is_set() and f.error and f.app is None


def test_the_key_goes_on_stdin_as_base64(ca):
    seen = []

    def run(cmd, **kw):
        seen.append((cmd, kw))
        return subprocess.CompletedProcess(cmd, 0, stdout="✓ CODER_GITHUB_APP_KEY saved\n", stderr="")

    assert ca.store_key("op@srv", PEM, run=run, out=lambda *a: None)
    (cmd, kw), = seen
    assert cmd == ["ssh", "op@srv", "cd /opt/scheff-of-staff && make secrets-set NAME=CODER_GITHUB_APP_KEY"]
    assert base64.b64decode(kw["input"]).decode() == PEM
    assert "MIIEfake" not in " ".join(cmd)


def test_preflight_names_the_fix(ca):
    def run(cmd, **kw):
        assert cmd[:2] == ["ssh", "op@srv"]
        assert "CODER_GITHUB_APP_KEY" in cmd[2] and ".scheff-server" in cmd[2]
        return subprocess.CompletedProcess(cmd, 1, stdout="", stderr="")
    with pytest.raises(ca.Refused) as e:
        ca.preflight("op@srv", run=run)
    assert "make deploy" in str(e.value)

    def unreachable(cmd, **kw):
        return subprocess.CompletedProcess(cmd, 255, stdout="", stderr="ssh: connect to host srv: timed out\n")
    with pytest.raises(ca.Refused) as e:
        ca.preflight("op@srv", run=unreachable)
    assert "timed out" in str(e.value)


def _settings(tmp_path, extra=""):
    p = tmp_path / "settings.yml"
    p.write_text('scheff_user: "op"\nscheff_hostname: "srv"\n' + extra)
    return p


def _get(port, path):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    c.request("GET", path)
    r = c.getresponse()
    body = r.read().decode()
    c.close()
    return r.status, dict(r.getheaders()), body


def test_the_whole_flow(ca, tmp_path):
    settings = _settings(tmp_path, "# my own override\nscheff_runner_validation: \"on\"\n")
    calls = []

    def run(cmd, **kw):
        calls.append((cmd, kw))
        return subprocess.CompletedProcess(cmd, 0, stdout="", stderr="")

    def browser(url):
        # Stand in for the operator: open the page, click Create on GitHub
        # (GitHub then calls /created), click Install (GitHub calls /installed).
        def click():
            u = urlparse(url)
            state = parse_qs(u.query)["s"][0]
            assert _get(u.port, u.path + "?" + u.query)[0] == 200
            status, headers, _ = _get(u.port, f"/created?code=abc&state={state}")
            assert status == 302, status
            assert _get(u.port, "/installed?installation_id=99&setup_action=install")[0] == 200
        threading.Thread(target=click, daemon=True).start()
        return True

    lines = []
    rc = ca.run(org="acme", name=None, replace=False, settings_path=settings, run=run,
                post=lambda url: conversion(), open_browser=browser, wait=10, out=lines.append)
    assert rc == 0, lines
    text = settings.read_text()
    assert 'scheff_coder_github_app_id: "4242"' in text
    assert 'scheff_coder_github_installation_id: "99"' in text
    assert "# my own override" in text and 'scheff_user: "op"' in text, "every other line stays"
    stores = [c for c in calls if "secrets-set" in c[0][2]]
    assert len(stores) == 1 and base64.b64decode(stores[0][1]["input"]).decode() == PEM
    joined = "\n".join(map(str, lines))
    assert "MIIEfake" not in joined and "csecret" not in joined and "BEGIN RSA" not in joined
    assert "make deploy" in joined and "make coding-up" in joined


def test_an_existing_app_is_kept_unless_replace(ca, tmp_path):
    settings = _settings(tmp_path, 'scheff_coder_github_app_id: "1"\n')
    opened = []
    with pytest.raises(ca.Refused) as e:
        ca.run(org="acme", name=None, replace=False, settings_path=settings,
               run=lambda *a, **k: None, post=lambda url: conversion(), open_browser=opened.append, wait=1, out=lambda *a: None)
    assert "REPLACE=1" in str(e.value) and not opened


def test_nothing_opens_when_the_server_is_not_ready(ca, tmp_path):
    settings = _settings(tmp_path)
    opened = []

    def run(cmd, **kw):
        return subprocess.CompletedProcess(cmd, 1, stdout="", stderr="")
    with pytest.raises(ca.Refused):
        ca.run(org="acme", name=None, replace=False, settings_path=settings, run=run,
               post=lambda url: conversion(), open_browser=opened.append, wait=1, out=lambda *a: None)
    assert not opened, "never create an App whose key has nowhere to go"


def test_make_target_and_catalog(ca):
    mk = (ROOT / "Makefile").read_text()
    assert re.search(r"^coder-app:\n\t@python3 scripts/coder_app\.py", mk, re.M)
    so = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1).replace("\\\n", " ").split()
    assert "coder-app" not in so, "it runs on the controller, where the browser is"
    toml = (ROOT / "config/secrets.toml").read_text()
    block = toml[toml.index("[secrets.CODER_GITHUB_APP_KEY]"):]
    assert "make coder-app" in block
