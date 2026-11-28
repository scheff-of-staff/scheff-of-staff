"""Every image reference must be pinned to a specific version or digest.

Forbidden:
- implicit `:latest` (no tag specified)
- explicit `:latest`
- rolling-tag aliases (`main`, `main-latest`, `stable`, `develop`)

Allowed:
- specific semver tags (`16-alpine`, `v0.5.0`, `1.78.0`)
- digest pins (`@sha256:...`)
"""
from __future__ import annotations

from typing import Any

FORBIDDEN_TAGS = frozenset({"latest", "main", "main-latest", "stable", "develop"})


def _image_tag(image: str) -> str | None:
    """Returns the tag of an image reference, or None if no tag is set."""
    if "@" in image:
        # Digest pin, e.g. postgres@sha256:abc... — always acceptable.
        return None
    # Strip registry/repo path before checking for tag.
    last_segment = image.rsplit("/", 1)[-1]
    if ":" in last_segment:
        return image.rsplit(":", 1)[1]
    return ""  # no tag — Docker treats as :latest implicitly


def test_no_unpinned_image_tags(compose_doc: dict[str, Any]) -> None:
    offenders: list[tuple[str, str, str]] = []
    for name, svc in compose_doc["services"].items():
        image = svc.get("image")
        if not image:
            continue  # build-only services (none in MVP)
        tag = _image_tag(image)
        if tag is None:
            continue  # digest pin — acceptable
        if tag == "":
            offenders.append((name, image, "no tag (implicit :latest)"))
        elif tag in FORBIDDEN_TAGS:
            offenders.append((name, image, f"forbidden rolling tag :{tag}"))
    assert offenders == [], (
        f"Unpinned image tags found: {offenders}. "
        "Pin to a specific version or @sha256 digest."
    )
