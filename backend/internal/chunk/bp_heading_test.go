package chunk

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const body = "Some body text that is long enough to be kept as a chunk by the splitter."

func sectionsOf(t *testing.T, text string) []string {
	t.Helper()
	var out []string
	for _, c := range Split("wellarchitected-framework.txt", text, DefaultOptions()) {
		if len(out) == 0 || out[len(out)-1] != c.Section {
			out = append(out, c.Section)
		}
	}
	return out
}

func TestSplitDetectsBestPracticeHeadings(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "60文字を超える見出し",
			text: "\nCOST02-BP01 Implement granular resource tagging for workload cost allocation\n\n" + body + "\n",
			want: []string{"COST02-BP01 Implement granular resource tagging for workload cost allocation"},
		},
		{
			name: "2行に折り返した見出し（ハイフンで終わる行は空白なしでつなぐ）",
			text: "\nFND06-BP06 Build strategies for commitment discounts and volume-\nbased pricing\n" + body + "\n",
			want: []string{"FND06-BP06 Build strategies for commitment discounts and volume-based pricing"},
		},
		{
			name: "2行に折り返した見出し（単語の区切りは空白でつなぐ）",
			text: "\nREL02-BP01 Use highly available network connectivity for your workload public\nendpoints\n\n" + body + "\n",
			want: []string{"REL02-BP01 Use highly available network connectivity for your workload public endpoints"},
		},
		{
			name: "直後に空行を挟まず本文が続く見出し",
			text: "\nFND07-BP03 Establish centralized DNS management\nCentralized DNS management provides reliable name resolution across your organization through\n",
			want: []string{"FND07-BP03 Establish centralized DNS management"},
		},
		{
			name: "見出しの後の汎用の小見出しには、親の見出しを前置きする",
			text: "\nPERF02-BP05 Use optimized hardware-based compute accelerators\n\n" + body + "\n\nImplementation guidance\n\n" + body + "\n",
			want: []string{
				"PERF02-BP05 Use optimized hardware-based compute accelerators",
				"PERF02-BP05 Use optimized hardware-based compute accelerators / Implementation guidance",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sectionsOf(t, tt.text)
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("sections =\n  %q\nwant\n  %q", got, tt.want)
			}
		})
	}
}

func TestSplitIgnoresBestPracticeMentionsThatAreNotHeadings(t *testing.T) {
	parent := "\nPERF02-BP04 Scale your compute resources dynamically\n\n" + body + "\n"
	tests := map[string]string{
		// ページ上部の柱。末尾にページ番号が付く
		"ページ上部の柱": "\nPERF02-BP04 Scale your compute resources dynamically                    227\n\n" + body + "\n",
		// 本文中の言及。行末が , で、2つ目の ID を含む
		"本文中の言及": "\nOPS02-BP03 Regularly analyze workload metrics, OPS02-BP04 Regularly analyze workload logs,\nand OPS02-BP05 Regularly analyze workload traces already use assistants to read telemetry.\n",
		// 直前が空行でない（段落の途中の行）
		"段落の途中": "Related practice is described in\nREL04-BP02 Implement loosely coupled dependencies and more text here\n",
	}
	for name, mention := range tests {
		t.Run(name, func(t *testing.T) {
			got := sectionsOf(t, parent+mention)
			if len(got) != 1 || got[0] != "PERF02-BP04 Scale your compute resources dynamically" {
				t.Errorf("見出しが増えた: %q", got)
			}
		})
	}
}

// 字下げされた行は、BP の見出しとしては扱わない（表の中などに ID が出るため）。
// 前後が空行の短い行を見出しとみなす汎用の規則（headingOf）は別にあり、ここでは見ない。
func TestBPHeadingAtRejectsIndentedLine(t *testing.T) {
	lines := []string{"", "   REL04-BP02 Implement loosely coupled dependencies", ""}
	if title, _, ok := bpHeadingAt(lines, 1); ok {
		t.Errorf("字下げされた行が見出しになった: %q", title)
	}
}

// 実物の Framework があれば、原文の行頭にある BP の ID がすべて見出しになることを確かめる。
// 別の場所にあるときは FRAMEWORK_TXT でパスを指定する。
func TestSplitDetectsEveryBestPracticeInRealFramework(t *testing.T) {
	path := os.Getenv("FRAMEWORK_TXT")
	if path == "" {
		path = "../../../data/raw/wellarchitected-framework.txt"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skip("Framework のテキストが無いのでスキップ（FRAMEWORK_TXT で指定できる）")
	}
	idAtLineStart := regexp.MustCompile(`(?m)^([A-Z]{3,4}\d{2}-BP\d{2})`)
	want := map[string]bool{}
	for _, m := range idAtLineStart.FindAllStringSubmatch(string(raw), -1) {
		want[m[1]] = true
	}
	got := map[string]bool{}
	for _, c := range Split("wellarchitected-framework.txt", string(raw), DefaultOptions()) {
		if m := idAtLineStart.FindStringSubmatch(c.Section); m != nil {
			got[m[1]] = true
		}
	}
	var missing []string
	for id := range want {
		if !got[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		t.Errorf("見出しにならなかった BP %d/%d: %v", len(missing), len(want), missing)
	}
	t.Logf("BP %d 個すべてが見出しになった", len(want))
}
