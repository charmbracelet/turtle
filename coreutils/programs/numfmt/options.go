package numfmt

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/numparse"
	"charm.land/turtle/coreutils/internal/sizeparse"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// scale names one of the unit families a number is read or written in.
type scale int

const (
	scaleNone scale = iota
	scaleAuto
	scaleSI
	scaleIEC
	scaleIECI
)

// roundMode names how the digits past the one kept settle a value.
type roundMode int

const (
	roundFromZero roundMode = iota
	roundUp
	roundDown
	roundToZero
	roundNearest
)

// invalidMode names what --invalid makes a conversion error do.
type invalidMode int

const (
	invalidAbort invalidMode = iota
	invalidFail
	invalidWarn
	invalidIgnore
)

// The limits GNU works with: 18 digits are all a number prints without
// scaling, 33 of them are all it converts, and the tenth power is the largest
// suffix.
const (
	maxPrintDigits = 18
	maxInputDigits = 33
	maxSuffixPower = 10
)

// maxOutputWidth is the most characters one number may be padded or printed
// with. GNU clamps the width of its counters and then builds the whole run, so
// a pathological argument drives an allocation and an output of the same size
// as the number it was asked to hold; refusing past this bound keeps the
// padding, the digit string and the power of ten one number needs bounded. It
// sits far above any column a text filter aligns to and far above the 5119
// digits the GNU suite prints, so no sane run reaches it.
const maxOutputWidth = 1 << 16

// valueError reports an option argument or a format string numfmt refuses,
// which GNU diagnoses on its own, without the hint to the help.
type valueError struct {
	msg string
}

func (e *valueError) Error() string { return e.msg }

// options holds what a run of numfmt selects.
type options struct {
	from      scale
	to        scale
	invalid   invalidMode
	fromUnit  *big.Int
	toUnit    *big.Int
	padding   int64
	header    uint64
	format    string
	formatSet bool
	suffix    string
	grouping  bool
	debug     bool
	operands  []string

	// delimiter and unitSep keep their Set flags to tell the empty argument,
	// which stands for the NUL byte between the fields and for no separator at
	// all, from an option which was never given.
	delimiter      string
	delimiterSet   bool
	unitSep        string
	unitSepSet     bool
	fields         []fieldRange
	fieldsSet      bool
	round          roundMode
	zeroTerminated bool
}

// The characters the long options of numfmt which have no short form of their
// own stand for.
const (
	optFrom rune = 0x100 + iota
	optFromUnit
	optTo
	optToUnit
	optPadding
	optHeader
	optFormat
	optInvalid
	optGrouping
	optSuffix
	optDebug
	optField
	optRound
	optUnitSep
)

// longOptions maps the long options of numfmt to the characters they stand
// for.
var longOptions = map[string]rune{
	"debug":           optDebug,
	"delimiter":       'd',
	"field":           optField,
	"format":          optFormat,
	"from":            optFrom,
	"from-unit":       optFromUnit,
	"grouping":        optGrouping,
	"header":          optHeader,
	"invalid":         optInvalid,
	"padding":         optPadding,
	"round":           optRound,
	"suffix":          optSuffix,
	"to":              optTo,
	"to-unit":         optToUnit,
	"unit-separator":  optUnitSep,
	"zero-terminated": 'z',
}

// optSet describes the options of numfmt. The argument of --header only
// counts when it's attached, so an operand which follows the option stays an
// operand.
var optSet = getopt.Set{
	Valued: "d" + string([]rune{
		optFrom, optFromUnit, optTo, optToUnit, optPadding, optFormat, optInvalid,
		optSuffix, optField, optRound, optUnitSep,
	}),
	Optional: string(optHeader),
	Long:     longOptions,
}

