package decisions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecisionAnswerValidation(t *testing.T) {
	for _, raw := range []string{"", "{}", `{"answers":[{}]}`, `{"answers":[{"type":"choice","choice":"X"}]}`, `{"answers":[{"type":"predicate","probability":0.1}]}`, `{"answers":[{"type":"choice","choice":"X","confidence":2}]}`, `{"answers":[{"type":"choice","choice":"X","confidence":1,"probabilities":[{}]}]}`} {
		_, err := readAnswers([]byte(raw), []question{newQuestion()})
		require.Error(t, err)
	}
	m := testEditor(t)
	label := strings.Repeat("x", 110) + "end"
	data := `{"answers":[{"type":"choice","choice":"` + label + `","confidence":0.29,"probabilities":[{"value":"A","probability":0.29},{"value":"B","probability":0.71}]}]}`
	var err error
	m.answers, err = readAnswers([]byte(data), m.d.questions[:1])
	require.NoError(t, err)
	result := strings.Join(m.answerRows(35), "")
	require.Contains(t, result, label)
	require.Contains(t, result, "29% confidence")
	require.Contains(t, result, "71%")
	require.Equal(t, "1 answer", countLabel(1, "answer"))
}
