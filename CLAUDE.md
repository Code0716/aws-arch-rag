# CLAUDE.md

要件テキストから AWS 構成案（Mermaid）・Well-Architected の根拠（引用付き）・懸念点を返す RAG デモ。Go（`backend/`）+ React（`frontend/`）+ PostgreSQL / pgvector。設計判断と評価結果は `README.md`、評価の調査メモは `data/eval/NOTES.md`。

**応答言語**: コード説明・レビュー・提案はすべて日本語で行う。

## コマンド

```bash
make test / make vet        # Go の単体テスト・静的解析（DB・API キー不要）
cd frontend && pnpm test && pnpm build   # フロントのテストと型チェック込みビルド
make up / make down         # DB の起動 + マイグレーション / 停止
make mock + make web        # キーも DB も使わず画面を確認
make ingest / make search Q="..."        # Voyage を使う
make evaluate               # 検索の評価（Voyage のみ）。GENERATE=1 / TRANSLATE=1 は Claude の課金あり
make eval-run LIMIT=2       # 生成の評価（Claude の課金あり）
make review-stats           # AI レビューゲートの記録を集計
```

評価の手順は `.claude/skills/rag-eval/SKILL.md`。

## 構成

```
backend/cmd/        ingest, search, sections, server, mock, eval
backend/internal/   chunk, ingest（取り込み） / embed, store, retrieve（検索） /
                    generate, translate（Claude 呼び出し） / server（API・SSE） /
                    evaluate（評価） / config, obs, mock
```

## 守ること

- `migrations/0001` の `vector(1024)` と `EMBED_DIM` を一致させる。
- モデル名はコードに直接書かず `.env` で指定する。
- テストで外部 API（Voyage / Claude）を実際に呼び出さない。
- `data/raw/` の AWS 文書は著作物なので commit しない。
- 評価の期待値（`cases.yaml`）を検索結果に合わせて変えない。
- 実測していない数字を README に書かない。

## ブランチと PR

- main から作業ブランチを切る。main へは PR 経由。
- CI が緑になってから **merge commit** でマージする（squash はスタックしたブランチを壊し、改善の過程も消える）。

## Claude Code のガードレール（`.claude/`）

- **review-gate**: レビュー済みの印が無い `git commit` / `gh pr create` をフックが拒否する。手順は `.claude/skills/review-gate/SKILL.md`。`mark` が権限判定で拒否される場合は、ユーザーが `!` 付きで実行する。
- **billing-guard**: Claude の課金が発生するコマンド（`make eval-run`、`GENERATE=1` / `TRANSLATE=1`、`/api/propose` への curl）は実行前に確認を出す。ブラウザ画面からの生成は検知できない。
- **postedit**: `.go` は goimports + `go vet`、`.ts` / `.tsx` は `tsc --noEmit` を編集直後に実行する。
- **deny / ask**: `.env` の読み取り・force push・main への push は不可（main をチェックアウト中は、タグや `--delete` を含むすべての push を拒否する）。フック・`settings.json`・workflow の編集、`git reset --hard`、`git clean` は毎回確認。
- どれも「うっかり」を防ぐもので、意図的な迂回は防げない。