// usage describes the options of numfmt.
const usage = `Usage: numfmt [OPTION]... [NUMBER]...
Reformat NUMBER(s), or the numbers from standard input if none are specified.

      --debug
         print warnings about invalid input
  -d, --delimiter=X
         use the character X instead of whitespace for field delimiter; an
         empty X takes a whole line as one field
      --field=FIELDS
         convert the numbers in these input fields (default=1); see FIELDS
         below for details
      --format=FORMAT
         use printf style floating-point FORMAT, which must hold one '%f'
         directive with only the quote, '-', '0', width and precision
         modifiers
      --from=UNIT
         auto-scale input numbers to UNITs; default is 'none'; see UNIT below
      --from-unit=N
         specify the input unit size (instead of the default 1)
      --grouping
         use grouping of digits in the output numbers, e.g. 1,000,000; no
         locale is read here, so no separator is ever printed
      --header[=N]
         print (without converting) the first N header lines; N defaults to 1
         if not specified
      --invalid=MODE
         failure mode for invalid numbers; MODE can be: abort (default), fail,
         warn, ignore
      --padding=N
         pad the output to N characters; positive N will right-align, negative
         N will left-align; padding is ignored if the output is wider than N;
         the default is to automatically pad if a whitespace is found
      --round=METHOD
         use METHOD for rounding when scaling; METHOD can be: up, down,
         from-zero (default), towards-zero, nearest
      --suffix=SUFFIX
         add SUFFIX to output numbers, and accept an optional SUFFIX in input
         numbers
      --to=UNIT
         auto-scale output numbers to UNITs; see UNIT below
      --to-unit=N
         the output unit size (instead of the default 1)
      --unit-separator=SEP
         support a separator SEP between number and unit, with --from or --to
         auto-scaled units; by default a blank is accepted on input and no
         separator is printed on output
  -z, --zero-terminated
         delimit items with a zero byte rather than a newline, and treat the
         newline character as a field separator
` + stdopts.Tail + `
FIELDS supports cut(1) style field ranges:
  N    N'th field, counted from 1
  N-   from N'th field, to end of line
  N-M  from N'th to M'th field (inclusive)
  -M   from first to M'th field (inclusive)
  -    all fields
Multiple fields and ranges can be separated with commas.

UNIT options:
  none       no auto-scaling is done; suffixes will trigger an error
  auto       --from only; accept an optional single/two letter suffix:
               1K = 1000, 1k = 1000,
               1Ki = 1024,
               1M = 1000000,
               1Mi = 1048576,
  si         accept optional single letter suffix:
               1k = 1000, 1K = 1000,
               1M = 1000000,
               ...
  iec        accept optional single letter suffix:
               1K = 1024, 1k = 1024,
               1M = 1048576,
               ...
  iec-i      accept optional two-letter suffix:
               1Ki = 1024, 1ki = 1024,
               1Mi = 1048576,
               ...

FORMAT must be suitable for printing one floating-point argument '%f'.
Optional quote (%'f) will enable --grouping, which prints no separator without
a locale to read grouping rules from.
Optional width value (%10f) will pad output. Optional zero (%010f) width
will zero pad the number. Optional negative values (%-10f) will left align.
Optional precision (%.1f) will override the input determined precision.

Exit status is 0 if all input numbers were successfully converted. By
default, numfmt will stop at the first conversion error with exit status 2.
With --invalid='fail' a warning is printed for each conversion error and the
exit status is 2. With --invalid='warn' each conversion error is diagnosed,
but the exit status is 0. With --invalid='ignore' conversion errors are not
diagnosed and the exit status is 0.
`

// The names --from, --to, --invalid and --round take, which GNU matches by an
// unambiguous prefix. Only --from takes auto.
var (
	fromNames    = []string{"none", "auto", "si", "iec", "iec-i"}
	fromKinds    = []scale{scaleNone, scaleAuto, scaleSI, scaleIEC, scaleIECI}
	toNames      = []string{"none", "si", "iec", "iec-i"}
	toKinds      = []scale{scaleNone, scaleSI, scaleIEC, scaleIECI}
	invalidNames = []string{"abort", "fail", "warn", "ignore"}
	invalidKinds = []invalidMode{invalidAbort, invalidFail, invalidWarn, invalidIgnore}
	roundNames   = []string{"up", "down", "from-zero", "towards-zero", "nearest"}
	roundKinds   = []roundMode{roundUp, roundDown, roundFromZero, roundToZero, roundNearest}
)

