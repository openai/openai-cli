package reporting

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCSVText(t *testing.T) {
	for _, value := range []string{"=SUM(A1)", "+1", "-2", "@cmd", "  =x", "\u2003+1", "\tplain", "a\nb", "a\rb", "'quoted"} {
		require.Equal(t, "'"+value, CSVText(value))
	}
	for _, value := range []string{"proj_example", "usd", "", "   ", "with,comma", "with\"quote", "東京", "name@example"} {
		require.Equal(t, value, CSVText(value))
	}
}
