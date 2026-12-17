# 評価の調査メモ（Phase 0）

評価の仕組みを既存の基盤（`backend/cmd/eval`、`backend/internal/evaluate`、`data/eval/cases.yaml`）の拡張で作るための、調査結果と質問。
このフェーズではコードを変更していない。数字は DB `rag`（2026-11-29 時点）と README、コードから読み取った値で、出典を併記する。

配置について: 引き継ぎ文書は `evals/` と `internal/eval/` を新設する構成だったが、評価の基盤がすでに `data/eval/`・`backend/cmd/eval`・`backend/internal/evaluate` にあるため、そこへ足す。評価が2系統に分かれるのを避けるため。

## 1. 処理の流れ

`POST /api/propose`（`backend/internal/server/server.go`）

1. 入力を検証する（空はエラー、4000文字まで、ボディは 64KiB まで）
2. `Retriever.Search(requirements, k)`: 要件を Voyage で埋め込み、pgvector で上位 k 件を取る（k は `Server.K`、未設定なら 8）。SSE で `retrieved`（id・score・pillar・section・source）を流す
3. `Generator.Generate(requirements, hits)`: プロンプトを組み立て、Claude を JSON outputs で呼ぶ。`delta`（文字数だけ）を流す
4. `ParseProposal` で必須項目を検証し、`FilterCitations` で取得していない chunk_id を取り除く。SSE で `result`（Proposal）を流す

| 項目 | 場所 |
|---|---|
| 検索 | `retrieve.Retriever.Search(ctx, query, k) (Result, error)`（`retrieve/retrieve.go:47`）。`Result.Hits` は `[]store.Hit{ID, Score, Source, Pillar, Section, Content}` |
| 生成 | `generate.Generator.Generate(ctx, requirements, hits, onText) (Proposal, Usage, error)`（`generate/generate.go:74`）。`LLM` はインターフェース（`Stream`）なので fake に差し替えられる |
| HTTP を通さず呼べるか | 呼べる。`cmd/eval/main.go` がすでにそうしている |
| model | 環境変数 `CLAUDE_MODEL`（`config.LoadServer` で必須）。翻訳は `TRANSLATE_MODEL` |
| max_tokens | 生成は 16000 固定（`generate/anthropic.go`）、翻訳は 2000 固定。環境変数では変えられない |
| temperature | 指定なし（API の既定値） |
| 出力の形 | JSON outputs（`output_config.format`）で `proposalSchema` に適合する JSON。`mermaid` は文字列フィールド |
| 検索の閾値 | **なし**。類似度が低くても、常に上位 k 件を返す（`store.Search` は `ORDER BY embedding <=> $1 LIMIT $2` だけ） |

k の違いに注意: サーバーの既定は 8、`make evaluate` の `-k` の既定は 5。生成の評価は `-generate` を付けたときだけ走り、検索は最大の k で1回だけ行う。

### ID の扱い（expected_docs の代わり）
- `chunks.id` は BIGSERIAL の整数で、取り込みのたびに変わる。**テストケースには書けない。**
- 照合は `store.Hit.Section` の大文字小文字を無視した部分一致で行う（既存の `SectionRecall`）。`expect.sections` に BP ID（例: `REL10-BP01`）か見出しの一部を書く。
- Framework の Section は `REL09-BP03 Perform data backup automatically / Implementation guidance` のように BP の見出しが前に付く（`chunk.qualifySection`）。
- **Serverless Lens の Section は BP ID ではなく、図のキャプションや節名**（後述の「質問 1」）。

## 2. ナレッジベースの構成

DB `rag`（英語のみ、チャンク 512 トークン／重なり 64、見出しは埋め込まない既定）。

| 文書 | 区分 | チャンク数 | 割合 |
|---|---|---|---|
| framework | general | 418 | 20.4% |
| framework | reliability | 403 | 19.7% |
| framework | security | 321 | 15.7% |
| framework | operational-excellence | 227 | 11.1% |
| framework | cost-optimization | 213 | 10.4% |
| framework | performance-efficiency | 170 | 8.3% |
| framework | sustainability | 149 | 7.3% |
| serverless-lens | serverless-lens | 149 | 7.3% |

