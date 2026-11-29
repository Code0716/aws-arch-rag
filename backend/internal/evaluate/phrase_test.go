package evaluate

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPhraseUnmarshal(t *testing.T) {
	var got struct {
		Items []Phrase `yaml:"items"`
	}
	src := "items:\n  - CloudFront\n  - [ALB, Application Load Balancer]\n"
	if err := yaml.Unmarshal([]byte(src), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || len(got.Items[0]) != 1 || len(got.Items[1]) != 2 {
		t.Fatalf("got %#v", got.Items)
	}
}

func TestPhraseUnmarshalRejectsBadInput(t *testing.T) {
	for name, src := range map[string]string{
		"空リスト":   "items:\n  - []\n",
		"空文字":    "items:\n  - [\"\"]\n",
		"マップは不可": "items:\n  - {a: b}\n",
	} {
		var got struct {
			Items []Phrase `yaml:"items"`
		}
		if err := yaml.Unmarshal([]byte(src), &got); err == nil {
			t.Errorf("%s: エラーになるはずが通った: %#v", name, got.Items)
		}
	}
}

func TestPhraseMatches(t *testing.T) {
	tests := []struct {
		name    string
		phrase  Phrase
		text    string
		want    bool
		variant string
	}{
		{"大文字小文字を区別しない", Phrase{"CloudFront"}, "Use cloudfront for delivery", true, "CloudFront"},
		{"言い換えのどれか1つで満たす", Phrase{"Multi-AZ", "マルチAZ"}, "RDS はマルチAZ 構成にします", true, "マルチAZ"},
		{"全角英数を半角として照合する", Phrase{"Multi-AZ"}, "Ｍｕｌｔｉ-ＡＺ 構成", true, "Multi-AZ"},
		{"半角カナを全角として照合する", Phrase{"サーバーレス"}, "ｻｰﾊﾞｰﾚｽ構成", true, "サーバーレス"},
		{"合字（ﬁ）を展開して照合する", Phrase{"configuration"}, "Conﬁguration notes", true, "configuration"},
		{"含まれなければ偽", Phrase{"ALB", "Application Load Balancer"}, "NLB を使う", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, ok := tt.phrase.Matches(tt.text)
			if ok != tt.want || v != tt.variant {
				t.Errorf("Matches(%q) = (%q, %v), want (%q, %v)", tt.text, v, ok, tt.variant, tt.want)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	if got := Normalize("ＡＢＣ ｱｲｳ ﬁ"); got != "abc アイウ fi" {
		t.Errorf("Normalize = %q", got)
	}
}

// 実在しない見出しの警告などは DB が要るので、ここでは形式の検証だけを見る。
func TestLoadCasesCategories(t *testing.T) {
	load := func(t *testing.T, src string) ([]Case, []string, error) {
		t.Helper()
		path := t.TempDir() + "/cases.yaml"
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return LoadCases(path)
	}

	t.Run("範囲外ケースは expect が空でもよい", func(t *testing.T) {
		cases, _, err := load(t, "- id: a\n  requirements: x\n  category: out_of_scope\n")
		if err != nil || len(cases) != 1 {
			t.Fatalf("cases=%v err=%v", cases, err)
		}
	})
	t.Run("通常のケースは expect が空だとエラー", func(t *testing.T) {
		if _, _, err := load(t, "- id: a\n  requirements: x\n"); err == nil {
			t.Fatal("エラーになるはず")
		}
	})
	t.Run("ra ケースは source が必要", func(t *testing.T) {
		_, _, err := load(t, "- id: a\n  requirements: x\n  category: ra\n  expect: {sections: [s]}\n")
		if err == nil || !strings.Contains(err.Error(), "source") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("ra ケースの must_include が空なら警告", func(t *testing.T) {
		_, w, err := load(t, "- id: a\n  requirements: x\n  category: ra\n  source: s\n  expect: {sections: [s]}\n")
		if err != nil || len(w) != 1 || !strings.Contains(w[0], "must_include") {
			t.Fatalf("w=%v err=%v", w, err)
		}
	})
	t.Run("未知のフィールドはエラー", func(t *testing.T) {
		if _, _, err := load(t, "- id: a\n  requirements: x\n  expect: {sections: [s]}\n  must_inlcude: [x]\n"); err == nil {
			t.Fatal("タイプミスのフィールドはエラーになるはず")
		}
	})
	t.Run("ID の重複はエラー", func(t *testing.T) {
		_, _, err := load(t, "- {id: a, requirements: x, expect: {sections: [s]}}\n- {id: a, requirements: y, expect: {sections: [s]}}\n")
		if err == nil || !strings.Contains(err.Error(), "重複") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("不正な category・柱はエラー", func(t *testing.T) {
		if _, _, err := load(t, "- id: a\n  requirements: x\n  category: foo\n  expect: {sections: [s]}\n"); err == nil {
			t.Error("category foo はエラーになるはず")
		}
		if _, _, err := load(t, "- id: a\n  requirements: x\n  expect: {pillars: [cost]}\n"); err == nil {
			t.Error("柱 cost はエラーになるはず")
		}
	})
}
