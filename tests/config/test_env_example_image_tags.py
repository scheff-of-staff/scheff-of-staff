""".env.example is where a host set up without the deploy starts, so the
image tags it names must be the defaults env.j2 renders, or that host
runs an older package than a deployed one."""
from __future__ import annotations

import pathlib
import re

ENV_TAG = re.compile(r"^([A-Z]+_IMAGE_TAG)=\{\{ scheff_[a-z]+_image_tag \| default\('([0-9.]+)'\) \}\}$", re.M)
EXAMPLE_TAG = re.compile(r"^([A-Z]+_IMAGE_TAG)=(.*)$", re.M)


def test_env_example_names_the_env_template_defaults(repo_root: pathlib.Path) -> None:
    env = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    example = (repo_root / ".env.example").read_text()
    defaults = dict(ENV_TAG.findall(env))
    named = EXAMPLE_TAG.findall(example)
    assert defaults, "env.j2 sets no image tags"
    names = [var for var, _ in named]
    assert len(names) == len(set(names)), f".env.example names a tag twice: {sorted(names)}"
    tags = dict(named)
    wrong = [f"{var}: .env.example says {tags.get(var)!r}, env.j2 {want!r}" for var, want in sorted(defaults.items()) if tags.get(var) != want]
    assert not wrong, "; ".join(wrong)
    extra = sorted(set(tags) - set(defaults))
    assert not extra, f".env.example names tags env.j2 doesn't set: {extra}"
