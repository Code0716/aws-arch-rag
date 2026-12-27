-include .env
export

K ?= 5

.PHONY: eval-run eval-from-run up down demo demo-ingest demo-ingest-sample mock extract ingest search sections server web evaluate validate-cases extract-ra test vet review-stats

# PDF なしで試す: data/sample の短いサンプル文書（自作）を取り込む。Voyage の API キーは必要
demo-ingest-sample:
	docker compose run --rm --build ingest -dir /data/sample

# API キー・DB なしで画面を確認する（固定データを返すモック API、:8080）。別ターミナルで make web
mock:
	cd backend && go run ./cmd/mock

# DB + API + フロントを docker compose で一括起動（http://localhost:3000）
demo:
	docker compose up -d --build

# data/raw の文書を compose 上で取り込む（make demo の後に実行）
demo-ingest:
	docker compose run --rm --build ingest

up:
	docker compose up -d --wait db
	docker compose run --rm migrate

down:
	docker compose down

# data/raw/*.pdfをpdftotextでテキスト化する（brew install poppler）
extract:
	@for f in data/raw/*.pdf; do \
		[ -e "$$f" ] || { echo "data/raw に PDF がありません"; exit 1; }; \
		echo "extract: $$f"; \
		pdftotext -layout "$$f" "$${f%.pdf}.txt"; \
	done

ingest:
	cd backend && go run ./cmd/ingest -dir ../data/raw

# 使い方: make search Q="要件テキスト" [K=5]
search:
	@test -n "$(Q)" || { echo 'Q="要件テキスト" を指定してください'; exit 1; }
	cd backend && go run ./cmd/search -k $(K) "$(Q)"

# 取り込み済みの見出し（section）を柱ごとに一覧表示する。評価ケースの期待値を決めるときに使う
sections:
	cd backend && go run ./cmd/sections

# API サーバー（要 ANTHROPIC_API_KEY / CLAUDE_MODEL）
server:
	cd backend && go run ./cmd/server

# フロント開発サーバー（:5173、/api は :8080 へ中継）
web:
	cd frontend && pnpm install && pnpm dev

# 検索評価（recall@k）。LABEL は改善前後の比較用。GENERATE=1 で出力品質も評価（Claude の課金あり）
# TRANSLATE=1 で検索前に要件を英語に訳す（TRANSLATE_MODEL を使う。Claude の課金あり）
evaluate:
	cd backend && go run ./cmd/eval -k $(K) -label "$(or $(LABEL),baseline)" $(if $(GENERATE),-generate) $(if $(TRANSLATE),-translate)

# 各ケースを生成して data/eval/runs/<日時>-<LABEL>/outputs.jsonl に保存する。Claude の課金が発生する。
# 使い方: make eval-run [NORAG=1] [REPEAT=2] [LIMIT=2] [ONLY=id1,id2] [LABEL=...]
eval-run:
	cd backend && go run ./cmd/eval -run -label "$(or $(LABEL),baseline)" $(if $(NORAG),-norag) $(if $(REPEAT),-repeat $(REPEAT)) $(if $(LIMIT),-limit $(LIMIT)) $(if $(ONLY),-only $(ONLY))

# 保存済みの実行を読み、生成をせずに集計する。課金なし。使い方: make eval-from-run RUN=../data/eval/runs/<dir>
eval-from-run:
	cd backend && go run ./cmd/eval -from-run $(RUN)

# 評価ケース（data/eval/cases.yaml）の形式を検証する。課金なし。DB に接続できれば expect.sections の実在も確かめる。
# CASES=../data/eval/cases.sample.yaml のように、別のファイルも指定できる
validate-cases:
	cd backend && go run ./cmd/eval -validate $(if $(CASES),-cases $(CASES))

# Serverless Lens のリファレンスアーキテクチャ6シナリオを data/eval/ra_scenarios.md に抜き出す。課金なし。
# 入力は data/raw の Lens のテキスト（make extract で作る）。RA_SRC=... で別のファイルも指定できる
extract-ra:
	cd backend && go run ./cmd/eval -extract-ra $(if $(RA_SRC),-ra-src $(RA_SRC))

vet:
	cd backend && go vet ./...

test:
	cd backend && go test ./...

# AI レビューゲートの記録を集計する。使い方: make review-stats [since=YYYY-MM-DD]
review-stats:
	@bash .claude/hooks/review-gate.sh stats $(since)
