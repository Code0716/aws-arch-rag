package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Code0716/aws-arch-rag/backend/internal/evaluate"
	"github.com/Code0716/aws-arch-rag/backend/internal/generate"
	"github.com/Code0716/aws-arch-rag/backend/internal/retrieve"
)

// searcher は生成の評価で使う検索。テストでは fake に差し替える。
type searcher interface {
	Search(ctx context.Context, query string, k int) (retrieve.Result, error)
}

type runOpts struct {
	Label     string
	Model     string
	OutDir    string
	NoRAG     bool
	Repeat    int
	GenK      int
	AllCases  int // 絞り込む前のケース数（全件の費用の概算に使う）
	CasesPath string
	GitSHA    string
	// Translate は検索前に要件を英語に訳すか。TranslateModel はそのモデル
	Translate      bool
	TranslateModel string
	EmbedModel     string
	EmbedDim       int
}

// runMeta は run.json に書く、実行の条件。別の日の実行と並べるときに、条件が同じかを確かめる。
type runMeta struct {
	Label          string   `json:"label"`
	Model          string   `json:"model"`
	Configs        []string `json:"configs"`
	Repeat         int      `json:"repeat"`
	GenK           int      `json:"gen_k"`
	CasesPath      string   `json:"cases_path"`
	CaseIDs        []string `json:"case_ids"`
	GitSHA         string   `json:"git_sha"`
	Translate      bool     `json:"translate"`
	TranslateModel string   `json:"translate_model,omitempty"`
	EmbedModel     string   `json:"embed_model"`
	EmbedDim       int      `json:"embed_dim"`
	StartedAt      string   `json:"started_at"`
}

// runGenerate は各ケースを rag（と -norag なら norag）で生成し、outputs.jsonl に1件ずつ書き足す。
// 生成の失敗は記録して続ける。検索の失敗は止める（止まるときも、それまでの分の集計は w に出す）。
func runGenerate(ctx context.Context, w io.Writer, s searcher, gen *generate.Generator, cases []evaluate.Case, o runOpts) (err error) {
	configs := []string{evaluate.ConfigRAG}
	if o.NoRAG {
		configs = append(configs, evaluate.ConfigNoRAG)
	}
	if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
		return err
	}
	// 前の実行を上書きしないよう、outputs.jsonl が既にあれば run.json も書かずに止める
	outPath := filepath.Join(o.OutDir, "outputs.jsonl")
	f, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("outputs.jsonl を作れません（既にある場合は -out を変える）: %w", err)
	}
	defer f.Close()
	meta := runMeta{Label: o.Label, Model: o.Model, Configs: configs, Repeat: o.Repeat, GenK: o.GenK,
		CasesPath: o.CasesPath, GitSHA: o.GitSHA, Translate: o.Translate, TranslateModel: o.TranslateModel,
		EmbedModel: o.EmbedModel, EmbedDim: o.EmbedDim, StartedAt: time.Now().Format(time.RFC3339)}
	for _, c := range cases {
		meta.CaseIDs = append(meta.CaseIDs, c.ID)
	}
	mb, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(o.OutDir, "run.json"), append(mb, '\n'), 0o644); err != nil {
		return err
	}

	var records []evaluate.OutputRecord
	defer func() {
		fmt.Fprintf(w, "## 生成: %s\n\n保存先: `%s`\n\n", o.Label, outPath)
		if err != nil {
			fmt.Fprintf(w, "**途中で止まりました**（%v）。ここまでの %d 件の集計です。\n\n", err, len(records))
		}
		full := map[string]int{}
		for _, cfg := range configs {
			full[cfg] = o.AllCases * o.Repeat
		}
		evaluate.WriteRunSummary(w, records, full)
	}()
	total := o.Repeat * len(cases) * len(configs)
	n := 0
	for rep := 1; rep <= o.Repeat; rep++ {
		for _, c := range cases {
			for _, cfg := range configs {
				n++
				rec := evaluate.OutputRecord{CaseID: c.ID, Category: c.Category, Config: cfg, Repeat: rep, Requirements: c.Requirements}
				var p generate.Proposal
				var usage generate.Usage
				var genErr error
				if cfg == evaluate.ConfigRAG {
					res, err := s.Search(ctx, c.Requirements, o.GenK)
					if err != nil {
						return fmt.Errorf("case %s: %w", c.ID, err)
					}
					rec.Retrieved = evaluate.ToRetrieved(res.Hits)
					if res.Query != c.Requirements {
						rec.Query = res.Query
					}
					p, usage, genErr = gen.Generate(ctx, c.Requirements, res.Hits, nil)
				} else {
					p, usage, genErr = gen.GenerateNoRAG(ctx, c.Requirements, nil)
				}
				rec.Model = usage.Model
				if rec.Model == "" {
					rec.Model = o.Model
				}
				rec.InputTokens, rec.OutputTokens = usage.InputTokens, usage.OutputTokens
				rec.LatencyMS = usage.LLMDuration.Milliseconds()
				rec.DroppedIDs = usage.DroppedIDs
				rec.StopReason = usage.StopReason
				if genErr != nil {
					rec.Error = genErr.Error()
					rec.RawText = usage.RawText
				} else {
					rec.Proposal = &p
				}
				if err := evaluate.AppendOutput(f, rec); err != nil {
					return err
				}
				records = append(records, rec)
				status := "ok"
				if rec.Error != "" {
					status = "error: " + rec.Error
				}
				fmt.Fprintf(os.Stderr, "[%d/%d] %s %s #%d in=%d out=%d %.1fs %s\n",
					n, total, c.ID, cfg, rep, rec.InputTokens, rec.OutputTokens, float64(rec.LatencyMS)/1000, status)
			}
		}
	}
	return nil
}

// runFromRun は保存済みの outputs.jsonl を読み、生成をせずに集計だけ出す（課金なし）。
func runFromRun(dir string) error {
	records, err := evaluate.ReadOutputs(filepath.Join(dir, "outputs.jsonl"))
	if err != nil {
		return err
	}
	fmt.Printf("## 保存済みの生成: `%s`（%d 件）\n\n", dir, len(records))
	evaluate.WriteRunSummary(os.Stdout, records, nil)
	return nil
}
