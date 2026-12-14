package bc

import (
	"context"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
)

func TestValueText(t *testing.T) {
	tests := []struct {
		name  string
		uns   string
		scale int
		base  int
		want  string
	}{
		{name: "an integer", uns: "42", base: 10, want: "42"},
		{name: "a negative integer", uns: "-42", base: 10, want: "-42"},
		{name: "a fraction keeps its zeros", uns: "150", scale: 2, base: 10, want: "1.50"},
		{name: "a fraction below one drops the leading zero", uns: "50", scale: 2, base: 10, want: ".50"},
		{name: "a negative fraction below one", uns: "-5", scale: 1, base: 10, want: "-.5"},
		{name: "zero prints a single digit", uns: "0", scale: 3, base: 10, want: "0"},
		{name: "hexadecimal", uns: "255", base: 16, want: "FF"},
		{name: "binary", uns: "10", base: 2, want: "1010"},
		{name: "a binary fraction", uns: "5", scale: 1, base: 2, want: ".1000"},
		{name: "a hexadecimal fraction", uns: "142", scale: 3, base: 16, want: ".245"},
		{name: "a base above sixteen", uns: "1024", base: 25, want: " 01 15 24"},
		{name: "a base above a hundred", uns: "1024", base: 125, want: " 008 024"},
		{name: "a negative in a base above sixteen", uns: "-1024", base: 25, want: "- 01 15 24"},
		{name: "a fraction in a base above sixteen", uns: "333", scale: 3, base: 100, want: ".33 30"},
		{name: "a whole with a scale in a base above sixteen", uns: "100", scale: 2, base: 100, want: " 01.00"},
		{name: "zero in a base above sixteen", uns: "0", scale: 2, base: 100, want: "0"},
		{name: "an octal fraction", uns: "125", scale: 2, base: 8, want: "1.200"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			uns, _ := new(big.Int).SetString(test.uns, 10)
			got := newVal(uns, test.scale).text(test.base)
			if got != test.want {
				t.Errorf("text(%d) = %q, want %q", test.base, got, test.want)
			}
		})
	}
}

func TestFracLen(t *testing.T) {
	tests := []struct {
		name  string
		scale int
		base  int
		want  int
	}{
		{name: "decimal keeps the scale", scale: 7, base: 10, want: 7},
		{name: "binary grows past the scale", scale: 1, base: 2, want: 4},
		{name: "binary with a larger scale", scale: 3, base: 2, want: 10},
		{name: "octal grows past the scale", scale: 2, base: 8, want: 3},
		{name: "hexadecimal shrinks below the scale", scale: 3, base: 16, want: 3},
		{name: "hexadecimal with a larger scale", scale: 20, base: 16, want: 17},
		{name: "a base above sixteen", scale: 3, base: 100, want: 2},
		{name: "a base above a thousand", scale: 20, base: 100000, want: 4},
		{name: "zero scale", scale: 0, base: 16, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := fracLen(test.scale, test.base); got != test.want {
				t.Errorf("fracLen(%d, %d) = %d, want %d", test.scale, test.base, got, test.want)
			}
		})
	}
}

func TestNumberWriter(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "a short number", parts: []string{"123"}, want: "123\n"},
		{
			name:  "a line filling the width",
			parts: []string{strings.Repeat("1", 69)},
			want:  strings.Repeat("1", 69) + "\n",
		},
		{
			name:  "one character past the width",
			parts: []string{strings.Repeat("1", 70)},
			want:  strings.Repeat("1", 69) + "\\\n" + "1\n",
		},
		{
			name:  "a long number split across the pieces",
			parts: []string{strings.Repeat("2", 50), strings.Repeat("3", 40)},
			want: strings.Repeat("2", 50) + strings.Repeat("3", 19) + "\\\n" +
				strings.Repeat("3", 21) + "\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out := new(strings.Builder)
			nw := &numberWriter{ctx: t.Context(), w: out}
			for _, part := range test.parts {
				if err := nw.write(part); err != nil {
					t.Fatalf("write() error = %v", err)
				}
			}
			nw.newline()
			if err := nw.flush(); err != nil {
				t.Fatalf("flush() error = %v", err)
			}
			if got := out.String(); got != test.want {
				t.Errorf("output = %q, want %q", got, test.want)
			}
		})
	}

	t.Run("stops when the context is done", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		nw := &numberWriter{ctx: ctx, w: new(strings.Builder)}
		if err := nw.write(strings.Repeat("7", readChunk+1)); !errors.Is(err, context.Canceled) {
			t.Errorf("write() error = %v, want context.Canceled", err)
		}
	})
}

