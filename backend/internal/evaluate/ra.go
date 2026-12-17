package evaluate

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/Code0716/aws-arch-rag/backend/internal/store"
)

// RAScenarioNames は Serverless Applications Lens の「Scenarios」章にある6つのシナリオの見出し（原文のまま、出てくる順）。
var RAScenarioNames = []string{
	"RESTful microservices",
	"Alexa skills",
	"Mobile backend",
	"Streaming processing",
	"Web application",
	"Event-driven architectures",
}

const raSectionEnd = "Operational excellence pillar" // Scenarios 章の次の章

// RAScenario は Lens の1シナリオから、評価ケースを作る材料を機械的に抜き出したもの。
// LLM は使っていない。すべて原文の行から切り出している。
type RAScenario struct {
	Name      string
	StartLine int // 元のテキストファイルでの行番号（1始まり）
	EndLine   int

	Intro           string   // 見出しから Characteristics / Reference architecture の前まで（原文）
	Characteristics []string // Characteristics の箇条書き（原文）
	Figures         []string // 「Figure N: ...」の行
	Steps           []string // Reference architecture の番号付きの説明（原文）。Event-driven のように無いシナリオもある

	ServicesFrom  string // サービスを拾った範囲（Steps か、Reference architecture 節の本文）
	Services      []ServiceMention
	IntroServices []ServiceMention // 導入文と Characteristics だけに出てくるサービス（図に出るとは限らない）
}

// ServiceMention は本文に出てきたサービス名と、出てきた回数。
type ServiceMention struct {
	Name   string
	Count  int
	Prefix bool // false なら「Amazon / AWS」の接頭辞が無い名前（許可リストで拾ったもの）
}

type numberedLine struct {
	n    int // 元ファイルの行番号
	text string
}

var (
	pageHeaderRe = regexp.MustCompile(`^Serverless Applications Lens\s+AWS Well-Architected Framework$`)
	pageFooterRe = regexp.MustCompile(`^\S.*\s{3,}\d+$`)
	// 番号付きの項目の始まり。原文は 1〜9 番が「1. Text」、10 番以降が「10.Text」とスペースがない。
	// 折り返し行の小数（「3.5 times」）を項目と誤認しないよう、ピリオドの後ろはスペースか英字に限る。
	stepStartRe = regexp.MustCompile(`^\d+\.(?:\s+\S|[A-Za-z])`)
	figureRe    = regexp.MustCompile(`^Figure \d+:`)
	serviceRe   = regexp.MustCompile(`\b(?:Amazon|AWS)(?:\s+[A-Z][A-Za-z0-9-]*)+`)
)

// 接頭辞なしで書かれやすいサービス名。接頭辞付きで拾えたものに含まれていなければ、別枠で出す。
var bareServices = []string{
	"API Gateway", "Lambda", "DynamoDB", "S3", "SQS", "SNS", "EventBridge", "Kinesis", "Cognito",
	"AppSync", "CloudFront", "Step Functions", "Firehose", "OpenSearch", "CloudWatch", "X-Ray",
}

// ExtractRA は Lens の本文（pdftotext の出力）から、6シナリオの材料を取り出す。
func ExtractRA(text string) ([]RAScenario, error) {
	lines := cleanLines(text)

	// 「Scenarios」章の本文は、目次（点線つき）ではなく、単独の行になっている最初の「Scenarios」から始まる
	pos := indexOfLine(lines, 0, "Scenarios")
	if pos < 0 {
		return nil, fmt.Errorf("「Scenarios」章の見出しが見つかりません")
	}
	starts := make([]int, len(RAScenarioNames))
	for i, name := range RAScenarioNames {
		pos = indexOfLine(lines, pos+1, name)
		if pos < 0 {
			return nil, fmt.Errorf("シナリオの見出し %q が見つかりません", name)
		}
		starts[i] = pos
	}
	end := indexOfLine(lines, starts[len(starts)-1]+1, raSectionEnd)
	if end < 0 {
		return nil, fmt.Errorf("Scenarios 章の終わり（%q）が見つかりません", raSectionEnd)
	}

	out := make([]RAScenario, len(RAScenarioNames))
	for i, name := range RAScenarioNames {
		stop := end
		if i+1 < len(starts) {
			stop = starts[i+1]
		}
		out[i] = parseScenario(name, lines[starts[i]:stop])
	}
	return out, nil
}

// cleanLines は NFKC で合字（ﬁ など）を展開し、ページの見出し・ページ番号の行を除く。行番号は元のまま持つ。
func cleanLines(text string) []numberedLine {
	var out []numberedLine
	for i, raw := range strings.Split(norm.NFKC.String(text), "\n") {
		line := strings.TrimRight(strings.ReplaceAll(raw, "\f", ""), " \t\r")
		trimmed := strings.TrimSpace(line)
		if pageHeaderRe.MatchString(trimmed) || pageFooterRe.MatchString(trimmed) {
			continue
		}
		out = append(out, numberedLine{n: i + 1, text: line})
	}
	return out
}

