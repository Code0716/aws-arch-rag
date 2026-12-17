package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/Code0716/aws-arch-rag/backend/internal/evaluate"
	"github.com/Code0716/aws-arch-rag/backend/internal/generate"
	"github.com/Code0716/aws-arch-rag/backend/internal/retrieve"
	"github.com/Code0716/aws-arch-rag/backend/internal/store"
)

type fakeSearch struct{ calls int }

func (f *fakeSearch) Search(_ context.Context, q string, k int) (retrieve.Result, error) {
	f.calls++
	return retrieve.Result{Query: q, Hits: []store.Hit{{ID: 1, Section: "REL05-BP03 x", Pillar: "reliability", Content: "本文", Score: 0.5}}}, nil
}

type fakeLLM struct{ n int }

func (f *fakeLLM) Stream(_ context.Context, system, user string, _ func(string)) (generate.LLMResult, error) {
	f.n++
	if f.n == 2 { // 2回目は壊れた出力（失敗しても続けることを確かめる）
		return generate.LLMResult{Text: "not json", InputTokens: 5, OutputTokens: 1, Model: "claude-opus-5-5", StopReason: "end_turn"}, nil
	}
	return generate.LLMResult{
		Text:        `{"summary":"s","components":[],"mermaid":"flowchart LR\nA-->B","rationale":[{"pillar":"reliability","text":"t","chunk_ids":[1]}],"concerns":[],"questions":[]}`,
		InputTokens: 1000, OutputTokens: 200, Model: "claude-opus-5-5", StopReason: "end_turn",
	}, nil
}

func TestRunGenerateWritesOutputsForEachConfigAndRepeat(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	s := &fakeSearch{}
	gen := &generate.Generator{LLM: &fakeLLM{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	cases := []evaluate.Case{{ID: "a", Requirements: "r1"}, {ID: "b", Requirements: "r2", Category: evaluate.CategoryRA}}

	stdout := os.Stdout
	os.Stdout, _ = os.Open(os.DevNull)
	err := runGenerate(context.Background(), s, gen, cases, runOpts{
		Label: "t", Model: "claude-opus-5-5", OutDir: dir, NoRAG: true, Repeat: 2, GenK: 8, AllCases: 33,
	})
	os.Stdout = stdout
	if err != nil {
		t.Fatal(err)
	}

	recs, err := evaluate.ReadOutputs(filepath.Join(dir, "outputs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 8 { // 2ケース × 2設定 × 2回
		t.Fatalf("件数 = %d, want 8", len(recs))
	}
	if s.calls != 4 { // 検索は rag のときだけ
		t.Errorf("検索の回数 = %d, want 4", s.calls)
	}
	first, second := recs[0], recs[1]
	if first.Config != evaluate.ConfigRAG || len(first.Retrieved) != 1 || first.Proposal == nil || first.Proposal.Rationale[0].ChunkIDs[0] != 1 {
		t.Errorf("rag の記録 = %+v", first)
	}
	if second.Config != evaluate.ConfigNoRAG || second.Retrieved != nil || second.Error == "" || second.Proposal != nil {
		t.Errorf("norag の記録（失敗）= %+v", second)
	}
	if recs[4].Repeat != 2 || recs[3].Category != evaluate.CategoryRA {
		t.Errorf("repeat / category = %+v / %+v", recs[4], recs[3])
	}
	if _, err := os.Stat(filepath.Join(dir, "run.json")); err != nil {
		t.Error(err)
	}

	// 同じ保存先に2回目を書くと、上書きせずに止まる
	if err := runGenerate(context.Background(), s, gen, cases, runOpts{OutDir: dir, Repeat: 1, GenK: 8}); err == nil {
		t.Error("既存の outputs.jsonl を上書きした")
	}
}