// TestBoundedVal checks the digit cap at a reduced limit, which is the helper
// every literal and every arithmetic result goes through.
func TestBoundedVal(t *testing.T) {
	tests := []struct {
		name    string
		uns     string
		scale   int
		limit   int
		want    string
		wantErr bool
	}{
		{name: "zero fits", uns: "0", limit: 8, want: "0"},
		{name: "the last value which fits", uns: "99999999", limit: 8, want: "99999999"},
		{name: "the first value which does not", uns: "100000000", limit: 8, wantErr: true},
		{name: "a negative of the last value", uns: "-99999999", limit: 8, want: "-99999999"},
		{name: "a negative one past the limit", uns: "-100000000", limit: 8, wantErr: true},
		{name: "a huge value refused from the bit length", uns: strings.Repeat("9", 200), limit: 8, wantErr: true},
		{name: "a fraction counts its digits", uns: "123456789", scale: 9, limit: 8, wantErr: true},
		{name: "no limit lets anything through", uns: "123456789", limit: 0, want: "123456789"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			uns, ok := new(big.Int).SetString(test.uns, 10)
			if !ok {
				t.Fatalf("bad test number %q", test.uns)
			}
			got, err := boundedVal(uns, test.scale, test.limit)
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "too many digits") {
					t.Fatalf("error = %v, want a too many digits diagnostic", err)
				}
				if status(err) != 1 {
					t.Errorf("status = %d, want 1", status(err))
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if text := got.text(10); text != test.want {
				t.Errorf("value = %q, want %q", text, test.want)
			}
		})
	}
}

// TestSigDigits checks which digits of a constant can reach the value: the
// leading zeros of the integer part are not significant, and a fraction
// shifts the integer part rather than adding to a value which has none.
func TestSigDigits(t *testing.T) {
	tests := []struct {
		name string
		lit  numLit
		want int
	}{
		{name: "plain", lit: numLit{integer: "123"}, want: 3},
		{name: "leading zeros", lit: numLit{integer: "007"}, want: 1},
		{name: "all zeros", lit: numLit{integer: "0000"}, want: 1},
		{name: "zeros with a fraction", lit: numLit{integer: "0000", frac: "50"}, want: 2},
		{name: "no integer part", lit: numLit{frac: "125"}, want: 3},
		{name: "leading zeros in a lone fraction", lit: numLit{frac: "000125"}, want: 3},
		{name: "an all zero fraction", lit: numLit{integer: "0", frac: "000"}, want: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.lit.sigDigits(); got != test.want {
				t.Errorf("sigDigits(%+v) = %d, want %d", test.lit, got, test.want)
			}
		})
	}
}

// TestOverLen checks the count check which refuses a huge constant before it
// is built, at a reduced limit.
func TestOverLen(t *testing.T) {
	tests := []struct {
		name   string
		digits int
		base   int
		limit  int
		want   bool
	}{
		{name: "an empty run", digits: 0, base: 10, limit: 8, want: false},
		{name: "a single digit", digits: 1, base: 2, limit: 8, want: false},
		{name: "eight decimal digits", digits: 8, base: 10, limit: 8, want: false},
		{name: "nine decimal digits are left to the exact check", digits: 9, base: 10, limit: 8, want: false},
		{name: "binary digits weigh less", digits: 20, base: 2, limit: 8, want: false},
		{name: "enough binary digits", digits: 40, base: 2, limit: 8, want: true},
		{name: "hexadecimal digits are left to the exact check", digits: 8, base: 16, limit: 8, want: false},
		{name: "enough hexadecimal digits", digits: 12, base: 16, limit: 8, want: true},
		{name: "no significant digit", digits: 0, base: 10, limit: 8, want: false},
		{name: "a run of zeros", digits: 1, base: 10, limit: 8, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := overLen(test.digits, test.base, test.limit); got != test.want {
				t.Errorf("overLen(%d, %d, %d) = %v, want %v",
					test.digits, test.base, test.limit, got, test.want)
			}
		})
	}
}