func indexOfLine(lines []numberedLine, from int, want string) int {
	for i := from; i < len(lines); i++ {
		if strings.TrimSpace(lines[i].text) == want {
			return i
		}
	}
	return -1
}

func parseScenario(name string, lines []numberedLine) RAScenario {
	s := RAScenario{Name: name, StartLine: lines[0].n, EndLine: lines[len(lines)-1].n}

	var intro, characteristics, reference []numberedLine
	current := &intro
	for _, l := range lines[1:] {
		switch strings.TrimSpace(l.text) {
		case "Characteristics":
			current = &characteristics
			continue
		case "Reference architecture":
			current = &reference
			continue
		case "Configuration notes":
			current = nil
		}
		if current != nil {
			*current = append(*current, l)
		}
		if figureRe.MatchString(strings.TrimSpace(l.text)) {
			s.Figures = append(s.Figures, strings.TrimSpace(l.text))
		}
	}

	s.Intro = joinParagraphs(intro)
	s.Characteristics = bullets(characteristics)
	s.Steps = numberedSteps(reference)

	servicesText := strings.Join(s.Steps, "\n")
	s.ServicesFrom = "Reference architecture の番号付きの説明"
	if len(s.Steps) == 0 {
		servicesText = joinParagraphs(reference)
		s.ServicesFrom = "Reference architecture 節の本文（番号付きの説明がないシナリオ）"
	}
	s.Services = findServices(servicesText)

	// 導入文と Characteristics だけに出てくるサービス（図に出るとは限らない）。図の側で拾えたものは除く
	for _, m := range findServices(s.Intro + "\n" + strings.Join(s.Characteristics, "\n")) {
		if !slices.ContainsFunc(s.Services, func(x ServiceMention) bool { return x.Name == m.Name }) {
			s.IntroServices = append(s.IntroServices, m)
		}
	}
	return s
}

