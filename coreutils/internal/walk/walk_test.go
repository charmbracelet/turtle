package walk

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"testing"

	"charm.land/turtle/fsx"
)

func TestDirError(t *testing.T) {
	inner := fs.ErrPermission
	tests := []struct {
		name     string
		err      error
		wantMsg  string
		wantIsOK bool
	}{
		{
			name:     "a readdirent failure is a directory read failure",
			err:      &fs.PathError{Op: "readdirent", Path: "dir", Err: inner},
			wantMsg:  "cannot read directory 'dir': permission denied",
			wantIsOK: true,
		},
		{
			name:     "a readdir failure is a directory read failure",
			err:      &fs.PathError{Op: "readdir", Path: "dir", Err: inner},
			wantMsg:  "cannot read directory 'dir': permission denied",
			wantIsOK: true,
		},
		{
			name:    "a path error of another operation is not one",
			err:     &fs.PathError{Op: "open", Path: "dir", Err: inner},
			wantMsg: "",
		},
		{
			name:    "any other error is not one",
			err:     fs.ErrNotExist,
			wantMsg: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, isDirErr := DirError("dir", tt.err)
			if isDirErr != tt.wantIsOK {
				t.Errorf("DirError() isDirErr = %v, want %v", isDirErr, tt.wantIsOK)
			}
			if msg != tt.wantMsg {
				t.Errorf("DirError() msg = %q, want %q", msg, tt.wantMsg)
			}
		})
	}
	if _, isDirErr := DirError("dir", nil); isDirErr {
		t.Error("DirError() reported a nil error as a directory read failure")
	}
	if _, isDirErr := DirError("dir", errors.Join(fs.ErrNotExist)); isDirErr {
		t.Error("DirError() reported a joined error as a directory read failure")
	}
}

// statCounter counts the stats a file system is asked for, failing the
// ones of the fail file.
type statCounter struct {
	fsx.MemoryFS
	stats map[string]int
	fail  string
}

func (c *statCounter) Stat(name string) (fs.FileInfo, error) {
	c.stats[name]++
	if name == c.fail {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
	}
	return fs.Stat(c.MemoryFS, name)
}

func (c *statCounter) Lstat(name string) (fs.FileInfo, error) {
	c.stats[name]++
	if name == c.fail {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: fs.ErrPermission}
	}
	return c.MemoryFS.Lstat(name)
}

