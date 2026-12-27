#!/bin/bash
# Claude API の課金が発生するコマンドを、実行前にユーザー確認(ask)へ回す PreToolUse フック。
# Voyage だけを使う ingest / search / evaluate は止めない（voyage-4 系は無料枠内の想定）。
# 限界: ブラウザ画面からの生成、スクリプト内の呼び出し、空白を含む引用符内の書き方は検知できない。
input=$(cat)
[ -z "$input" ] && exit 0

REASON='Claude API の課金が発生します（生成1回 約 $0.07、全件の評価は数ドル以上）。件数と概算を確認してから承認してください。まず LIMIT=2 がおすすめです。'
ask() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"%s"}}\n' "$REASON"
  exit 0
}

# jq / perl が無い場合は入力全体をざっくり判定する（確認が増える側に倒す）
if ! command -v jq >/dev/null 2>&1 || ! command -v perl >/dev/null 2>&1; then
  printf '%s' "$input" | grep -Eq 'eval-run|GENERATE=|TRANSLATE=|cmd/eval|/api/propose' && ask
  exit 0
fi

cmd=$(printf '%s' "$input" | jq -r '.tool_input.command // empty' 2>/dev/null)
[ -z "$cmd" ] && exit 0

# コミットメッセージ等の文言に反応しないよう、heredoc 本体と引用符内を除く（review-gate と同じ前処理）。
# bash -c / eval のラッパーは引用符内が本体なので残す
SCAN_PL="$(dirname "$0")/review-gate-scan.pl"
# words モード: "-run" や "GENERATE=1" のような引用符付きの引数は残し、空白を含むメッセージは除く
scan=$(printf '%s\n' "$cmd" | perl "$SCAN_PL" words) || ask
# ラッパーの判定は引用符除去後の文字列で行う（メッセージ中の "bash -c" に反応しない）
if printf '%s' "$scan" | grep -Eq '(^|[;&|( ])(bash|sh|zsh)( +-[a-zA-Z]+)* +-[a-zA-Z]*c( |$)|(^|[;&|( ])eval( |$)'; then
  scan=$(printf '%s\n' "$cmd" | perl "$SCAN_PL" wrap) || ask
fi

# 区切り（; & | 改行）ごとに1コマンドとして判定する
segments=$(printf '%s\n' "$scan" | sed -E 's/[0-9]*>&[0-9-]+//g; s/&>/>/g' | tr ';&|' '\n\n\n')
has() { printf '%s\n' "$1" | grep -Eq -- "$2"; }
W='(^|[ (`])'    # 単語の始まり
E='([ )`<>]|$)'  # 単語の終わり（リダイレクトの直前も含む）

while IFS= read -r seg; do
  if has "$seg" "(^|[ (\`/])make${E}"; then
    has "$seg" "${W}eval-run${E}" && ask
    # GENERATE= は前置き・後置き・直前の export のどれでも効くので、コマンド全体で見る
    has "$seg" "${W}evaluate${E}" && has "$scan" '(GENERATE|TRANSLATE)=' && ask
  fi
  # go run ./cmd/eval、cd cmd/eval 後の go run .、ビルド済みバイナリ。go test -run は対象外
  if { has "$seg" "${W}go( +-C +[^ ]+)? +run${E}" && has "$scan" 'cmd/eval'; } || has "$seg" "(^|[ (\`/])bin/eval${E}|${W}\./eval${E}"; then
    has "$seg" ' --?(run|generate|translate)([= )`<>]|$)' && ask
  fi
  # URL は引用符で囲むことが多いので、/api/propose は元のコマンドで見る
  has "$seg" "(^|[ (\`/])curl${E}" && has "$cmd" '/api/propose' && ask
done <<< "$segments"
exit 0
