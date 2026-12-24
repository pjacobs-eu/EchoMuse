"""controller/doebrite_bootchain mirrors emos/doebrite/bootchain.

The controller image's Docker build context is controller/, so it cannot COPY
anything from ../emos. The bootchain it needs to wrap an emOS image for
doebrite therefore lives beside the controller code as a mirror. This test
keeps the two byte-identical, so the mirror can never silently drift from the
canonical copy the off-target suite (emos/doebrite/bootchain/test_bootchain.py)
actually tests.
"""
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
CANON = ROOT / "emos" / "doebrite" / "bootchain"
MIRROR = ROOT / "controller" / "doebrite_bootchain"

# Every file the wrap path reads at runtime: the module, its FDT helper,
# stage2.S (read for the template staleness check) and the pre-assembled
# template a controller with no assembler patches.
MIRRORED = ("bootchain.py", "fdt.py", "stage2.S", "stage2.tmpl.json")


@pytest.mark.skipif(not CANON.exists(),
                    reason="canonical emos/doebrite/bootchain not in this checkout")
@pytest.mark.parametrize("name", MIRRORED)
def test_mirror_file_is_byte_identical(name):
    assert (MIRROR / name).read_bytes() == (CANON / name).read_bytes(), (
        f"{name} differs from emos/doebrite/bootchain — copy the canonical "
        f"file over the mirror (and run gen_template.py if stage2.S changed)")


def test_mirror_carries_every_runtime_file():
    for name in MIRRORED + ("__init__.py",):
        assert (MIRROR / name).exists(), f"mirror is missing {name}"
