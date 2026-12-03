package mv

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

var (
	oldTime   = time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	newTime   = time.Date(2005, 6, 7, 8, 9, 10, 0, time.UTC)
	otherTime = time.Date(1999, 12, 31, 23, 59, 58, 0, time.UTC)
)

type testCase struct {
	name     string
	files    fsx.MemoryFS
	fsys     fsx.FS
	wd       string
	stdin    string
	args     []string
	want     map[string]string
	wantMode map[string]fs.FileMode
	wantTime map[string]time.Time
	present  []string
	absent   []string
	wantOut  string
	wantErr  string
	wantExit int
}

// runCase runs one case, checking the modification and access times of the
// moved files itself, as the shared runner only knows the modification ones.
func runCase(t *testing.T, test testCase) {
	t.Helper()

	fsys := test.fsys
	if fsys == nil {
		fsys = test.files
	}
	testutil.Once(t, New, testutil.Case{
		Name:      test.name,
		FS:        fsys,
		Dir:       test.wd,
		Stdin:     strings.NewReader(test.stdin),
		Args:      test.args,
		Want:      test.wantOut,
		WantFiles: test.want,
		WantMode:  test.wantMode,
		Present:   test.present,
		Absent:    test.absent,
		WantErr:   test.wantErr,
		WantExit:  test.wantExit,
	})

	for name, want := range test.wantTime {
		fi, err := fs.Stat(test.files, name)
		if err != nil {
			t.Errorf("Stat(%q) error = %v", name, err)
			continue
		}
		if got := fi.ModTime(); !got.Equal(want) {
			t.Errorf("%s modified time = %v, want %v", name, got, want)
		}
		if got, ok := fsx.Atime(fi); ok && !got.Equal(want) {
			t.Errorf("%s access time = %v, want %v", name, got, want)
		}
	}
}