// joinParagraphs は行をつなぎ、連続する空行は1つにまとめる。
func joinParagraphs(lines []numberedLine) string {
	var parts []string
	for _, l := range lines {
		t := strings.TrimSpace(l.text)
		if t == "" && (len(parts) == 0 || parts[len(parts)-1] == "") {
			continue
		}
		parts = append(parts, t)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// bullets は「•」で始まる項目を、続きの行（字下げ）を足して1項目にする。
func bullets(lines []numberedLine) []string {
	var out []string
	for _, l := range lines {
		t := strings.TrimSpace(l.text)
		switch {
		case t == "":
		case strings.HasPrefix(t, "•"):
			out = append(out, strings.TrimSpace(strings.TrimPrefix(t, "•")))
		case len(out) > 0 && strings.HasPrefix(l.text, " "):
			out[len(out)-1] += " " + t
		}
	}
	return out
}

// numberedSteps は「1. ...」で始まる項目を、続きの行（字下げ）を足して1項目にする。
func numberedSteps(lines []numberedLine) []string {
	var out []string
	open := false
	for _, l := range lines {
		t := strings.TrimSpace(l.text)
		switch {
		case t == "":
			// ページをまたぐと項目の途中に空行が入るので、空行では閉じない
		case stepStartRe.MatchString(t) && !strings.HasPrefix(l.text, "      "):
			out = append(out, t)
			open = true
		case open && strings.HasPrefix(l.text, " "):
			out[len(out)-1] += " " + t
		default:
			open = false
		}
	}
	return out
}

func findServices(text string) []ServiceMention {
	var out []ServiceMention
	index := map[string]int{}
	for _, m := range serviceRe.FindAllString(text, -1) {
		name := strings.Join(strings.Fields(m), " ")
		if i, ok := index[name]; ok {
			out[i].Count++
			continue
		}
		index[name] = len(out)
		out = append(out, ServiceMention{Name: name, Count: 1, Prefix: true})
	}
	for _, bare := range bareServices {
		if covered(out, bare) {
			continue
		}
		if n := countWord(text, bare); n > 0 {
			out = append(out, ServiceMention{Name: bare, Count: n})
		}
	}
	return out
}

// covered は、接頭辞付きで拾えた名前のどれかに bare が含まれているか。
func covered(found []ServiceMention, bare string) bool {
	for _, f := range found {
		if f.Prefix && strings.Contains(f.Name, bare) {
			return true
		}
	}
	return false
}

func countWord(text, word string) int {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`)
	return len(re.FindAllStringIndex(text, -1))
}

// WriteRAMarkdown は抽出結果を、人が元資料と照合しやすい Markdown にして書く。
// lensSections は DB にある serverless-lens の見出し（nil なら DB の照合を省く）。
func WriteRAMarkdown(w io.Writer, scenarios []RAScenario, src string, lensSections []store.SectionCount) {
	p := func(format string, a ...any) { fmt.Fprintf(w, format+"\n", a...) }

	p("# Serverless Lens リファレンスアーキテクチャの抜き出し")
	p("")
	p("`go run ./cmd/eval -extract-ra` で自動生成した。元のテキスト: `%s`", src)
	p("")
	p("このファイルは cases.yaml の `must_include` と `expect.sections` を書くための材料で、**正解そのものではない**。")
	p("")
	p("- 抜き出しは機械的（LLM は使っていない）。原文の行を切り出して並べただけで、要約も言い換えもしていない。")
	p("- **図は画像なのでテキストに残っていない。** 「図に出てくるサービス」は、図の説明（番号付きの文、または本文）に出てくる名前を拾ったもの。図そのものとの照合は、元の PDF を見て行うこと。")
	p("- サービス名は「Amazon / AWS」で始まる名前を拾い、接頭辞のない名前（Lambda など）は許可リストで補っている。取りこぼしや、余計な語の巻き込みがありうる。")
	p("- 行番号は元のテキストファイルのもの。")
	p("")

	for _, s := range scenarios {
		p("---")
		p("")
		p("## %s", s.Name)
		p("")
		p("元のテキストの %d〜%d 行", s.StartLine, s.EndLine)
		p("")
		p("### 想定シナリオ（原文）")
		p("")
		p("%s", quote(s.Intro))
		p("")
		if len(s.Characteristics) > 0 {
			p("**Characteristics**")
			p("")
			for _, c := range s.Characteristics {
				p("- %s", c)
			}
			p("")
		} else {
			p("（このシナリオには Characteristics の節がない）")
			p("")
		}

		p("### 図")
		p("")
		if len(s.Figures) == 0 {
			p("（図のキャプションなし）")
		}
		for _, f := range s.Figures {
			p("- %s", f)
		}
		p("")

		if len(s.Steps) > 0 {
			p("### 図の説明（番号付き・原文）")
			p("")
			for _, st := range s.Steps {
				p("- %s", st)
			}
			p("")
		} else {
			p("### 図の説明")
			p("")
			p("（番号付きの説明はない。図と本文を元の PDF で確認すること）")
			p("")
		}

		p("### 図に出てくる主要サービス（機械抽出）")
		p("")
		p("拾った範囲: %s", s.ServicesFrom)
		p("")
		if len(s.Services) == 0 {
			p("（拾えなかった。元の PDF で確認すること）")
		}
		for _, sv := range s.Services {
			note := ""
			if !sv.Prefix {
				note = "（接頭辞なしの名前）"
			}
			p("- %s × %d%s", sv.Name, sv.Count, note)
		}
		p("")
		if len(s.IntroServices) > 0 {
			p("導入文・Characteristics にだけ出てくるサービス（図に出るとは限らない）:")
			p("")
			for _, sv := range s.IntroServices {
				p("- %s × %d", sv.Name, sv.Count)
			}
			p("")
		}

		if lensSections != nil {
			p("### DB の見出し（`expect.sections` に書ける形）")
			p("")
			matched := matchLensSections(s, lensSections)
			if len(matched) == 0 {
				p("（図のキャプションと一致する見出しがない）")
			}
			for _, m := range matched {
				p("- `%s`（%d チャンク）", m.Section, m.Chunks)
			}
			p("")
		}
	}

	if lensSections != nil {
		p("---")
		p("")
		p("## どのシナリオか見出しだけでは分からない Lens の見出し")
		p("")
		p("見出しが `Reference architecture` や `Characteristics` のように、シナリオ名を含まないもの。`expect.sections` に書くと、別のシナリオのチャンクにも一致する。")
		p("")
		for _, sc := range lensSections {
			switch strings.TrimSpace(sc.Section) {
			case "Reference architecture", "Characteristics":
				p("- `%s`（%d チャンク）", sc.Section, sc.Chunks)
			}
		}
		p("")
		p("Lens の見出しは BP の ID を持たず、取り込み時に図のキャプションや節名から付いたもの。シナリオ名と一対一には対応しない。")
	}
}

func quote(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// matchLensSections は、シナリオに対応する DB の見出しを返す。次のどちらかに当てはまるもの。
//   - 見出しが、シナリオの図のキャプションと一致する
//   - 見出しが、番号付きの説明の先頭と一致する（番号付きの説明の1行目が、取り込み時に見出しになったもの）
func matchLensSections(s RAScenario, sections []store.SectionCount) []store.SectionCount {
	const minHeadingLen = 12 // 短い見出しの偶然の前方一致を避ける
	var out []store.SectionCount
	for _, sc := range sections {
		heading := Normalize(sc.Section)
		matched := false
		for _, f := range s.Figures {
			if heading == Normalize(f) {
				matched = true
			}
		}
		for _, st := range s.Steps {
			if len(heading) >= minHeadingLen && strings.HasPrefix(Normalize(st), heading) {
				matched = true
			}
		}
		if matched {
			out = append(out, sc)
		}
	}
	return out
}
