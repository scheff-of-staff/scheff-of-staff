"""The workflow loaders (workflows/_loader/*.sh) call n8n's API with
SCHEFF_N8N_API_KEY. n8n's keys can expire or be deleted in its UI; a 401
must say so and how to replace the key, not just "HTTP 401"."""
import pathlib
import re

import pytest

LOADER = pathlib.Path(__file__).resolve().parents[2] / "workflows" / "_loader"


@pytest.mark.parametrize("name", ["activate.sh", "retire.sh", "update.sh"])
def test_a_refused_key_says_what_to_do(name):
    text = (LOADER / name).read_text()
    assert "r.status === 401" in text
    for want in ["SCHEFF_N8N_API_KEY", "Settings → n8n API", "make secrets-set NAME=SCHEFF_N8N_API_KEY"]:
        assert want in text, f"{name}: missing {want!r}"
    # The JS is inside a single-quoted shell string: no apostrophes in it.
    js = re.search(r"node -e '(.*?)\n'", text, re.S).group(1)
    assert "'" not in js
