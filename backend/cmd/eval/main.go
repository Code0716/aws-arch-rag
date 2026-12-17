// eval は評価ケースに対する recall@k と、（-generate 指定時は）出力品質を測り、Markdown の表で出力する。
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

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
	doRun := flag.Bool("run", false, "各ケースを生成して outputs.jsonl に保存する（Claude の課金が発生する）")
	noRAG := flag.Bool("norag", false, "-run で、RAG なし（文書を渡さない）の生成も行う")
	repeat := flag.Int("repeat", 1, "-run で各ケースを生成する回数（ばらつきの基準線を取るときは 2）")
	genK := flag.Int("gen-k", 8, "-run で生成に渡すチャンク数（サーバーの既定と同じ 8）")
	outDir := flag.String("out", "", "-run の保存先（既定: ../data/eval/runs/<日時>-<label>）")
	fromRun := flag.String("from-run", "", "保存済みの実行ディレクトリを読み、生成をせずに集計する（課金なし）")
	limit := flag.Int("limit", 0, "先頭の N ケースだけ使う（0 は全件）")
	only := flag.String("only", "", "指定した ID のケースだけ使う（カンマ区切り）")
	flag.Parse()

	if *validate {
		return runValidate(*casesPath)
	}
	if *extractRA {
		return runExtractRA(*raSrc, *raOut)
	}
	if err := checkRunFlags(*doRun, *fromRun != "", *repeat, *genK); err != nil {
		return err
	}
	if *fromRun != "" {
		return runFromRun(*fromRun)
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
	allCases := len(cases)
	var ids []string
	if *only != "" {
		for _, id := range strings.Split(*only, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	if cases, err = evaluate.FilterCases(cases, ids, *limit); err != nil {
		return err
	}

	var cfg config.Config
	if *doGenerate || *doRun {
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
	if *doGenerate || *doRun {
		gen = &generate.Generator{LLM: generate.NewAnthropic(cfg.AnthropicAPIKey, cfg.ClaudeModel), Log: log}
	}
	if *doRun {
		dir := *outDir
		if dir == "" {
			dir = filepath.Join("../data/eval/runs", time.Now().Format("20060102-150405")+"-"+*label)
		}
		return runGenerate(ctx, os.Stdout, retriever, gen, cases, runOpts{
			Label: *label, Model: cfg.ClaudeModel, OutDir: dir, NoRAG: *noRAG,
			Repeat: *repeat, GenK: *genK, AllCases: allCases,
			CasesPath: *casesPath, GitSHA: gitSHA(), Translate: *doTranslate, TranslateModel: translateModel(*doTranslate, cfg),
			EmbedModel: cfg.EmbedModel, EmbedDim: cfg.EmbedDim,
		})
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

// checkRunFlags は、-run 用のフラグが -run なしで黙って無視されることと、
// -from-run が他の指定を黙って無視することを防ぐ。
func checkRunFlags(doRun, fromRun bool, repeat, genK int) error {
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if fromRun {
		for _, name := range []string{"run", "generate", "translate", "norag", "repeat", "gen-k", "out", "limit", "only"} {
			if set[name] {
				return fmt.Errorf("-from-run は -%s と一緒に指定できません（保存済みの集計だけを行う）", name)
			}
		}
		return nil
	}
	if !doRun {
		for _, name := range []string{"norag", "repeat", "gen-k", "out"} {
			if set[name] {
				return fmt.Errorf("-%s は -run と一緒に指定してください", name)
			}
		}
		return nil
	}
	if set["generate"] {
		return errors.New("-run と -generate は一緒に指定できません")
	}
	if repeat < 1 {
		return errors.New("-repeat は 1 以上で指定してください")
	}
	if genK < 1 {
		return errors.New("-gen-k は 1 以上で指定してください（0 だと文書なしのまま rag として課金される）")
	}
	return nil
}

// gitSHA は実行時のコミット。取れなければ空。未コミットの変更があれば末尾に -dirty を付ける。
func gitSHA() string {
	out, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	sha := strings.TrimSpace(string(out))
	if st, err := exec.Command("git", "status", "--porcelain").Output(); err == nil && len(bytes.TrimSpace(st)) > 0 {
		sha += "-dirty"
	}
	return sha
}

func translateModel(on bool, cfg config.Config) string {
	if !on {
		return ""
	}
	return cfg.TranslateModel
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
