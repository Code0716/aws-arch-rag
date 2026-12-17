package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/Code0716/aws-arch-rag/backend/internal/evaluate"
	"github.com/Code0716/aws-arch-rag/backend/internal/store"
)

// openStoreIfAvailable は DATABASE_URL があれば DB に接続して、見出しの一覧を返す。
// -validate と -extract-ra は DB が無くても動くので、接続できない場合は理由を返して続行する（課金は発生しない）。
func openStoreIfAvailable(ctx context.Context) (sections []store.SectionCount, skipReason string) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return nil, "DATABASE_URL が未設定のため、DB の見出しとの照合を省きました"
	}
	st, err := store.New(ctx, url)
	if err != nil {
		return nil, fmt.Sprintf("DB に接続できないため、見出しとの照合を省きました: %v", err)
	}
	defer st.Close()
	sections, err = st.Sections(ctx)
	if err != nil {
		return nil, fmt.Sprintf("DB の見出しを読めないため、見出しとの照合を省きました: %v", err)
	}
	return sections, ""
}

// runValidate は cases.yaml の形式を検証し、DB に接続できれば expect.sections が実在する見出しに一致するかも確かめる。
// 形式のエラーは終了コード 1、見出しの不一致は警告（終了コード 0）。
func runValidate(casesPath string) error {
	cases, warnings, err := evaluate.LoadCases(casesPath)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, c := range cases {
		counts[c.Category]++
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	sections, skip := openStoreIfAvailable(ctx)
	if skip != "" {
		warnings = append(warnings, skip)
	} else {
		warnings = append(warnings, unmatchedSections(cases, sections)...)
	}

	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	fmt.Printf("OK: %s: %d ケース（通常 %d / ra %d / non_serverless %d / out_of_scope %d）、警告 %d 件\n",
		casesPath, len(cases), counts[evaluate.CategoryDefault], counts[evaluate.CategoryRA],
		counts[evaluate.CategoryNonServerless], counts[evaluate.CategoryOutOfScope], len(warnings))
	return nil
}

// unmatchedSections は、expect.sections のうち、DB のどの見出しにも部分一致しないものを警告にする。
func unmatchedSections(cases []evaluate.Case, sections []store.SectionCount) []string {
	var out []string
	for _, c := range cases {
		for _, want := range c.Expect.Sections {
			found := false
			for _, s := range sections {
				if strings.Contains(strings.ToLower(s.Section), strings.ToLower(want)) {
					found = true
					break
				}
			}
			if !found {
				out = append(out, fmt.Sprintf("case %q: expect.sections %q はどの見出しにも部分一致しません", c.ID, want))
			}
		}
	}
	return out
}

// runExtractRA は Lens のテキストから6シナリオの材料を抜き出して、Markdown に書く。
func runExtractRA(src, dst string) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("Lens のテキストを読めません（make extract で PDF をテキスト化してください）: %w", err)
	}
	scenarios, err := evaluate.ExtractRA(string(raw))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	sections, skip := openStoreIfAvailable(ctx)
	if skip != "" {
		fmt.Fprintln(os.Stderr, "warning:", skip)
	} else {
		sections = lensOnly(sections)
	}

	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	evaluate.WriteRAMarkdown(f, scenarios, src, sections)
	fmt.Printf("OK: %d シナリオを %s に書きました\n", len(scenarios), dst)
	return nil
}

func lensOnly(sections []store.SectionCount) []store.SectionCount {
	out := []store.SectionCount{}
	for _, s := range sections {
		if s.Pillar == "serverless-lens" {
			out = append(out, s)
		}
	}
	return out
}