合計 2050。Framework 本体 1901（92.7%）、Serverless Lens 149（7.3%）。異なる見出しの数は Framework 1007、Lens 85。

## 3. 「上位の 43%」の測り方

- 出典: README の「recall が 0 のケースの調査」の節。
- 対象: recall が 0 だった4ケース（`ec-site-availability-cost` / `log-analytics-cost` / `data-lake-batch` / `startup-mvp`）の上位10件、計40枠。
- 結果: 40枠のうち17枠（43%）が `general` か `serverless-lens`。
- **偏りがある。** recall が 0 のケースだけを選んで数えている。全15ケースでは測っていない。
- 比較の目安: ナレッジ全体での general + serverless-lens の割合は 27.7%（418+149 / 2050）。上位ではおよそ 1.5 倍多く出ている。

## 4. 「精度を下げている」と判断した根拠

- **根拠は観察だけで、因果は検証していない。**
- 正解の物差しは `cases.yaml` の `expect.sections`（Framework の BP の見出し）。比べたのは、正解の順位が10位以内に入らないという事実と、上位を占める文書の観察。
- 外したり降格したりして recall が上がるか、という比較実験はしていない。
- 物差しの側の問題もありうる。期待値が Framework の BP に偏っていれば、Lens や general が上位に来ること自体が「外れ」と数えられる。それが実際に役に立たない文書なのかは、生成の目視確認をしないと分からない（バックログの1番）。
- 結論: 仮説の段階。検索の調整はベースラインを取ったあとに、eval 上の実験として行う。**Serverless Lens は cases.yaml の正解の元資料なので、除外も降格もしない。**

## 5. 埋め込みモデルと言語

- `voyage-4`、1024次元（`EMBED_MODEL`・`EMBED_DIM` の既定）。
- 日本語の質問で英語の文書を検索した結果（README、15ケース）

| 条件 | 見出し recall@3 / @5 / @10 | MRR |
|---|---|---|
| そのまま（baseline） | 0.189 / 0.228 / 0.294 | 0.404 |
| 英訳してから検索（3回平均） | 0.161 / 0.239 / 0.352 | 0.416 |

- 英訳で改善したのは recall@10 だけ（3回とも baseline を上回った）。@3・@5・MRR は揺れの範囲。
- recall が 0 の4ケースでは、14件の期待のうち10件で順位が上がり、4件は下がった。10位以内に入る期待は増えていない。
- 所見: **言語が主因だとは言えない。** ただし多言語の検索性能そのものを単独で測った実験はないので、「日本語の質問でも英語の文書をよく拾える」とまでは言えない。

## 6. Framework 本体（英語版）

- ナレッジに**残っている**（1901チャンク）。
- 外したのは Framework の**日本語版**（2024-11-06 版。英語の最新版と BP の番号・中身がずれていた）だけ。
- Serverless Lens（英語）は本文の Publication date が 2022-07-14（表紙の Copyright は 2026）。古さを理由に外したことはない。

## 7. 検索の調整案と実装コスト

ベースラインを取ったあとに、eval 上の実験として行う。ここでは実装しない。

| 案 | コスト | 備考 |
|---|---|---|
| 区分ごとの件数上限（上位 k 件のうち general / lens は n 件まで） | 小 | 多めに取ってから絞る。`retrieve` に閉じる |
| 同じ BP は上位 k 件で 1〜2 件まで | 小 | Section から BP ID を取ってまとめる。Lens の見出しには BP ID がないので Framework だけが対象 |
| 区分ごとの降格（スコアに係数を掛ける） | 小 | 係数の決め方が恣意的になる |
| リランキング（Voyage rerank か LLM） | 中 | API が1つ増える。呼び出しごとに費用がかかる |
| ハイブリッド検索（全文検索と組み合わせる） | 中〜大 | tsvector の migration と取り込み直し、スコアの融合が要る |
| 翻訳をサーバーにも適用する | 小 | PR#13 の部品を流用。`TRANSLATE_MODEL` が未設定なら無効にする形。効果は recall@10 だけ |

## 8. 範囲外の質問に、今のアプリがどう応答するか

コードを読んだだけで、実際には呼び出していない（課金されるため）。以下は**コードから読み取れる範囲**で、実際の応答は未確認。

