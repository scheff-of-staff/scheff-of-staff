"""The reader wears the dashboard's menu (scheff-reader 0.7.0), so
moving between the two looks like one site: the reader's header shows
the dashboard's name and entries with Reading as the current page.

The deploy hands the reader that menu as READER_HOST_MENU, entries
separated by "|", each "Label=address"; the one entry without an
address is the reader itself. So the menu is written twice: in the
dashboard's pages and in env.j2. These tests keep the two the same,
and keep the line something an env file can carry.
"""
from __future__ import annotations

import pathlib
import re
from typing import Any

ENV_J2 = "ansible/roles/scheff_layout/templates/env.j2"
HEADER_NAV = re.compile(r'<header class="site">.*?<nav>(.*?)</nav>', re.S)
LINK = re.compile(r'<a href="([^"]*)"[^>]*>([^<]+)</a>')
HUB = "{{ scheff_hub }}"


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def _page_menus(repo_root: pathlib.Path) -> dict[str, list[tuple[str, str]]]:
    """Each dashboard page's menu as (address, label) pairs."""
    menus = {}
    for page in sorted((repo_root / "spa/templates").glob("*.html")):
        m = HEADER_NAV.search(page.read_text())
        if m:
            menus[page.name] = LINK.findall(m.group(1))
    return menus


def _menu_line(repo_root: pathlib.Path) -> str:
    line = re.search(r"^READER_HOST_MENU=(.*)$", (repo_root / ENV_J2).read_text(), re.M)
    assert line, "env.j2 doesn't set READER_HOST_MENU"
    return line.group(1)


def _deploy_menu(repo_root: pathlib.Path) -> list[tuple[str, str]]:
    """The menu the deploy gives the reader as (label, address) pairs."""
    spec = re.sub(r"\{%.*?%\}", "", _menu_line(repo_root))
    out = []
    for part in spec.split("|"):
        label, _, address = part.strip().partition("=")
        out.append((label.strip(), address.strip()))
    return out


def test_every_dashboard_page_has_the_same_menu(repo_root: pathlib.Path) -> None:
    menus = _page_menus(repo_root)
    assert len(menus) >= 10, sorted(menus)
    first = menus["dashboard.html"]
    for page, menu in menus.items():
        assert menu == first, f"{page}'s menu differs from the dashboard's"


def test_the_reader_is_given_the_dashboards_menu(repo_root: pathlib.Path) -> None:
    on_the_pages = [label for _, label in _page_menus(repo_root)["dashboard.html"]]
    to_the_reader = [label for label, _ in _deploy_menu(repo_root)]
    assert to_the_reader == on_the_pages, "env.j2's READER_HOST_MENU and the dashboard's menu list different entries"


def test_reading_is_the_readers_own_entry(repo_root: pathlib.Path) -> None:
    pages = dict((label, address) for address, label in _page_menus(repo_root)["dashboard.html"])
    assert pages["Reading"] == "/reading"
    without_address = [label for label, address in _deploy_menu(repo_root) if address == ""]
    assert without_address == ["Reading"], "exactly one entry, Reading, is the reader itself"


def test_the_other_entries_lead_to_the_same_pages(repo_root: pathlib.Path) -> None:
    text = (repo_root / ENV_J2).read_text()
    assert re.search(
        r"^\{% set scheff_hub = 'https://' ~ scheff_hostname ~ '\.' ~ tailnet_name ~ ':8444' %\}$", text, re.M
    ), "the dashboard's own address is built once, as scheff_hub"
    deploy = dict(_deploy_menu(repo_root))
    for address, label in _page_menus(repo_root)["dashboard.html"]:
        if label == "Reading":
            continue
        if address.startswith("/"):
            assert deploy[label] == HUB + address, f"{label}: the dashboard links to {address}"
    assert deploy["Chat ↗"] == "{{ scheff_openwebui_url }}"
    assert deploy["Writer ↗"] == "https://{{ scheff_hostname }}.{{ tailnet_name }}:8445/"


def test_chat_is_listed_only_with_an_address_the_reader_accepts(repo_root: pathlib.Path) -> None:
    """The dashboard shows Chat when SCHEFF_OPENWEBUI_URL is set. The
    reader refuses to start on a menu address that isn't a plain
    http(s) one, so the deploy lists Chat only when the address is:
    an odd setting costs the reader's menu one entry, not the reader."""
    line = _menu_line(repo_root)
    guard = re.search(r"\{% if \(scheff_openwebui_url \| default\(''\)\) is match\('([^']+)'\) %\} \| Chat ↗=\{\{ scheff_openwebui_url \}\}\{% endif %\}", line)
    assert guard, "Chat isn't guarded"
    ok = re.compile(guard.group(1))
    assert ok.match("https://chat.example/") and ok.match("http://127.0.0.1:3000")
    for bad in ("", "chat.example", "javascript:alert(1)", "https://chat.example/a b", "https://a.example/|x=", "https://a.example/#x", "https://a.example/$x"):
        assert not ok.match(bad), bad


def test_an_env_file_can_carry_the_line(repo_root: pathlib.Path) -> None:
    line = re.sub(r"\{\{.*?\}\}|\{%.*?%\}", "", _menu_line(repo_root))
    for sign in "#$\"'`\\":
        assert sign not in line, f"{sign!r} in READER_HOST_MENU: compose would read the line differently"
    name = re.search(r"^READER_HOST_NAME=(.*)$", (repo_root / ENV_J2).read_text(), re.M)
    assert name and name.group(1) == "Scheff of Staff"


def test_only_the_reader_gets_the_menu(compose_doc: dict[str, Any]) -> None:
    services = compose_doc["services"]
    reader = _env(services["scheff-reader"])
    assert reader["READER_HOST_MENU"] == "${READER_HOST_MENU:-}", "unset leaves the reader's own header"
    assert reader["READER_HOST_NAME"] == "${READER_HOST_NAME:-}"
    for name, svc in services.items():
        if name == "scheff-reader":
            continue
        env = _env(svc)
        assert "READER_HOST_MENU" not in env and "READER_HOST_NAME" not in env, name


def test_the_example_shows_both_settings(repo_root: pathlib.Path) -> None:
    example = (repo_root / ".env.example").read_text()
    assert re.search(r"^READER_HOST_NAME=Scheff of Staff$", example, re.M)
    menu = re.search(r"^READER_HOST_MENU=(.*)$", example, re.M)
    assert menu, ".env.example doesn't show READER_HOST_MENU"
    labels = [part.strip().partition("=")[0].strip() for part in menu.group(1).split("|")]
    assert labels == [label for _, label in _page_menus(repo_root)["dashboard.html"]]
    assert "| Reading= |" in menu.group(1)


def test_the_reader_image_can_show_a_menu(repo_root: pathlib.Path) -> None:
    tag = re.search(r"^READER_IMAGE_TAG=\{\{ scheff_reader_image_tag \| default\('([0-9.]+)'\) \}\}$",
                    (repo_root / ENV_J2).read_text(), re.M)
    assert tag, "env.j2 doesn't set READER_IMAGE_TAG"
    assert tuple(int(n) for n in tag.group(1).split(".")) >= (0, 7, 0), "the host menu needs scheff-reader 0.7.0"
