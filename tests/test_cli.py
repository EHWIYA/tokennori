import pytest

from tokennori import __version__
from tokennori.cli import main


def test_version_flag_prints_version(capsys):
    with pytest.raises(SystemExit) as exited:
        main(["--version"])
    assert exited.value.code == 0
    assert capsys.readouterr().out.strip() == f"tokennori {__version__}"


def test_no_arguments_succeeds():
    assert main([]) == 0
