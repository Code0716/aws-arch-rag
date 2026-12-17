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
		// 単語の境界: 英数字の語は、前後が英数字なら一致しない
		{"ASK は task に一致しない", Phrase{"ASK"}, "task を分けて basket に入れる", false, ""},
		{"ASK は単独の語には一致する", Phrase{"ASK"}, "ASK を使う", true, "ASK"},
		{"ASK は日本語が続いても一致する", Phrase{"ASK"}, "ASKの設定を行う", true, "ASK"},
		{"S3 は S3バケット に一致する", Phrase{"S3"}, "S3バケットに置く", true, "S3"},
		{"S3 は S30 に一致しない", Phrase{"S3"}, "S30 という型番", false, ""},
		{"S3 は EC2S3 のような続きに一致しない", Phrase{"S3"}, "xS3", false, ""},
		{"1回目が境界で外れても、後ろに単語があれば一致する", Phrase{"ALB"}, "SALB と ALB", true, "ALB"},
		{"記号が続く場合は一致する", Phrase{"Lambda"}, "(Lambda), Lambda-based", true, "Lambda"},
		{"日本語が端の言い換えは単純な部分一致", Phrase{"サーバーレス"}, "サーバーレス構成", true, "サーバーレス"},
		{"端が日本語で、反対側が英数字のとき、その側だけ境界を見る", Phrase{"マルチAZ"}, "マルチAZ構成と マルチAZs", true, "マルチAZ"},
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
	t.Run("non_serverless ケースは ra と同じく source が必要", func(t *testing.T) {
		_, _, err := load(t, "- id: a\n  requirements: x\n  category: non_serverless\n  expect: {sections: [s]}\n")
		if err == nil || !strings.Contains(err.Error(), "source") {
			t.Fatalf("err=%v", err)
		}
		if _, _, err := load(t, "- id: a\n  requirements: x\n  category: non_serverless\n  source: s\n  expect: {sections: [s]}\n  must_include: [Spot]\n"); err != nil {
			t.Fatalf("正しい non_serverless ケースが通らない: %v", err)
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

func TestLoadCasesWarnsWhenRequirementsLeakMustInclude(t *testing.T) {
	path := t.TempDir() + "/cases.yaml"
	src := `- id: leak
  category: ra
  source: s
  requirements: Lambda と DynamoDB で API を作りたい。task も管理する。
  expect: {sections: [s]}
  must_include:
    - [Lambda, AWS Lambda]
    - [DynamoDB]
    - [ASK]
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, w, err := LoadCases(path)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(w, "\n")
	for _, want := range []string{`"Lambda"`, `"DynamoDB"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("警告に %s が無い: %v", want, w)
		}
	}
	// "task" の中の "ask" は、単語境界のため一致しない（誤警告しない）
	if strings.Contains(joined, `"ASK"`) {
		t.Errorf("ASK が task に誤一致した: %v", w)
	}
}