- 検索に閾値がないので、範囲外の要件（ML 基盤、ハイブリッド構成など）でも、無関係なチャンクが上位 k 件そのまま渡る。
- システムプロンプトにあるのは「`<documents>` に基づいて書く」「根拠となるチャンクが無い主張は `chunk_ids` を空配列にする」「存在しない chunk_id は書かない」だけ。
- **「ナレッジに根拠がない」と利用者に伝える指示はない。** `concerns` と `questions` の欄はあるが、根拠不足を書くよう求める文はない。
- スキーマは `rationale` に最低件数がなく、`chunk_ids` は空配列を許す。つまり、根拠なしで書く経路は仕組み上ある。
- 仮説（未検証）: モデルは、手元の無関係なチャンクを根拠として引用するか、チャンクなしで一般知識から書くかのどちらかになる。どちらになるかは実行してみないと分からない。

## 9. 範囲外ケースの機械チェック案

### 引用 ID が取得したチャンクに含まれるか
- **既存の `DroppedIDs` で足りる。** `Generate` が `FilterCitations` で、取得していない chunk_id を取り除き、その一覧を `Usage.DroppedIDs` に入れる。`eval` はいま件数だけ記録している。
- 注意: 取り除いた後の Proposal には不正な ID が残らないので、あとから再検査できない。Phase 2 の `outputs.jsonl` に `DroppedIDs` の一覧そのものを保存する。
- 限界: 取得したがケースと無関係なチャンクを引用していても、この検査は通る。それは grounding の判定（judge と人手）の役目。

### 根拠不足を明示しているか（判定方法の案）
現状のプロンプトには、そう書く指示がないので、**今のアプリがやらないことは十分ありうる**。それ自体が測るべき結果。

| 案 | 内容 | 長所 | 短所 |
|---|---|---|---|
| A. 引用の少なさ | rationale のうち chunk_ids が空の割合、引用の総数 | 機械的で判定が一意 | 「根拠不足を述べたか」ではなく間接的 |
| B. 語句の検出 | concerns / questions / summary に「ナレッジに記載がない」「根拠が不足」などの語があるか | 機械的 | 語句のリストを先に決める必要がある。言い換えに弱い |
| C. judge の項目 | 範囲外ケースだけ「根拠がないことを明示したか」を judge が判定 | 言い換えに強い | 費用がかかり、judge のブレが入る |

おすすめは A と B を機械チェックにして、C は Phase 4 で範囲外ケースだけに足す形。B の語句リストは、最初の実行結果を見てから決める。
プロンプトを直す（根拠不足を明示させる）のは、現状を測ったあとの別の実験とする。「既存の挙動は変えない」ルールのため、評価の中では変えない。

## 10. Phase 1 で分かったこと

- `make extract-ra` で6シナリオを `data/eval/ra_scenarios.md` に抜き出せる（課金なし・LLM 不使用・`.gitignore` 対象）。見出しは原文のとおり `Streaming processing`（引き継ぎ文書の "Stream processing" ではない）。
- **Event-driven architectures だけ構造が違う。** Characteristics の節も、番号付きの図の説明もない。サービスは Reference architecture 節の本文から拾うが、導入文にだけ出る SQS / SNS は別枠にした。図に何が描かれているかは、PDF で確認するしかない。
- **図は画像なのでテキストに残っていない。** 「図に出てくるサービス」は図の説明の文から拾った名前で、図そのものではない。
- **Lens の見出しは2種類ある。** 図のキャプション（`Figure 1: Reference architecture for RESTful microservices` など）と、**番号付きの説明の1行目が見出しになったもの**（例: `9. An AWS Lambda function manages streaming data between DynamoDB and OpenSearch`、2チャンク）。後者は Mobile backend の図の説明 5〜9 を含むチャンクで、`Figure 4` の見出しの下（1チャンク）には入っていない。`expect.sections` を図のキャプションだけにすると、このチャンクが当たりに数えられない。`ra_scenarios.md` の「DB の見出し」には、両方を対応づけて出している。
- 番号付きの説明は、**10 番以降が `10.AWS IoT` のようにピリオドの後ろにスペースがない**（1〜9 番は `1. Text`）。最初の抽出はこれを取りこぼし、Alexa の 10〜14 番と Mobile の 10・11 番が欠けていた。TS の指摘で修正し、テストを足した（折り返し行の小数 `3.5 times` を項目と誤認しない条件つき）。実物の Lens でのテストは、`LENS_TXT=<パス> go test ./internal/evaluate/` で動く。
- `Reference architecture`（2チャンク）は、見出しだけではどのシナリオか分からない。`expect.sections` には書かない方がよい。
- `cases.yaml` の読み込みは厳密になった（未知のフィールド、ID の重複、不正な柱名・category はエラー）。既存の15ケースは変更なしで通る。`make evaluate` の数字も変わらない（見出し recall@3/5/10 = 0.189 / 0.228 / 0.294、MRR 0.404）。
- 書き方の見本は `cases.yaml` ではなく `cases.sample.yaml` に置いた。`cases.yaml` に足すと15ケースのベースラインが変わるため。RA ケースと範囲外ケースを `cases.yaml` に足す時点で、ベースラインは変わる（ケース数が変わるので、検索の数字は別枠で比べる）。

