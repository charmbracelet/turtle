package numfmt

import (
	"strings"
	"testing"

	"charm.land/turtle/coreutils/internal/testutil"
)

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "numfmt", usage)
}

func TestRunOperands(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "no operands and no input",
			Stdin: strings.NewReader(""),
			Want:  "",
		},
		{
			Name: "an unscaled number is printed as it came",
			Args: []string{"1234"},
			Want: "1234\n",
		},
		{
			Name: "every operand is a line of its own",
			Args: []string{"--to=si", "1000", "2000", "3000"},
			Want: "1.0k\n2.0k\n3.0k\n",
		},
		{
			Name: "the digits after the point are kept",
			Args: []string{"1.1", "1.22"},
			Want: "1.1\n1.22\n",
		},
		{
			Name: "the leading zeros are dropped",
			Args: []string{"0000000000000000000000000001"},
			Want: "1\n",
		},
		{
			Name: "a number without its integer part",
			Args: []string{".1"},
			Want: "0.1\n",
		},
		{
			Name: "the option terminator takes the negative numbers",
			Args: []string{"--", "-1234", "-0.1"},
			Want: "-1234\n-0.1\n",
		},
		{
			Name: "a negative zero loses its sign",
			Args: []string{"--", "-0"},
			Want: "0\n",
		},
		{
			Name:     "a number with two points is invalid",
			Args:     []string{"--", "-0.-1"},
			WantErr:  "numfmt: invalid number: '-0.-1'\n",
			WantExit: 2,
		},
		{
			Name:     "scientific notation is not an input number",
			Args:     []string{"1e9"},
			WantErr:  "numfmt: invalid suffix in input: '1e9'\n",
			WantExit: 2,
		},
		{
			Name:     "a point with no digits after it is invalid",
			Args:     []string{"1."},
			WantErr:  "numfmt: invalid number: '1.'\n",
			WantExit: 2,
		},
		{
			Name:     "a point before the digits of a broken number",
			Args:     []string{"bad.1"},
			WantErr:  "numfmt: invalid number: 'bad.1'\n",
			WantExit: 2,
		},
		{
			Name:     "a point where a suffix belongs",
			Args:     []string{"1.22."},
			WantErr:  "numfmt: invalid suffix in input: '1.22.'\n",
			WantExit: 2,
		},
		{
			Name: "the fields which follow a number are written as they came",
			Args: []string{"4 M"},
			Want: "4 M\n",
		},
		{
			Name:     "a point which leads the number",
			Args:     []string{"..1"},
			WantErr:  "numfmt: invalid suffix in input: '..1'\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunStdin(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "one number per line",
			Stdin: strings.NewReader("1234\n"),
			Want:  "1234\n",
		},
		{
			Name:  "the last line without its newline",
			Stdin: strings.NewReader("1000\n2000"),
			Args:  []string{"--to=si"},
			Want:  "1.0k\n2.0k",
		},
		{
			Name:     "a missing number is written as it came",
			Stdin:    strings.NewReader("no_NL"),
			Args:     []string{"--invalid=fail"},
			Want:     "no_NL",
			WantErr:  "numfmt: invalid number: 'no_NL'\n",
			WantExit: 2,
		},
		{
			Name:  "the first field of a line is the number",
			Stdin: strings.NewReader("1000\t2\n"),
			Args:  []string{"--to=si"},
			Want:  "1.0k 2\n",
		},
		{
			Name:  "the blank which separates fields becomes one space",
			Stdin: strings.NewReader("1\t2\n"),
			Want:  "1 2\n",
		},
		{
			Name:  "the blanks past the first one are kept",
			Stdin: strings.NewReader("1\t\t2\n"),
			Want:  "1 \t2\n",
		},
		{
			Name:  "a blank run at the end of the line is kept",
			Stdin: strings.NewReader("1\t2\t\n"),
			Want:  "1 2 \n",
		},
		{
			Name:  "the blanks which lead the first field are kept",
			Stdin: strings.NewReader("  1\t 2000\n"),
			Want:  "  1  2000\n",
		},
		{
			Name:     "a blank line has no number",
			Stdin:    strings.NewReader("\n"),
			Args:     []string{"--invalid=fail"},
			Want:     "\n",
			WantErr:  "numfmt: invalid number: ''\n",
			WantExit: 2,
		},
		{
			Name:  "an empty standard input",
			Stdin: strings.NewReader(""),
			Want:  "",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunFrom(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "none, the default, rejects a suffix",
			Args: []string{"4M"},
			WantErr: "numfmt: rejecting suffix in input: '4M' " +
				"(consider using --from)\n",
			WantExit: 2,
		},
		{
			Name:     "none rejects an unknown suffix too",
			Args:     []string{"4J"},
			WantErr:  "numfmt: invalid suffix in input: '4J'\n",
			WantExit: 2,
		},
		{
			Name: "si takes the single letter suffix",
			Args: []string{"--from=si", "1K", "1k", "1M", "4.0K"},
			Want: "1000\n1000\n1000000\n4000\n",
		},
		{
			Name: "iec takes the same letter for the binary power",
			Args: []string{"--from=iec", "1K", "1M"},
			Want: "1024\n1048576\n",
		},
		{
			Name: "iec-i requires the i of the name",
			Args: []string{"--from=iec-i", "1Ki", "1", "1ki"},
			Want: "1024\n1\n1024\n",
		},
		{
			Name:     "iec-i rejects a suffix without its i",
			Args:     []string{"--from=iec-i", "12M"},
			WantErr:  "numfmt: missing 'i' suffix in input: '12M' (e.g Ki/Mi/Gi)\n",
			WantExit: 2,
		},
		{
			Name: "auto tells the two families apart by the i",
			Args: []string{"--from=auto", "1K", "1Ki", "1M", "1Mi"},
			Want: "1000\n1024\n1000000\n1048576\n",
		},
		{
			Name:     "a letter which is no suffix at all",
			Args:     []string{"--from=si", "12.2J"},
			WantErr:  "numfmt: invalid suffix in input: '12.2J'\n",
			WantExit: 2,
		},
		{
			Name:     "a valid suffix followed by more letters",
			Args:     []string{"--from=si", "4MJ"},
			WantErr:  "numfmt: invalid suffix in input '4MJ': 'J'\n",
			WantExit: 2,
		},
		{
			Name:     "a two letter suffix followed by more letters",
			Args:     []string{"--from=auto", "4MiJ"},
			WantErr:  "numfmt: invalid suffix in input '4MiJ': 'J'\n",
			WantExit: 2,
		},
		{
			Name:     "a suffix letter which isn't a prefix",
			Args:     []string{"--from=auto", "4JiJ"},
			WantErr:  "numfmt: invalid suffix in input: '4JiJ'\n",
			WantExit: 2,
		},
		{
			Name:     "the lowercase of a letter but kilo is no suffix",
			Args:     []string{"--from=si", "4m"},
			WantErr:  "numfmt: invalid suffix in input: '4m'\n",
			WantExit: 2,
		},
		{
			Name: "a suffix needs no digits before the point",
			Args: []string{"--from=si", ".5K"},
			Want: "500\n",
		},
		{
			Name: "an unambiguous prefix of the name is taken",
			Args: []string{"--from=a", "5", "--from=iec", "1K"},
			Want: "5\n1024\n",
		},
		{
			Name:     "a prefix of two names is ambiguous",
			Args:     []string{"--from=i", "1"},
			WantErr:  "numfmt: ambiguous argument 'i' for '--from'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a name which matches nothing",
			Args:     []string{"--from=bogus", "1"},
			WantErr:  "numfmt: invalid argument 'bogus' for '--from'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "auto is only for the input",
			Args:     []string{"--to=auto", "1"},
			WantErr:  "numfmt: invalid argument 'auto' for '--to'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "an empty argument names no unit",
			Args:     []string{"--from=", "1"},
			WantErr:  "numfmt: ambiguous argument '' for '--from'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "no argument for an option which needs one",
			Args:     []string{"--from"},
			WantErr:  "numfmt: option '--from' requires an argument\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "an option-free number",
			Args:     []string{"--from=si", "foo"},
			WantErr:  "numfmt: invalid number: 'foo'\n",
			WantExit: 2,
		},
		{
			Name:     "an empty number",
			Args:     []string{"--from=si", ""},
			WantErr:  "numfmt: invalid number: ''\n",
			WantExit: 2,
		},
		{
			Name:     "a point with a suffix but no fraction",
			Args:     []string{"--from=si", "12.K"},
			WantErr:  "numfmt: invalid number: '12.K'\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunTo(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "none, the default, prints all the digits",
			Args: []string{"4000", "1.22"},
			Want: "4000\n1.22\n",
		},
		{
			Name: "si rounds a value past a thousand and writes k for the first",
			Args: []string{
				"--to=si", "800", "1000", "2001", "9999", "99999",
				"999000000000", "123600000000000",
			},
			Want: "800\n1.0k\n2.1k\n10k\n100k\n999G\n124T\n",
		},
		{
			Name: "iec scales by the powers of 1024 and writes K",
			Args: []string{
				"--to=iec", "999", "1023", "1024", "1025", "35000000",
				"99999", "102399", "999000000000",
			},
			Want: "999\n1023\n1.0K\n1.1K\n34M\n98K\n100K\n931G\n",
		},
		{
			Name: "iec-i carries the i only along with a suffix",
			Args: []string{"--to=iec-i", "0", "2048", "102399"},
			Want: "0\n2.0Ki\n100Ki\n",
		},
		{
			Name: "a zero is printed as a zero whatever the scale",
			Args: []string{"--to=iec-i", "0", "0.4", "--", "-0.4"},
			Want: "0\n0\n-0\n",
		},
		{
			Name: "the specification example of si",
			Args: []string{"--to=si", "500000"},
			Want: "500k\n",
		},
		{
			Name: "the specification example of iec",
			Args: []string{"--to=iec", "500000"},
			Want: "489K\n",
		},
		{
			Name: "the specification example of iec-i",
			Args: []string{"--to=iec-i", "500000"},
			Want: "489Ki\n",
		},
		{
			Name: "the largest suffix of the IEC names",
			Args: []string{"--from=si", "--to=iec-i", "2000R"},
			Want: "1.6Qi\n",
		},
		{
			Name: "the input scale comes first",
			Args: []string{"--from=si", "--to=iec", "1T"},
			Want: "932G\n",
		},
		{
			Name: "a value which needs no suffix",
			Args: []string{"--from=si", "1234"},
			Want: "1234\n",
		},
		{
			Name: "the values which round to the next tenth",
			Args: []string{"--to=si", "1999", "2000", "2001", "9900"},
			Want: "2.0k\n2.0k\n2.1k\n9.9k\n",
		},
		{
			Name: "a rounding which carries into the next suffix",
			Args: []string{"--from=si", "--to=si", "999.89K"},
			Want: "1.0M\n",
		},
		{
			Name: "a rounding which carries into the next digit",
			Args: []string{"--from=si", "--to=si", "9.99M"},
			Want: "10M\n",
		},
		{
			Name: "both signs of a rounded value",
			Args: []string{"--to=iec", "--", "9100", "-9100"},
			Want: "8.9K\n-8.9K\n",
		},
		{
			Name: "a half below ten takes the even digit, as the C conversion" +
				" of GNU does",
			Args: []string{
				"--to=si", "0.5", "1.5", "2.5", "4.5", "9.5",
				"--", "-0.5",
			},
			Want: "0\n2\n2\n4\n10\n-0\n",
		},
		{
			Name: "a half of a scaled value rounds away from zero",
			Args: []string{"--to=si", "12.5", "1024.5"},
			Want: "13\n1.1k\n",
		},
		{
			Name:     "an unscaled value past the printable digits",
			Args:     []string{"10000000000000000000"},
			WantErr:  "numfmt: value too large to be printed: '1e+19' (consider using --to)\n",
			WantExit: 2,
		},
		{
			Name:     "the precision counts towards the printable digits",
			Args:     []string{"1000000000000000000.0"},
			WantErr:  "numfmt: value/precision too large to be printed: '1e+18/1' (consider using --to)\n",
			WantExit: 2,
		},
		{
			Name: "the largest unscaled value still prints",
			Args: []string{
				"1000000000000000000", "915339622755539213",
				"9.300000000000000000",
			},
			Want: "1000000000000000000\n915339622755539213\n9.300000000000000000\n",
		},
		{
			Name:     "a value past the largest suffix of all",
			Args:     []string{"--from=si", "--to=si", "1000Q"},
			WantErr:  "numfmt: value too large to be printed: '1e+33' (cannot handle values > 999Q)\n",
			WantExit: 2,
		},
		{
			Name:     "a value which rounds past the largest suffix of all",
			Args:     []string{"--to=si", "999500000000000000000000000000000"},
			WantErr:  "numfmt: value too large to be printed: '9.995e+32' (cannot handle values > 999Q)\n",
			WantExit: 2,
		},
		{
			Name:     "more digits than numfmt converts",
			Args:     []string{"--to=si", "6543219876543210000000000000000000"},
			WantErr:  "numfmt: value too large to be converted: '6543219876543210000000000000000000'\n",
			WantExit: 2,
		},
		{
			Name: "33 digits are all a value may hold",
			Args: []string{"--to=si", "543219876543210000000000000000000"},
			Want: "544Q\n",
		},
		{
			Name: "a value scaled down to the largest suffix",
			Args: []string{"--from=si", "--to=si", "999Q"},
			Want: "999Q\n",
		},
		{
			Name: "the unscaled digits of a suffixed number",
			Args: []string{"--from=si", "200M"},
			Want: "200000000\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunUnits(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "from-unit scales the input",
			Args: []string{"--from-unit=512", "4"},
			Want: "2048\n",
		},
		{
			Name: "to-unit scales the output",
			Args: []string{"--to-unit=512", "2048"},
			Want: "4\n",
		},
		{
			Name: "both units together",
			Args: []string{"--from-unit=512", "--to-unit=512", "4"},
			Want: "4\n",
		},
		{
			Name: "the unit size multiplies the scaled input",
			Args: []string{"--from-unit=512", "--from=si", "4M"},
			Want: "2048000000\n",
		},
		{
			Name: "the units of both sides and the scales",
			Args: []string{"--from-unit=512", "--from=iec", "--to=iec", "4M"},
			Want: "2.0G\n",
		},
		{
			Name: "the suffix of a unit size scales by 1000",
			Args: []string{"--from-unit=K", "30"},
			Want: "30000\n",
		},
		{
			Name: "the i of a unit suffix scales by 1024",
			Args: []string{"--from-unit=Ki", "30"},
			Want: "30720\n",
		},
		{
			Name: "the unit size decides the suffix of the output",
			Args: []string{"--to=iec-i", "--to-unit=885", "100000"},
			Want: "113\n",
		},
		{
			Name: "a unit size keeps the precision of the input",
			Args: []string{"--from=iec", "--from-unit=959", "--", "-615484.454"},
			Want: "-590249591.386\n",
		},
		{
			Name:     "a unit size which is no number",
			Args:     []string{"--from-unit=AA", "4"},
			WantErr:  "numfmt: invalid unit size: 'AA'\n",
			WantExit: 1,
		},
		{
			Name:     "a letter which is no unit suffix",
			Args:     []string{"--from-unit=54W", "4"},
			WantErr:  "numfmt: invalid unit size: '54W'\n",
			WantExit: 1,
		},
		{
			Name:     "an i which has no letter to carry it",
			Args:     []string{"--from-unit=i", "4"},
			WantErr:  "numfmt: invalid unit size: 'i'\n",
			WantExit: 1,
		},
		{
			Name:     "an i which follows the digits",
			Args:     []string{"--from-unit=1i", "4"},
			WantErr:  "numfmt: invalid unit size: '1i'\n",
			WantExit: 1,
		},
		{
			Name:     "a unit size of zero",
			Args:     []string{"--from-unit=0", "1"},
			WantErr:  "numfmt: invalid unit size: '0'\n",
			WantExit: 1,
		},
		{
			Name:     "an output unit size of zero",
			Args:     []string{"--to-unit=0", "1"},
			WantErr:  "numfmt: invalid unit size: '0'\n",
			WantExit: 1,
		},
		{
			Name:     "a unit size which overflows the counters",
			Args:     []string{"--to-unit=18446744073709551616", "1"},
			WantErr:  "numfmt: invalid unit size: '18446744073709551616'\n",
			WantExit: 1,
		},
		{
			Name:     "a unit suffix which overflows the counters",
			Args:     []string{"--to-unit=18014398509481984Ki", "1000"},
			WantErr:  "numfmt: invalid unit size: '18014398509481984Ki'\n",
			WantExit: 1,
		},
		{
			Name: "the rounding of a divided unit goes away from zero",
			Args: []string{
				"--to-unit=1024", "--", "6000", "-6000",
				"6000.0", "-6000.0", "6000.00", "6000.0000",
			},
			Want: "6\n-6\n5.9\n-5.9\n5.86\n5.8594\n",
		},
		{
			Name: "a unit size named by its suffix alone",
			Args: []string{"--format=%.1f", "9991239123", "--to-unit=G"},
			Want: "10.0\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunSuffix(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the suffix is added to the output",
			Args: []string{"--suffix=Foo", "70"},
			Want: "70Foo\n",
		},
		{
			Name: "the suffix is taken off the input",
			Args: []string{"--suffix=Foo", "70Foo"},
			Want: "70Foo\n",
		},
		{
			Name: "the suffix comes before the unit ones",
			Args: []string{"--suffix=M", "--from=si", "40M"},
			Want: "40M\n",
		},
		{
			Name: "the input suffix is a unit of its own",
			Args: []string{"--suffix=M", "--from=si", "40MM"},
			Want: "40000000M\n",
		},
		{
			Name: "the auto family reads the i through the suffix",
			Args: []string{"--suffix=M", "--from=auto", "40MiM"},
			Want: "41943040M\n",
		},
		{
			Name: "the unscaled digits of a suffixed value",
			Args: []string{"--from=si", "9.7M"},
			Want: "9700000\n",
		},
		{
			Name: "the largest suffix of the SI family",
			Args: []string{"--to=si", "1000000000000000000"},
			Want: "1.0E\n",
		},
		{
			Name: "the scaled output keeps the suffix",
			Args: []string{"--suffix=Foo", "--from=si", "70K"},
			Want: "70000Foo\n",
		},
		{
			Name: "a suffix taken off a scaled number",
			Args: []string{"--suffix=Foo", "--from=si", "70KFoo"},
			Want: "70000Foo\n",
		},
		{
			Name: "the suffix of a human readable number",
			Args: []string{"--suffix=Foo", "--to=si", "7000Foo"},
			Want: "7.0kFoo\n",
		},
		{
			Name: "a suffix which is also a unit letter",
			Args: []string{"--suffix=M", "4000000"},
			Want: "4000000M\n",
		},
		{
			Name: "a suffix which is also a unit letter of the output",
			Args: []string{"--suffix=M", "--to=si", "4000000"},
			Want: "4.0MM\n",
		},
		{
			Name:     "a suffix which isn't the one asked for",
			Args:     []string{"--suffix=Foo", "--to=si", "7000Bar"},
			WantErr:  "numfmt: invalid suffix in input: '7000Bar'\n",
			WantExit: 2,
		},
		{
			Name:     "a suffix which only starts like the one asked for",
			Args:     []string{"--suffix=Foo", "--to=si", "7000FooF"},
			WantErr:  "numfmt: invalid suffix in input: '7000FooF'\n",
			WantExit: 2,
		},
		{
			Name: "the suffix of a multi-byte name",
			Args: []string{"--suffix=Ω", "70Ω"},
			Want: "70Ω\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunPadding(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a positive width right-aligns",
			Args: []string{"--padding=10", "5"},
			Want: "         5\n",
		},
		{
			Name: "a negative width left-aligns",
			Args: []string{"--padding=-10", "5"},
			Want: "5         \n",
		},
		{
			Name: "the padded number counts its suffix",
			Args: []string{"--padding=10", "--to=si", "50000"},
			Want: "       50k\n",
		},
		{
			Name: "the padded number counts its custom suffix",
			Args: []string{"--padding=10", "--suffix=foo", "--to=si", "50000"},
			Want: "    50kfoo\n",
		},
		{
			Name: "a left-aligned number with a suffix",
			Args: []string{"--padding=-10", "--suffix=foo", "--to=si", "50000"},
			Want: "50kfoo    \n",
		},
		{
			Name: "a width narrower than the number is ignored",
			Args: []string{"--padding=2", "--to=si", "1000"},
			Want: "1.0k\n",
		},
		{
			Name: "a width which is exactly the number",
			Args: []string{"--padding=5", "--", "-1234"},
			Want: "-1234\n",
		},
		{
			Name: "one more character pads a negative number",
			Args: []string{"--padding=6", "--", "-1234"},
			Want: " -1234\n",
		},
		{
			Name: "the blanks which lead a number pad it to their own width",
			Args: []string{"--to=si", " 6000000"},
			Want: "    6.0M\n",
		},
		{
			Name: "a number which needs no padding is left alone",
			Args: []string{"--to=si", "6000000"},
			Want: "6.0M\n",
		},
		{
			Name: "the leading blanks of a short number pad it",
			Args: []string{"--to=si", " 6500"},
			Want: " 6.5k\n",
		},
		{
			Name:  "every line of the input keeps its own width",
			Stdin: strings.NewReader("   100000\n         20000000\n"),
			Args:  []string{"--to=si"},
			Want:  "     100k\n              20M\n",
		},
		{
			Name: "an explicit padding turns the automatic one off",
			Args: []string{"--padding=4", "--to=si", " 6000000"},
			Want: "6.0M\n",
		},
		{
			Name:     "a padding which is no number",
			Args:     []string{"--padding=A", "5"},
			WantErr:  "numfmt: invalid padding value 'A'\n",
			WantExit: 1,
		},
		{
			Name:     "a padding past what a counter holds",
			Args:     []string{"--padding=99999999999999999999", "1"},
			WantErr:  "numfmt: invalid padding value '99999999999999999999'\n",
			WantExit: 1,
		},
		{
			Name:     "the largest positive padding of a counter",
			Args:     []string{"--padding=9223372036854775807", "1"},
			WantErr:  "numfmt: invalid padding value '9223372036854775807'\n",
			WantExit: 1,
		},
		{
			Name:     "the largest negative padding of a counter",
			Args:     []string{"--padding=-9223372036854775808", "1"},
			WantErr:  "numfmt: invalid padding value '-9223372036854775808'\n",
			WantExit: 1,
		},
		{
			Name:     "a padding past what one number may hold",
			Args:     []string{"--padding=65537", "1"},
			WantErr:  "numfmt: invalid padding value '65537'\n",
			WantExit: 1,
		},
		{
			Name: "the widest padding a run takes is still applied",
			Args: []string{"--padding=-65536", "1"},
			Want: "1" + strings.Repeat(" ", 65535) + "\n",
		},
		{
			Name:     "a padding of zero",
			Args:     []string{"--padding=0", "5"},
			WantErr:  "numfmt: invalid padding value '0'\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunHeader(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the first line goes out as it came",
			Stdin: strings.NewReader("size\n5000\n90000\n"),
			Args:  []string{"--header", "--to=iec"},
			Want:  "size\n4.9K\n88K\n",
		},
		{
			Name:  "a counted header",
			Stdin: strings.NewReader("hello\nworld\nsize\n5000\n90000\n"),
			Args:  []string{"--header=3", "--to=iec"},
			Want:  "hello\nworld\nsize\n4.9K\n88K\n",
		},
		{
			Name:  "a header longer than the input",
			Stdin: strings.NewReader("hello\nworld\n"),
			Args:  []string{"--header=3", "--to=iec"},
			Want:  "hello\nworld\n",
		},
		{
			Name:  "a header of exactly the input",
			Stdin: strings.NewReader("hello\nworld\n"),
			Args:  []string{"--header=2", "--to=iec"},
			Want:  "hello\nworld\n",
		},
		{
			Name: "the operands are all numbers, so nothing is a header",
			Args: []string{"--header", "--to=iec", "4096"},
			Want: "4.0K\n",
		},
		{
			Name: "an operand which follows the option stays an operand",
			Args: []string{"--header", "7", "8"},
			Want: "7\n8\n",
		},
		{
			Name:  "a header line without its newline",
			Stdin: strings.NewReader("size"),
			Args:  []string{"--header"},
			Want:  "size",
		},
		{
			Name:  "a header count past the largest signed counter",
			Stdin: strings.NewReader("size\n5000\n"),
			Args:  []string{"--header=9223372036854775808", "--to=iec"},
			Want:  "size\n5000\n",
		},
		{
			Name:  "a header count of the largest unsigned counter",
			Stdin: strings.NewReader("size\n"),
			Args:  []string{"--header=18446744073709551615", "--to=iec"},
			Want:  "size\n",
		},
		{
			Name:     "a header count past what a counter holds",
			Args:     []string{"--header=18446744073709551616", "1"},
			WantErr:  "numfmt: invalid header value '18446744073709551616'\n",
			WantExit: 1,
		},
		{
			Name:     "a header count which is no number",
			Args:     []string{"--header=A", "1"},
			WantErr:  "numfmt: invalid header value 'A'\n",
			WantExit: 1,
		},
		{
			Name:     "a header count of zero",
			Args:     []string{"--header=0", "1"},
			WantErr:  "numfmt: invalid header value '0'\n",
			WantExit: 1,
		},
		{
			Name:     "a negative header count",
			Args:     []string{"--header=-6", "1"},
			WantErr:  "numfmt: invalid header value '-6'\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunFormat(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a plain directive",
			Args: []string{"--format", "%f", "5000"},
			Want: "5000\n",
		},
		{
			Name: "the text around the directive",
			Args: []string{"--format", "--%f--", "5000000", "--to=si"},
			Want: "--5.0M--\n",
		},
		{
			Name: "a doubled percent is a literal one",
			Args: []string{"--format", "%% %f", "5000"},
			Want: "%%5000\n",
		},
		{
			Name: "a doubled percent after the directive",
			Args: []string{"--format", "%f %%", "5000"},
			Want: "5000 %%\n",
		},
		{
			Name: "a width pads the number",
			Args: []string{"--format", "--%10f--", "--to=si", "5000000"},
			Want: "--      5.0M--\n",
		},
		{
			Name: "a negative width aligns it to the left",
			Args: []string{"--format", "--%-10f--", "--to=si", "5000000"},
			Want: "--5.0M      --\n",
		},
		{
			Name: "a width which doesn't fit is ignored",
			Args: []string{"--format", "--%5f--", "5000000"},
			Want: "--5000000--\n",
		},
		{
			Name: "a width pads the unscaled digits",
			Args: []string{"--format", "--%10f--", "5000000"},
			Want: "--   5000000--\n",
		},
		{
			Name: "a huge width",
			Args: []string{"--format", "--%40f--", "--to=si", "4200"},
			Want: "--" + strings.Repeat(" ", 36) + "4.2k--\n",
		},
		{
			Name: "the width of a zero flag pads with zeros",
			Args: []string{"--format", "%06f", "1234"},
			Want: "001234\n",
		},
		{
			Name: "the blanks of a directive are skipped",
			Args: []string{"--format", "%0 6f", "1234"},
			Want: "001234\n",
		},
		{
			Name: "a zero flag past the largest suffix",
			Args: []string{"--from=none", "--format=%018.2f", "--", "-9869647"},
			Want: "-00000009869647.00\n",
		},
		{
			Name: "the padding of a directive and of the option together",
			Args: []string{"--format", "%06f", "--padding=7", "1234"},
			Want: " 001234\n",
		},
		{
			Name: "a left padding of a directive and of the option together",
			Args: []string{"--format", "%06f", "--padding=-7", "1234"},
			Want: "001234 \n",
		},
		{
			Name: "a width of the format wins over the option",
			Args: []string{"--format=%6f", "--padding=66", "1234"},
			Want: "  1234\n",
		},
		{
			Name: "the padding counts the custom suffix",
			Args: []string{"--format", "--%10f--", "--suffix", "Foo", "50"},
			Want: "--     50Foo--\n",
		},
		{
			Name: "a precision overrides the one of the input",
			Args: []string{"--format=%.1f", "1", "1.12"},
			Want: "1.0\n1.2\n",
		},
		{
			Name: "a precision which rounds away from zero",
			Args: []string{"--format=%.4f", "9991239123", "--to=si"},
			Want: "9.9913G\n",
		},
		{
			Name: "a precision which carries into the next suffix",
			Args: []string{"--format=%.1f", "9991239123", "--to=si"},
			Want: "10.0G\n",
		},
		{
			Name: "a precision of zero drops the point",
			Args: []string{"--to=iec", "--format=%.0f", "5183776"},
			Want: "5M\n",
		},
		{
			Name: "many digits of precision",
			Args: []string{"--format=%.20f", "--to=si", "1"},
			Want: "1." + strings.Repeat("0", 20) + "\n",
		},
		{
			Name: "a precision of thousands of digits",
			Args: []string{"--to=si", "--format=%.5119f", "1"},
			Want: "1." + strings.Repeat("0", 5119) + "\n",
		},
		{
			Name: "a blank between the flags and the precision",
			Args: []string{"--format", "% .1f", "9991239123", "--to-unit=G"},
			Want: "10.0\n",
		},
		{
			Name: "the quote flag enables the grouping",
			Args: []string{"--format", "%'f", "50000"},
			Want: "50000\n",
		},
		{
			Name: "the quote flag with a width",
			Args: []string{"--format", "%'-10f", "50000"},
			Want: "50000     \n",
		},
		{
			Name: "the quote flag and the padding of an unscaled number",
			Args: []string{"--format", "==%'15f==", "--from=iec", "2G"},
			Want: "==     2147483648==\n",
		},
		{
			Name:     "a format with no directive",
			Args:     []string{"--format", "", "1"},
			WantErr:  "numfmt: format '' has no % directive\n",
			WantExit: 1,
		},
		{
			Name:     "a format with only text",
			Args:     []string{"--format", "hello", "1"},
			WantErr:  "numfmt: format 'hello' has no % directive\n",
			WantExit: 1,
		},
		{
			Name:     "a format which ends in a percent",
			Args:     []string{"--format", "hello%", "1"},
			WantErr:  "numfmt: format 'hello%' ends in %\n",
			WantExit: 1,
		},
		{
			Name:     "a directive which isn't a floating point one",
			Args:     []string{"--format", "%d", "1"},
			WantErr:  "numfmt: invalid format '%d', directive must be %[0]['][-][N][.][N]f\n",
			WantExit: 1,
		},
		{
			Name:     "a flag in the place of a width",
			Args:     []string{"--format", "% -43 f", "1"},
			WantErr:  "numfmt: invalid format '% -43 f', directive must be %[0]['][-][N][.][N]f\n",
			WantExit: 1,
		},
		{
			Name: "a width past what a counter holds",
			Args: []string{"--format=%99999999999999999999f", "1"},
			WantErr: "numfmt: invalid format '%99999999999999999999f', " +
				"directive must be %[0]['][-][N][.][N]f\n",
			WantExit: 1,
		},
		{
			Name: "a width past what one number may hold",
			Args: []string{"--format=%65537f", "1"},
			WantErr: "numfmt: invalid format '%65537f', directive must be " +
				"%[0]['][-][N][.][N]f\n",
			WantExit: 1,
		},
		{
			Name: "a negative width past that bound",
			Args: []string{"--format=%-65537f", "1"},
			WantErr: "numfmt: invalid format '%-65537f', directive must be " +
				"%[0]['][-][N][.][N]f\n",
			WantExit: 1,
		},
		{
			Name: "a zero width past that bound",
			Args: []string{"--format=%065537f", "1"},
			WantErr: "numfmt: invalid format '%065537f', directive must be " +
				"%[0]['][-][N][.][N]f\n",
			WantExit: 1,
		},
		{
			Name:     "a precision past what a counter holds",
			Args:     []string{"--format=%.99999999999999999999f", "1"},
			WantErr:  "numfmt: invalid precision in format '%.99999999999999999999f'\n",
			WantExit: 1,
		},
		{
			Name:     "a precision past what one number may hold",
			Args:     []string{"--to=si", "--format=%.1000000000f", "1"},
			WantErr:  "numfmt: invalid precision in format '%.1000000000f'\n",
			WantExit: 1,
		},
		{
			Name:     "a precision just past that bound",
			Args:     []string{"--format=%.65537f", "1"},
			WantErr:  "numfmt: invalid precision in format '%.65537f'\n",
			WantExit: 1,
		},
		{
			Name: "the largest precision the GNU suite prints",
			Args: []string{"--to=si", "--format=%.5119f", "1"},
			Want: "1." + strings.Repeat("0", 5119) + "\n",
		},
		{
			Name:     "a format with two directives",
			Args:     []string{"--format", "%f %f", "1"},
			WantErr:  "numfmt: format '%f %f' has too many % directives\n",
			WantExit: 1,
		},
		{
			Name:     "a negative precision",
			Args:     []string{"--format=%.-1f", "1.1"},
			WantErr:  "numfmt: invalid precision in format '%.-1f'\n",
			WantExit: 1,
		},
		{
			Name:     "a precision with a sign",
			Args:     []string{"--format=%.+1f", "1.1"},
			WantErr:  "numfmt: invalid precision in format '%.+1f'\n",
			WantExit: 1,
		},
		{
			Name:     "a precision with a blank",
			Args:     []string{"--format=%. 1f", "1.1"},
			WantErr:  "numfmt: invalid precision in format '%. 1f'\n",
			WantExit: 1,
		},
		{
			Name:     "the grouping option with a format",
			Args:     []string{"--format", "%f", "--grouping"},
			WantErr:  "numfmt: --grouping cannot be combined with --format\n",
			WantExit: 1,
		},
		{
			Name:     "the grouping flag with an output scale",
			Args:     []string{"--format", "%'f", "--to=si", "1"},
			WantErr:  "numfmt: grouping cannot be combined with --to\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunGrouping(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the C locale has no grouping to apply",
			Args: []string{"--from=iec", "--grouping", "2G"},
			Want: "2147483648\n",
		},
		{
			Name:    "the option together with the debug warning",
			Args:    []string{"--debug", "--grouping", "--from=si", "4.0K"},
			Want:    "4000\n",
			WantErr: "numfmt: grouping has no effect in this locale\n",
		},
		{
			Name:     "an output scale leaves nothing to group",
			Args:     []string{"--from=si", "--to=si", "--grouping", "7M"},
			WantErr:  "numfmt: grouping cannot be combined with --to\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunInvalid(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "abort, the default, stops at the first bad number",
			Args:     []string{"--to=si", "1000", "Foo", "3000"},
			Want:     "1.0k\n",
			WantErr:  "numfmt: invalid number: 'Foo'\n",
			WantExit: 2,
		},
		{
			Name:     "fail diagnoses every number and exits with the status of abort",
			Args:     []string{"--invalid=fail", "--to=si", "1000", "Foo", "3000"},
			Want:     "1.0k\nFoo\n3.0k\n",
			WantErr:  "numfmt: invalid number: 'Foo'\n",
			WantExit: 2,
		},
		{
			Name:    "warn diagnoses every number and exits with success",
			Args:    []string{"--invalid=warn", "--to=si", "1000", "Foo", "3000"},
			Want:    "1.0k\nFoo\n3.0k\n",
			WantErr: "numfmt: invalid number: 'Foo'\n",
		},
		{
			Name: "ignore writes the numbers and diagnoses nothing",
			Args: []string{"--invalid=ignore", "--to=si", "1000", "2000", "bad", "3000"},
			Want: "1.0k\n2.0k\nbad\n3.0k\n",
		},
		{
			Name:     "an unaccepted suffix is written as it came",
			Args:     []string{"--invalid=fail", "4J"},
			Want:     "4J\n",
			WantErr:  "numfmt: invalid suffix in input: '4J'\n",
			WantExit: 2,
		},
		{
			Name: "a rejected suffix is written as it came",
			Args: []string{"--invalid=fail", "4M"},
			Want: "4M\n",
			WantErr: "numfmt: rejecting suffix in input: '4M' " +
				"(consider using --from)\n",
			WantExit: 2,
		},
		{
			Name: "a too large value is written as it came",
			Args: []string{"--invalid=fail", "10000000000000000000"},
			Want: "10000000000000000000\n",
			WantErr: "numfmt: value too large to be printed: '1e+19' " +
				"(consider using --to)\n",
			WantExit: 2,
		},
		{
			Name: "an ignored value too large to print",
			Args: []string{"--invalid=ignore", "10000000000000000000"},
			Want: "10000000000000000000\n",
		},
		{
			Name:     "the fields past a bad number are written all the same",
			Stdin:    strings.NewReader("bad 2\n"),
			Args:     []string{"--invalid=fail"},
			Want:     "bad 2\n",
			WantErr:  "numfmt: invalid number: 'bad'\n",
			WantExit: 2,
		},
		{
			Name: "an ignored value keeps its custom suffix",
			Args: []string{"--invalid=ignore", "--suffix=QWE", "12q3QWE"},
			Want: "12q3QWE\n",
		},
		{
			Name:    "a bad input from the standard input",
			Stdin:   strings.NewReader("1000\nFoo\n3000\n"),
			Args:    []string{"--invalid=warn", "--to=si"},
			Want:    "1.0k\nFoo\n3.0k\n",
			WantErr: "numfmt: invalid number: 'Foo'\n",
		},
		{
			Name:  "every failure of an input of many lines",
			Stdin: strings.NewReader("1000\nbad\n2000\nalso-bad\n"),
			Args:  []string{"--invalid=fail", "--to=si"},
			Want:  "1.0k\nbad\n2.0k\nalso-bad\n",
			WantErr: "numfmt: invalid number: 'bad'\n" +
				"numfmt: invalid number: 'also-bad'\n",
			WantExit: 2,
		},
		{
			Name:     "a mode which matches no name",
			Args:     []string{"--invalid=bogus", "1"},
			WantErr:  "numfmt: invalid argument 'bogus' for '--invalid'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name: "an unambiguous prefix of a mode",
			Args: []string{"--invalid=a", "5"},
			Want: "5\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunDebug(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:    "nothing to convert",
			Args:    []string{"--debug", "4096"},
			Want:    "4096\n",
			WantErr: "numfmt: no conversion option specified\n",
		},
		{
			Name: "the padding option is a conversion of its own",
			Args: []string{"--debug", "--padding", "10", "4096"},
			Want: "      4096\n",
		},
		{
			Name: "the input scale counts",
			Args: []string{"--debug", "--from=si", "4.0K"},
			Want: "4000\n",
		},
		{
			Name:    "a header ignored with the operands",
			Args:    []string{"--debug", "--header", "--to=iec", "4096"},
			Want:    "4.0K\n",
			WantErr: "numfmt: --header ignored with command-line input\n",
		},
		{
			Name:  "a header of the standard input is no warning",
			Stdin: strings.NewReader("size\n5000\n"),
			Args:  []string{"--debug", "--header", "--to=iec"},
			Want:  "size\n4.9K\n",
		},
		{
			Name: "a format is a conversion of its own",
			Args: []string{"--debug", "--format", "%f", "5000"},
			Want: "5000\n",
		},
		{
			Name:    "the padding of a format overrides the option",
			Args:    []string{"--debug", "--format=%6f", "--padding=66", "1234"},
			Want:    "  1234\n",
			WantErr: "numfmt: --format padding overriding --padding\n",
		},
		{
			Name: "a zero width of a format keeps the padding of the option",
			Args: []string{"--debug", "--format=%06f", "--padding=8", "1234"},
			Want: "  001234\n",
		},
		{
			Name: "a value which loses precision",
			Args: []string{"--debug", "--to=si", "12345678901234567890"},
			Want: "13E\n",
			WantErr: "numfmt: large input value '12345678901234567890': " +
				"possible precision loss\n",
		},
		{
			Name: "a value which loses precision with a suffix",
			Args: []string{"--debug", "--to=si", "--from=si", "1.12345678901234567890Y"},
			Want: "1.2Y\n",
			WantErr: "numfmt: large input value '1.12345678901234567890Y': " +
				"possible precision loss\n",
		},
		{
			Name: "a run which failed to convert some of the numbers",
			Args: []string{"--debug", "--invalid=fail", "--to=si", "1000", "Foo", "3000"},
			Want: "1.0k\nFoo\n3.0k\n",
			WantErr: "numfmt: invalid number: 'Foo'\n" +
				"numfmt: failed to convert some of the input numbers\n",
			WantExit: 2,
		},
		{
			Name:    "the grouping of a format is a grouping of its own",
			Args:    []string{"--debug", "--format", "%'f", "5000"},
			Want:    "5000\n",
			WantErr: "numfmt: grouping has no effect in this locale\n",
		},
		{
			Name: "a run which converted everything",
			Args: []string{"--debug", "--invalid=fail", "--to=si", "1000", "2000", "3000"},
			Want: "1.0k\n2.0k\n3.0k\n",
		},
		{
			Name:     "an unknown long option",
			Args:     []string{"--foobar", "1"},
			WantErr:  "numfmt: unrecognized option '--foobar'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a negative operand which looks like an option",
			Args:     []string{"--to=iec", "-9923868"},
			WantErr:  "numfmt: invalid option -- '9'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

// TestRunOptionsAfterOperands checks that, as GNU getopt does, the options
// which stand past the operands are still taken.
func TestRunOptionsAfterOperands(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "an option past the operands",
			Args: []string{"1000", "--to=si"},
			Want: "1.0k\n",
		},
		{
			Name: "the last value of an option wins",
			Args: []string{"--to=iec", "--to=si", "2000"},
			Want: "2.0k\n",
		},
		{
			Name: "an attached option argument",
			Args: []string{"--to=si", "--padding=-6", "4200"},
			Want: "4.2k  \n",
		},
	}

	testutil.Run(t, New, tests)
}

