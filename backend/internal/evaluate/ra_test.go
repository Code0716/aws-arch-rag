package evaluate

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Code0716/aws-arch-rag/backend/internal/store"
)

// 6シナリオ分の最小のテキスト。最初のシナリオだけ、実物と同じ癖（ページ跨ぎ・合字・目次・Configuration notes）を入れる。
func fakeLens() string {
	var b strings.Builder
	b.WriteString("Table of Contents\nScenarios ........................................ 9\n   RESTful microservices ......... 9\n\n")
	b.WriteString("Scenarios\nIn this section, we cover six scenarios.\n\nKey scenarios\n• RESTful microservices\n• Alexa skills\n\n")
	b.WriteString(`RESTful microservices
Build a service. Use Amazon SQS for queues.

Characteristics
• You want a secure framework that is simple to replicate and has high
  resiliency.
RESTful microservices                                  9
Serverless Applications Lens                           AWS Well-Architected Framework
• You want to log utilization.

Reference architecture
Figure 1: Reference architecture for RESTful microservices
1. Customers call HTTP APIs.
2. Amazon API Gateway hosts requests and the
   Lambda function handles them
Reference architecture                                 10
Serverless Applications Lens                           AWS Well-Architected Framework

   after the page break, using Amazon DynamoDB too.
3. AWS Lambda runs the logic,
   3.5 times faster than before.
10.AWS IoT allows devices to connect, and
   keeps them in sync.
11.Amazon Pinpoint sends messages.

Conﬁguration notes
• Use Amazon CloudWatch Logs here, which is not in the diagram.
`)
	for _, name := range RAScenarioNames[1:] {
		b.WriteString("\n" + name + "\nIntro of " + name + ".\n\nReference architecture\nFigure 9: Reference architecture for " + name + "\n")
	}
	b.WriteString("\nOperational excellence pillar\nOther chapter with Amazon Nothing.\n")
	return b.String()
}

func TestExtractRA(t *testing.T) {
	got, err := ExtractRA(fakeLens())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(RAScenarioNames) {
		t.Fatalf("シナリオ数 = %d, want %d", len(got), len(RAScenarioNames))
	}
	for i, name := range RAScenarioNames {
		if got[i].Name != name {
			t.Errorf("got[%d].Name = %q, want %q", i, got[i].Name, name)
		}
	}
	rest := got[0]

	t.Run("Characteristics はページ跨ぎと折り返しをつないで1項目にする", func(t *testing.T) {
		want := []string{
			"You want a secure framework that is simple to replicate and has high resiliency.",
			"You want to log utilization.",
		}
		if !slices.Equal(rest.Characteristics, want) {
			t.Errorf("Characteristics = %q", rest.Characteristics)
		}
	})
	t.Run("番号付きの説明はページ跨ぎの途中の空行で切れない", func(t *testing.T) {
		if len(rest.Steps) != 5 {
			t.Fatalf("Steps = %q", rest.Steps)
		}
		if !strings.Contains(rest.Steps[1], "after the page break, using Amazon DynamoDB too.") {
			t.Errorf("項目2が途中で切れた: %q", rest.Steps[1])
		}
	})
	t.Run("10 番以降のピリオドの後ろにスペースがない項目も拾う", func(t *testing.T) {
		if !strings.HasPrefix(rest.Steps[3], "10.AWS IoT allows devices to connect, and keeps them in sync.") {
			t.Errorf("10番が拾えていない（または続きの行が欠けた）: %q", rest.Steps)
		}
		if !strings.HasPrefix(rest.Steps[4], "11.Amazon Pinpoint") {
			t.Errorf("11番が拾えていない: %q", rest.Steps)
		}
		if !slices.Contains(serviceNames(rest.Services), "AWS IoT") {
			t.Errorf("AWS IoT がサービスに入っていない: %v", serviceNames(rest.Services))
		}
	})
	t.Run("折り返し行の小数（3.5 times）を新しい項目と誤認しない", func(t *testing.T) {
		if !strings.Contains(rest.Steps[2], "3.5 times faster than before.") {
			t.Errorf("項目3の続きの行が別項目になった: %q", rest.Steps)
		}
	})
	t.Run("ページの見出し・ページ番号の行は混ざらない", func(t *testing.T) {
		all := strings.Join(rest.Steps, "\n") + rest.Intro + strings.Join(rest.Characteristics, "\n")
		if strings.Contains(all, "AWS Well-Architected Framework") || strings.Contains(all, "RESTful microservices   ") {
			t.Errorf("ページの見出し・番号が混ざった: %q", all)
		}
	})
	t.Run("サービスは番号付きの説明だけから拾い、Configuration notes 以降は含めない", func(t *testing.T) {
		names := serviceNames(rest.Services)
		for _, want := range []string{"Amazon API Gateway", "Amazon DynamoDB", "AWS Lambda"} {
			if !slices.Contains(names, want) {
				t.Errorf("%q が拾えていない: %v", want, names)
			}
		}
		if slices.Contains(names, "Amazon CloudWatch Logs") {
			t.Errorf("Configuration notes のサービスが混ざった: %v", names)
		}
	})
	t.Run("導入文だけに出るサービスは別枠に出す", func(t *testing.T) {
		names := serviceNames(rest.IntroServices)
		if !slices.Contains(names, "Amazon SQS") {
			t.Errorf("IntroServices = %v", names)
		}
	})
	t.Run("図のキャプションを拾う", func(t *testing.T) {
		if !slices.Equal(rest.Figures, []string{"Figure 1: Reference architecture for RESTful microservices"}) {
			t.Errorf("Figures = %q", rest.Figures)
		}
	})
	t.Run("番号付きの説明が無いシナリオは、節の本文からサービスを拾う", func(t *testing.T) {
		last := got[len(got)-1]
		if len(last.Steps) != 0 || !strings.Contains(last.ServicesFrom, "本文") {
			t.Errorf("Steps=%q ServicesFrom=%q", last.Steps, last.ServicesFrom)
		}
	})
}

