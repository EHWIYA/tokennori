"""tokennori 명령행 진입점. 수집(collect)·표시(status)는 MVP 1에서 추가한다."""
from __future__ import annotations

import argparse

from . import __version__


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="tokennori", description="AI 구독 계정 사용량·한도 보기")
    parser.add_argument("--version", action="version", version=f"tokennori {__version__}")
    return parser


def main(argv: list[str] | None = None) -> int:
    build_parser().parse_args(argv)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