func TestWalkEntries(t *testing.T) {
	files := fsx.MemoryFS{
		"r/a":      {},
		"r/d/b":    {},
		"r/link":   {Mode: fs.ModeSymlink, Data: []byte("d")},
		"r/broken": {Mode: fs.ModeSymlink, Data: []byte("nowhere")},
	}
	tests := []struct {
		name      string
		opts      Options
		info      bool   // the visit asks for the information
		fail      string // the file whose stat fails
		wantStats []string
		wantTypes map[string]fs.FileMode
		wantOrder []string // the files visited, in order
		wantErrs  []string // the files whose information failed
	}{
		{
			name:      "nothing below the root is stat'ed by default",
			opts:      Options{MaxDepth: -1},
			wantStats: []string{"r"},
			wantTypes: map[string]fs.FileMode{
				"r": fs.ModeDir, "r/a": 0, "r/d": fs.ModeDir, "r/d/b": 0,
				"r/link": fs.ModeSymlink, "r/broken": fs.ModeSymlink,
			},
		},
		{
			name:      "-L stats the links and the directories",
			opts:      Options{Follow: 'L', MaxDepth: -1},
			wantStats: []string{"r", "r/broken", "r/d", "r/link"},
			wantTypes: map[string]fs.FileMode{
				"r": fs.ModeDir, "r/a": 0, "r/d": fs.ModeDir, "r/d/b": 0,
				"r/link": fs.ModeDir, "r/link/b": 0, "r/broken": fs.ModeSymlink,
			},
		},
		{
			name:      "-xdev stats the directories",
			opts:      Options{XDev: true, MaxDepth: -1},
			wantStats: []string{"r", "r/d"},
		},
		{
			name:      "-mount stats everything",
			opts:      Options{Mount: true, MaxDepth: -1},
			wantStats: []string{"r", "r/a", "r/broken", "r/d", "r/d/b", "r/link"},
		},
		{
			name:      "asking for the information stats once",
			opts:      Options{MaxDepth: -1},
			info:      true,
			wantStats: []string{"r", "r/a", "r/broken", "r/d", "r/d/b", "r/link"},
		},
		{
			name:      "-depth visits the entries first",
			opts:      Options{Depth: true, MaxDepth: -1},
			wantStats: []string{"r"},
			wantOrder: []string{"r/a", "r/broken", "r/d/b", "r/d", "r/link", "r"},
		},
		{
			name:      "-mindepth skips the files above it",
			opts:      Options{MinDepth: 2, MaxDepth: -1},
			wantStats: []string{"r"},
			wantOrder: []string{"r/d/b"},
		},
		{
			name:      "a failed stat is returned by Info, once",
			opts:      Options{MaxDepth: -1},
			info:      true,
			fail:      "r/a",
			wantStats: []string{"r", "r/a", "r/broken", "r/d", "r/d/b", "r/link"},
			wantTypes: map[string]fs.FileMode{
				"r": fs.ModeDir, "r/a": 0, "r/d": fs.ModeDir, "r/d/b": 0,
				"r/link": fs.ModeSymlink, "r/broken": fs.ModeSymlink,
			},
			wantErrs: []string{"r/a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &statCounter{MemoryFS: files, stats: map[string]int{}, fail: tt.fail}
			types := map[string]fs.FileMode{}
			var order, errs []string
			err := WalkEntries(t.Context(), c, tt.opts, "r", "r", func(e *Entry) (bool, error) {
				types[e.Name] = e.Type()
				order = append(order, e.Name)
				if tt.info {
					for range 2 {
						if _, err := e.Info(); err != nil && !errors.Is(err, fs.ErrPermission) {
							t.Errorf("Info(%s) = %v", e.Name, err)
						}
					}
					if _, err := e.Info(); err != nil {
						errs = append(errs, e.Name)
					}
				}
				return true, nil
			})
			if err != nil {
				t.Fatalf("WalkEntries() = %v", err)
			}
			var stats []string
			for name, n := range c.stats {
				// A broken link -L follows is stat'ed, then lstat'ed.
				if n != 1 && tt.opts.Follow != 'L' {
					t.Errorf("%s stat'ed %d times", name, n)
				}
				stats = append(stats, name)
			}
			slices.Sort(stats)
			if !slices.Equal(stats, tt.wantStats) {
				t.Errorf("stats = %v, want %v", stats, tt.wantStats)
			}
			if tt.wantTypes != nil && !maps.Equal(types, tt.wantTypes) {
				t.Errorf("types = %v, want %v", types, tt.wantTypes)
			}
			if tt.wantOrder != nil && !slices.Equal(order, tt.wantOrder) {
				t.Errorf("order = %v, want %v", order, tt.wantOrder)
			}
			if !slices.Equal(errs, tt.wantErrs) {
				t.Errorf("Info() failed on %v, want %v", errs, tt.wantErrs)
			}
		})
	}
}

// TestWalkStatsAll checks that Walk stats every file before visiting it,
// unlike WalkEntries.
func TestWalkStatsAll(t *testing.T) {
	c := &statCounter{MemoryFS: fsx.MemoryFS{"r/a": {}, "r/d/b": {}}, stats: map[string]int{}}
	err := Walk(t.Context(), c, Options{MaxDepth: -1}, "r", "r", func(name, _ string, fi fs.FileInfo, _ int) (bool, error) {
		if fi == nil {
			t.Errorf("%s visited without its information", name)
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("Walk() = %v", err)
	}
	stats := slices.Sorted(maps.Keys(c.stats))
	if want := []string{"r", "r/a", "r/d", "r/d/b"}; !slices.Equal(stats, want) {
		t.Errorf("stats = %v, want %v", stats, want)
	}
}