// TestRunCombinations covers the options which GNU defines together.
func TestRunCombinations(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "a header and the scale of the input and of the output",
			Stdin: strings.NewReader("Bytes\n1K\n2048\n"),
			Args:  []string{"--header", "--from=iec", "--to=iec"},
			Want:  "Bytes\n1.0K\n2.0K\n",
		},
		{
			Name: "a format, a suffix and the scale together",
			Args: []string{"--format", "[%8f]", "--suffix", "B", "--to=iec", "3000"},
			Want: "[   3.0KB]\n",
		},
		{
			Name: "padding an unscaled number with a format precision",
			Args: []string{"--padding=-8", "--format=%.2f", "5"},
			Want: "5.00    \n",
		},
		{
			Name: "the input scale with a padding of the output",
			Args: []string{"--from=auto", "--to=iec", "--padding=6", "1Ki"},
			Want: "  1.0K\n",
		},
		{
			Name: "a unit size with a suffix of both sides",
			Args: []string{"--suffix=B", "--from-unit=512", "--from=si", "4MB"},
			Want: "2048000000B\n",
		},
		{
			Name:  "an ignored failure of a padded line",
			Stdin: strings.NewReader("  bad\n  6500\n"),
			Args:  []string{"--to=si", "--invalid=ignore"},
			Want:  "  bad\n  6.5k\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunUsageErrors(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a short option numfmt doesn't take",
			Args:     []string{"-f", "%f", "1"},
			WantErr:  "numfmt: invalid option -- 'f'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a delimiter which is more than one character",
			Args:     []string{"-d", ",,", "--to=si", "1"},
			WantErr:  "numfmt: the delimiter must be a single character\n",
			WantExit: 1,
		},
		{
			Name:     "an option which takes no argument",
			Args:     []string{"--grouping=1", "1"},
			WantErr:  "numfmt: option '--grouping=1' doesn't allow an argument\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "an option which loses its argument",
			Args:     []string{"1000", "--padding"},
			WantErr:  "numfmt: option '--padding' requires an argument\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a negative number taken for an option",
			Args:     []string{"--to=iec", "-9100"},
			WantErr:  "numfmt: invalid option -- '9'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "an operand the terminator protects from the options",
			Args:     []string{"--", "--to=si"},
			WantErr:  "numfmt: invalid number: '--to=si'\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunDelimiter(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the delimiter which ends a field is written back",
			Args: []string{"--delimiter=:", "--from=auto", "40M:"},
			Want: "40000000:\n",
		},
		{
			Name: "the fields which aren't selected are written as they came",
			Args: []string{"--delimiter=:", "--from=auto", "40M:60M"},
			Want: "40000000:60M\n",
		},
		{
			Name: "an empty delimiter holds the whole line in one field",
			Args: []string{"--delimiter=", "--from=auto", "40 M"},
			Want: "40000000\n",
		},
		{
			Name: "a blank delimiter splits where the blanks stand",
			Args: []string{"--delimiter= ", "--from=auto", "40M Foo"},
			Want: "40000000 Foo\n",
		},
		{
			Name: "a selected field past the first",
			Args: []string{"-d", ":", "--field=2", "--from=auto", ":40M:60M"},
			Want: ":40000000:60M\n",
		},
		{
			Name: "a field number the line doesn't reach",
			Args: []string{"-d", ":", "--field", "3", "--from=auto", "40M:60M"},
			Want: "40M:60M\n",
		},
		{
			Name: "a delimiter of more than one byte",
			Args: []string{"--delimiter=\u00b7", "--field=2", "--to=si", "1\u00b72000"},
			Want: "1\u00b72.0k\n",
		},
		{
			Name: "a delimiter turns the automatic padding off",
			Args: []string{"--delimiter=,", "--to=si", " 6000000"},
			Want: "6.0M\n",
		},
		{
			Name:     "an empty field of a line",
			Stdin:    strings.NewReader("a::b\n"),
			Args:     []string{"--delimiter=:", "--field=2", "--to=si"},
			Want:     "a:",
			WantErr:  "numfmt: invalid number: ''\n",
			WantExit: 2,
		},
		{
			Name: "a partial byte of a sequence stays in the field",
			Args: []string{
				"-d", "\xc2", "--field=2", "--invalid=ignore",
				"1\xc2\xb72K",
			},
			Want: "1\xc2\xb72K\n",
		},
		{
			Name:  "the input without the delimiter holds one field",
			Stdin: strings.NewReader("40M\n"),
			Args:  []string{"--delimiter=:", "--from=auto"},
			Want:  "40000000\n",
		},
		{
			Name:  "a range to the end of a delimited line",
			Stdin: strings.NewReader("a:1000:2000\n"),
			Args:  []string{"-d", ":", "--field", "2-", "--to=si"},
			Want:  "a:1.0k:2.0k\n",
		},
		{
			Name:  "a delimiter inside the items of --zero-terminated",
			Stdin: strings.NewReader("a,2000\x00b,3000\x00"),
			Args:  []string{"-z", "-d", ",", "--field", "2", "--to=si"},
			Want:  "a,2.0k\x00b,3.0k\x00",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunField(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "one field of a line",
			Args: []string{"--field", "2", "--from=auto", "Hello 40M World 90G"},
			Want: "Hello 40000000 World 90G\n",
		},
		{
			Name: "the last field of a line",
			Args: []string{"--field", "4", "--from=auto", "Hello 40M World 90G"},
			Want: "Hello 40M World 90000000000\n",
		},
		{
			Name: "a list of fields",
			Args: []string{"--field", "2,4", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1000 2.0k 3000 4.0k 5000\n",
		},
		{
			Name: "a closed range",
			Args: []string{"--field", "2-4", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1000 2.0k 3.0k 4.0k 5000\n",
		},
		{
			Name: "a range to the end of the line",
			Args: []string{"--field", "3-", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1000 2000 3.0k 4.0k 5.0k\n",
		},
		{
			Name: "a range from the first field",
			Args: []string{"--field", "-3", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1.0k 2.0k 3.0k 4000 5000\n",
		},
		{
			Name: "a lone dash takes every field",
			Args: []string{"--field", "-", "--to=si", "1000 2000 3000"},
			Want: "1.0k 2.0k 3.0k\n",
		},
		{
			Name: "a lone dash inside a list still takes every field",
			Args: []string{"--field", "3,-", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1.0k 2.0k 3.0k 4.0k 5.0k\n",
		},
		{
			Name: "ranges out of order",
			Args: []string{"--field", "4-5,1-2", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1.0k 2.0k 3000 4.0k 5.0k\n",
		},
		{
			Name: "a blank between two numbers of the list",
			Args: []string{"--field", "1,2 4", "--to=si", "1000 2000 3000 4000 5000"},
			Want: "1.0k 2.0k 3000 4.0k 5000\n",
		},
		{
			Name: "a field the line doesn't reach is left alone",
			Args: []string{"--field", "3", "--to=si", "Hello World"},
			Want: "Hello World\n",
		},
		{
			Name:  "the size column of a listing, behind a header",
			Stdin: strings.NewReader("total 0\n-rw-r--r-- 1 94000 Aug ABOUT-NLS\n"),
			Args:  []string{"--field", "3", "--header", "--to=si"},
			// The field is padded to the width it came with, which aligns
			// the column the way a listing left it.
			Want: "total 0\n-rw-r--r-- 1   94k Aug ABOUT-NLS\n",
		},
		{
			Name:  "two columns of a df style listing",
			Stdin: strings.NewReader("Filesystem 1B-blocks Used\nrootfs 132000000000 104741408\n"),
			Args:  []string{"--field", "2-3", "--header", "--to=iec"},
			Want: "Filesystem 1B-blocks Used\n" +
				"rootfs         123G      100M\n",
		},
		{
			Name:  "an explicit padding of a selected field",
			Stdin: strings.NewReader("a 2000\n"),
			Args:  []string{"--field", "2", "--to=si", "--padding=10"},
			Want:  "a       2.0k\n",
		},
		{
			Name:  "the blanks which lead a selected field pad it",
			Stdin: strings.NewReader("rootfs    100000\nudev         20000000\n"),
			Args:  []string{"--field", "2", "--to=si"},
			Want:  "rootfs      100k\nudev              20M\n",
		},
		{
			Name:  "the fields of a line past a bad number",
			Stdin: strings.NewReader("A 1K x\nB 2M y\nC 3G z\n"),
			Args:  []string{"--invalid=fail", "--field", "2", "--from=si", "--to=iec"},
			Want:  "A 1000 x\nB 2.0M y\nC 2.8G z\n",
		},
		{
			Name:     "a field number which is no number",
			Args:     []string{"--field", "A", "--to=si", "10"},
			WantErr:  "numfmt: invalid field value 'A'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a field number of zero",
			Args:     []string{"--field", "0", "--to=si", "10"},
			WantErr:  "numfmt: fields are numbered from 1\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a range which decreases",
			Args:     []string{"--field", "3-2", "--to=si", "10"},
			WantErr:  "numfmt: invalid decreasing range\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a range with two dashes",
			Args:     []string{"--field", "1-2-3", "--to=si", "10"},
			WantErr:  "numfmt: invalid field range\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a dash before a name",
			Args:     []string{"--field", "-foo", "--to=si", "10"},
			WantErr:  "numfmt: invalid field value 'foo'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name: "a field number past what a counter holds",
			Args: []string{"--field", "18446744073709551615,22", "--to=si", "10"},
			WantErr: "numfmt: field number '18446744073709551615' is too large\n" +
				"Try 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "two field specifications",
			Args:     []string{"--field", "-1", "--field", "1-", "--to=si", "10"},
			WantErr:  "numfmt: multiple field specifications\n",
			WantExit: 1,
		},
		{
			Name: "an unambiguous prefix of the range syntax is no problem",
			Args: []string{"--field", "2", "--from=auto", "x 40M"},
			Want: "x 40000000\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunRound(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "from-zero, the default, takes the next tenth",
			Args: []string{"--round=from-zero", "--to=si", "1901", "1999"},
			Want: "2.0k\n2.0k\n",
		},
		{
			Name: "up takes the next tenth of a positive value",
			Args: []string{"--round=up", "--to=si", "1901", "--", "-1901"},
			Want: "2.0k\n-1.9k\n",
		},
		{
			Name: "down takes the previous tenth of a negative value",
			Args: []string{"--round=down", "--to=si", "--", "-1999"},
			Want: "-2.0k\n",
		},
		{
			Name: "down truncates a positive value",
			Args: []string{"--round=down", "--to=si", "1901", "1999"},
			Want: "1.9k\n1.9k\n",
		},
		{
			Name: "towards-zero drops what's left",
			Args: []string{"--round=towards-zero", "--to=si", "1999"},
			Want: "1.9k\n",
		},
		{
			Name: "nearest settles a half away from zero",
			Args: []string{"--round=nearest", "--to=si", "1901", "1945", "1955"},
			Want: "1.9k\n1.9k\n2.0k\n",
		},
		{
			Name: "down truncates the binary scale",
			Args: []string{"--round=down", "--to=iec", "2049", "2047"},
			Want: "2.0K\n1.9K\n",
		},
		{
			Name: "up takes the next tenth of the binary scale",
			Args: []string{"--round=up", "--to=iec", "2040"},
			Want: "2.0K\n",
		},
		{
			Name: "a divided unit of both signs",
			Args: []string{"--round=up", "--to-unit=1024", "--", "6000", "-6000"},
			Want: "6\n-5\n",
		},
		{
			Name: "a divided unit of both signs, rounded down",
			Args: []string{"--round=down", "--to-unit=1024", "--", "6000", "-6000"},
			Want: "5\n-6\n",
		},
		{
			Name: "a divided unit of both signs, towards zero",
			Args: []string{"--round=towards-zero", "--to-unit=1024", "--", "6000", "-6000"},
			Want: "5\n-5\n",
		},
		{
			Name: "a divided unit keeps the precision of the input",
			Args: []string{
				"--round=nearest", "--to-unit=1024", "--", "6000.0000",
				"-6000.0000",
			},
			Want: "5.8594\n-5.8594\n",
		},
		{
			Name: "the unscaled output rounds with the method too",
			Args: []string{"--format=%.1f", "--round=down", "1.15"},
			Want: "1.1\n",
		},
		{
			Name: "the unscaled output rounds up as well",
			Args: []string{"--format=%.1f", "--round=up", "1.15", "--", "-1.15"},
			Want: "1.2\n-1.1\n",
		},
		{
			Name: "an unambiguous prefix of a method",
			Args: []string{"--round=n", "--to=si", "1955"},
			Want: "2.0k\n",
		},
		{
			Name:     "a method numfmt doesn't take",
			Args:     []string{"--round=bogus", "1"},
			WantErr:  "numfmt: invalid argument 'bogus' for '--round'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "an argument which names no method",
			Args:     []string{"--round=half", "1"},
			WantErr:  "numfmt: invalid argument 'half' for '--round'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
		{
			Name:     "a prefix of every method",
			Args:     []string{"--round=", "1"},
			WantErr:  "numfmt: ambiguous argument '' for '--round'\nTry 'numfmt --help' for more information.\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunUnitSeparator(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the separator stands between the number and the unit",
			Args: []string{"--to=si", "--unit-separator= ", "1000"},
			Want: "1.0 k\n",
		},
		{
			Name: "the IEC names keep their i after the separator",
			Args: []string{"--to=iec-i", "--unit-separator= ", "2048"},
			Want: "2.0 Ki\n",
		},
		{
			Name: "a separator of more than one character",
			Args: []string{"--to=iec", "--unit-separator=::", "2048"},
			Want: "2.0::K\n",
		},
		{
			Name: "a number with no unit prints no separator",
			Args: []string{"--to=si", "--unit-separator= ", "500"},
			Want: "500\n",
		},
		{
			Name: "the separator and a suffix of the run",
			Args: []string{"--to=si", "--unit-separator= ", "--suffix=B", "1000"},
			Want: "1.0 kB\n",
		},
		{
			Name:  "a blank which is also a field delimiter wins",
			Stdin: strings.NewReader("4::K\n5 K\n"),
			Args:  []string{"--from=iec", "--unit-separator=::"},
			Want:  "4096\n5 K\n",
		},
		{
			Name: "a blank still leads the suffix when the separator misses",
			Args: []string{"--delimiter=", "--from=iec", "--unit-separator=::", "5 K"},
			Want: "5120\n",
		},
		{
			Name:  "a separator longer than one blank",
			Stdin: strings.NewReader("1  K\n2 K\n"),
			Args:  []string{"--delimiter=", "--from=si", "--unit-separator=  "},
			Want:  "1000\n2000\n",
		},
		{
			Name: "the separator read from the input",
			Args: []string{"--delimiter=", "--from=si", "--unit-separator= ", "1 K"},
			Want: "1000\n",
		},
		{
			Name: "a non-breaking space leads the suffix without an option",
			Args: []string{"--delimiter=", "--from=iec", "2\u00a0M"},
			Want: "2097152\n",
		},
		{
			Name: "a non-breaking space inside an operand's first field",
			Args: []string{"--from=iec", "2\u00a0M"},
			Want: "2097152\n",
		},
		{
			Name: "an empty separator refuses the non-breaking space",
			Args: []string{
				"--delimiter=", "--unit-separator=", "--from=iec",
				"2\u00a0M",
			},
			WantErr:  "numfmt: invalid suffix in input: '2\u00a0M'\n",
			WantExit: 2,
		},
		{
			Name: "a separator which misses falls back to the non-breaking space",
			Args: []string{
				"--delimiter=", "--from=iec", "--unit-separator=::",
				"2\u00a0M",
			},
			Want: "2097152\n",
		},
		{
			Name: "a separator outside the ASCII set",
			Args: []string{
				"--delimiter=", "--from=si", "--unit-separator=\u00a0",
				"1\u00a0K",
			},
			Want: "1000\n",
		},
		{
			Name: "a separator outside the ASCII set on output",
			Args: []string{"--to=si", "--unit-separator=\u00a0", "1000"},
			Want: "1.0\u00a0k\n",
		},
		{
			Name: "the separator read from the input of the binary family",
			Args: []string{"--delimiter=", "--from=iec", "--unit-separator= ", "2 M"},
			Want: "2097152\n",
		},
		{
			Name:  "a separator read through the input of a line",
			Stdin: strings.NewReader("4::K\n"),
			Args:  []string{"--from=iec", "--unit-separator=::"},
			Want:  "4096\n",
		},
		{
			Name:  "an empty separator turns the blanks off on input",
			Stdin: strings.NewReader("1K\n2M\n"),
			Args:  []string{"--delimiter=", "--from=si", "--unit-separator="},
			Want:  "1000\n2000000\n",
		},
		{
			Name:  "a round trip keeps the separator of both sides",
			Stdin: strings.NewReader("1_K\n"),
			Args:  []string{"--from=iec", "--to=iec", "--unit-separator=_"},
			Want:  "1.0_K\n",
		},
		{
			Name:     "a blank the empty separator refuses",
			Args:     []string{"--delimiter=", "--from=si", "--unit-separator=", "1 K"},
			WantErr:  "numfmt: invalid suffix in input: '1 K'\n",
			WantExit: 2,
		},
		{
			Name: "the field delimiter wins over the separator",
			Args: []string{"--from=si", "--unit-separator= ", "1 K"},
			Want: "1 K\n",
		},
		{
			Name:  "a suffix of the run after the separator",
			Stdin: strings.NewReader("5 KB\n"),
			Args:  []string{"--delimiter=", "--from=si", "--unit-separator= ", "--suffix=B"},
			Want:  "5000B\n",
		},
		{
			Name: "the debug notice about the precedence",
			Args: []string{"--debug", "--unit-separator= ", "--to=si", "1000"},
			Want: "1.0 k\n",
			WantErr: "numfmt: field delimiters have higher precedence than unit " +
				"separators\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunZeroTerminated(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the items of the input end with a NUL",
			Stdin: strings.NewReader("1025\x002048\x00"),
			Args:  []string{"-z", "--to=iec"},
			Want:  "1.1K\x002.0K\x00",
		},
		{
			Name: "an operand ends with a NUL too",
			Args: []string{"-z", "--to=iec", "1024"},
			Want: "1.0K\x00",
		},
		{
			Name:  "the fields of a NUL terminated item",
			Stdin: strings.NewReader("A B 1001 C\x00D E 2002 F\x00"),
			Args:  []string{"-z", "--field=3", "--to=si"},
			Want:  "A B 1.1k C\x00D E 2.1k F\x00",
		},
		{
			Name:  "a newline inside an item separates two fields",
			Stdin: strings.NewReader("A\nB 1001 C\x00D E\n2002 F\x00"),
			Args:  []string{"-z", "--field=3", "--to=si"},
			Want:  "A B 1.1k C\x00D E 2.1k F\x00",
		},
		{
			Name:  "a header item loses the NUL which ended it",
			Stdin: strings.NewReader("size\x001024\x00"),
			Args:  []string{"-z", "--header", "--to=iec"},
			Want:  "size1.0K\x00",
		},
		{
			Name:  "an item without its NUL",
			Stdin: strings.NewReader("1024"),
			Args:  []string{"-z", "--to=iec"},
			Want:  "1.0K",
		},
		{
			Name: "the long form",
			Args: []string{"--zero-terminated", "--to=si", "1000"},
			Want: "1.0k\x00",
		},
		{
			Name:  "without the option a NUL ends the line, as a C string does",
			Stdin: strings.NewReader("1234\x00foo bar\n"),
			Want:  "1234\n",
		},
	}

	testutil.Run(t, New, tests)
}

// TestRunCancelled checks that a run stops with the context error, without
// writing anything.
func TestRunCancelled(t *testing.T) {
	testutil.Cancelled(t, New, strings.NewReader("1000\n"), nil, "--to=si")
	testutil.Cancelled(t, New, strings.NewReader("1000\n"), nil, "--to=si", "1", "2")
}