// parseFlags parses the options and the operands. As GNU getopt does, it takes
// the options which stand after the operands, and the value last given for an
// option wins.
func parseFlags(args []string) (options, error) {
	// The first field alone holds the number, unless --field says otherwise.
	opts := options{
		fromUnit: big.NewInt(1),
		toUnit:   big.NewInt(1),
		fields:   []fieldRange{{lo: 1, hi: 1}},
	}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case optFrom:
			from, err := matchName(value, "--from", fromNames, fromKinds)
			if err != nil {
				return err
			}
			opts.from = from
		case optTo:
			to, err := matchName(value, "--to", toNames, toKinds)
			if err != nil {
				return err
			}
			opts.to = to
		case optInvalid:
			mode, err := matchName(value, "--invalid", invalidNames, invalidKinds)
			if err != nil {
				return err
			}
			opts.invalid = mode
		case optFromUnit:
			unit, err := parseUnit(value)
			if err != nil {
				return err
			}
			opts.fromUnit = unit
		case optToUnit:
			unit, err := parseUnit(value)
			if err != nil {
				return err
			}
			opts.toUnit = unit
		case 'd':
			return opts.setDelimiter(value)
		case optField:
			return opts.setFields(value)
		case optRound:
			round, err := matchName(value, "--round", roundNames, roundKinds)
			if err != nil {
				return err
			}
			opts.round = round
		case optUnitSep:
			opts.unitSep, opts.unitSepSet = value, true
		case 'z':
			opts.zeroTerminated = true
		case optPadding:
			return opts.setPadding(value)
		case optHeader:
			return opts.setHeader(value)
		case optFormat:
			opts.format, opts.formatSet = value, true
		case optGrouping:
			opts.grouping = true
		case optSuffix:
			opts.suffix = value
		case optDebug:
			opts.debug = true
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return options{}, err
	}
	opts.operands = operands
	return opts, nil
}

// setDelimiter keeps the character which separates the fields of an input. The
// empty argument stands for the NUL byte, which makes a whole line one field.
func (o *options) setDelimiter(value string) error {
	if _, size := utf8.DecodeRuneInString(value); value != "" && size != len(value) {
		return &valueError{"the delimiter must be a single character"}
	}
	o.delimiter, o.delimiterSet = value, true
	return nil
}

// setFields keeps the ranges of the --field argument. Only one of them drives
// a run, as the ranges of a second one could not be told from the first.
func (o *options) setFields(value string) error {
	if o.fieldsSet {
		return &valueError{"multiple field specifications"}
	}
	ranges, err := parseFields(value)
	if err != nil {
		return err
	}
	o.fields, o.fieldsSet = ranges, true
	return nil
}

func (o *options) setPadding(value string) error {
	n, err := numparse.Signed(value)
	if err != nil || n == 0 || n > maxOutputWidth || n < -maxOutputWidth {
		return &valueError{fmt.Sprintf("invalid padding value '%s'", value)}
	}
	o.padding = n
	return nil
}

func (o *options) setHeader(value string) error {
	if value == "" {
		o.header = 1
		return nil
	}
	// The count reaches as far as the largest one the machine holds, which is
	// how wide GNU reads it.
	bad := &valueError{fmt.Sprintf("invalid header value '%s'", value)}
	if !numparse.AllDigits(value) {
		return bad
	}
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil || n == 0 {
		return bad
	}
	o.header = n
	return nil
}

// fieldRange is one of the cut-style ranges the --field argument holds, with
// an open upper bound kept as the largest count there is.
type fieldRange struct {
	lo, hi uint64
}

// maxField ends a range which runs to the last field of a line. It is also the
// number a range may not name, since naming it means running past the end.
const maxField = ^uint64(0)

// parseFields reads the field numbers and ranges of --field: N, N-, N-M, -M
// and -, the separators cut takes.
func parseFields(value string) ([]fieldRange, error) {
	var ranges []fieldRange
	i := 0
	for {
		i = skipBlanks(value, i)
		lo, hi, next, err := parseRange(value, i)
		if err != nil {
			return nil, err
		}
		if lo == 0 || hi == 0 {
			return nil, errors.New("fields are numbered from 1")
		}
		if hi != maxField && lo > hi {
			return nil, errors.New("invalid decreasing range")
		}
		ranges, i = append(ranges, fieldRange{lo, hi}), next
		after := skipBlanks(value, i)
		if after == len(value) {
			return ranges, nil
		}
		// A comma separates two ranges, and so does a blank on its own: the
		// list cut takes both.
		if value[after] == ',' {
			i = after + 1
			continue
		}
		if after == i {
			return nil, errBadRange
		}
		i = after
	}
}

// parseRange reads one field range from i of the argument and returns its
// bounds with where the argument goes on. A bound which runs to the last field
// comes back as the largest count.
func parseRange(value string, i int) (lo, hi uint64, next int, err error) {
	if i < len(value) && value[i] == '-' {
		i++
		if i < len(value) && value[i] == '-' {
			return 0, 0, i, errBadRange
		}
		if atRangeEnd(value, i) {
			return 1, maxField, i, nil
		}
		hi, i, err = fieldNumber(value, i)
		return 1, hi, i, err
	}
	lo, i, err = fieldNumber(value, i)
	if err != nil {
		return 0, 0, i, err
	}
	hi = lo
	if i < len(value) && value[i] == '-' {
		i++
		if atRangeEnd(value, i) {
			return lo, maxField, i, nil
		}
		hi, i, err = fieldNumber(value, i)
	}
	return lo, hi, i, err
}

