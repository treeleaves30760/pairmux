"""A KohakuTerrarium of its own for the tests, with this package in it."""

import os
import shutil
import tempfile
from pathlib import Path

import pytest

# KT reads this when it is imported. A KT that a test starts has the same one: to another
# it would be a session from elsewhere, which it does not trust.
_HOME = os.environ.get("KTP_HOME") or tempfile.mkdtemp(prefix="ktp-", dir="/tmp")
os.environ["KTP_HOME"] = _HOME
os.environ["KT_CONFIG_DIR"] = f"{_HOME}/kt"

from kohakuterrarium.packages.install import install_package  # noqa: E402


@pytest.fixture(scope="session", autouse=True)
def installed():
    install_package(str(Path(__file__).resolve().parents[1]))
    yield
    shutil.rmtree(_HOME, ignore_errors=True)
