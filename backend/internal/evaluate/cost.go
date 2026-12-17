package evaluate

import (
	"fmt"
	"io"
	"slices"
)

// Price は 1M トークンあたりの単価（USD）。
type Price struct{ Input, Output float64 }

// Prices は Anthropic API の標準単価（claude-api スキルの表、2026-11-03 時点）。
// キャッシュやバッチの割引は使っていないので入れていない。単価が変わったらここを直す。
// Haiku 5.5 はプロンプトが 100K トークン以下の単価（超えると $0.50 / $2.50）。今の RAG のプロンプトは届かない。
// -translate の翻訳のトークンは記録していないので、集計に入らない。
var Prices = map[string]Price{
	"claude-opus-5-5":   {Input: 4, Output: 20},
	"claude-sonnet-5-5": {Input: 2, Output: 10},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50},
}

// Cost は1回分の費用。単価が分からないモデルは ok=false。
func Cost(model string, in, out int) (usd float64, ok bool) {
	p, ok := Prices[model]
	if !ok {
		return 0, false
	}
	return (float64(in)*p.Input + float64(out)*p.Output) / 1e6, true
}

// RunTotals は設定ごとの件数・トークン数・費用の合計。
type RunTotals struct {
	Config       string
	Calls        int
	Errors       int
	InputTokens  int
	OutputTokens int
	USD          float64
	UnknownModel []string
	LatencyMS    int64
}

// Totals は記録を設定ごとに集計する（rag, norag の順）。
func Totals(records []OutputRecord) []RunTotals {
	by := map[string]*RunTotals{}
	var order []string
	for _, r := range records {
		t, ok := by[r.Config]
		if !ok {
			t = &RunTotals{Config: r.Config}
			by[r.Config] = t
			order = append(order, r.Config)
		}
		t.Calls++
		if r.Error != "" {
			t.Errors++
		}
		t.InputTokens += r.InputTokens
		t.OutputTokens += r.OutputTokens
		t.LatencyMS += r.LatencyMS
		if usd, ok := Cost(r.Model, r.InputTokens, r.OutputTokens); ok {
			t.USD += usd
		} else if r.Model != "" && !slices.Contains(t.UnknownModel, r.Model) {
			t.UnknownModel = append(t.UnknownModel, r.Model)
		}
	}
	slices.SortStableFunc(order, func(a, b string) int { return configRank(a) - configRank(b) })
	out := make([]RunTotals, len(order))
	for i, c := range order {
		out[i] = *by[c]
	}
	return out
}

func configRank(c string) int {
	switch c {
	case ConfigRAG:
		return 0
	case ConfigNoRAG:
		return 1
	}
	return 2
}

// WriteRunSummary は生成の件数・トークン・費用を表にする。
// fullCalls > 0 なら、1回あたりの平均費用から、全件を回した場合（fullCalls 回）の概算も出す。
func WriteRunSummary(w io.Writer, records []OutputRecord, fullCalls map[string]int) {
	fmt.Fprintln(w, "### 生成の件数・トークン・費用")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| 設定 | 回数 | 失敗 | 入力トークン | 出力トークン | 1回あたり入力 / 出力 | 平均レイテンシ | 費用 (USD) |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|")
	var total float64
	var unknown []string
	for _, t := range Totals(records) {
		avgIn, avgOut, avgMS := 0, 0, int64(0)
		if t.Calls > 0 {
			avgIn, avgOut, avgMS = t.InputTokens/t.Calls, t.OutputTokens/t.Calls, t.LatencyMS/int64(t.Calls)
		}
		fmt.Fprintf(w, "| %s | %d | %d | %d | %d | %d / %d | %.1fs | $%.3f |\n",
			t.Config, t.Calls, t.Errors, t.InputTokens, t.OutputTokens, avgIn, avgOut, float64(avgMS)/1000, t.USD)
		total += t.USD
		unknown = append(unknown, t.UnknownModel...)
	}
	fmt.Fprintf(w, "\n合計: **$%.3f**", total)
	if len(unknown) > 0 {
		fmt.Fprintf(w, "（単価が分からないモデルを除く: %v）", unknown)
	}
	fmt.Fprintln(w)

	if len(fullCalls) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "#### 全件を回した場合の概算（1回あたりの平均費用 × 回数）")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| 設定 | 回数 | 概算 (USD) |")
	fmt.Fprintln(w, "|---|---|---|")
	var est float64
	for _, t := range Totals(records) {
		n := fullCalls[t.Config]
		if n == 0 || t.Calls == 0 {
			continue
		}
		usd := t.USD / float64(t.Calls) * float64(n)
		est += usd
		fmt.Fprintf(w, "| %s | %d | $%.2f |\n", t.Config, n, usd)
	}
	fmt.Fprintf(w, "\n概算の合計（生成のみ。judge は含まない）: **$%.2f**\n", est)
}