// TestPowDigits checks the fixed-point power against an exact computation, so
// the truncation of its products stays invisible in the answer.
func TestPowDigits(t *testing.T) {
	tests := []struct {
		name  string
		uns   string
		scale int
		power int
		want  int
		recip bool
	}{
		{name: "an integer", uns: "7", power: 5, want: 0},
		{name: "a fraction", uns: "125", scale: 2, power: 3, want: 2},
		{name: "a truncated fraction", uns: "5", scale: 1, power: 3, want: 0},
		{name: "a long fraction", uns: strings.Repeat("9", 40), scale: 40, power: 16, want: 40},
		{name: "a long fraction at a high power", uns: strings.Repeat("9", 40), scale: 40, power: 64, want: 40},
		{name: "a truncated long fraction", uns: strings.Repeat("9", 40), scale: 40, power: 16, want: 7},
		{name: "a reciprocal", uns: "2", power: 10, want: 12, recip: true},
		{name: "a reciprocal at a low scale", uns: "3", power: 2, want: 0, recip: true},
		{name: "a reciprocal of a fraction", uns: "5", scale: 1, power: 7, want: 20, recip: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a, ok := new(big.Int).SetString(test.uns, 10)
			if !ok {
				t.Fatalf("bad test number %q", test.uns)
			}
			got, err := powDigits(value{uns: a, scale: test.scale}, test.power, test.want, test.recip)
			if err != nil {
				t.Fatalf("powDigits() error = %v", err)
			}
			if want := exactPower(a, test.scale, test.power, test.want, test.recip); got.Cmp(want) != 0 {
				t.Errorf("powDigits() = %s, want %s", got, want)
			}
		})
	}
}

// exactPower computes the same figure with the whole intermediate, which only
// the small cases of the test can afford.
func exactPower(a *big.Int, scale, power, want int, recip bool) *big.Int {
	full := scale * power
	pow := new(big.Int).Exp(a, big.NewInt(int64(power)), nil)
	if !recip {
		if full > want {
			pow.Quo(pow, pow10(full-want))
		}
		return pow
	}
	return new(big.Int).Quo(pow10(full+want), pow)
}

func TestBaseDigits(t *testing.T) {
	tests := []struct {
		name string
		text string
		base int
		want []int
	}{
		{name: "zero", text: "0", base: 25, want: []int{0}},
		{name: "one digit", text: "7", base: 25, want: []int{7}},
		{name: "two digits", text: "1024", base: 25, want: []int{1, 15, 24}},
		{name: "hexadecimal", text: "255", base: 16, want: []int{15, 15}},
		{name: "binary", text: "10", base: 2, want: []int{1, 0, 1, 0}},
		{
			name: "a large value in a large base", text: "999999999999999999999999", base: 1000,
			want: []int{999, 999, 999, 999, 999, 999, 999, 999},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			n, ok := new(big.Int).SetString(test.text, 10)
			if !ok {
				t.Fatalf("bad test number %q", test.text)
			}
			if got := baseDigits(n, test.base); !slices.Equal(got, test.want) {
				t.Errorf("baseDigits(%s, %d) = %v, want %v", test.text, test.base, got, test.want)
			}
		})
	}
}