## 11. cases.yaml 作成の準備（2026-12-17）

- **照合に単語の境界を入れた。** `Phrase.Matches` は、言い換えの端が英数字のとき、その外側が英数字なら一致としない。`ASK` が `task` に当たらない。`S3バケット` のように日本語が続く場合は当たる。`must_not` にも同じ規則が効く。
- **別表を実装した。** `make evaluate` の最初の表は、category が空のケースだけを集計する。`ra` と `out_of_scope` は、その後ろに別の節として出る。ra・範囲外が無いときの出力は、これまでと同じ。
- **答えの漏れを検出する。** `-validate` は、requirements に must_include の語が書かれていたら警告する。
- **requirements は Claude が下書きし、TS が確認する。** 書き方のルール: AWS のサービス名・製品名を書かない（`Alexa` は題材なので可）／Lens の文を訳さない／規模や性能の条件は変えない／ペアは業界と情報量（詳しめ・ざっくり）を変える。
- **範囲外の題材は、ナレッジに語句が1件も出てこないものにした**（メインフレーム/COBOL、ブロックチェーン/台帳、衛星）。ML・ハイブリッド・Windows は Framework に数十件出るので、「範囲外」ではなく「記述が薄い」ケースになる。検索で上位6件を見て、3件とも無関係なことを確かめた（Voyage の埋め込みだけ、Claude の課金なし）。
  - 注意: `oos-3`（衛星）の上位は、ストリーム処理の一般論（Lens の Streaming processing、Kinesis）だった。衛星そのものの記述はないが、「受信してすぐ処理する」という部分には、部分的に使えるチャンクがある。「根拠不足を明示したか」の判定では、この点を考慮する（全体が根拠なしとは言い切れない）。
- **ベースラインを取り直した（同日の数字を比較に使う）。** 今回の `make evaluate K=3,5,10`: 見出し recall@3/5/10 = 0.189 / 0.228 / **0.317**、MRR **0.410〜0.411**、柱 recall@10 = 0.600。README（0.294、MRR 0.404、柱 0.567）と @10・MRR・柱@10 が合わない（@3・@5 は一致）。
  - recall の計算コードは変えていない（`Score` の差分は category の受け渡しだけ）。
  - 3回続けて実行しても MRR が 0.410 / 0.411 / 0.411 と揺れた。**検索が完全には決定的でない。** 原因は未特定（候補: HNSW の近似検索、Voyage 側の埋め込みの変化。README にも「HNSW では 11 位、10 位との差は 0.0001」の記述がある）。
  - 対応: Phase 2 以降の前後比較は、その日に同じ条件で取り直した数字どうしで比べる。README の数字とは比べない。
- **docker compose の罠。** worktree から `docker compose up` すると、プロジェクト名が worktree のディレクトリ名になり、**空の DB が新しく作られる**（元のデータは `aws-arch-rag_pgdata` ボリュームに残っている）。評価には、元のコンテナ `docker start aws-arch-rag-db-1` を使う。今回、誤って作った空のコンテナとボリュームは削除済み。

## 12. サーバーレスに向かない要件と、取り込みの見出しの取りこぼし（2026-12-17）

