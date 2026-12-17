package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Code0716/aws-arch-rag/backend/internal/evaluate"
	"github.com/Code0716/aws-arch-rag/backend/internal/generate"
	"github.com/Code0716/aws-arch-rag/backend/internal/retrieve"
	"github.com/Code0716/aws-arch-rag/backend/internal/store"
)

type fakeSearch struct {
	calls  int
	failAt int // この回の検索で失敗する（0 なら失敗しない）
}

func (f *fakeSearch) Search(_ context.Context, q string, k int) (retrieve.Result, error) {
	f.calls++
	if f.calls == f.failAt {
		return retrieve.Result{}, errors.New("db down")
	}
	return retrieve.Result{Query: "translated: " + q, Hits: []store.Hit{{ID: 1, Source: "wellarchitected-framework.txt", Section: "REL05-BP03 x", Pillar: "reliability", Content: "本文", Score: 0.5}}}, nil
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

func newTestGen() *generate.Generator {
	return &generate.Generator{LLM: &fakeLLM{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

var testCases = []evaluate.Case{{ID: "a", Requirements: "r1"}, {ID: "b", Requirements: "r2", Category: evaluate.CategoryRA}}

func TestRunGenerateWritesOutputsForEachConfigAndRepeat(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	s := &fakeSearch{}
	var out bytes.Buffer
	err := runGenerate(context.Background(), &out, s, newTestGen(), testCases, runOpts{
		Label: "t", Model: "claude-opus-5-5", OutDir: dir, NoRAG: true, Repeat: 2, GenK: 8, AllCases: 33,
		GitSHA: "abc123", EmbedModel: "voyage-4", EmbedDim: 1024, CasesPath: "cases.yaml",
	})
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
	if first.Requirements != "r1" || first.Query != "translated: r1" || first.Retrieved[0].Source == "" || first.StopReason != "end_turn" || first.RawText != "" {
		t.Errorf("rag の記録の付帯情報 = %+v", first)
	}
	if second.Config != evaluate.ConfigNoRAG || second.Retrieved != nil || second.Error == "" || second.Proposal != nil || second.RawText != "not json" {
		t.Errorf("norag の記録（失敗）= %+v", second)
	}
	if recs[4].Repeat != 2 || recs[3].Category != evaluate.CategoryRA {
		t.Errorf("repeat / category = %+v / %+v", recs[4], recs[3])
	}
	var meta runMeta
	b, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &meta); err != nil || meta.GitSHA != "abc123" || meta.EmbedModel != "voyage-4" || len(meta.CaseIDs) != 2 || len(meta.Configs) != 2 {
		t.Errorf("run.json = %+v (%v)", meta, err)
	}
	if !strings.Contains(out.String(), "| rag | 4 | 0 |") || !strings.Contains(out.String(), "| norag | 4 | 1 |") {
		t.Errorf("集計:\n%s", out.String())
	}

	// 同じ保存先に2回目を書くと、outputs.jsonl も run.json も上書きせずに止まる
	if err := runGenerate(context.Background(), io.Discard, s, newTestGen(), testCases, runOpts{Label: "second", OutDir: dir, Repeat: 1, GenK: 8}); err == nil {
		t.Error("既存の outputs.jsonl を上書きした")
	}
	b2, _ := os.ReadFile(filepath.Join(dir, "run.json"))
	if !bytes.Equal(b, b2) {
		t.Error("run.json が上書きされた")
	}
}

func TestRunGenerateStopsOnSearchErrorButKeepsRecordsAndSummary(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	var out bytes.Buffer
	err := runGenerate(context.Background(), &out, &fakeSearch{failAt: 2}, newTestGen(), testCases, runOpts{
		Label: "t", OutDir: dir, Repeat: 1, GenK: 8, AllCases: 2,
	})
	if err == nil {
		t.Fatal("検索の失敗で止まらない")
	}
	recs, rerr := evaluate.ReadOutputs(filepath.Join(dir, "outputs.jsonl"))
	if rerr != nil || len(recs) != 1 || recs[0].CaseID != "a" {
		t.Errorf("止まる前の記録 = %+v (%v)", recs, rerr)
	}
	if !strings.Contains(out.String(), "途中で止まりました") || !strings.Contains(out.String(), "| rag | 1 |") {
		t.Errorf("止まったときの集計:\n%s", out.String())
	}
}
