---
name: review-gate
description: git commit / gh pr create の前に必ず通すAIレビューゲート。コミット・PR作成の依頼時、またはフックが「AIレビュー未実施」で拒否した時に使う。
---

# review-gate

`.claude/hooks/review-gate.sh`（PreToolUse、`.claude/settings.json` で登録）が、レビュー済みの印が無い `git commit` / `gh pr create` を拒否する。この skill は印を付けるまでの手順。印は `.git/review-gate/` に置かれ、コミット対象外。

## コミット前
1. 変更を `git add`（**commit と同一コマンドに連結しない**）。`-a` を使う場合も可。
2. `Skill` で `code-review` を呼ぶ（既定 `medium`。対象はステージ済みdiff）。
3. `important` 指摘は修正する。修正したら再度 `git add` し、2 に戻って再レビュー（diffが変わると印は無効）。
4. 未解決の important が無ければ、レビュー結果の件数を付けて印を付ける:
   `bash "$(git rev-parse --show-toplevel)"/.claude/hooks/review-gate.sh mark commit --findings 3 --important 1 --fixed 2 --dismissed 1 --rounds 2`（`git commit -a` 時は `commit-all`）
   - 件数は 2〜3 の全ラウンドの合計。`--findings` 指摘総数 / `--important` うち important / `--fixed` 修正した数 / `--dismissed` 見送った数（誤検知・nit 見送り等）/ `--rounds` レビュー実行回数
   - `--fixed` + `--dismissed` は `--findings` と一致させる（未対応の指摘を残したままでは印を付けられない）。指摘ゼロなら `--findings 0`
5. 通常どおり `git commit` を実行。

## PR作成前
1. 全コミット済みであること。`Skill` で `code-review` をブランチ全体（base との差分）に対して実行。
2. 指摘解消後、コミット前と同じ要領で件数を付けて `bash "$(git rev-parse --show-toplevel)"/.claude/hooks/review-gate.sh mark pr --findings N ...` → `gh pr create`。

## レビュー記録
- `mark` のたびに `.git/review-gate/log.jsonl` に1行追記される（日時・種別・diff の規模・指摘件数）。印と同じくコミット対象外
- 集計は `make review-stats`（`since=YYYY-MM-DD` で期間指定）。採用率（修正数 / 指摘数）・見送り率・平均ラウンド数などを出す

## 注意
- 件数の指定を省略しても印は付くが、記録が件数なしになり集計に入らない。省略しない。
- `mark` の種別は実際のコミット形式と一致させる（`git commit -a` → `commit-all`、それ以外 → `commit`）。不一致だとハッシュが合わず拒否される。
- `git commit <path>` / `--only(-o)` / `--include(-i)` は対象diffが特定できないため使わない（`-o`/`-i` 系は拒否、index が空で未ステージ変更がある場合の path 指定も拒否。index に別の変更がある状態での path 指定は検知できない）。必ず `git add` してから素の `git commit`。
- `gh pr create --base <b>` を使う場合は `PR_BASE=<b> bash "$(git rev-parse --show-toplevel)"/.claude/hooks/review-gate.sh mark pr`（レビューも `origin/<b>` との差分に対して行う）。
- commit と `gh pr create` を `&&` で連結しない（拒否される）。
- base 解決に失敗して PR が拒否されたら `git fetch origin` してから再実行。

## このゲートの限界（ソフトゲート）
- 目的は「Claude がレビューを忘れること」の防止で、意図的な迂回の完全防止ではない。コマンド文字列を正規表現で解釈するため、`{ git commit; }`・`git "commit"`・サブシェル内 cd・同一コマンド内の複数 commit などの特殊な書き方は検知できない/先頭だけ判定になる場合がある。
- 判定するのは実行前の diff。同じコマンド内でファイルを書き換えてから `git commit -a` する書き方は、書き換え後の内容を検査できない。変更と commit は別のコマンドにする。
- 二重引用符内の `$(...)` は、入れ子の括弧があると中身を検出できない。
- heredoc の本体は判定しない。`bash <<EOF` で渡したコマンドは、このゲートも `billing-guard.sh` も検知できない。
- 印は diff の内容だけで決まる。コミットが1つのブランチでは、commit 用の印で `gh pr create` も通る。PR 前のレビューは手順として行う。
- `billing-guard.sh` は、前の呼び出しで `cd backend/cmd/eval` した後の `go run .` を検知できない。
- 印は `mark` を呼んだ事実しか証明しない（レビュー実行までは検証しない）。件数も自己申告で、レビュー出力との突合はしていない。
- 印は期限なしで `.git/review-gate/` に残る。溜まったら手で削除してよい。
- `cd`/`-C` 先が git リポジトリでないと拒否される。cd と commit は別コマンドに分ける。`git commit` / `gh pr create` より後ろの `cd` は無視される。
- `cd` 先に使える変数は `$HOME` / `${HOME}` / `$PWD` / `${PWD}` / `~` のみ。それ以外の変数やコマンド置換を含む `cd` は拒否される。
- 同一コマンドに複数の `git commit` / `gh pr create`（main 上 push 判定では複数の `git push`）がある場合、最初の1つだけを基準にディレクトリを解決する（連結しない）。`eval "cd X && git commit"` の cd も解決できない。
- 引数付きのラッパー（`timeout 60` / `nice -n 5` / `sudo -u root` / `env -i` / `env -C dir`）経由や、`/bin/bash -c`・`bash --norc -c`・`bash -o pipefail -c` のようなシェル起動の中の `git commit` は検出できない。単一引用符内の `$HOME` もシェルとは違い展開される。
- jq / perl が無い環境では、コマンドに単語としての `git` / `gh` を含む場合だけ拒否し、それ以外は素通しになる。

## 禁止事項
- レビューを実行せず、または指摘が残ったまま `mark` しない。
- 印ファイル（`.git/review-gate/`）を手で作らない。
- ゲートを迂回するコマンド分割・別経路でのコミットをしない。迂回が必要ならユーザーに確認する。
