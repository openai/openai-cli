package costs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTerminalAmount(t *testing.T) {
	for _, test := range []struct{ amount, currency, want string }{
		{"0", "usd", "$0.00"},
		{"0.1", "usd", "$0.10"},
		{"0.009", "usd", "<$0.01"},
		{"-0.008", "usd", "-$0.008"},
		{"1234.564", "usd", "$1,234.56"},
		{"-999.995", "USD", "-$1,000.00"},
		{"999999999999999999.995", "usd", "$1,000,000,000,000,000,000.00"},
		{"-1234.567", "other", "-1,234.567"},
		{"1e2000000", "usd", "1e2000000"},
	} {
		require.Equal(t, test.want, terminalAmount(test.amount, test.currency), test)
	}
}
