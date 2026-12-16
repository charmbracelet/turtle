package fmt

import (
	"fmt"
	"strings"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/numparse"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// options holds the parsed command line options.
type options struct {
	width      int
	goal       int
	crown      bool
	tagged     bool
	splitOnly  bool
	uniform    bool
	prefix     string
	prefixLead int
	prefixFull int
	prefixSet  bool
	goalRaw    string
	widthSet   bool
	goalSet    bool
}

// setPrefix follows set_prefix in fmt.c: the argument's spaces are
// trimmed, the stripped lead becoming required before the prefix and the
// stripped tail becoming required whitespace after it.
func (o *options) setPrefix(raw string) {
	o.prefixSet = true
	o.prefixLead = len(raw) - len(strings.TrimLeft(raw, " "))
	p := raw[o.prefixLead:]
	o.prefixFull = len(p)
	o.prefix = strings.TrimRight(p, " ")
}

// matchPrefix reports whether a line carries the prefix and is thus
// subject to formatting, returning the count of characters consumed from
// it for a failed copy_rest. The set_prefix lead is required even when the
// trimmed prefix comes out empty.
func (o options) matchPrefix(ws, rest string) (int, bool) {
	if len(ws) < o.prefixLead {
		return 0, false
	}
	if o.prefix == "" {
		return 0, true
	}
	matched := commonPrefix(rest, o.prefix)
	if matched < len(o.prefix) {
		return matched, false
	}
	return matched, countBlanks(rest[matched:]) >= o.prefixFull-len(o.prefix)
}

// status1Error wraps the GNU numeric diagnostic, which fmt reports with
// status 1 and without the try-help hint.
type status1Error struct {
	err error
}

func (e status1Error) Error() string { return e.err.Error() }

func (e status1Error) Unwrap() error { return e.err }

// hint1Error wraps a usage diagnostic that fmt.c also exits 1 with, after
// closing it with the try-help hint.
type hint1Error struct {
	err error
}

func (e hint1Error) Error() string { return e.err.Error() }

func (e hint1Error) Unwrap() error { return e.err }

// setup derives the goal and the width left out, as fmt.c does: the width
// defaults to 75, the goal to LEEWAY percent less, and a goal given alone
// widens the width to it plus 10. A goal is bound to the width in effect
// before that widening, exactly as the range given to xdectoumax is.
func (o *options) setup() error {
	if o.goalSet {
		if o.goal > o.width {
			return status1Error{fmt.Errorf("invalid goal: %s", quote(o.goalRaw))}
		}
		if !o.widthSet {
			o.width = o.goal + 10
		}
		return nil
	}
	o.goal = o.width * (2*(100-leeway) + 1) / 200
	return nil
}

var longOptions = map[string]rune{
	"crown-margin":     'c',
	"tagged-paragraph": 't',
	"width":            'w',
	"goal":             'g',
	"prefix":           'p',
	"split-only":       's',
	"uniform-spacing":  'u',
}

var optSet = getopt.Set{Valued: "wgp", Long: longOptions}

const usage = `Usage: fmt [-WIDTH] [OPTION]... [FILE]...
Reformat each paragraph in the FILE(s), writing to standard output.
The option -WIDTH is an abbreviated form of --width=DIGITS.
With no FILE, or when FILE is -, read standard input.

  -c
  --crown-margin
         preserve the indentation of the first two lines within a
         paragraph, and align the left margin of each later line with
         that of the second
  -g
  --goal=GOAL
         try to make lines GOAL characters wide, 7% shorter than the
         width by default
  -p
  --prefix=PREFIX
         reformat only lines beginning with PREFIX, reattaching the
         prefix to reformatted lines, and pass the others through
  -s
  --split-only
         split long lines, but do not refill
  -t
  --tagged-paragraph
         like crown margin, except that a first line indented like the
         second stands as a one-line paragraph
  -u
  --uniform-spacing
         one space between words, two after sentences
  -w
  --width=WIDTH
         maximum line width, 75 characters by default, or GOAL plus 10
         when only -g is given
` + stdopts.Tail

// legacyWidth splits the old plain form of the width, a dash followed by a
// digit, as fmt.c recognizes it in the first argument alone. The rest is
// validated as a width, so a mixed value like -72x errors like GNU's.
func legacyWidth(s string) (string, bool) {
	if len(s) > 1 && s[0] == '-' && numparse.IsDigit(s[1]) {
		return s[1:], true
	}
	return "", false
}

func parseFlags(args []string) (options, []string, error) {
	opts := options{width: defaultWidth}
	if len(args) > 0 {
		if digits, ok := legacyWidth(args[0]); ok {
			n, err := parseDim("width", digits)
			if err != nil {
				return opts, nil, err
			}
			opts.width, opts.widthSet = n, true
			args = args[1:]
		}
	}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'c':
			opts.crown = true
		case 'g':
			n, err := parseDim("goal", value)
			if err != nil {
				return err
			}
			opts.goal, opts.goalSet, opts.goalRaw = n, true, value
		case 'p':
			opts.setPrefix(value)
		case 's':
			opts.splitOnly = true
		case 't':
			opts.tagged = true
		case 'u':
			opts.uniform = true
		case 'w':
			n, err := parseDim("width", value)
			if err != nil {
				return err
			}
			opts.width, opts.widthSet = n, true
		default:
			if opt >= '0' && opt <= '9' {
				return hint1Error{fmt.Errorf("invalid option -- %c; -WIDTH is recognized"+
					" only when it is the first\noption; use -w N instead", opt)}
			}
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return opts, operands, err
	}
	err = opts.setup()
	return opts, operands, err
}

func parseDim(name, s string) (int, error) {
	n, err := numparse.Unsigned(s)
	if err != nil || n > maxWidth {
		return 0, status1Error{fmt.Errorf("invalid %s: %s", name, quote(s))}
	}
	return int(n), nil
}

// quote shows a value the way gnulib's quote does: as it stands when it is
// a safe shell word, single quoted otherwise.
func quote(s string) string {
	if s == "" {
		return "''"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("@%+=:,./-_", c) >= 0:
		default:
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}