- **対比用の category `non_serverless` を足した。** レビュー（サブエージェント）で、RA の12件のうち10件に Lambda、9件に DynamoDB が入り、「いつもサーバーレスの定番を返す」出力が高い点を取る偏りが指摘された。その対策として、ナレッジ（Framework）に別の正解の根拠がある3件を足した（GPU のレンダリング PERF02-BP05、一定負荷の長期割引 FND06-BP06、中断を許すバッチの Spot COST07-BP01）。レポートでは別の節に出し、通常の平均には含めない。`-validate` の検証は ra と同じ（source が必須）。
  - 検索の順位（k=10、評価前の確認）: GPU は期待の見出しが3位、長期割引は7位、Spot は10位以内に無かった。期待値は検索結果に合わせない方針なので、このまま測る。
- **取り込みで、BP の見出しを大量に取りこぼしている（既存の不具合・未修正）。** 原文にある BP の ID 261個のうち、100個が DB の見出し（section の先頭）に現れない。取りこぼした BP の本文は、直前の BP の見出しの下に入っている。例: PERF02-BP05（GPU）の本文は `PERF02-BP04 ... / Implementation guidance` に、FND06-BP06（Savings Plans）の本文は `FND06-BP03 ... / Implementation guidance` に入っている。
  - 既存の15ケースの `expect.sections` には、取りこぼした BP は含まれていない（確認済み）。期待値を `make sections`（DB の見出し一覧）から選んだためと思われる（推測）。
  - 影響: 取りこぼした BP は、見出しでは検索結果に当たらない。また、直前の BP の見出しの下に別の BP の本文が混ざるので、生成の引用や評価の照合が不正確になる。
  - 今回の non_serverless の2件は、本文が実際に入っている見出しを `expect.sections` に書いた。取り込みを直したら、本来の BP ID に書き換える。
  - **→ 修正済み（2026-12-17、PR #17 `fix/bp-headings`）。** 長い見出し・2行に折り返した見出し・直後に本文が続く見出しを拾えていなかった。BP の ID で始まる行を専用の規則で判定し、261個すべてが見出しになった（チャンク 2050→2085）。DB `rag` は修正後のものに入れ替え、元は `rag_before_bpfix` に残した。上の2件の `expect.sections` は `PERF02-BP05` / `FND06-BP06` に書き換えた。
  - 修正後の通常15ケース: 見出し recall@3/5/10 = 0.172 / 0.194 / 0.300、MRR 0.398（修正前 0.189 / 0.228 / 0.317、0.411）。下がったのは誤った見出しによる見かけの当たりが消えたため（README に例）。以降の比較のベースラインはこの数字。
  - 以下は修正前に書いた記録。原因は未調査（ページ番号が後ろについた見出しや、2行に折り返した見出しの可能性。例: 原文 10137 行の `FND06-BP06 Build strategies for commitment discounts and volume-` は2行に折り返している）。

## 13. cases.yaml へ移した（2026-12-17）

- 下書き（`cases.ra.draft.yaml`）の18件を、既存の15ケースの後ろに足した。合計33件（通常15 / ra 12 / non_serverless 3 / out_of_scope 3）。下書きのファイルは削除した。
- 移す前に、独立したレビュー（サブエージェント）の指摘を反映した。要修正4件（ra-restful-2・ra-stream-2・ra-web-2・oos-3）と軽微5件（ra-restful-1・ra-stream-1・ra-event-2・oos-1・oos-2）。
- 検索評価の数字（`make evaluate K=3,5,10`、同日）

| グループ | ケース数 | 見出し recall@3 / @5 / @10 | MRR |
|---|---|---|---|
| 通常（既存） | 15 | 0.189 / 0.228 / 0.317 | 0.411 |
| ra | 12 | 0.500 / 0.667 / 0.667 | 0.340 |
| non_serverless | 3 | 0.333 / 0.333 / 0.667 | 0.159 |
| out_of_scope | 3 | -（対象外） | - |

  通常の15ケースの数字は、ケースを足す前と同じ（別表の集計が効いている）。

## 14. Phase 2 の実装（2026-12-17、`feat/eval-phase2`）