func TestNumLitValue(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		base  int
		value string
		scale int
	}{
		{name: "decimal integer", text: "123", base: 10, value: "123"},
		{name: "decimal fraction", text: "1.50", base: 10, value: "150", scale: 2},
		{name: "trailing radix point", text: "3.", base: 10, value: "3"},
		{name: "leading radix point", text: ".5", base: 10, value: "5", scale: 1},
		{name: "octal integer", text: "11", base: 8, value: "9"},
		{name: "hexadecimal digits", text: "FF", base: 16, value: "255"},
		{name: "binary integer", text: "10101", base: 2, value: "21"},
		{name: "a fraction read in another base", text: ".1", base: 8, value: "1", scale: 1},
		{name: "a mixed number in another base", text: "F.F", base: 16, value: "159", scale: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			integer, frac, _ := strings.Cut(test.text, ".")
			lit := numLit{integer: integer, frac: frac}
			got, err := lit.value(test.base)
			if err != nil {
				t.Fatalf("value(%d) error = %v", test.base, err)
			}
			if got.uns.String() != test.value || got.scale != test.scale {
				t.Errorf("value(%d) = %s/%d, want %s/%d",
					test.base, got.uns, got.scale, test.value, test.scale)
			}
		})
	}
}

func TestValueOps(t *testing.T) {
	t.Run("the scales follow the specification", func(t *testing.T) {
		tests := []struct {
			name  string
			scale int
			op    func(a, b value, scale int) (value, error)
			a, b  string
			want  string
		}{
			{
				name: "product capped by the register", scale: 0, want: "3.0", a: "1.5", b: "2",
				op: mul,
			},
			{
				name: "product at the sum of the scales", scale: 5, want: "3.375", a: "1.5", b: "2.25",
				op: mul,
			},
			{name: "quotient at the register", scale: 4, op: quo, a: "1", b: "3", want: ".3333"},
			{name: "remainder at the derived scale", scale: 2, op: rem, a: "10", b: "3.5", want: ".025"},
			{name: "power of a fraction", scale: 5, op: pow, a: "0.5", b: "2", want: ".25"},
			{name: "negative power at the register", scale: 2, op: pow, a: "5", b: "-2", want: ".04"},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				a, b := parse(t, test.a), parse(t, test.b)
				got, err := test.op(a, b, test.scale)
				check(t, got, err, test.want)
			})
		}
	})

	t.Run("the square root takes the larger scale", func(t *testing.T) {
		two, quarter := parse(t, "2"), parse(t, "0.25")
		got, err := sqrt(two, 0)
		check(t, got, err, "1")
		got, err = sqrt(two, 4)
		check(t, got, err, "1.4142")
		got, err = sqrt(quarter, 0)
		check(t, got, err, ".50")
	})

	t.Run("length counts the digits of the value", func(t *testing.T) {
		tests := []struct {
			text string
			want int
		}{{"123.456", 6}, {"0", 1}, {"0.010", 2}, {"10.00", 4}}
		for _, test := range tests {
			if got := parse(t, test.text).digits(); got != test.want {
				t.Errorf("digits(%s) = %d, want %d", test.text, got, test.want)
			}
		}
	})

	t.Run("the comparisons ignore the scale", func(t *testing.T) {
		if parse(t, "1.50").cmp(parse(t, "1.5")) != 0 {
			t.Error("1.50 and 1.5 compared unequal")
		}
		if parse(t, "-2").cmp(parse(t, "-1.9999")) >= 0 {
			t.Error("-2 compared not below -1.9999")
		}
	})
}

// check fails t when an operation failed, and compares the decimal text of
// its result otherwise.
func check(t *testing.T, got value, err error, want string) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if text := got.text(10); text != want {
		t.Errorf("value = %q, want %q", text, want)
	}
}

// parse reads a numeric constant in base ten.
func parse(t *testing.T, text string) value {
	t.Helper()
	integer, frac, _ := strings.Cut(text, ".")
	v, err := numLit{integer: integer, frac: frac}.value(10)
	if err != nil {
		t.Fatalf("value(%q) error = %v", text, err)
	}
	return v
}
