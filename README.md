# aws-arch-rag

要件テキストから AWS 構成案（Mermaid）・Well-Architected Framework（WAF）の柱ごとの根拠（引用付き）・懸念点を返す RAG デモ。

ローカルの `docker compose` だけで動かせる RAG デモです。要件を入力すると、AWS 構成図・柱ごとの根拠（引用元へ辿れる）・懸念点がその場で返ってきます。

動くだけでなく、**検索精度を数値（recall@k）で測って改善できること**と、**運用を意識した作り（リクエスト単位のトークン数・レイテンシの構造化ログ）**も重視しています。

## ロードマップ

実装は Phase 1〜3 まで入っています。実際の Voyage / Claude の API キーでの通し動作確認が、まだ済んでいません。

- [x] Phase 1: 取り込みと検索（CLI）
- [x] Phase 2: 生成（Claude・JSON 出力・引用検証）と API（SSE）
- [x] Phase 3: UI（React）と評価 CLI（recall@k）。評価ケースは 15 件
- [ ] 実キーでの通し確認（取り込み → 検索 → 生成 → 画面）
- [ ] recall@k の実測と、チャンク分割などを変えた改善前後の比較
- [ ] デモ動画

## アーキテクチャ（Phase 1）

```mermaid
flowchart LR
    A[WAF PDF/テキスト<br/>data/raw] -->|make extract| B[txt]
    B --> C[ingest CLI<br/>見出し分割 + 重なり付き分割]
    C -->|未登録分のみ| D[Voyage AI<br/>embedding]
    D --> E[(PostgreSQL + pgvector<br/>HNSW / cosine)]
    F[要件テキスト] --> G[search CLI]
    G -->|query embedding| D
    G --> E
```

## 設計上の判断

| 判断 | 理由 |
|---|---|
| 埋め込みは `Embedder` インターフェースの背後（既定: Voyage `voyage-4`） | プロバイダ差し替え・テスト用 fake を容易にするため。次元数は `EMBED_DIM`（既定 1024。`voyage-4` 系は `output_dimension` に 1024 を指定できる）。旧モデルの `voyage-3.5` は無料枠の対象外で、`voyage-4` 系は各アカウント 2億トークンが無料のため切り替えた。モデルを変えるとベクトルの互換性が変わる可能性があるので、変更時は再取り込みする |
| pgvector + HNSW（cosine） | 別の検索基盤を増やさず、メタデータ（pillar）と同じ DB で完結。再構築不要で追加登録できる |
| 再実行しても重複しない（`source + section + content_hash` で一意） | 未登録チャンクだけ埋め込むので、再実行で API 課金が発生しない |
| トークン数は「4文字 ≒ 1トークン」の近似 | 依存を増やさず、チャンクサイズ比較（Phase 3）には十分 |
| 構成案は `output_config.format`（JSON outputs）で受け取る | 目的は「固定形の JSON を返させること」なので、ツール呼び出しではなく JSON outputs が合っている。応答テキストがスキーマ（`internal/generate/schema.go`。pillar は enum、Mermaid の書き方は `description`）に適合する JSON になり、前後に文章が付く・JSON が壊れる失敗が起きない。以前の「文字列から `{...}` を切り出す」処理は不要になった。当初は tool use（`submit_proposal`）を検討したが、現行モデル（既定の `claude-opus-5-5` など）は `tool_choice` の強制指定が 400 になり、`auto` では呼ばれる保証が無いため、JSON outputs を選んだ |
| 生成中の SSE `delta` は進み具合（文字数）だけを流す | tool use の断片は JSON の一部で、そのまま表示しても意味のある文章にならない。フロントは「生成中…（N文字）」を表示し、完成後の `result` で全体を描画する |
| ログは slog（JSON） | チャンク数・埋め込みトークン数・処理時間を機械可読で残す |

## セットアップ

