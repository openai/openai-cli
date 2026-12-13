package app

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSkillPickerRequiresVisibleAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, content, want, failure string
		picker                       bool
	}{
		{"blank", `{"type":"output_text","text":" \n\t"}`, "", "did not contain answer text", true},
		{"formatting only", `{"type":"output_text","text":" \u200b\ufeff\u200d\t"}`, "", "did not contain answer text", true},
		{"variation selector only", `{"type":"output_text","text":"\ufe0f"}`, "", "did not contain answer text", true},
		{"joined emoji", `{"type":"output_text","text":"👩\u200d💻"}`, "👩\u200d💻\n", "", true},
		{"script preserves whitespace", `{"type":"output_text","text":" \n\t"}`, " \n\t\n", "", false},
		{"later visible part", `{"type":"output_text","text":" "},{"type":"output_text","text":"  notes"}`, " \n\n  notes\n", "", true},
		{"refusal", `{"type":"refusal","refusal":"private"}`, "", "contains a refusal", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), responseAnswerOnlyKey{}, responseAnswerOptions{requireVisibleText: tc.picker})
			response := gjson.Parse(`{"status":"completed","output":[{"role":"assistant","type":"message","content":[` + tc.content + `]}]}`)
			var out bytes.Buffer
			err := showOnlyResponseAnswer(response, ShowJSONOpts{Context: ctx, Stdout: &out})
			if tc.failure != "" {
				require.ErrorContains(t, err, tc.failure)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, out.String())
		})
	}
}
