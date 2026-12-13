package decisions

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/readable"
)

type answer struct {
	Kind          string   `json:"type"`
	Name          string   `json:"name"`
	Choice        *string  `json:"choice"`
	Score         *float64 `json:"score"`
	Probability   *float64 `json:"probability"`
	Confidence    *float64 `json:"confidence"`
	Probabilities []struct {
		Value       any      `json:"value"`
		Label       string   `json:"label"`
		Probability *float64 `json:"probability"`
	} `json:"probabilities"`
}

func validProbability(n *float64) bool { return n != nil && *n >= 0 && *n <= 1 }

func readAnswers(raw []byte, questions []question) ([]answer, error) {
	var result struct {
		Answers []answer `json:"answers"`
	}
	bad := problem("The API returned an incomplete Decisions result. Check the response before sending again.")
	if json.Unmarshal(raw, &result) != nil || len(result.Answers) != len(questions) {
		return nil, bad
	}
	for i, a := range result.Answers {
		if a.Kind == "refusal" {
			result.Answers[i].Probabilities = nil
			continue
		}
		if a.Kind != questions[i].kind {
			return nil, bad
		}
		switch a.Kind {
		case "choice":
			if a.Choice == nil || !validProbability(a.Confidence) {
				return nil, bad
			}
		case "predicate":
			if !validProbability(a.Probability) {
				return nil, bad
			}
		case "score":
			if a.Score == nil || !validProbability(a.Confidence) {
				return nil, bad
			}
		default:
			return nil, bad
		}
		for _, p := range a.Probabilities {
			if !validProbability(p.Probability) {
				return nil, bad
			}
		}
	}
	return result.Answers, nil
}

func percent(n float64) string {
	return strconv.FormatFloat(math.Round(n*10000)/100, 'f', -1, 64) + "%"
}

func (m *editor) answerRows(width int) []string {
	var rows []string
	add := func(s string) { rows = append(rows, wrapped(s, width)...) }
	if m.d.input.text != "" {
		add(m.accent("Input"))
		add(readable.InlineText(m.d.input.text))
		add("")
	}
	for i, a := range m.answers {
		q := m.d.questions[i]
		title := q.name
		if title == "" {
			title = q.kind
		}
		add(m.accent(fmt.Sprintf("%02d  %s", i+1, readable.InlineText(title))))
		if q.instructions.text != "" {
			add(readable.InlineText(q.instructions.text))
		}
		switch a.Kind {
		case "refusal":
			add("    Model declined to answer.")
		case "choice":
			add("    " + m.strong(readable.InlineText(*a.Choice)) + "   " + m.dim(percent(*a.Confidence)+" confidence"))
		case "score":
			add("    " + m.strong(fmt.Sprintf("Score %g", *a.Score)) + "   " + m.dim(percent(*a.Confidence)+" confidence"))
		case "predicate":
			add("    " + m.strong(percent(*a.Probability)+" probability true"))
		}
		for _, p := range a.Probabilities {
			label := p.Label
			if label == "" {
				label, _ = p.Value.(string)
			}
			span := min(16, max(4, width/4))
			fill := int(math.Round(*p.Probability * float64(span)))
			bar := m.accent(strings.Repeat("█", fill)) + m.edge(strings.Repeat("─", span-fill))
			add(fmt.Sprintf("    %s  %5s  %s", bar, percent(*p.Probability), readable.InlineText(label)))
		}
		rows = append(rows, "")
	}
	return rows
}
