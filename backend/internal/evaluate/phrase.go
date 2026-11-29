package evaluate

import (
	"fmt"
	"strings"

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
func (p Phrase) Matches(text string) (string, bool) {
	t := Normalize(text)
	for _, v := range p {
		if strings.Contains(t, Normalize(v)) {
			return v, true
		}
	}
	return "", false
}
