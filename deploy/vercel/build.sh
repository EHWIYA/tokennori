#!/usr/bin/env bash
# Vercel 업로드용 사본을 만든다. Go 래퍼는 함수 모듈 이름을 handler로 요구하므로
# 사본에서만 모듈 이름과 내부 import 접두사를 바꾼다. 원본 저장소는 그대로 둔다.
set -euo pipefail
out=${1:?usage: deploy/vercel/build.sh <out-dir>}
root=$(cd "$(dirname "$0")/../.." && pwd)
module=github.com/EHWIYA/tokennori
rm -rf "$out"
mkdir -p "$out"
cp "$root/go.mod" "$root/go.sum" "$out/"
cp -R "$root/deploy/vercel/api" "$root/deploy/vercel/vercel.json" "$out/"
cp -R "$root/internal" "$out/internal"
# 정적 파일은 public/에서만 제공한다(소스 파일이 정적 주소로 열리지 않게, 아이콘은 함수 없이 바로).
mkdir -p "$out/public"
cp "$root/deploy/vercel/public/"* "$out/public/"
for f in apple-touch-icon.png icon-192.png icon-512.png manifest.json badge.js; do
  cp "$root/internal/web/assets/$f" "$out/public/$f"
done
# 화면도 정적 파일이다(데이터만 /api/dashboard 함수). Vercel이 사이트 아이콘·미리보기를 찾을 수 있다.
sed 's#<html lang="ko">#<html lang="ko" data-cloud>#' "$root/internal/web/index.html" > "$out/public/index.html"
grep -q '<html lang="ko" data-cloud>' "$out/public/index.html" || { echo "클라우드 화면 표시를 넣지 못했어요" >&2; exit 1; }
find "$out" \( -name '*_test.go' -o -name '*.test.cjs' \) -delete
sed -i "s#^module $module\$#module handler#" "$out/go.mod"
grep -rl --include='*.go' "\"$module/" "$out" | xargs -r sed -i "s#\"$module/#\"handler/#g"
if grep -rq --include='*.go' "$module" "$out"; then
  echo "모듈 경로가 남았어요" >&2
  exit 1
fi
echo "$out"
