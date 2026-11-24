#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
unit_dir="$HOME/.config/systemd/user"
bin="$HOME/.local/bin/tokennori"
if [ "${1:-}" = "--uninstall" ]; then
    echo '타이머를 끄고 실행 파일과 단위 파일을 삭제합니다. DB는 남깁니다.'
    systemctl --user disable --now tokennori-collect.timer
    rm -f "$unit_dir/tokennori-collect.service" "$unit_dir/tokennori-collect.timer" "$bin"
    systemctl --user daemon-reload
    exit 0
fi
if [ "$#" -ne 0 ]; then echo '사용법: deploy/install.sh [--uninstall]' >&2; exit 1; fi
echo '실행 파일을 빌드·설치하고 사용자 타이머를 5분 간격으로 켭니다.'
mkdir -p "$(dirname "$bin")" "$unit_dir"
tmp_bin=$(mktemp "${bin}.XXXXXX")
trap 'rm -f "$tmp_bin"' EXIT HUP INT TERM
go_bin=${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}
"$go_bin" build -trimpath -ldflags '-s -w' -o "$tmp_bin" ./cmd/tokennori
chmod 0755 "$tmp_bin"
mv "$tmp_bin" "$bin"
cp deploy/systemd/tokennori-collect.service deploy/systemd/tokennori-collect.timer "$unit_dir/"
systemctl --user daemon-reload
systemctl --user enable --now tokennori-collect.timer
