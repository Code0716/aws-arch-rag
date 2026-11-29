// eval は評価ケースに対する recall@k と、（-generate 指定時は）出力品質を測り、Markdown の表で出力する。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"

	"github.com/Code0716/aws-arch-rag/backend/internal/config"
	"github.com/Code0716/aws-arch-rag/backend/internal/embed"
	"github.com/Code0716/aws-arch-rag/backend/internal/evaluate"
	"github.com/Code0716/aws-arch-rag/backend/internal/generate"
	"github.com/Code0716/aws-arch-rag/backend/internal/obs"
	"github.com/Code0716/aws-arch-rag/backend/internal/retrieve"
	"github.com/Code0716/aws-arch-rag/backend/internal/store"
	"github.com/Code0716/aws-arch-rag/backend/internal/translate"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	casesPath := flag.String("cases", "../data/eval/cases.yaml", "評価ケースの YAML")
	kFlag := flag.String("k", "5", "recall@k の k。カンマ区切りで複数指定できる（例: 3,5,10）")
	label := flag.String("label", "baseline", "この実行のラベル（例: chunk512-overlap64）。改善前後の比較用")
	doGenerate := flag.Bool("generate", false, "生成も実行して出力品質を評価する（Claude の課金が発生する）")
	doTranslate := flag.Bool("translate", false, "検索前に要件を英語に訳す（TRANSLATE_MODEL を使う。Claude の課金が発生する）")
	validate := flag.Bool("validate", false, "cases.yaml の形式を検証して終わる（課金なし。DB に接続できれば見出しの実在も確かめる）")
	extractRA := flag.Bool("extract-ra", false, "Serverless Lens のリファレンスアーキテクチャ6シナリオを抜き出して Markdown に書いて終わる（課金なし）")
	raSrc := flag.String("ra-src", "../data/raw/wellarchitected-serverless-applications-lens.txt", "-extract-ra の入力（Lens のテキスト）")
	raOut := flag.String("ra-out", "../data/eval/ra_scenarios.md", "-extract-ra の出力")
	flag.Parse()

	if *validate {
		return runValidate(*casesPath)
	}
	if *extractRA {
		return runExtractRA(*raSrc, *raOut)
	}

	ks, err := parseKs(*kFlag)
	if err != nil {
		return err
	}
	maxK := ks[len(ks)-1]

	cases, warnings, err := evaluate.LoadCases(*casesPath)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}

	var cfg config.Config
	if *doGenerate {
		cfg, err = config.LoadServer()
	} else {
		cfg, err = config.Load()
	}
	if err != nil {
		return err
	}
	if *doTranslate && (cfg.AnthropicAPIKey == "" || cfg.TranslateModel == "") {
		return errors.New("-translate には ANTHROPIC_API_KEY と TRANSLATE_MODEL が必要です（例: TRANSLATE_MODEL=claude-haiku-5-5）")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()

	log := obs.NewLogger()
	retriever := &retrieve.Retriever{
		Embed: embed.NewVoyage(cfg.VoyageAPIKey, cfg.EmbedModel, cfg.EmbedDim),
		Store: st,
		Log:   log,
	}
	if *doTranslate {
		retriever.Translate = translate.NewAnthropic(cfg.AnthropicAPIKey, cfg.TranslateModel)
	}
	var gen *generate.Generator
	if *doGenerate {
		gen = &generate.Generator{LLM: generate.NewAnthropic(cfg.AnthropicAPIKey, cfg.ClaudeModel), Log: log}
	}

	results := make([]evaluate.CaseResult, 0, len(cases))
	for _, c := range cases {
		// 検索は最大の k で1回だけ行い、各 k は上位から切り出して採点する
		res, err := retriever.Search(ctx, c.Requirements, maxK)
		if err != nil {
			return fmt.Errorf("case %s: %w", c.ID, err)
		}
		if *doTranslate {
			// 訳文は採点に使わないが、変な訳が無いかをあとで目で確かめるために残す
			fmt.Fprintf(os.Stderr, "translated %s: %s\n", c.ID, res.Query)
		}
		r := evaluate.Score(c, res.Hits, ks)

		if gen != nil {
			r.Generated = true
			p, usage, err := gen.Generate(ctx, c.Requirements, res.Hits, nil)
			if err != nil {
				r.GenerateError = err.Error()
				r.ParseFailed = errors.Is(err, generate.ErrParse)
			} else {
				r.SchemaProblems = evaluate.CheckSchema(p)
				r.MermaidProblems = evaluate.CheckMermaid(p.Mermaid)
				r.DroppedIDs = len(usage.DroppedIDs)
			}
		}
		results = append(results, r)
	}

	evaluate.WriteMarkdown(os.Stdout, *label, ks, results)
	return nil
}

// parseKs は "3,5,10" を昇順・重複なしの []int にする。
func parseKs(s string) ([]int, error) {
	var ks []int
	for _, part := range strings.Split(s, ",") {
		k, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || k <= 0 {
			return nil, fmt.Errorf("-k は正の整数のカンマ区切りで指定してください: %q", s)
		}
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return slices.Compact(ks), nil
}
