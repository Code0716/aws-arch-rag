#!/bin/bash
# 編集直後のチェックを行う PostToolUse フック（Edit / Write / MultiEdit）。
#   .go       : goimports（無ければ gofmt）で整形し、そのパッケージに go vet をかける
#   .ts / .tsx: frontend/ で型チェック（tsc --noEmit）
# 指摘があれば exit 2 で stderr を Claude に返す（ツール自体は実行済みで、取り消しはしない）。
# 必要な道具が無い環境や対象外のファイルでは何もせず終了する。
input=$(cat)
[ -z "$input" ] && exit 0

if command -v jq >/dev/null 2>&1; then
  file=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty' 2>/dev/null)
else
  # 最初に現れる "file_path" を取る（.* の貪欲マッチで Write の本文中の文字列を拾わない）
  file=$(printf '%s' "$input" | grep -oE '"file_path" *: *"([^"\\]|\\.)*"' | head -1 | sed -E 's/^"file_path" *: *"(.*)"$/\1/')
fi

case "$file" in
  *.go | *.ts | *.tsx) ;;
  *) exit 0 ;;
esac
[ -f "$file" ] || exit 0
# プロジェクト外のファイル（スクラッチや別リポジトリ）は対象外
proj=${CLAUDE_PROJECT_DIR:-$(git -C "$(dirname "$file")" rev-parse --show-toplevel 2>/dev/null)}
[ -n "$proj" ] || exit 0
proj=${proj%/}
[ "${file#"$proj"/}" = "$file" ] && exit 0

with_timeout() { if command -v timeout >/dev/null 2>&1; then timeout 90 "$@"; else "$@"; fi; }

# --- TypeScript ---
if [ "${file%.go}" = "$file" ]; then
  dir=$(dirname "$file")
  while [ "$dir" != "$proj" ] && [ "$dir" != / ] && [ ! -f "$dir/package.json" ]; do dir=$(dirname "$dir"); done
  [ "$(basename "$dir")" = frontend ] || exit 0
  # node_modules が無い worktree などでは何もしない
  [ -x "$dir/node_modules/.bin/tsc" ] || exit 0
  out=$(cd "$dir" && with_timeout node_modules/.bin/tsc --noEmit 2>&1)
  rc=$?
  # タイムアウトはコード起因ではないため報告しない
  [ "$rc" -eq 0 ] || [ "$rc" -eq 124 ] && exit 0
  { echo "型チェックの指摘（tsc --noEmit）:"; printf '%s\n' "$out" | head -30; } >&2
  exit 2
fi

# --- Go ---
command -v go >/dev/null 2>&1 || exit 0
PATH="$PATH:$(go env GOPATH 2>/dev/null)/bin"
problems=""
formatted=""

before=$(shasum -a 256 "$file" 2>/dev/null | cut -d' ' -f1)
if command -v goimports >/dev/null 2>&1; then
  # 自プロジェクトの import を別グループにする
  fmt_out=$(goimports -local github.com/Code0716/aws-arch-rag/backend -w "$file" 2>&1) || problems="goimports でエラー（構文エラーの可能性）:
$fmt_out"
else
  fmt_out=$(gofmt -w "$file" 2>&1) || problems="gofmt でエラー（構文エラーの可能性）:
$fmt_out"
fi
after=$(shasum -a 256 "$file" 2>/dev/null | cut -d' ' -f1)
[ "$before" != "$after" ] && formatted=1

# 構文エラー時は vet しても同じエラーが重なるだけなので省略する
if [ -z "$problems" ]; then
  vet_out=$(cd "$(dirname "$file")" && with_timeout go vet . 2>&1)
  vet_rc=$?
  if [ "$vet_rc" -ne 0 ] && [ "$vet_rc" -ne 124 ]; then
    problems="go vet の指摘（$(dirname "$file")）:
$(printf '%s\n' "$vet_out" | head -30)"
  fi
fi

if [ -n "$problems" ]; then
  {
    [ -n "$formatted" ] && echo "※ $file を整形しました。以降の Edit は再読込してから行ってください。"
    printf '%s\n' "$problems"
  } >&2
  exit 2
fi

if [ -n "$formatted" ] && command -v jq >/dev/null 2>&1; then
  jq -n --arg m "$file を goimports/gofmt で整形しました。以降の Edit は再読込してから行ってください。" \
    '{hookSpecificOutput: {hookEventName: "PostToolUse", additionalContext: $m}}'
fi
exit 0
