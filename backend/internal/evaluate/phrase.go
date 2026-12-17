package evaluate

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

// Phrase は must_include / must_not の1項目。言い換えのリストで、どれか1つに一致すれば満たしたとみなす。
// YAML では文字列1つ（"CloudFront"）でも、リスト（[ALB, Application Load Balancer]）でも書ける。
type Phrase []string

func (p *Phrase) UnmarshalYAML(n *yaml.Node) error {
	var variants []string
	switch n.Kind {
	case yaml.ScalarNode:
		var s string
		if err := n.Decode(&s); err != nil {
			return err
		}
		variants = []string{s}
	case yaml.SequenceNode:
		if err := n.Decode(&variants); err != nil {
			return err
		}
	default:
		return fmt.Errorf("line %d: 文字列か、言い換えの文字列のリストで書いてください", n.Line)
	}
	if len(variants) == 0 {
		return fmt.Errorf("line %d: 言い換えのリストが空です", n.Line)
	}
	for _, v := range variants {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("line %d: 空の文字列は書けません", n.Line)
		}
	}
	*p = variants
	return nil
}

// Normalize は照合用に文字列を正規化する。NFKC（全角英数→半角、半角カナ→全角、合字の展開など）にして、小文字にする。
func Normalize(s string) string {
	return strings.ToLower(norm.NFKC.String(s))
}

// Matches は text に Phrase のどれかの言い換えが含まれているかを返す。含まれていれば、一致した言い換え（書いたままの形）も返す。
//
// 言い換えの端が英数字のときは、その外側が英数字でない場合だけ一致とみなす（単語の境界）。
// 例: "ASK" は "task" や "basket" には一致しないが、"ASK を使う" や "ASKの設定" には一致する。
// 端が日本語のときは、これまでどおり単純な部分一致。
func (p Phrase) Matches(text string) (string, bool) {
	t := Normalize(text)
	for _, v := range p {
		if containsWord(t, Normalize(v)) {
			return v, true
		}
	}
	return "", false
}

func containsWord(text, v string) bool {
	first, firstSize := utf8.DecodeRuneInString(v)
	last, _ := utf8.DecodeLastRuneInString(v)
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], v)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(v)
		ok := true
		if isASCIIAlnum(first) && start > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:start]); isASCIIAlnum(r) {
				ok = false
			}
		}
		if ok && isASCIIAlnum(last) && end < len(text) {
			if r, _ := utf8.DecodeRuneInString(text[end:]); isASCIIAlnum(r) {
				ok = false
			}
		}
		if ok {
			return true
		}
		from = start + firstSize
	}
	return false
}

func isASCIIAlnum(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}