// atRangeEnd reports where a bound is missing, which leaves the range open.
func atRangeEnd(value string, i int) bool {
	return i == len(value) || value[i] == ',' || isBlank(value[i])
}

// errBadRange reports anything between two ranges which is neither of the
// separators they take.
var errBadRange = errors.New("invalid field range")

// fieldNumber reads one field number and returns it with where the argument
// goes on.
func fieldNumber(value string, i int) (uint64, int, error) {
	start := i
	for i < len(value) && numparse.IsDigit(value[i]) {
		i++
	}
	if start == i {
		return 0, i, fmt.Errorf("invalid field value '%s'", value[start:])
	}
	n, err := strconv.ParseUint(value[start:i], 10, 64)
	if err != nil || maxField <= n {
		return 0, i, fmt.Errorf("field number '%s' is too large", value[start:i])
	}
	return n, i, nil
}

// skipBlanks returns where the run of blanks which starts at i of a field list
// ends.
func skipBlanks(value string, i int) int {
	for i < len(value) && isBlank(value[i]) {
		i++
	}
	return i
}

// includes reports whether a field of a line is one of the selected ranges.
func (o *options) includes(field uint64) bool {
	for _, r := range o.fields {
		if r.lo <= field && field <= r.hi {
			return true
		}
	}
	return false
}

// matchName returns the value an option argument names, which an unambiguous
// prefix of one of them selects too.
func matchName[T any](value, opt string, names []string, kinds []T) (T, error) {
	var found T
	matches := 0
	for i, name := range names {
		if name == value {
			return kinds[i], nil
		}
		if strings.HasPrefix(name, value) {
			found, matches = kinds[i], matches+1
		}
	}
	switch matches {
	case 1:
		return found, nil
	case 0:
		return found, fmt.Errorf("invalid argument '%s' for '%s'", value, opt)
	}
	return found, fmt.Errorf("ambiguous argument '%s' for '%s'", value, opt)
}

// parseUnit reads the size of --from-unit and --to-unit: a decimal number with
// an optional suffix, which scales by the powers of 1000 unless the suffix
// carries the i of the IEC names. The number may be left out, standing for
// one, and a size past the machine's counters isn't taken.
func parseUnit(value string) (*big.Int, error) {
	digits, suffix := splitDigits(value)
	if digits == "" && suffix == "" {
		return nil, unitError(value)
	}
	mult, ok := unitMultiplier(suffix)
	if !ok {
		return nil, unitError(value)
	}
	n := big.NewInt(1)
	if digits != "" {
		n = digitsValue(digits)
	}
	unit := mult.Mul(mult, n)
	if unit.Sign() == 0 || !unit.IsUint64() {
		return nil, unitError(value)
	}
	return unit, nil
}

// unitMultiplier returns what a unit suffix scales by: the powers of 1000 of a
// plain letter, the ones of 1024 of a letter which carries the i.
func unitMultiplier(suffix string) (*big.Int, bool) {
	if suffix == "" {
		return big.NewInt(1), true
	}
	power := suffixPower(suffix[0])
	if power == 0 {
		return nil, false
	}
	base := int64(1000)
	switch suffix[1:] {
	case "":
	case "i":
		base = 1024
	default:
		return nil, false
	}
	return new(big.Int).Exp(big.NewInt(base), big.NewInt(int64(power)), nil), true
}

// suffixPower returns the power a suffix letter stands for, or zero when it
// isn't one. Only the kilo letter comes in both cases, as the suffix list of
// numfmt holds the other ones in uppercase alone. The bool which
// sizeparse.Power also reports says whether the multiplier fits an int64,
// which numfmt doesn't care for: it scales with values of its own width.
func suffixPower(letter byte) int {
	if letter >= 'a' && letter <= 'z' && letter != 'k' {
		return 0
	}
	power, _ := sizeparse.Power(letter, 1024)
	return power
}

// splitDigits returns the leading decimal digits of a word and the rest.
func splitDigits(value string) (digits, rest string) {
	i := 0
	for i < len(value) && numparse.IsDigit(value[i]) {
		i++
	}
	return value[:i], value[i:]
}

func unitError(value string) error {
	return &valueError{fmt.Sprintf("invalid unit size: '%s'", value)}
}