func TestExtractRAMissingHeading(t *testing.T) {
	if _, err := ExtractRA("Scenarios\nRESTful microservices\nonly one\n"); err == nil {
		t.Fatal("見出しが足りなければエラーになるはず")
	}
}

func TestMatchLensSections(t *testing.T) {
	s := RAScenario{
		Figures: []string{"Figure 4: Reference architecture for a mobile backend"},
		Steps:   []string{"9. An AWS Lambda function manages streaming data between DynamoDB and OpenSearch Service, allowing customers"},
	}
	sections := []store.SectionCount{
		{Section: "Figure 4: Reference architecture for a mobile backend", Chunks: 1},
		{Section: "9. An AWS Lambda function manages streaming data between DynamoDB and OpenSearch", Chunks: 2},
		{Section: "Figure 5: Reference architecture for stream processing", Chunks: 3},
		{Section: "Reference architecture", Chunks: 2},
	}
	got := matchLensSections(s, sections)
	if len(got) != 2 || got[0].Chunks != 1 || got[1].Chunks != 2 {
		t.Errorf("matchLensSections = %v", got)
	}
}

// 実物の Lens が手元にあるときだけ、6シナリオがすべて取れて、番号付きの説明が最後の番号まで揃うことを確かめる。
// 別の場所にあるときは LENS_TXT でパスを指定する。
func TestExtractRARealLens(t *testing.T) {
	path := os.Getenv("LENS_TXT")
	if path == "" {
		path = "../../../data/raw/wellarchitected-serverless-applications-lens.txt"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skip("Lens のテキストが無いのでスキップ（make extract で作る。別の場所なら LENS_TXT で指定）")
	}
	got, err := ExtractRA(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	// 原文の図の説明の最後の番号。10 番以降を取りこぼすと、この数に届かない
	wantSteps := map[string]int{"RESTful microservices": 4, "Alexa skills": 14, "Mobile backend": 11}
	for _, s := range got {
		if len(s.Figures) == 0 || len(s.Services) == 0 {
			t.Errorf("%s: Figures=%d Services=%d", s.Name, len(s.Figures), len(s.Services))
		}
		if want, ok := wantSteps[s.Name]; ok && len(s.Steps) != want {
			t.Errorf("%s: Steps = %d 件, want %d", s.Name, len(s.Steps), want)
		}
	}
}

func serviceNames(ms []ServiceMention) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}
