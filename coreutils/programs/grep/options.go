package grep

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"

	"charm.land/turtle/coreutils/internal/glob"
)

// options holds the options of a search.
type options struct {
	mode         byte // 'B', 'E' or 'F'
	output       byte // 'o' lines, 'c' count, 'l' names, 'L' names without match or 'q' quiet
	ignoreCase   bool
	lineNum      bool
	suppress     bool
	invert       bool
	whole        bool
	words        bool
	onlyMatching bool
	byteOffset   bool

	// maxCount stops the search of an input after that many selected
	// lines; a negative one never does.
	maxCount int64

	// filename tells whether the name of an input prefixes the output
	// lines: 0 by default, 1 with -H and -1 with -h.
	filename int8

	label        string
	labelSet     bool
	initialTab   bool
	lineBuffered bool // --line-buffered
	nullName     bool // -Z
	nullData     bool // -z

	after        int64
	before       int64
	contextGiven bool // -A, -B or -C, even with zero lines
	groupSep     string
	groupSepNo   bool // --no-group-separator

	// binary tells how a binary input is handled: 0, the default,
	// suppresses its output; 'I' assumes no match; 'a' reads it as text.
	binary byte

	// dirs tells how a directory operand is handled: 0, the default, reads
	// it as a file; 's' skips it; 'R' recurses into it.
	dirs byte

	// devices tells how devices are handled: 0, the default, reads the
	// command-line ones and skips the ones met while recursing; 'r' reads
	// them all; 's' skips them all.
	devices byte

	// follow tells how symbolic links are followed while recursing: 0 and
	// 'H' follow the command-line ones only, 'L' follows every one.
	follow byte

	selectors   []selector       // --include, --exclude and --exclude-from, in order
	excludeDirs []*regexp.Regexp // --exclude-dir globs

	// color tells when the output is colored: 0 and 'n' never, 'a' when
	// the standard output is a terminal, 'y' always.
	color byte

	patternLists []string
	patternFiles []string
}

// context reports whether any context option is in effect. One asking for
// no lines still separates the groups of selected lines, as GNU grep does,
// and so does -o, which leaves the context lines out but not the groups.
func (o options) context() bool {
	return o.output == 'o' && o.contextGiven
}

// keep reports whether a file is searched, honoring the --include and
// --exclude options. When some of them match, the last one given wins;
// when none does, the file is searched unless the first one includes.
func (o options) keep(name string, depth int) bool {
	if len(o.selectors) == 0 {
		return true
	}
	base := path.Base(name)
	keep := true
	matched := false
	for _, sel := range o.selectors {
		if sel.matches(name, base, depth) {
			keep = sel.include
			matched = true
		}
	}
	if matched {
		return keep
	}
	return !o.selectors[0].include
}

// skipDir reports whether a directory is skipped, honoring --exclude-dir.
func (o options) skipDir(name string, depth int) bool {
	if len(o.excludeDirs) == 0 {
		return false
	}
	return matchesAny(name, depth, o.excludeDirs)
}

// skipDevice reports whether a device, FIFO or socket is skipped, honoring
// -D and the defaults of -r and -R.
func (o options) skipDevice(fi fs.FileInfo, depth int) bool {
	if fi.Mode()&(fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket) == 0 {
		return false
	}
	switch o.devices {
	case 's':
		return true
	case 'r':
		return false
	}
	// The default reads the devices of the command line and the ones met
	// while following every symbolic link, and skips the ones met while
	// recursing with -r.
	return depth > 0 && o.follow != 'L'
}

// matchesAny reports whether a name matches any of the given regular
// expressions, at its base name below the starting points and at any of
// its trailing parts there.
func matchesAny(name string, depth int, res []*regexp.Regexp) bool {
	for _, re := range res {
		if depth > 0 {
			if re.MatchString(path.Base(name)) {
				return true
			}
			continue
		}
		if matchSuffix(re, name) {
			return true
		}
	}
	return false
}

// selector is one --include, --exclude or --exclude-from option, in the
// order given.
type selector struct {
	re       *regexp.Regexp
	include  bool
	file     string // the --exclude-from file to expand
	fromFile bool
}

// matches reports whether the selector matches a file: at its base name
// below the starting points, and at any of its trailing parts there.
func (s selector) matches(name, base string, depth int) bool {
	if depth > 0 {
		return s.re.MatchString(base)
	}
	return matchSuffix(s.re, name)
}

// matchSuffix reports whether re matches a name or any trailing part of it
// that starts after a slash.
func matchSuffix(re *regexp.Regexp, name string) bool {
	if re.MatchString(name) {
		return true
	}
	for i := 0; i+1 < len(name); i++ {
		if name[i] == '/' && re.MatchString(name[i+1:]) {
			return true
		}
	}
	return false
}

// addSelector compiles and appends one --include or --exclude pattern.
func (o *options) addSelector(pattern string, include bool) error {
	re, err := glob.Compile(pattern, false)
	if err != nil {
		return err
	}
	o.selectors = append(o.selectors, selector{re: re, include: include})
	return nil
}

// count parses the argument of a context or max count option. A negative
// max count means infinity, and values outside int64 clamp or fail as GNU
// grep does.
func count(value string, max bool) (int64, error) {
	s := strings.TrimLeft(value, " \t\n\v\f\r")
	n, err := strconv.ParseInt(s, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		switch {
		case !strings.HasPrefix(s, "-"):
			return math.MaxInt64, nil
		case max:
			return -1, nil
		}
	} else if err == nil {
		if max {
			if n < 0 {
				return -1, nil
			}
			return n, nil
		}
		if n >= 0 {
			return n, nil
		}
	}
	if max {
		return 0, fmt.Errorf("invalid max count '%s'", value)
	}
	return 0, fmt.Errorf("invalid context length argument '%s'", value)
}

// expandContextArgs rewrites the old-style -NUM context options, which
// getopt can't describe, into their --context=NUM form. It walks the whole
// option syntax, including operands and short groups, so the argument of a
// valued option is never taken for one.
func expandContextArgs(args []string) ([]string, error) {
	valuedShort := "efmABCdD"
	valuedLong := map[string]bool{
		"regexp": true, "file": true, "max-count": true,
		"after-context": true, "before-context": true, "context": true,
		"devices": true, "directories": true, "exclude": true,
		"exclude-from": true, "exclude-dir": true, "label": true,
		"binary-files": true, "group-separator": true,
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			return append(out, args[i:]...), nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			out = append(out, arg)
		case strings.HasPrefix(arg, "--"):
			out = append(out, arg)
			name, _, given := strings.Cut(arg[2:], "=")
			if !given && valuedLong[name] && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		default:
			// Digits in a short group are context options; the group
			// ends at a valued option, whose argument may come next.
			for j := 1; j < len(arg); {
				c := arg[j]
				if c >= '0' && c <= '9' {
					k := j + 1
					for k < len(arg) && arg[k] >= '0' && arg[k] <= '9' {
						k++
					}
					digits := arg[j:k]
					if _, err := strconv.ParseInt(digits, 10, 64); err != nil {
						return nil, fmt.Errorf("invalid context length argument '%s'", digits)
					}
					out = append(out, "--context="+digits)
					j = k
					continue
				}
				if strings.IndexByte(valuedShort, c) >= 0 {
					out = append(out, "-"+arg[j:])
					if j+1 == len(arg) && i+1 < len(args) {
						i++
						out = append(out, args[i])
					}
					break
				}
				if c == '-' {
					return nil, fmt.Errorf("invalid option -- '-'")
				}
				out = append(out, "-"+string(c))
				j++
			}
		}
	}
	return out, nil
}
