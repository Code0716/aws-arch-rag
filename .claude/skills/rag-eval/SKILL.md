---
name: rag-eval
description: aws-arch-rag の検索・生成の評価を実行し、変更前後を比較して README と NOTES に記録する。「評価して」「recall を測って」「改善前後を比べて」、またはチャンク分割・埋め込み・検索方式を変えた時に使う。
---

# rag-eval

指標の定義は `README.md` の「評価」、過去の調査と費用の実測は `data/eval/NOTES.md`。始める前に両方の該当節を読む。

## 費用
| コマンド | 課金 |
|---|---|
| `make validate-cases` / `make eval-from-run` / `make extract-ra` | なし |
| `make ingest` / `make search` / `make evaluate` | Voyage のみ（`voyage-4` 系は無料枠内の想定） |
| `make evaluate GENERATE=1` / `TRANSLATE=1`、`make eval-run` | **Claude の従量課金**（`billing-guard.sh` が確認を出す） |

## 検索の評価
1. `make up` で DB を起動し、`make validate-cases` で `cases.yaml` を検証する。
2. 変更前を測る: `make evaluate LABEL=<名前>-before K=3,5,10`。
3. 変更を入れる。取り込み方（分割・埋め込む文・モデル）を変える場合は、**新しい DB に取り込む**（同じ DB では重複がスキップされ、再埋め込みされない）。取り込みは必ず `make ingest` 系で行う（`go run` を直接使うと `.env` が読まれず Voyage が 401 になる）。
4. 変更後を同じ条件で測る: `make evaluate LABEL=<名前>-after K=3,5,10`。
5. 前後は**同じ日に取り直した数字どうし**で比べる（同じ DB・コードでも日によって上位が少し変わる）。

## 生成の評価（必要な時だけ）
1. 対象の件数・設定（rag / norag・repeat）と概算費用をユーザーに示し、実行してよいか確認する。
2. まず `make eval-run LIMIT=2 LABEL=<名前>`。出力される実費から全件を見積もる。
3. 全件はユーザーの承認後に実行する。
4. 集計のやり直しは `make eval-from-run RUN=../data/eval/runs/<dir>`（課金なし）。生成し直さない。

## 記録
- `README.md` の「評価」に、条件（モデル・チャンク数・k・日付）と表を追記する。
- 調査の経緯は `data/eval/NOTES.md` に追記する。
- 「言えること」と「言えないこと」を分けて書く。期待した見出しは 15 ケースで約 55 個なので、0.01〜0.02 の差は 1 ヒット分で誤差の範囲。
- 効果が無かった結果も消さずに残す。

## 守ること
- `data/eval/cases.yaml` の期待値を、検索結果に合わせて変えない（評価が必ず高く出る）。見直しが必要なら理由を示し、ユーザーが判断する。
- `data/raw/` の文書と `data/eval/ra_scenarios.md`・`data/eval/runs/` は commit しない。