- `-run`: 各ケースを生成して `data/eval/runs/<日時>-<label>/outputs.jsonl` に1件ずつ書き足す（途中で止まってもそれまでの分は残る）。条件は同じ場所の `run.json`。同じ保存先に `outputs.jsonl` があれば上書きせずに止まる。`data/eval/runs/` は gitignore。
  - 1行の項目: case_id / category / config（rag・norag）/ repeat / 渡したチャンク（id・見出し・柱・スコア・**本文**）/ Proposal / エラー / モデル / 入出力トークン / レイテンシ / 除外した chunk_ids。
  - 本文も保存するのは、`chunks.id` が取り込みのたびに変わるため。judge や人手の確認を、DB の状態に依らずに outputs.jsonl だけで行える。
  - 生成の失敗は記録して続ける。検索の失敗は止める。
- `-norag`: rag に加えて、文書を渡さない生成も行う。違いは次だけで、ほかは rag と同じ（モデル・スキーマ・パース・`FilterCitations`）。
  - system プロンプトの「根拠の扱い」を「参照用の文書は渡されない。根拠は自分の知識で書く。chunk_ids は常に空配列」に置き換えた（`generate.noRAGSystemPrompt`）。
  - user プロンプトは `<requirements>` だけ（`<documents>` なし）。
  - スキーマは rag と同じ（chunk_ids の説明文に `<documents>` が出てくるが、構造をそろえることを優先した）。書かれた chunk_ids は実在しないので全部除外される。
  - 既定の経路（`Generate` と `systemPrompt`）は変えていない（テストで確認）。
- 生成に渡すチャンク数は `-gen-k`（既定 8 = サーバーの `defaultK`）。recall の `-k` とは別。
- `-repeat N`（既定 1）、`-limit N`、`-only id1,id2`。**プランの `-cases id1,id2` は、`-cases` が既に YAML のパスに使われているので `-only` にした。** `-limit` と `-only` は通常の `make evaluate` にも効く（指定しなければ従来どおり全件）。
- `-from-run <dir>`: 保存済みを読み、生成をせずに集計する（課金なし）。今は件数・トークン・費用だけ。機械チェックは Phase 3 で足す。
- 最後に設定ごとの件数・失敗・トークン・平均レイテンシ・費用と、1回あたりの平均から全件（絞り込み前のケース数 × repeat）の概算を出す。
- 単価（claude-api スキル、2026-11-03 時点、1M トークンあたり）: Opus 5.5 入力 $4 / 出力 $20、Sonnet 5.5 $2 / $10、Haiku 5.5 $0.10 / $0.50。`evaluate.Prices` に置いた。キャッシュやバッチは使っていないので割引は入れていない。
- 生成は `thinking` を指定していない。Opus 5.5 では省略すると adaptive thinking（effort の既定は medium）になり、思考のトークンも出力として課金される。本番と同じ条件なので、評価でも変えない。
- **judge の temperature 0 はできない。** Opus 5.5 と Sonnet 5.5 は temperature を指定すると 400 になる（スキルの表）。プラン 4 の「temperature 0」は外し、judge のばらつきは同じ入力を2回判定するなどで見る（Phase 4 で決める）。
- サブエージェントのレビュー（課金前）を受けて直したこと:
  - 記録に `requirements`（cases.yaml は今後も編集されるため）・`query`（`-translate` の訳文）・`stop_reason`・失敗時の `raw_text`・チャンクの `source` を足した。
  - `run.json` に `cases_path`・`git_sha`（未コミットの変更があれば `-dirty`）・`translate`・`embed_model`・`embed_dim` を足した。`outputs.jsonl` を作れてから `run.json` を書く（既存の実行の条件を上書きしない）。
  - 検索の失敗や Ctrl-C で止まっても、それまでの分の集計（費用）を出す。
  - `-gen-k 0`、負の `-limit`、`-only` の ID の重複、`-run` なしの `-norag` / `-repeat` / `-gen-k` / `-out`、`-from-run` と他の指定の併用、`-run` と `-generate` の併用はエラーにする。
  - `-translate` の翻訳のトークンは記録していないので、費用の集計に入らない。
- `-repeat` は rag と norag の両方に効く。ノイズの基準線（4-3）に要るのは rag の2回目だけなので、費用を抑えるなら rag だけの実行（`-norag` なし）を repeat 2 で別に回す。

## 15. `-limit 2` の実測と、全件の費用の概算（2026-12-17）

