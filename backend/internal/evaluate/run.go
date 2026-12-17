package evaluate

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Code0716/aws-arch-rag/backend/internal/generate"
	"github.com/Code0716/aws-arch-rag/backend/internal/store"
)

// 生成の設定。rag は検索したチャンクを渡し、norag は渡さない。
const (
	ConfigRAG   = "rag"
	ConfigNoRAG = "norag"
)

// RetrievedChunk は生成に渡したチャンク。chunks.id は取り込みのたびに変わるので、
// あとから judge や人手の確認に使えるよう、見出しと本文も保存する。
type RetrievedChunk struct {
	ID      int64   `json:"id"`
	Source  string  `json:"source"`
	Pillar  string  `json:"pillar"`
	Section string  `json:"section"`
	Score   float64 `json:"score"`
	Content string  `json:"content"`
}

// OutputRecord は outputs.jsonl の1行（1ケース × 1設定 × 1回分の生成）。
type OutputRecord struct {
	CaseID       string             `json:"case_id"`
	Category     string             `json:"category,omitempty"`
	Config       string             `json:"config"`
	Repeat       int                `json:"repeat"`
	Requirements string             `json:"requirements"`
	Query        string             `json:"query,omitempty"` // 検索に使った文（-translate のときの訳文）。要件と同じなら空
	Retrieved    []RetrievedChunk   `json:"retrieved,omitempty"`
	Proposal     *generate.Proposal `json:"proposal,omitempty"`
	Error        string             `json:"error,omitempty"`
	StopReason   string             `json:"stop_reason,omitempty"`
	RawText      string             `json:"raw_text,omitempty"` // 失敗したときだけ。課金済みの応答を確かめられるように
	Model        string             `json:"model"`
	InputTokens  int                `json:"input_tokens"`
	OutputTokens int                `json:"output_tokens"`
	LatencyMS    int64              `json:"latency_ms"`
	DroppedIDs   []int64            `json:"dropped_ids,omitempty"`
}

// ToRetrieved は検索結果を保存用の形にする。
func ToRetrieved(hits []store.Hit) []RetrievedChunk {
	out := make([]RetrievedChunk, len(hits))
	for i, h := range hits {
		out[i] = RetrievedChunk{ID: h.ID, Source: h.Source, Pillar: h.Pillar, Section: h.Section, Score: h.Score, Content: h.Content}
	}
	return out
}

// AppendOutput は1行を書き足す。途中で止まっても、それまでの結果が残るように1件ずつ書く。
func AppendOutput(w io.Writer, r OutputRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadOutputs は outputs.jsonl を読む。
func ReadOutputs(path string) ([]OutputRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []OutputRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r OutputRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// FilterCases は -only（ID の一覧）と -limit でケースを絞る。どちらも空・0 なら全件。
// 重複した ID と負の limit はエラーにする（同じケースを二重に生成して課金しないため）。
func FilterCases(cases []Case, ids []string, limit int) ([]Case, error) {
	if limit < 0 {
		return nil, fmt.Errorf("-limit は 0 以上で指定してください: %d", limit)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return nil, fmt.Errorf("-only: ケース %q が重複しています", id)
		}
		seen[id] = true
	}
	out := cases
	if len(ids) > 0 {
		byID := make(map[string]Case, len(cases))
		for _, c := range cases {
			byID[c.ID] = c
		}
		out = make([]Case, 0, len(ids))
		for _, id := range ids {
			c, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("-only: ケース %q がありません", id)
			}
			out = append(out, c)
		}
	}
	if limit > 0 && limit < len(out) {
		out = out[:limit]
	}
	return out, nil
}