func TestRunDefaults(t *testing.T) {
	tests := []testCase{
		{
			name:     "moves a file to a new name",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("hello"), Mode: 0o604, ModTime: oldTime}},
			args:     []string{"a.txt", "b.txt"},
			want:     map[string]string{"b.txt": "hello"},
			wantMode: map[string]fs.FileMode{"b.txt": 0o604},
			wantTime: map[string]time.Time{"b.txt": oldTime},
			absent:   []string{"a.txt"},
		},
		{
			name:   "overwrites an existing file",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:   []string{"a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:    "moves a file into an existing directory",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("hello")}, "d/keep.txt": {Data: []byte("keep")}},
			args:    []string{"a.txt", "d"},
			want:    map[string]string{"d/a.txt": "hello"},
			present: []string{"d/keep.txt"},
			absent:  []string{"a.txt"},
		},
		{
			name:   "moves multiple files into a directory",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "b.txt": {Data: []byte("b")}, "d/keep.txt": {}},
			args:   []string{"a.txt", "b.txt", "d"},
			want:   map[string]string{"d/a.txt": "a", "d/b.txt": "b"},
			absent: []string{"a.txt", "b.txt"},
		},
		{
			name:  "a trailing slash on the target is ignored",
			files: fsx.MemoryFS{"a.txt": {Data: []byte("hello")}, "d/keep.txt": {}},
			args:  []string{"a.txt", "d/"},
			want:  map[string]string{"d/a.txt": "hello"},
		},
		{
			name:   "a path with a directory component moves to its base name",
			files:  fsx.MemoryFS{"sub/a.txt": {Data: []byte("hello")}, "d/keep.txt": {}},
			args:   []string{"sub/a.txt", "d"},
			want:   map[string]string{"d/a.txt": "hello"},
			absent: []string{"sub/a.txt"},
		},
		{
			name:     "keeps moving after a failing source",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("hello")}, "d/keep.txt": {}},
			args:     []string{"missing.txt", "a.txt", "d"},
			want:     map[string]string{"d/a.txt": "hello"},
			wantErr:  "mv: cannot stat 'missing.txt': file does not exist\n",
			wantExit: 1,
		},
		{
			name:     "a missing source is an error",
			files:    fsx.MemoryFS{},
			args:     []string{"missing.txt", "b.txt"},
			absent:   []string{"b.txt"},
			wantErr:  "mv: cannot stat 'missing.txt': file does not exist\n",
			wantExit: 1,
		},
		{
			name:     "a missing destination parent is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"a.txt", "nodir/b.txt"},
			present:  []string{"a.txt"},
			absent:   []string{"nodir"},
			wantErr:  "mv: cannot move 'a.txt' to 'nodir/b.txt': file does not exist\n",
			wantExit: 1,
		},
		{
			name:     "a destination under a file is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}, "f.txt": {Data: []byte("y")}},
			args:     []string{"a.txt", "f.txt/b.txt"},
			present:  []string{"a.txt", "f.txt"},
			wantErr:  "mv: cannot stat 'f.txt/b.txt': not a directory\n",
			wantExit: 1,
		},
		{
			name:   "moves a directory with its contents",
			files:  fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}, "d/sub/g.txt": {Data: []byte("g")}},
			args:   []string{"d", "e"},
			want:   map[string]string{"e/f.txt": "f", "e/sub/g.txt": "g"},
			absent: []string{"d"},
		},
		{
			name:    "moves a directory into an existing directory",
			files:   fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}, "e/keep.txt": {Data: []byte("keep")}},
			args:    []string{"d", "e"},
			want:    map[string]string{"e/d/f.txt": "f"},
			present: []string{"e/keep.txt"},
			absent:  []string{"d"},
		},
		{
			name:    "replaces an empty directory with a directory",
			files:   fsx.MemoryFS{"d1/f.txt": {Data: []byte("f")}, "e/d1": {Mode: fs.ModeDir}},
			args:    []string{"d1", "e"},
			want:    map[string]string{"e/d1/f.txt": "f"},
			absent:  []string{"d1"},
			present: []string{"e"},
		},
		{
			name:     "a directory onto a non-empty directory is an error",
			files:    fsx.MemoryFS{"d1/f.txt": {Data: []byte("f")}, "e/d1/keep.txt": {Data: []byte("keep")}},
			args:     []string{"d1", "e"},
			present:  []string{"d1/f.txt", "e/d1/keep.txt"},
			wantErr:  "mv: cannot move 'd1' to 'e/d1': directory not empty\n",
			wantExit: 1,
		},
		{
			name:     "a file onto a directory is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}, "d/a.txt": {Mode: fs.ModeDir}},
			args:     []string{"a.txt", "d"},
			present:  []string{"a.txt"},
			wantErr:  "mv: cannot overwrite directory 'd/a.txt' with non-directory 'a.txt'\n",
			wantExit: 1,
		},
		{
			name:     "a directory onto a file is an error",
			files:    fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}, "file.txt": {Data: []byte("x")}},
			args:     []string{"d", "file.txt"},
			present:  []string{"d/f.txt", "file.txt"},
			wantErr:  "mv: cannot overwrite non-directory 'file.txt' with directory 'd'\n",
			wantExit: 1,
		},
		{
			name:     "a file onto itself is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"a.txt", "a.txt"},
			present:  []string{"a.txt"},
			wantErr:  "mv: 'a.txt' and 'a.txt' are the same file\n",
			wantExit: 1,
		},
		{
			name:     "an equivalent path is still the same file",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"a.txt", "./a.txt"},
			present:  []string{"a.txt"},
			wantErr:  "mv: 'a.txt' and './a.txt' are the same file\n",
			wantExit: 1,
		},
		{
			name:     "a file into the directory holding it is the same file",
			files:    fsx.MemoryFS{"d/a.txt": {Data: []byte("x")}},
			args:     []string{"d/a.txt", "d"},
			present:  []string{"d/a.txt"},
			wantErr:  "mv: 'd/a.txt' and 'd/a.txt' are the same file\n",
			wantExit: 1,
		},
		{
			name:     "a file into the working directory is the same file",
			files:    fsx.MemoryFS{"f.txt": {Data: []byte("x")}},
			args:     []string{"f.txt", "."},
			present:  []string{"f.txt"},
			wantErr:  "mv: 'f.txt' and 'f.txt' are the same file\n",
			wantExit: 1,
		},
		{
			name:     "a directory into itself is an error",
			files:    fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}},
			args:     []string{"d", "d"},
			present:  []string{"d/f.txt"},
			wantErr:  "mv: cannot move a directory, 'd', into itself, 'd/d'\n",
			wantExit: 1,
		},
		{
			name:     "a directory into its own subdirectory is an error",
			files:    fsx.MemoryFS{"d/sub/x": {Data: []byte("x")}},
			args:     []string{"d", "d/sub"},
			present:  []string{"d/sub/x"},
			wantErr:  "mv: cannot move a directory, 'd', into itself, 'd/sub/d'\n",
			wantExit: 1,
		},
		{
			name:   "a trailing slash on the source is ignored",
			files:  fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}, "e/keep.txt": {}},
			args:   []string{"d/", "e"},
			want:   map[string]string{"e/d/f.txt": "f"},
			absent: []string{"d"},
		},
		{
			name:   "a trailing dot on the source names the directory",
			files:  fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}},
			args:   []string{"d/.", "e"},
			want:   map[string]string{"e/f.txt": "f"},
			absent: []string{"d"},
		},
		{
			name:    "moves an empty file",
			files:   fsx.MemoryFS{"a.txt": {}},
			args:    []string{"a.txt", "b.txt"},
			want:    map[string]string{"b.txt": ""},
			absent:  []string{"a.txt"},
			present: []string{"b.txt"},
		},
		{
			name:   "moves contents with any bytes",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte{0, 1, 2, 0xff, '\n'}}},
			args:   []string{"a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "\x00\x01\x02\xff\n"},
			absent: []string{"a.txt"},
		},
		{
			name:   "a dash names a file",
			files:  fsx.MemoryFS{"-": {Data: []byte("dash")}},
			args:   []string{"-", "b.txt"},
			want:   map[string]string{"b.txt": "dash"},
			absent: []string{"-"},
		},
		{
			name:   "options end at a double dash",
			files:  fsx.MemoryFS{"-i": {Data: []byte("dash i")}},
			args:   []string{"--", "-i", "b.txt"},
			want:   map[string]string{"b.txt": "dash i"},
			absent: []string{"-i"},
		},
		{
			name:   "relative paths resolve inside the working directory",
			wd:     "base",
			files:  fsx.MemoryFS{"base/a.txt": {Data: []byte("rel")}},
			args:   []string{"a.txt", "b.txt"},
			want:   map[string]string{"base/b.txt": "rel"},
			absent: []string{"base/a.txt"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunDirectoryModeAndTimes(t *testing.T) {
	tests := []testCase{
		{
			name:     "the moved tree keeps its modes and times",
			files:    fsx.MemoryFS{"d": {Mode: fs.ModeDir | 0o750, ModTime: oldTime}, "d/f.txt": {Data: []byte("f"), Mode: 0o640, ModTime: oldTime}},
			args:     []string{"d", "e"},
			want:     map[string]string{"e/f.txt": "f"},
			wantMode: map[string]fs.FileMode{"e": fs.ModeDir | 0o750, "e/f.txt": 0o640},
			wantTime: map[string]time.Time{"e": oldTime, "e/f.txt": oldTime},
		},
		{
			name:     "nested directories keep their modes and times",
			files:    fsx.MemoryFS{"d": {Mode: fs.ModeDir | 0o755}, "d/sub": {Mode: fs.ModeDir | 0o710, ModTime: otherTime}, "d/sub/g.txt": {Data: []byte("g"), ModTime: oldTime}},
			args:     []string{"d", "e"},
			want:     map[string]string{"e/sub/g.txt": "g"},
			wantMode: map[string]fs.FileMode{"e/sub": fs.ModeDir | 0o710},
			wantTime: map[string]time.Time{"e/sub": otherTime, "e/sub/g.txt": oldTime},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunInteractive(t *testing.T) {
	tests := []testCase{
		{
			name:    "prompts and overwrites when affirmative",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "y\n",
			args:    []string{"-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:    "a capital answer is affirmative too",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "Y\n",
			args:    []string{"-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:    "declines on a negative answer",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "n\n",
			args:    []string{"-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:    "declines on any other answer",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "maybe\n",
			args:    []string{"-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:    "declines at the end of the input",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:    []string{"-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:   "doesn't prompt when the destination doesn't exist",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}},
			args:   []string{"-i", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:    "prompts for every existing destination",
			files:   fsx.MemoryFS{"a1": {Data: []byte("1")}, "a2": {Data: []byte("2")}, "d/a1": {Data: []byte("old1")}, "d/a2": {Data: []byte("old2")}},
			stdin:   "y\nn\n",
			args:    []string{"-i", "a1", "a2", "d"},
			want:    map[string]string{"d/a1": "1", "d/a2": "old2"},
			absent:  []string{"a1"},
			present: []string{"a2"},
			wantErr: "mv: overwrite 'd/a1'? mv: overwrite 'd/a2'? ",
		},
		{
			name:     "a directory into itself doesn't prompt",
			files:    fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}},
			args:     []string{"-i", "d", "d"},
			present:  []string{"d/f.txt"},
			wantErr:  "mv: cannot move a directory, 'd', into itself, 'd/d'\n",
			wantExit: 1,
		},
		{
			name:     "a destination directory doesn't prompt",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}, "d/a.txt": {Mode: fs.ModeDir}},
			args:     []string{"-i", "a.txt", "d"},
			present:  []string{"a.txt"},
			wantErr:  "mv: cannot overwrite directory 'd/a.txt' with non-directory 'a.txt'\n",
			wantExit: 1,
		},
		{
			name:   "f cancels an earlier i",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:   []string{"-if", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:    "i cancels an earlier f",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "n\n",
			args:    []string{"-fi", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:    "the last of the i options wins",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "n\n",
			args:    []string{"-i", "-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunInteractiveWithoutStdin(t *testing.T) {
	files := fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}}
	stderr := new(bytes.Buffer)
	rt := &coreutils.Runtime{Stderr: stderr, FS: files}

	if err := New(rt).Run(t.Context(), "-i", "a.txt", "b.txt"); err != nil {
		t.Errorf("Run() error = %v, want nil", err)
	}
	if want := "mv: overwrite 'b.txt'? "; stderr.String() != want {
		t.Errorf("Run() stderr = %q, want %q", stderr.String(), want)
	}
	if got, err := fs.ReadFile(files, "b.txt"); err != nil || string(got) != "old" {
		t.Errorf("ReadFile(%q) = %q, %v, want %q", "b.txt", got, err, "old")
	}
	if _, err := fs.Stat(files, "a.txt"); err != nil {
		t.Errorf("Stat(%q) error = %v, want it to still exist", "a.txt", err)
	}
}

func TestRunNoClobber(t *testing.T) {
	tests := []testCase{
		{
			name:    "skips an existing destination silently",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:    []string{"-n", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
		},
		{
			name:   "moves when the destination is missing",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}},
			args:   []string{"-n", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:    "skips only the existing destinations",
			files:   fsx.MemoryFS{"a1": {Data: []byte("1")}, "a2": {Data: []byte("2")}, "d/a1": {Data: []byte("old1")}},
			args:    []string{"-n", "a1", "a2", "d"},
			want:    map[string]string{"d/a2": "2"},
			absent:  []string{"a2"},
			present: []string{"a1", "d/a1"},
		},
		{
			name:    "n wins over an earlier i",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "y\n",
			args:    []string{"-in", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
		},
		{
			name:    "i wins over an earlier n",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "y\n",
			args:    []string{"-ni", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:   "f wins over an earlier n",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:   []string{"-nf", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:    "the long form skips an existing destination",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:    []string{"--no-clobber", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunUpdate(t *testing.T) {
	tests := []testCase{
		{
			name:   "moves when the destination is missing",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new"), ModTime: newTime}},
			args:   []string{"-u", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:   "moves when the source is newer",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new"), ModTime: newTime}, "b.txt": {Data: []byte("old"), ModTime: oldTime}},
			args:   []string{"-u", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:    "skips when the destination is newer",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("old"), ModTime: oldTime}, "b.txt": {Data: []byte("new"), ModTime: newTime}},
			args:    []string{"-u", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			present: []string{"a.txt"},
		},
		{
			name:    "skips when the times are equal",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new"), ModTime: oldTime}, "b.txt": {Data: []byte("old"), ModTime: oldTime}},
			args:    []string{"-u", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
		},
		{
			name:   "a directory source moves regardless",
			files:  fsx.MemoryFS{"d": {Mode: fs.ModeDir, ModTime: oldTime}, "d/f.txt": {Data: []byte("f")}, "e/d": {Mode: fs.ModeDir, ModTime: newTime}},
			args:   []string{"-u", "d", "e"},
			want:   map[string]string{"e/d/f.txt": "f"},
			absent: []string{"d"},
		},
		{
			name:    "n makes u irrelevant",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new"), ModTime: newTime}, "b.txt": {Data: []byte("old"), ModTime: oldTime}},
			args:    []string{"-nu", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
		},
		{
			name:    "a newer destination is skipped without prompting",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("old"), ModTime: oldTime}, "b.txt": {Data: []byte("new"), ModTime: newTime}},
			stdin:   "y\n",
			args:    []string{"-u", "-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			present: []string{"a.txt"},
		},
		{
			name:   "the long form moves when the source is newer",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new"), ModTime: newTime}, "b.txt": {Data: []byte("old"), ModTime: oldTime}},
			args:   []string{"--update", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunVerbose(t *testing.T) {
	tests := []testCase{
		{
			name:    "reports a rename",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:    []string{"-v", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "x"},
			absent:  []string{"a.txt"},
			wantOut: "renamed 'a.txt' -> 'b.txt'\n",
		},
		{
			name:    "reports each move into a directory",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "b.txt": {Data: []byte("b")}, "d/keep.txt": {}},
			args:    []string{"-v", "a.txt", "b.txt", "d"},
			want:    map[string]string{"d/a.txt": "a", "d/b.txt": "b"},
			absent:  []string{"a.txt", "b.txt"},
			wantOut: "renamed 'a.txt' -> 'd/a.txt'\nrenamed 'b.txt' -> 'd/b.txt'\n",
		},
		{
			name:    "the long form reports a rename",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:    []string{"--verbose", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "x"},
			absent:  []string{"a.txt"},
			wantOut: "renamed 'a.txt' -> 'b.txt'\n",
		},
		{
			name:    "a declined overwrite isn't reported",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "n\n",
			args:    []string{"-v", "-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:     "a failing move isn't reported",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"-v", "a.txt", "nodir/b.txt"},
			present:  []string{"a.txt"},
			wantErr:  "mv: cannot move 'a.txt' to 'nodir/b.txt': file does not exist\n",
			wantExit: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunTargetDirectory(t *testing.T) {
	tests := []testCase{
		{
			name:   "moves every source into the directory",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "b.txt": {Data: []byte("b")}, "d/keep.txt": {}},
			args:   []string{"-t", "d", "a.txt", "b.txt"},
			want:   map[string]string{"d/a.txt": "a", "d/b.txt": "b"},
			absent: []string{"a.txt", "b.txt"},
		},
		{
			name:   "an attached value works in a group",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "d/keep.txt": {}},
			args:   []string{"-td", "a.txt"},
			want:   map[string]string{"d/a.txt": "a"},
			absent: []string{"a.txt"},
		},
		{
			name:   "the long form takes an attached value",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "d/keep.txt": {}},
			args:   []string{"--target-directory=d", "a.txt"},
			want:   map[string]string{"d/a.txt": "a"},
			absent: []string{"a.txt"},
		},
		{
			name:    "overwrites inside the directory with -i",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "d/a.txt": {Data: []byte("old")}},
			stdin:   "y\n",
			args:    []string{"-t", "d", "-i", "a.txt"},
			want:    map[string]string{"d/a.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "mv: overwrite 'd/a.txt'? ",
		},
		{
			name:     "a missing target directory is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("a")}},
			args:     []string{"-t", "nodir", "a.txt"},
			present:  []string{"a.txt"},
			absent:   []string{"nodir"},
			wantErr:  "mv: target 'nodir' is not a directory\n",
			wantExit: 1,
		},
		{
			name:     "a file as target directory is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "f.txt": {Data: []byte("f")}},
			args:     []string{"-t", "f.txt", "a.txt"},
			present:  []string{"a.txt", "f.txt"},
			wantErr:  "mv: target 'f.txt' is not a directory\n",
			wantExit: 1,
		},
		{
			name:     "without sources it is an error",
			files:    fsx.MemoryFS{"d": {Mode: fs.ModeDir}},
			args:     []string{"-t", "d"},
			wantErr:  "mv: missing file operand\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "t and T cannot be combined",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "d": {Mode: fs.ModeDir}},
			args:     []string{"-t", "d", "-T", "a.txt"},
			absent:   []string{"d/a.txt"},
			wantErr:  "mv: cannot combine --target-directory (-t) and --no-target-directory (-T)\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:    "reports the destination inside the directory",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "d/keep.txt": {}},
			args:    []string{"-t", "d", "-v", "a.txt"},
			want:    map[string]string{"d/a.txt": "a"},
			absent:  []string{"a.txt"},
			wantOut: "renamed 'a.txt' -> 'd/a.txt'\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunNoTargetDirectory(t *testing.T) {
	tests := []testCase{
		{
			name:   "overwrites the destination as a plain file",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:   []string{"-T", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
		{
			name:   "moves a directory over an empty destination directory",
			files:  fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}, "e": {Mode: fs.ModeDir}},
			args:   []string{"-T", "d", "e"},
			want:   map[string]string{"e/f.txt": "f"},
			absent: []string{"d"},
		},
		{
			name:     "a directory destination is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "e": {Mode: fs.ModeDir}},
			args:     []string{"-T", "a.txt", "e"},
			present:  []string{"a.txt", "e"},
			wantErr:  "mv: cannot overwrite directory 'e' with non-directory 'a.txt'\n",
			wantExit: 1,
		},
		{
			name:     "more than one source is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("a")}, "b.txt": {Data: []byte("b")}, "c.txt": {Data: []byte("c")}},
			args:     []string{"-T", "a.txt", "b.txt", "c.txt"},
			present:  []string{"a.txt", "b.txt", "c.txt"},
			wantErr:  "mv: extra operand 'c.txt'\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "a trailing slash on the destination is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("a")}},
			args:     []string{"-T", "a.txt", "nodir/"},
			present:  []string{"a.txt"},
			absent:   []string{"nodir"},
			wantErr:  "mv: target 'nodir/' is not a directory\n",
			wantExit: 1,
		},
		{
			name:   "the long form overwrites the destination",
			files:  fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:   []string{"--no-target-directory", "a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

// crossFS wraps a MemoryFS whose renames always fail as cross-device moves, so
// mv falls back to duplicating the file and removing the source. Renaming
// mv's own temporary copy stays on one device and works. Opening the files
// named in unreadable fails.
type crossFS struct {
	fsx.MemoryFS
	unreadable []string
}

// Rename implements fsx.RenameFS.
func (m *crossFS) Rename(oldPath, newPath string) error {
	if strings.Contains(path.Base(oldPath), ".mv-tmp-") {
		return m.MemoryFS.Rename(oldPath, newPath)
	}
	return &fs.PathError{Op: "rename", Path: oldPath, Err: exdev}
}

// Open implements fs.FS.
func (m *crossFS) Open(name string) (fs.File, error) {
	if slices.Contains(m.unreadable, name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return m.MemoryFS.Open(name)
}

func TestRunCrossDevice(t *testing.T) {
	newCase := func(files fsx.MemoryFS, test testCase) testCase {
		test.files = files
		test.fsys = &crossFS{MemoryFS: files}
		return test
	}

	t.Run("moves a file", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("hello"), Mode: 0o604, ModTime: oldTime}}
		runCase(t, newCase(files, testCase{
			args:     []string{"a.txt", "b.txt"},
			want:     map[string]string{"b.txt": "hello"},
			wantMode: map[string]fs.FileMode{"b.txt": 0o604},
			wantTime: map[string]time.Time{"b.txt": oldTime},
			absent:   []string{"a.txt"},
		}))
	})

	t.Run("overwrites an existing file", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}}
		runCase(t, newCase(files, testCase{
			args:   []string{"a.txt", "b.txt"},
			want:   map[string]string{"b.txt": "new"},
			absent: []string{"a.txt"},
		}))
	})

	t.Run("keeps the destination when the copy fails", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}}
		var stdout, stderr bytes.Buffer
		rt := &coreutils.Runtime{FS: &crossFS{MemoryFS: files, unreadable: []string{"a.txt"}}, Stdout: &stdout, Stderr: &stderr}
		if err := New(rt).Run(t.Context(), "a.txt", "b.txt"); err == nil {
			t.Fatalf("Run() succeeded, want an error (stderr %q)", stderr.String())
		}
		if got := string(files["b.txt"].Data); got != "old" {
			t.Errorf("b.txt = %q, want %q", got, "old")
		}
		if _, ok := files["a.txt"]; !ok {
			t.Error("a.txt was removed")
		}
		for name := range files {
			if strings.Contains(name, ".mv-tmp-") {
				t.Errorf("temporary file %q left behind", name)
			}
		}
	})

	t.Run("moves a directory with its contents", func(t *testing.T) {
		files := fsx.MemoryFS{"d": {Mode: fs.ModeDir | 0o750, ModTime: oldTime}, "d/f.txt": {Data: []byte("f"), ModTime: oldTime}, "d/sub/g.txt": {Data: []byte("g")}}
		runCase(t, newCase(files, testCase{
			args:     []string{"d", "e"},
			want:     map[string]string{"e/f.txt": "f", "e/sub/g.txt": "g"},
			wantMode: map[string]fs.FileMode{"e": fs.ModeDir | 0o750},
			wantTime: map[string]time.Time{"e": oldTime, "e/f.txt": oldTime},
			absent:   []string{"d"},
		}))
	})

	t.Run("moves a directory into an existing directory", func(t *testing.T) {
		files := fsx.MemoryFS{"d/f.txt": {Data: []byte("f")}, "e/keep.txt": {Data: []byte("keep")}}
		runCase(t, newCase(files, testCase{
			args:    []string{"d", "e"},
			want:    map[string]string{"e/d/f.txt": "f"},
			present: []string{"e/keep.txt"},
			absent:  []string{"d"},
		}))
	})

	t.Run("replaces an empty destination directory", func(t *testing.T) {
		files := fsx.MemoryFS{"d1/f.txt": {Data: []byte("f")}, "e/d1": {Mode: fs.ModeDir}}
		runCase(t, newCase(files, testCase{
			args:   []string{"d1", "e"},
			want:   map[string]string{"e/d1/f.txt": "f"},
			absent: []string{"d1"},
		}))
	})

	t.Run("a non-empty destination directory is an error", func(t *testing.T) {
		files := fsx.MemoryFS{"d1/f.txt": {Data: []byte("f")}, "e/d1/keep.txt": {Data: []byte("keep")}}
		runCase(t, newCase(files, testCase{
			args:     []string{"d1", "e"},
			present:  []string{"d1/f.txt", "e/d1/keep.txt"},
			wantErr:  "mv: cannot remove 'e/d1': directory not empty\n",
			wantExit: 1,
		}))
	})

	t.Run("a failing copy keeps the source", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("x")}}
		runCase(t, newCase(files, testCase{
			args:     []string{"a.txt", "nodir/b.txt"},
			present:  []string{"a.txt"},
			absent:   []string{"nodir"},
			wantErr:  "mv: cannot create 'nodir/b.txt': file does not exist\n",
			wantExit: 1,
		}))
	})

	t.Run("prompts before copying", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}}
		runCase(t, newCase(files, testCase{
			stdin:   "y\n",
			args:    []string{"-i", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		}))
	})

	t.Run("skips an existing destination with n", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}}
		runCase(t, newCase(files, testCase{
			args:    []string{"-n", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "old"},
			present: []string{"a.txt"},
		}))
	})

	t.Run("skips an older source with u", func(t *testing.T) {
		files := fsx.MemoryFS{"a.txt": {Data: []byte("old"), ModTime: oldTime}, "b.txt": {Data: []byte("new"), ModTime: newTime}}
		runCase(t, newCase(files, testCase{
			args:    []string{"-u", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			present: []string{"a.txt"},
		}))
	})

	t.Run("moves a symbolic link as a link", func(t *testing.T) {
		files := fsx.MemoryFS{"target/f": {Data: []byte("data")}, "link": {Data: []byte("target"), Mode: fs.ModeSymlink | 0o777}, "out/keep": {}}
		runCase(t, newCase(files, testCase{
			args:    []string{"link", "out"},
			present: []string{"target/f", "out/keep"},
			absent:  []string{"link"},
		}))
		checkLink(t, files, "out/link", "target")
	})

	t.Run("moves a directory tree with its symbolic links", func(t *testing.T) {
		files := fsx.MemoryFS{
			"src/f":     {Data: []byte("f")},
			"src/lf":    {Data: []byte("f"), Mode: fs.ModeSymlink | 0o777},
			"src/ld":    {Data: []byte("sub"), Mode: fs.ModeSymlink | 0o777},
			"src/dang":  {Data: []byte("nowhere"), Mode: fs.ModeSymlink | 0o777},
			"src/sub/g": {Data: []byte("g")},
		}
		moveLinks(t, &crossFS{MemoryFS: files}, "src", "dst")
		checkLink(t, files, "dst/lf", "f")
		checkLink(t, files, "dst/ld", "sub")
		checkLink(t, files, "dst/dang", "nowhere")
		if _, err := files.Lstat("src"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(%q) error = %v, want fs.ErrNotExist", "src", err)
		}
	})

	t.Run("replaces a symbolic link without writing through it", func(t *testing.T) {
		files := fsx.MemoryFS{"a": {Data: []byte("new")}, "imp": {Data: []byte("important")}, "b": {Data: []byte("imp"), Mode: fs.ModeSymlink | 0o777}}
		runCase(t, newCase(files, testCase{
			args:   []string{"a", "b"},
			want:   map[string]string{"b": "new", "imp": "important"},
			absent: []string{"a"},
		}))
		if fi, err := files.Lstat("b"); err != nil || fi.Mode()&fs.ModeSymlink != 0 {
			t.Errorf("Lstat(%q) = %v, %v, want a regular file", "b", fi, err)
		}
	})

	t.Run("replaces a hard link without changing its other name", func(t *testing.T) {
		shared := &fsx.MemoryFile{Data: []byte("old")}
		files := fsx.MemoryFS{"a": {Data: []byte("new")}, "b": shared, "b2": shared}
		runCase(t, newCase(files, testCase{
			args:   []string{"a", "b"},
			want:   map[string]string{"b": "new", "b2": "old"},
			absent: []string{"a"},
		}))
	})
}

func TestRunSymlinks(t *testing.T) {
	t.Run("renames a dangling link", func(t *testing.T) {
		files := fsx.MemoryFS{"dang": {Data: []byte("nowhere"), Mode: fs.ModeSymlink | 0o777}}
		moveLinks(t, files, "dang", "dang2")
		checkLink(t, files, "dang2", "nowhere")
		if _, err := files.Lstat("dang"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(%q) error = %v, want fs.ErrNotExist", "dang", err)
		}
	})

	t.Run("replaces a file with a link to a directory", func(t *testing.T) {
		files := fsx.MemoryFS{"d/x": {Data: []byte("x")}, "dl": {Data: []byte("d"), Mode: fs.ModeSymlink | 0o777}, "f": {Data: []byte("f")}}
		moveLinks(t, files, "dl", "f")
		checkLink(t, files, "f", "d")
		if _, err := files.Lstat("dl"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(%q) error = %v, want fs.ErrNotExist", "dl", err)
		}
	})

	t.Run("skips a dangling link without -n overwriting it", func(t *testing.T) {
		files := fsx.MemoryFS{"a": {Data: []byte("a")}, "dang": {Data: []byte("nowhere"), Mode: fs.ModeSymlink | 0o777}}
		moveLinks(t, files, "-n", "a", "dang")
		checkLink(t, files, "dang", "nowhere")
	})
}

// moveLinks runs mv on fsys, failing the test unless it succeeds quietly.
func moveLinks(t *testing.T, fsys fsx.FS, args ...string) {
	t.Helper()
	stderr := new(bytes.Buffer)
	rt := &coreutils.Runtime{Stderr: stderr, FS: fsys}
	if err := New(rt).Run(t.Context(), args...); err != nil {
		t.Errorf("Run(%q) error = %v", args, err)
	}
	if stderr.Len() > 0 {
		t.Errorf("Run(%q) stderr = %q, want none", args, stderr)
	}
}

// checkLink checks that name is a symbolic link to target, without following it.
func checkLink(t *testing.T, fsys fs.ReadLinkFS, name, target string) {
	t.Helper()
	fi, err := fsys.Lstat(name)
	if err != nil {
		t.Errorf("Lstat(%q) error = %v", name, err)
		return
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("%q is not a symbolic link, mode %v", name, fi.Mode())
		return
	}
	if got, err := fsys.ReadLink(name); err != nil || got != target {
		t.Errorf("ReadLink(%q) = %q, %v, want %q", name, got, err, target)
	}
}

func TestRunLongOptions(t *testing.T) {
	tests := []testCase{
		{
			name:    "interactive prompts and overwrites when affirmative",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			stdin:   "y\n",
			args:    []string{"--interactive", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "mv: overwrite 'b.txt'? ",
		},
		{
			name:    "force cancels an earlier interactive",
			files:   fsx.MemoryFS{"a.txt": {Data: []byte("new")}, "b.txt": {Data: []byte("old")}},
			args:    []string{"--interactive", "--force", "a.txt", "b.txt"},
			want:    map[string]string{"b.txt": "new"},
			absent:  []string{"a.txt"},
			wantErr: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunErrors(t *testing.T) {
	shared := &fsx.MemoryFile{Data: []byte("data")}
	tests := []testCase{
		{
			name:     "missing file operand",
			args:     []string{},
			wantErr:  "mv: missing file operand\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "missing destination operand",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"a.txt"},
			wantErr:  "mv: missing destination file operand after 'a.txt'\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "invalid option",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"-x", "a.txt", "b.txt"},
			absent:   []string{"b.txt"},
			wantErr:  "mv: invalid option -- 'x'\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "the R option is not supported",
			files:    fsx.MemoryFS{"d/f.txt": {}},
			args:     []string{"-R", "d", "e"},
			absent:   []string{"e"},
			wantErr:  "mv: invalid option -- 'R'\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "an unrecognized long option",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"--bogus", "a.txt", "b.txt"},
			absent:   []string{"b.txt"},
			wantErr:  "mv: unrecognized option '--bogus'\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
		{
			name:     "a symbolic link onto its target is the same file",
			files:    fsx.MemoryFS{"a": {Data: []byte("precious")}, "s": {Data: []byte("a"), Mode: fs.ModeSymlink | 0o777}},
			args:     []string{"s", "a"},
			want:     map[string]string{"a": "precious"},
			present:  []string{"s"},
			wantErr:  "mv: 's' and 'a' are the same file\n",
			wantExit: 1,
		},
		{
			name:     "hard links to one file are the same file",
			files:    fsx.MemoryFS{"a": shared, "b": shared},
			args:     []string{"a", "b"},
			want:     map[string]string{"a": "data", "b": "data"},
			present:  []string{"a", "b"},
			wantErr:  "mv: 'a' and 'b' are the same file\n",
			wantExit: 1,
		},
		{
			name:     "an empty source",
			files:    fsx.MemoryFS{"a.txt": {}},
			args:     []string{"", "b.txt"},
			absent:   []string{"b.txt"},
			wantErr:  "mv: invalid zero-length file name\n",
			wantExit: 1,
		},
		{
			name:     "an empty target",
			files:    fsx.MemoryFS{"a.txt": {}},
			args:     []string{"a.txt", ""},
			present:  []string{"a.txt"},
			wantErr:  "mv: invalid zero-length file name\n",
			wantExit: 1,
		},
		{
			name:     "a missing directory as target",
			files:    fsx.MemoryFS{"a.txt": {}, "c.txt": {}},
			args:     []string{"a.txt", "c.txt", "missing"},
			present:  []string{"a.txt", "c.txt"},
			wantErr:  "mv: target 'missing' is not a directory\n",
			wantExit: 1,
		},
		{
			name:     "a file as target with multiple sources",
			files:    fsx.MemoryFS{"a.txt": {}, "c.txt": {}, "b.txt": {Data: []byte("old")}},
			args:     []string{"a.txt", "c.txt", "b.txt"},
			present:  []string{"a.txt", "c.txt", "b.txt"},
			wantErr:  "mv: target 'b.txt' is not a directory\n",
			wantExit: 1,
		},
		{
			name:     "a trailing slash requires a directory",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"a.txt", "missing/"},
			present:  []string{"a.txt"},
			absent:   []string{"missing"},
			wantErr:  "mv: target 'missing/' is not a directory\n",
			wantExit: 1,
		},
		{
			name:     "a trailing slash onto a file is an error",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}, "b.txt": {Data: []byte("y")}},
			args:     []string{"a.txt", "b.txt/"},
			present:  []string{"a.txt", "b.txt"},
			wantErr:  "mv: target 'b.txt/' is not a directory\n",
			wantExit: 1,
		},
		{
			name:     "the WHEN form of update is out of scope",
			files:    fsx.MemoryFS{"a.txt": {Data: []byte("x")}},
			args:     []string{"--update=older", "a.txt", "b.txt"},
			absent:   []string{"b.txt"},
			wantErr:  "mv: option '--update=older' doesn't allow an argument\nTry 'mv --help' for more information.\n",
			wantExit: 2,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runCase(t, test)
		})
	}
}

func TestRunContext(t *testing.T) {
	testutil.Cancelled(t, New, nil, fsx.MemoryFS{}, "a.txt", "b.txt")
}

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "mv", usage)
}