`make eval-run NORAG=1 LIMIT=2 LABEL=limit2`（Opus 5.5、先頭2ケース × rag / norag、4回）。4件とも成功（stop_reason は end_turn、除外した引用は0件）。実費 **$0.276**。

| 設定 | 1回あたり入力 / 出力トークン | 1回あたり費用 | 平均レイテンシ |
|---|---|---|---|
| rag | 4,839 / 2,676 | $0.073 | 26s |
| norag | 1,655 / 2,915 | $0.065 | 29s |

出力トークンには思考の分が入る（構成案の JSON 自体は 3,400〜4,600 文字）。norag は文書が無い分、出力（思考）が少し多い。

### 全件・全フェーズの概算（33ケース）

生成は実測から。judge（Phase 4）は未実装なので、次の仮定で見積もった（±30% 程度は外れうる。Phase 4 でも `-limit 2` で確かめる）。
- 4-1 絶対評価: 入力 ≈ 8k（要件・取得した文書・構成案・notes・must_include・採点基準）、出力 ≈ 1.5k（思考込み）→ Opus で 1回 $0.062
- 4-2 / 4-3 比較: 入力 ≈ 4.5k（要件・引用を除いた構成案2つ・基準）、出力 ≈ 1k → Opus で 1回 $0.038。順番を入れ替えて2回判定

| 項目 | 回数 | 概算 |
|---|---|---|
| 生成 rag | 33 | $2.40 |
| 生成 norag | 33 | $2.14 |
| 生成 rag の2回目（4-3 用） | 33 | $2.40 |
| 4-1 絶対評価（rag） | 33 | $2.05 |
| 4-2 ブラインド比較（rag vs norag） | 66 | $2.51 |
| 4-3 ノイズの基準線（rag1 vs rag2） | 66 | $2.51 |
| **合計** | | **約 $14.0** |

5ドルに収まらない。削り方とその概算:

| 案 | 内容 | 概算 |
|---|---|---|
| A | judge を Sonnet 5.5 にする（単価が半分） | 約 $10.5 |
| B | 比較（4-2・4-3）を RA ケース12件だけにする（norag と rag の2回目の生成も12件だけ） | 約 $7.9 |
| C | repeat を減らす（rag の2回目を作らず、4-3 をやめる） | 約 $9.1 |
| A+B | | 約 $6.0 |
| B+C（judge は Opus のまま） | | 約 $6.1 |
| A+B+C | | **約 $4.7** |

- 生成を Sonnet 5.5 に下げる案は、本番と条件が変わるので入れていない（質問3）。
- 実行済みの `limit2` の2ケース分は、全件の実行に流用せず、全件を新しく回す前提で計算した（流用すれば約 $0.3 減る）。

## 質問（推測で埋めていないもの）

1. ~~Lens のシナリオと見出しの対応~~ → **Phase 1 で対応づけた**（上の10節、`ra_scenarios.md`）。
   - **決定（2026-11-29）**: `category: ra` と `out_of_scope` のケースは、見出し recall の平均には含めず、別の表にする。通常の15ケースの数字を比べ続けられる。レポート（Phase 3・5）はこの方針で作る。
   - RA ケースの下書きは `data/eval/cases.ra.draft.yaml`（TS 作成、must_include は PDF の図と照合済み）。requirements を TS が書き終えたら `cases.yaml` に移す。それまで Phase 2 は始めない。
   - Mobile backend の Amazon Pinpoint は 2026-10-30 にサポート終了のため、正解（must_include）に含めない。出てきた場合は懸念として扱う（draft の notes）。
2. ~~範囲外ケースの判定~~ → **決定（2026-11-29）**: 案 A（引用の少なさ）と案 B（語句の検出）を機械チェックにし、案 C（judge）は Phase 4 で範囲外ケースだけに足す。B の語句リストは最初の実行結果を見てから決める。
3. **生成のモデル。** 本番は Opus。評価の生成を Sonnet に下げるか（本番も下げるか）は未決定。Phase 2 の費用の見積もりの後に決める。
4. **単価。** 費用の計算は、Phase 2 で claude-api スキルの最新の価格表を見て行う。ここには書かない。
5. ~~ブランチ~~ → **決定（2026-11-29）**: `main` から `feat/eval-phase0-notes` を切ってコミットする。
