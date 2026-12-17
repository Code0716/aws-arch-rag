package evaluate

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Code0716/aws-arch-rag/backend/internal/generate"
)

func TestOutputsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outputs.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []OutputRecord{
		{CaseID: "a", Config: ConfigRAG, Repeat: 1, Model: "claude-opus-5-5", InputTokens: 100, OutputTokens: 10,
			Retrieved: []RetrievedChunk{{ID: 7, Section: "REL05-BP03", Content: "本文"}},
			Proposal:  &generate.Proposal{Summary: "s", Mermaid: "flowchart LR"}},
		{CaseID: "a", Config: ConfigNoRAG, Repeat: 1, Error: "boom"},
	}
	for _, r := range want {
		if err := AppendOutput(f, r); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()

	got, err := ReadOutputs(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Retrieved[0].Content != "本文" || got[0].Proposal.Summary != "s" || got[1].Error != "boom" || got[1].Proposal != nil {
		t.Errorf("got = %+v", got)
	}
}

func TestCostAndTotals(t *testing.T) {
	// Opus 5.5: 入力 $4 / 出力 $20（1M トークンあたり）
	if usd, ok := Cost("claude-opus-5-5", 1_000_000, 100_000); !ok || math.Abs(usd-6) > 1e-9 {
		t.Errorf("Cost = %v, %v; want 6", usd, ok)
	}
	if _, ok := Cost("unknown-model", 1, 1); ok {
		t.Error("未知のモデルで ok=true")
	}
	recs := []OutputRecord{
		{Config: ConfigNoRAG, Model: "claude-opus-5-5", InputTokens: 500_000},
		{Config: ConfigRAG, Model: "claude-opus-5-5", InputTokens: 1_000_000, Error: "x"},
		{Config: ConfigRAG, Model: "other", OutputTokens: 10},
	}
	ts := Totals(recs)
	if len(ts) != 2 || ts[0].Config != ConfigRAG || ts[1].Config != ConfigNoRAG {
		t.Fatalf("順序 = %+v", ts)
	}
	if ts[0].Calls != 2 || ts[0].Errors != 1 || math.Abs(ts[0].USD-4) > 1e-9 || len(ts[0].UnknownModel) != 1 {
		t.Errorf("rag = %+v", ts[0])
	}
}

func TestWriteRunSummaryProjectsFullRun(t *testing.T) {
	recs := []OutputRecord{
		{Config: ConfigRAG, Model: "claude-opus-5-5", InputTokens: 10_000, OutputTokens: 2_000}, // $0.08
		{Config: ConfigRAG, Model: "claude-opus-5-5", InputTokens: 10_000, OutputTokens: 2_000},
	}
	var b bytes.Buffer
	WriteRunSummary(&b, recs, map[string]int{ConfigRAG: 33})
	out := b.String()
	for _, want := range []string{"$0.160", "| rag | 33 | $2.64 |", "$2.64**"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q が無い:\n%s", want, out)
		}
	}
}

func TestFilterCases(t *testing.T) {
	cs := []Case{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	got, err := FilterCases(cs, nil, 2)
	if err != nil || len(got) != 2 || got[1].ID != "b" {
		t.Errorf("limit: %v %v", got, err)
	}
	got, err = FilterCases(cs, []string{"c", "a"}, 0)
	if err != nil || len(got) != 2 || got[0].ID != "c" || got[1].ID != "a" {
		t.Errorf("ids: %v %v", got, err)
	}
	if _, err := FilterCases(cs, []string{"zzz"}, 0); err == nil {
		t.Error("存在しない ID でエラーにならない")
	}
	if _, err := FilterCases(cs, []string{"a", "a"}, 0); err == nil {
		t.Error("重複した ID でエラーにならない")
	}
	if _, err := FilterCases(cs, nil, -1); err == nil {
		t.Error("負の limit でエラーにならない")
	}
	if got, _ := FilterCases(cs, nil, 0); len(got) != 3 {
		t.Errorf("絞り込みなしで %d 件", len(got))
	}
}
