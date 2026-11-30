package requestflag

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIntegerFlagBases(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  int64
	}{
		{"100", 100}, {"0100", 100}, {"0108", 108}, {"000", 0},
		{"+0108", 108}, {"-0108", -108}, {"1_000", 1000}, {"0_108", 108},
		{"0x64", 100}, {"0X64", 100}, {"+0x64", 100}, {"-0x64", -100},
		{"0o100", 64}, {"0O100", 64}, {"-0o100", -64},
		{"0b100", 4}, {"0B100", 4}, {"0x_FF", 255},
		{"09223372036854775807", math.MaxInt64}, {"-09223372036854775808", math.MinInt64},
	} {
		t.Run(tc.input, func(t *testing.T) {
			scalar := &cliValue[int64]{}
			assert.NoError(t, scalar.Set(tc.input))
			assert.Equal(t, tc.want, scalar.Get())
			nullable := &cliValue[*int64]{}
			assert.NoError(t, nullable.Set(tc.input))
			assert.Equal(t, &tc.want, nullable.Get())
		})
	}
	nullable := &cliValue[*int64]{}
	assert.NoError(t, nullable.Set("null"))
	assert.Nil(t, nullable.Get())
}

func TestIntegerFlagInvalidValues(t *testing.T) {
	for _, input := range []string{"", "+", "-", " 100", "100 ", "1.0", "1e2", "0o108", "0x", "0b2", "_1", "1_", "1__0", "+_1", "0_x10", "09223372036854775808", "-09223372036854775809"} {
		t.Run(input, func(t *testing.T) {
			assert.Error(t, (&cliValue[int64]{}).Set(input))
			assert.Error(t, (&cliValue[*int64]{}).Set(input))
		})
	}
}