前提: Docker、Go、`poppler`（`brew install poppler`、PDF のテキスト化に使用）、[Voyage AI](https://www.voyageai.com/) の API キー。

```bash
cp .env.example .env          # VOYAGE_API_KEY を設定

# 1. 文書を data/raw/ に置く（下記）。リポジトリには含めていません
# 2. PDF をテキスト化
make extract

# 3. Postgres(pgvector) 起動 + マイグレーション
make up

# 4. 取り込み（再実行しても重複しない）
make ingest

# 5. 検索
make search Q="月間10万PVのECサイト。商品画像のアップロードあり。可用性を重視、予算は抑えたい。"
```

### Docker で一括起動（デモ用）

DB・API・フロントをまとめて起動できます。Go や Node をインストールしなくても動きます（PDF のテキスト化 `make extract` だけはホストの poppler を使います）。

```bash
cp .env.example .env     # VOYAGE_API_KEY / ANTHROPIC_API_KEY を設定（CLAUDE_MODEL は例のまま可）
make extract             # data/raw の PDF を txt に
make demo                # = docker compose up -d --build
make demo-ingest         # data/raw の文書を取り込む（初回のみ。再実行しても重複しない）
open http://localhost:3000
```

| サービス | 役割 | ポート |
|---|---|---|
| `db` | PostgreSQL + pgvector | 5432 |
| `migrate` | マイグレーション（起動時に1回実行して終了） | - |
| `api` | Go の API サーバー | 8081（`API_PORT` で変更可。`make server` でホスト実行する場合は 8080） |
| `web` | フロント（nginx。`/api` を `api` へ中継） | 3000 |

- `.env` に `ANTHROPIC_API_KEY` / `CLAUDE_MODEL` が無いと `api` は起動時にエラーで終了します（`docker compose logs api` で確認）。
- 停止は `make down`。DB のデータは `pgdata` ボリュームに残ります。

### キー無しで画面だけ確認する（モック API）

API キーも DB も使わず、固定のデータを返すモック API で画面を確認できます。実際の検索・生成は行いません。

```bash
make mock    # 別ターミナルで。:8080 でモック API が起動（SSE の流れ方は本物と同じ）
make web     # http://localhost:5173
```

### PDF なしで試す（サンプル文書）

`data/sample/` に、6 本の柱それぞれの短い英文サンプルがあります。これは AWS の文書ではなく、一般的な設計の考え方をこのリポジトリ用にまとめたものです。PDF を用意せずに、取り込みから検索・生成までの流れを試せます（Voyage / Anthropic の API キーは必要です）。

```bash
make demo                  # DB・API・フロントを起動
make demo-ingest-sample    # サンプルを取り込む
open http://localhost:3000
```

実際の評価（recall@k など）は、サンプルではなく AWS 公式の文書で行ってください。

### API サーバー（Phase 2）

`.env` に `ANTHROPIC_API_KEY` と `CLAUDE_MODEL`（例: `claude-opus-5-5`）を設定して起動します。

```bash
make server

# SSE で retrieved → delta → result の順にイベントが流れる
# delta は進み具合のみ: data: {"chars": 48}（構成案の本体は最後の result で届く）
curl -N -X POST localhost:8080/api/propose \
  -H 'Content-Type: application/json' \
  -d '{"requirements":"月間10万PVのECサイト。商品画像のアップロードあり。可用性を重視、予算は抑えたい。"}'

# 引用元のチャンクを取得
curl localhost:8080/api/chunks/12
```

- LLM が返した `chunk_ids` のうち、検索で渡していないものは除外され、ログ（`dropped_chunk_ids`）に残ります。
- リクエストごとに、検索時間・LLM の入出力トークン数・レイテンシ・モデル名を slog（JSON）で出力します。

### 画面（Phase 3）

```bash
make server   # 別ターミナルで API を起動
make web      # http://localhost:5173
```

要件を入力すると、構成図（Mermaid。描画に失敗したらコードを表示）・柱ごとの根拠・懸念点・追加の質問が表示されます。根拠の `[12]` のような引用をクリックすると、元のチャンクが右側に表示されます。

### 評価

`data/eval/cases.yaml` の各ケース（要件と、上位 k 件に入ってほしい**見出し**・柱）に対して recall@k を計算し、Markdown の表で出力します。

```bash
make sections                                # 取り込み済みの見出しを柱ごとに一覧（cases.yaml の期待値を決める材料）
make evaluate LABEL=baseline                 # 検索のみ（Voyage の課金のみ）。k=5
make evaluate LABEL=baseline K=3,5,10        # 複数の k をまとめて出す
make evaluate LABEL=baseline GENERATE=1      # 出力品質も評価（Claude の課金あり。生成には最大の k の検索結果を使う）
```

#### 指標

| 指標 | 意味 |
|---|---|
| **見出し recall@k**（主） | 期待した見出し（`expect.sections`）のうち、上位 k 件の見出しに現れた割合。見出しは大文字小文字を無視した部分一致 |
| 見出し MRR | 期待した見出しのどれかが**最初に現れた順位**の逆数（現れなければ 0）の平均 |
| 柱 recall@k（参考） | 期待した柱（`expect.pillars`）のうち、上位 k 件に現れた割合 |

表は見出し recall を左、柱 recall を右に並べます。`sections` が空のケースは見出し recall・MRR の対象外（表では `-`、起動時に警告）です。

#### なぜ見出し単位にしたか

最初は期待値がほぼ柱単位でした。柱は6本しかないので、上位5件を取ればほとんどのケースでどれかの柱が当たり、recall@k が最初から 1.0 近くに張り付きます。これではチャンクサイズや k を変えても差が見えず、改善を測れません。そこで、「その要件ならこの見出しの内容が必要」という粒度（見出し）に変え、柱は参考指標に下げました。

期待値は**検索結果に合わせて書きません**（出てきた見出しを期待値にすると評価が必ず高く出るため）。人間の判断で決め、`make sections` の一覧から選びます。サンプル文書（`data/sample/`）は見出しが少ないので評価には使いません。

#### baseline（検索のみ）

条件: 埋め込み `voyage-4`（1024 次元）、Well-Architected Framework + Serverless Applications Lens（2050 チャンク、既定のチャンク設定）、評価ケース 15 件（各 3〜4 個の見出しを期待）、k=3,5,10。

| 指標 | k=3 | k=5 | k=10 |
|---|---|---|---|
| **見出し recall@k**（主） | 0.189 | **0.228** | 0.294 |
| 見出し MRR | 0.404 | | |
| 柱 recall@k（参考） | 0.500 | 0.533 | 0.567 |

- 見出し recall@5 は **0.228**。まだ大きく改善の余地があり、チャンクサイズ・k・検索方式を変えた効果を比べられる水準です。
- 柱 recall も、1 ケースで 2 本の柱を期待するため、実測では 0.5〜0.57 でした（「どれかの柱が当たる」割合ではなく、期待した柱のうち当たった割合）。柱は粒度が粗く、ケース間の差も出にくいため、主指標は見出しのままにしています。
- recall が 0 のケース（`ec-site-availability-cost`、`log-analytics-cost`、`data-lake-batch`、`startup-mvp`）は、要件が日本語で文書が英語であること、または期待した見出しと実際の内容のずれが原因として考えられます。原因はまだ調べていません（期待値は検索結果に合わせて変えません）。
- 生成の評価（`GENERATE=1`）は未実施です。

再現: `make evaluate LABEL=baseline-voyage-4 K=3,5,10`（取り込み後）。

#### 検索前に要件を英語に訳す（`TRANSLATE=1`）

要件は日本語で文書は英語なので、検索の前に要件を英語へ訳して埋め込む案を試しました。訳には `TRANSLATE_MODEL`（`claude-haiku-5-5`）を使います。期待値・DB・埋め込みは baseline と同じです（`make evaluate TRANSLATE=1 K=3,5,10`）。訳は実行ごとに揺れるので 3 回測り、平均を載せます。

| 指標 | baseline | 訳してから検索（3 回平均） | 3 回の範囲 |
|---|---|---|---|
| 見出し recall@3 | 0.189 | 0.161 | 0.139〜0.189 |
| 見出し recall@5 | 0.228 | 0.239 | 0.211〜0.261 |
| 見出し recall@10 | 0.294 | 0.352 | 0.333〜0.372 |
| 見出し MRR | 0.404 | 0.416 | 0.384〜0.433 |

- 差は小さく、recall@3・@5・MRR は 3 回の揺れの範囲に収まります。recall@10 だけは 3 回とも baseline を上回りました（+0.04〜+0.08）。ただし 15 ケースの平均なので、効果があるとまでは言えません。
- 日本語版 Framework を DB に足す案は、日本語版が 2024-11-06 の古い版で BP の番号・中身が英語版（最新）とずれる（期待値の ID 33 個のうち 9 個は番号が同じで別の BP、3 個は日本語版に無い）ため、採用しませんでした。製品の構成が古い BP を引用してしまいます。
- 初回に、訳ではなく前置き文が返るケースが 1 件（45 件中）ありました。入力を `<requirements>` タグで包む形に直し、その後の 3 回（45 件）では出ていません。

#### チャンクサイズと k

`make ingest` の `-max-tokens` / `-overlap` を変え、別 DB に取り込んで同じ 15 ケースで測りました（翻訳なし、`voyage-4`）。`-max-tokens` は 1 つの見出しの中身を分ける上限です。分割は見出し単位なので、上限を上げてもチャンク数は 1490 までしか減りません。

| チャンク（最大トークン / 重なり） | チャンク数 | 見出し recall@1 | @3 | @5 | @10 | @20 | MRR |
|---|---|---|---|---|---|---|---|
| 256 / 32 | 3362 | 0.083 | 0.172 | 0.189 | 0.317 | 0.489 | 0.435 |
| **512 / 64（既定）** | 2050 | 0.067 | 0.189 | 0.228 | 0.294 | 0.456 | 0.414 |
| 1024 / 128 | 1561 | 0.100 | 0.206 | 0.222 | 0.311 | 0.483 | 0.497 |
| 2048 / 256 | 1490 | 0.100 | 0.222 | 0.222 | 0.311 | 0.500 | 0.508 |

- 差は小さいです。期待した見出しは 15 ケース合計で約 55 個なので、1 個当たるかどうかで recall が 0.01〜0.02 動きます。recall@1〜@10 の差はほぼこの範囲です。
- 目立つのは MRR（最初に当たる順位）で、512 の 0.414 に対し 1024 以上は 0.50 前後でした。大きいチャンクのほうが、期待した見出しが上位に来やすい傾向です。
- 256 は recall@5 が最も低く（0.189）、細かく切る利点は見えませんでした。
- k は大きいほど recall が上がります（@20 で 0.46〜0.50）。ただし生成に渡すチャンクが増えるので、生成の入力トークンと引用の精度（`GENERATE=1`）とのトレードオフです。この評価では測っていません。
- 既定値は変えていません。1024 以上を採るかは、生成側の評価（入力トークン・引用の質）を見てから決めます。

#### recall が 0 のケースの調査

baseline で見出し recall@10 が 0 の 4 ケース（`ec-site-availability-cost`、`log-analytics-cost`、`data-lake-batch`、`startup-mvp`）を調べました。Claude は使わず、Voyage でクエリを埋め込むだけです。期待した見出しが、全 2050 チャンクの中で何位かを、インデックスを使わない全件走査で測りました。要件の英訳は人手です（日本語 / 英語の順位を併記）。`cases.yaml` は変えていません。

期待した見出しの最良順位（1 位が最良、10 位以内なら当たり）:

| ケース | 期待した見出し | 日本語 | 英訳 |
|---|---|---|---|
| ec-site-availability-cost | REL10-BP01 | 198 | 39 |
| | REL11-BP03 | 526 | 380 |
| | COST08-BP03 | 44 | 177 |
| | COST07-BP01 | 18 | 29 |
| log-analytics-cost | COST03-BP03 | **10** | **7** |
| | SEC07-BP04 | 77 | 91 |
| | SUS04-BP01 | 18 | 27 |
| data-lake-batch | Time-based supply aligning capacity to predictable demand | 1376 | 1069 |
| | SUS02-BP01 | 189 | 32 |
| | COST08-BP01 | 39 | 36 |
| | COST07-BP01 | 141 | 44 |
| startup-mvp | Evaluate cost when selecting services | 94 | 74 |
| | COST08-BP03 | 350 | 63 |
| | PERF02-BP04 | 52 | 21 |

わかったこと:

- **惜しいのは 1 件だけです。** `log-analytics-cost` の COST03-BP03（10 位、英訳で 7 位）。評価の HNSW 検索では 11 位で、10 位とのスコア差は 0.0001 程度の同点でした。残り 13 件の期待は 10 位に遠く届きません（最も近い COST07-BP01 でも 18 位）。
- **英訳の効果は一部だけです。** 14 件中 10 件で順位が上がり、4 件は下がりました。10 位以内に入る期待は増えていません（COST03-BP03 が 10 位から 7 位に上がっただけ）。言語が主因ではありません。
- **上位 10 件のうち 43%（4 ケース×10 枠＝40 枠中 17 枠）が、`general`（FND 章など）と `serverless-lens` でした。** 特に `startup-mvp` は 10 件中 5 件が Serverless Lens の導入文や図の説明（"Blue/green deployments"、"Alexa Skill" など）で、要件が抽象的なほど、どの文書にも当てはまる文が上位に来ます。
- **同じ BP の複数チャンクが上位を占めます。** `log-analytics-cost` では REL06-BP05 が 3 件、FND05-BP03 が 3 件で、10 枠のうち 6 枠が 2 つの BP でした。
- **埋め込みの対象は本文（`c.Content`）だけで、見出しは含まれません**（`backend/internal/ingest/ingest.go`）。短いチャンクほど文脈を失います。例: SUS02-BP03 の「purpose-built silicon」（Trainium などの箇条書き、416 文字）は ML の要件で 724 位でした。
- **期待値の置き方にも疑問が残ります。** `Time-based supply aligning capacity to predictable demand` は、見出しは時間ベースのスケーリングですが、チャンクの本文は起動テンプレートの話です（1069 位）。`carbon intensity of AWS Regions` は、本文が再生可能エネルギーの指標の説明で、ML の要件から遠く、1435 位でした。`Evaluate cost when selecting services` は節の導入文だけです。期待値は検索結果に合わせて変えない方針なので、見直すかはまだ決めていません。

次に試すこと:

1. 埋め込む文に見出しを足す（`見出し + 本文`）。短いチャンクの文脈不足への対策です。→ 試しましたが、効果ははっきりしませんでした（次の節）。
2. 同じ BP のチャンクを上位 k 件で 1〜2 件までにする。
3. `general` と `serverless-lens` を検索の対象から外す、または順位を下げる。
4. 上の 3 つで、期待値の見直しが必要かを切り分ける。

#### 見出しを埋め込みに足す（`-embed-heading`）

`make ingest` の取り込みに `-embed-heading` を足しました。埋め込む文を `見出し + 本文` にします（DB に保存する本文とハッシュは変わりません。既定はオフ）。既存の DB は重複がスキップされて再埋め込みされないので、新しい DB に取り込んで測りました（翻訳なし、`voyage-4`、k=1〜20）。

| 設定 | 見出し recall@1 | @3 | @5 | @10 | @20 | MRR |
|---|---|---|---|---|---|---|
| 512/64、本文のみ（既定） | 0.067 | 0.189 | 0.228 | 0.294 | 0.456 | 0.414 |
| 512/64、見出し + 本文 | 0.067 | 0.206 | 0.222 | 0.300 | 0.489 | 0.443 |
| 1024/128、本文のみ | 0.100 | 0.206 | 0.222 | 0.311 | 0.483 | 0.497 |
| 1024/128、見出し + 本文 | 0.083 | 0.206 | 0.206 | 0.278 | 0.533 | 0.496 |

- **効果ははっきりしません。** recall@1〜@10 は 1 ヒット分（0.01〜0.02）程度の上下で、増減が混ざっています。512 では @3 と @20、MRR がわずかに上がり、1024 では @5 と @10 が下がりました。
- **recall が 0 の 4 ケースの期待 14 件の順位**（512/64、日本語）は、8 件で上がり 6 件で下がりました（例: `startup-mvp` の "Evaluate cost when selecting services" は 94 位から 45 位、`log-analytics-cost` の SUS04-BP01 は 18 位から 10 位。`data-lake-batch` の SUS02-BP01 は 189 位から 245 位）。10 位以内に新しく入ったのは SUS04-BP01（10 位）だけです。
- 見出しを足しても、`general` と `serverless-lens` の混入や、同じ BP の複数チャンクが枠を占める問題は残っています。既定はオフのままにしました。


`GENERATE=1` では、次も確認します。

- JSON のパース失敗件数（`ErrParse`。応答が空・JSON として不正・必須項目の欠落など）
- JSON がスキーマどおりか（柱名の妥当性、必須項目）
- Mermaid の簡易構文チェック（先頭の宣言・括弧の対応・エッジの有無）。厳密な構文検証ではありません
- 存在しない引用 ID が返されていないか

JSON パース失敗件数の修正前後（`GENERATE=1`、同じ `cases.yaml`）:

| | パース失敗 |
|---|---|
| 修正前（プロンプトで JSON を指示。コミット `e02f33d`、`claude-opus-5-5`、15 ケース） | **0 / 15** |
| 修正後（`output_config.format`、`voyage-4`、k=5、15 ケース） | **0 / 15** |

生成の評価（`make evaluate LABEL=baseline-voyage-4-generate K=5 GENERATE=1`、`CLAUDE_MODEL=claude-opus-5-5`）の結果:

| 指標 | 値 |
|---|---|
| 生成成功 | 15 / 15 |
| JSON パース失敗 | 0 / 15 |
| JSON スキーマ適合 | 15 / 15 |
| Mermaid 簡易構文OK | 15 / 15 |
| 引用IDがすべて実在（除外0件） | 15 / 15 |

修正前（プロンプトだけの方式）でも、この 15 ケースでは JSON パース失敗は 0 件で、スキーマ適合・Mermaid・引用 ID も全件通りました。**この標本では、修正の前後で件数に差は出ていません**（どちらも 0 / 15）。

- 修正前のパーサは前置き文やコードフェンスを許容していたため、「パースできた」ことと「出力が JSON だけだった」ことは同じではありません（フェンス付きの出力がどれだけあったかは数えていません）。
- 15 ケース 1 回ずつの結果で、ばらつきは見ていません。
- `output_config.format` の利点は、この標本で測れた件数の改善ではなく、構造がスキーマで保証される点（モデルや入力が変わっても壊れた JSON が返らない）にあります。

チャンクサイズなどを変えた前後は、`ingest` を `-max-tokens` / `-overlap` 付きで再取り込みし、`LABEL` を変えて同じ表を並べて比較します。

#### ベストプラクティスの見出しの取りこぼしを修正（2026-12-17）

**取り込みで、BP の見出しの多くを取りこぼしていました。** Framework の原文にある BP の ID 261 個のうち、DB の見出しになっていたのは 161 個だけでした。取りこぼした 100 個の BP の本文は、直前の BP の見出しの下に入っていました。例: PERF02-BP05（GPU などのアクセラレータ）の本文が `PERF02-BP04 ... / Implementation guidance` に、REL04-BP01 の本文が `REL04-BP04 ... / Implementation guidance` に入っていました。

原因は、見出しの判定が「前後が空行で 60 文字以下」という汎用の規則だけだったことです。次の3種類を拾えていませんでした。

- 60 文字を超える見出し（例: `COST02-BP01 Implement granular resource tagging for workload cost allocation`）
- 2 行に折り返した見出し（例: `FND06-BP06 Build strategies for commitment discounts and volume-` / `based pricing`）
- 直後に空行を挟まず本文が続く見出し（例: `FND07-BP03 Establish centralized DNS management`）

行頭が BP の ID で始まる行を、専用の規則で見出しと判定するようにしました（`chunk.bpHeadingAt`）。ページ上部の柱（末尾にページ番号がある行）と、本文中の言及（行末が `,` などで終わる、2 つ目の ID を含む）は除きます。修正後は 261 個すべてが見出しになり、チャンクは 2050 → 2085 になりました。

同じ条件（k=3,5,10、15 ケース、検索のみ）での比較です。どちらも 2 回実行して同じ値でした。

| 指標 | 修正前 | 修正後 |
|---|---|---|
| 見出し recall@3 | 0.189 | 0.172 |
| 見出し recall@5 | 0.228 | 0.194 |
| 見出し recall@10 | 0.317 | 0.300 |
| 見出し MRR | 0.411 | 0.398 |

- **下がったのは、誤った見出しによる見かけの当たりが消えたためです。** 例: `mobile-push-notifications` の 2 位のチャンクは、修正前は `REL04-BP04`（期待値）の見出しが付いていて当たりと数えられていましたが、本文は REL04-BP01 のものでした。修正後は正しく REL04-BP01 になり、当たりではなくなりました。変わったのは 4 ケースです。
- 修正前の recall@10 は、この README の baseline の節（0.294）と合いません。同じ DB・同じコードでも、日によって上位 10 件が少し変わることがあります（原因は未特定）。前後の比較は、同じ日に取り直した数字どうしで行っています。
- 再取り込みでは見出しが変わるため、既存の DB にそのまま取り込むと、古い見出しのチャンクが重複して残ります。新しい DB に取り込んでください（今回は `rag_bpfix` に取り込んでから `rag` と入れ替え、元の DB は `rag_before_bpfix` として残しています）。

### 取り込む文書

AWS 公式ドキュメントの PDF を `data/raw/` に置きます（著作物のため再配布しません）。

| 文書 | URL |
|---|---|
| Well-Architected Framework（6本の柱すべてを含む） | https://docs.aws.amazon.com/pdfs/wellarchitected/latest/framework/wellarchitected-framework.pdf |
| Serverless Applications Lens | https://docs.aws.amazon.com/pdfs/wellarchitected/latest/serverless-applications-lens/wellarchitected-serverless-applications-lens.pdf |
| SaaS Lens（任意） | https://docs.aws.amazon.com/pdfs/wellarchitected/latest/saas-lens/wellarchitected-saas-lens.pdf |

- 柱は、ファイル名（`reliability-pillar.txt` のように柱名を含む場合）か、フレームワーク文書内の柱の章見出しから判定します。
- 英語版を使い、出力は日本語にします。

### 注意

- `migrations/0001` の `vector(1024)` と `EMBED_DIM` は一致させてください。不一致の場合 ingest は起動時にエラーになります。
- `make test` / `make vet` で単体テストと静的解析を実行できます（DB・API キー不要）。

## ログの例

ingest は完了時に以下の形式で JSON を出力します（数値は書式の例で、実測値ではありません。実測は Phase 1 の動作確認後に差し替えます）。

```json
{"level":"INFO","msg":"ingest done","files":3,"chunks_total":812,"chunks_new":812,"chunks_skipped":0,"embed_tokens":301234,"embed_calls":3,"duration_ms":18423}
```

## ライセンス

MIT
