package turtlebox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

func TestRun(t *testing.T) {
	t.Run("invoked by name", func(t *testing.T) {
		var got []string
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"hello": programFunc(func(_ context.Context, args ...string) error {
				got = args
				return nil
			}),
		})

		if code := testutil.ExitCode(t, p.Run(t.Context(), "/usr/local/bin/hello", "-n", "hi")); code != 0 {
			t.Errorf("Run() = %d, want 0", code)
		}
		if want := []string{"-n", "hi"}; !slices.Equal(got, want) {
			t.Errorf("Run() args = %v, want %v", got, want)
		}
	})

	t.Run("named by first argument", func(t *testing.T) {
		var got []string
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"hello": programFunc(func(_ context.Context, args ...string) error {
				got = args
				return nil
			}),
		})

		if code := testutil.ExitCode(t, p.Run(t.Context(), "turtlebox", "hello", "hi")); code != 0 {
			t.Errorf("Run() = %d, want 0", code)
		}
		if want := []string{"hi"}; !slices.Equal(got, want) {
			t.Errorf("Run() args = %v, want %v", got, want)
		}
	})

	t.Run("status of the utility", func(t *testing.T) {
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"fail": programFunc(func(context.Context, ...string) error {
				return &coreutils.ExitError{Code: 3}
			}),
		})

		if code := testutil.ExitCode(t, p.Run(t.Context(), "fail")); code != 3 {
			t.Errorf("Run() = %d, want 3", code)
		}
	})

	t.Run("execution available", func(t *testing.T) {
		var available bool
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"exec": func(rt *coreutils.Runtime) coreutils.Program {
				available = rt.Exec != nil
				return program{run: func(context.Context, ...string) error { return nil }}
			},
		})
		p.Exec = func(context.Context, coreutils.ExecOpts) (int, error) { return 0, nil }

		p.Run(t.Context(), "exec")
		if !available {
			t.Error("Runtime.Exec is nil, want the bundled execution")
		}
	})

	t.Run("execution unavailable", func(t *testing.T) {
		var available bool
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"exec": func(rt *coreutils.Runtime) coreutils.Program {
				available = rt.Exec != nil
				return program{run: func(context.Context, ...string) error { return nil }}
			},
		})

		p.Run(t.Context(), "exec")
		if available {
			t.Error("Runtime.Exec is set, want it left unavailable")
		}
	})

	t.Run("windows name", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("Windows only")
		}
		var got []string
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"hello": programFunc(func(_ context.Context, args ...string) error {
				got = args
				return nil
			}),
		})

		if code := testutil.ExitCode(t, p.Run(t.Context(), `C:\bin\HELLO.exe`, "hi")); code != 0 {
			t.Errorf("Run() = %d, want 0", code)
		}
		if want := []string{"hi"}; !slices.Equal(got, want) {
			t.Errorf("Run() args = %v, want %v", got, want)
		}
	})
}

func TestDescribe(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{
			name:   "no arguments",
			code:   1,
			stdout: usage("turtlebox"),
		},
		{
			name:   "help",
			args:   []string{"--help"},
			stdout: usage("turtlebox"),
		},
		{
			name:   "version",
			args:   []string{"--version"},
			stdout: stdopts.VersionText("turtlebox"),
		},
		{
			name:   "list",
			args:   []string{"--list"},
			stdout: "cat\necho\n",
		},
		{
			name: "unknown utility",
			args: []string{"nope"},
			code: 127,
			stderr: "turtlebox: nope is not a utility\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "unknown option",
			args: []string{"-x"},
			code: 2,
			stderr: "turtlebox: invalid option -- 'x'\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "install and uninstall",
			args: []string{"--install", "--uninstall"},
			code: 2,
			stderr: "turtlebox: cannot combine --install and --uninstall\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "install with dry run",
			args: []string{"--install", "--dry-run"},
			code: 2,
			stderr: "turtlebox: option --dry-run is only meaningful with --uninstall\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "uninstall with force",
			args: []string{"--uninstall", "--force"},
			code: 2,
			stderr: "turtlebox: options --symbolic and --force are only meaningful with --install\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "extra list operand",
			args: []string{"--list", "cat"},
			code: 2,
			stderr: "turtlebox: extra operand 'cat'\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "extra install operand",
			args: []string{"--install", "one", "two"},
			code: 2,
			stderr: "turtlebox: extra operand 'two'\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "option without an action",
			args: []string{"-s"},
			code: 2,
			stderr: "turtlebox: one of --install, --uninstall or --list is required\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "option before a utility",
			args: []string{"-s", "cat"},
			code: 2,
			stderr: "turtlebox: one of --install, --uninstall or --list is required\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
		{
			name: "end of options without an action",
			args: []string{"--"},
			code: 2,
			stderr: "turtlebox: missing a utility or an option\n" +
				"Try 'turtlebox --help' for more information.\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p, stdout, stderr := testProg(t, map[string]coreutils.NewFunc{
				"cat":  programFunc(func(context.Context, ...string) error { return nil }),
				"echo": programFunc(func(context.Context, ...string) error { return nil }),
			})
			code := testutil.ExitCode(t, p.Run(t.Context(), append([]string{"turtlebox"}, test.args...)...))
			if code != test.code {
				t.Errorf("Run() = %d, want %d", code, test.code)
			}
			if got := stdout.String(); got != test.stdout {
				t.Errorf("stdout = %q, want %q", got, test.stdout)
			}
			if got := stderr.String(); got != test.stderr {
				t.Errorf("stderr = %q, want %q", got, test.stderr)
			}
		})
	}
}

func TestExec(t *testing.T) {
	t.Run("runs in-process", func(t *testing.T) {
		var (
			gotDir   string
			gotEnv   string
			gotStdin string
		)
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"inner": func(rt *coreutils.Runtime) coreutils.Program {
				return program{run: func(_ context.Context, args ...string) error {
					gotDir = rt.WorkingDir
					gotEnv = rt.Getenv("FOO")
					data, err := io.ReadAll(rt.Stdin)
					if err != nil {
						return err
					}
					gotStdin = string(data)
					_, err = io.WriteString(rt.Stdout, strings.Join(args, " "))
					return err
				}}
			},
		})
		system := func(context.Context, coreutils.ExecOpts) (int, error) {
			t.Error("system execution called, want the bundled one")
			return 0, nil
		}
		var stdout bytes.Buffer

		status, err := p.exec(t.Context(), system, coreutils.ExecOpts{
			Name:   "inner",
			Args:   []string{"a", "b"},
			Dir:    "sub",
			Env:    []string{"FOO=bar"},
			Stdin:  strings.NewReader("data"),
			Stdout: &stdout,
		})
		if err != nil {
			t.Errorf("exec() error = %v, want nil", err)
		}
		if status != 0 {
			t.Errorf("exec() = %d, want 0", status)
		}
		if got, want := stdout.String(), "a b"; got != want {
			t.Errorf("stdout = %q, want %q", got, want)
		}
		if got, want := filepath.ToSlash(gotDir), "/work/sub"; got != want {
			t.Errorf("WorkingDir = %q, want %q", got, want)
		}
		if got, want := gotEnv, "bar"; got != want {
			t.Errorf("FOO = %q, want %q", got, want)
		}
		if got, want := gotStdin, "data"; got != want {
			t.Errorf("stdin = %q, want %q", got, want)
		}
	})

	t.Run("status of the utility", func(t *testing.T) {
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"inner": programFunc(func(context.Context, ...string) error {
				return &coreutils.ExitError{Code: 4}
			}),
		})
		system := func(context.Context, coreutils.ExecOpts) (int, error) {
			t.Error("system execution called, want the bundled one")
			return 0, nil
		}

		status, err := p.exec(t.Context(), system, coreutils.ExecOpts{Name: "inner"})
		if err != nil {
			t.Errorf("exec() error = %v, want nil", err)
		}
		if status != 4 {
			t.Errorf("exec() = %d, want 4", status)
		}
	})

	t.Run("failure of the utility", func(t *testing.T) {
		boom := errors.New("boom")
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"inner": programFunc(func(context.Context, ...string) error { return boom }),
		})
		system := func(context.Context, coreutils.ExecOpts) (int, error) {
			t.Error("system execution called, want the bundled one")
			return 0, nil
		}

		status, err := p.exec(t.Context(), system, coreutils.ExecOpts{Name: "inner"})
		if !errors.Is(err, boom) {
			t.Errorf("exec() error = %v, want %v", err, boom)
		}
		if status != 1 {
			t.Errorf("exec() = %d, want 1", status)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		p, _, _ := testProg(t, map[string]coreutils.NewFunc{
			"inner": programFunc(func(ctx context.Context, _ ...string) error {
				return ctx.Err()
			}),
		})
		system := func(context.Context, coreutils.ExecOpts) (int, error) {
			t.Error("system execution called, want the bundled one")
			return 0, nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		status, err := p.exec(ctx, system, coreutils.ExecOpts{Name: "inner"})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("exec() error = %v, want %v", err, context.Canceled)
		}
		if status != 125 {
			t.Errorf("exec() = %d, want 125", status)
		}
	})

	t.Run("system execution", func(t *testing.T) {
		tests := []struct {
			name string
			opts coreutils.ExecOpts
		}{
			{
				name: "unknown utility",
				opts: coreutils.ExecOpts{Name: "nope"},
			},
			{
				name: "path to a utility",
				opts: coreutils.ExecOpts{Name: "./inner"},
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				var called bool
				system := func(_ context.Context, opts coreutils.ExecOpts) (int, error) {
					called = true
					if opts.Name != test.opts.Name {
						t.Errorf("ExecOpts.Name = %q, want %q", opts.Name, test.opts.Name)
					}
					return 7, nil
				}
				p, _, _ := testProg(t, map[string]coreutils.NewFunc{
					"inner": programFunc(func(context.Context, ...string) error { return nil }),
				})

				status, err := p.exec(t.Context(), system, test.opts)
				if err != nil {
					t.Errorf("exec() error = %v, want nil", err)
				}
				if status != 7 {
					t.Errorf("exec() = %d, want 7", status)
				}
				if !called {
					t.Error("system execution not called")
				}
			})
		}
	})
}

func TestInstallMissingDir(t *testing.T) {
	p, _, stderr := testProg(t, map[string]coreutils.NewFunc{
		"cat": programFunc(func(context.Context, ...string) error { return nil }),
	})
	dir := filepath.Join(t.TempDir(), "missing")

	if code := testutil.ExitCode(t, p.Run(t.Context(), "turtlebox", "--install", dir)); code != 1 {
		t.Errorf("Run() = %d, want 1", code)
	}
	if stderr.Len() == 0 {
		t.Error("stderr is empty, want a diagnostic")
	}
}

func TestUninstallMissingLinks(t *testing.T) {
	p, stdout, stderr := testProg(t, map[string]coreutils.NewFunc{
		"cat": programFunc(func(context.Context, ...string) error { return nil }),
	})

	if code := testutil.ExitCode(t, p.Run(t.Context(), "turtlebox", "--uninstall", t.TempDir())); code != 0 {
		t.Errorf("Run() = %d, want 0", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want it empty", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want it empty", stderr.String())
	}
}

// testProg returns a Prog with the given utilities whose streams are buffers,
// along with the buffers it writes to.
func testProg(t *testing.T, news map[string]coreutils.NewFunc) (p *Prog, stdout, stderr *bytes.Buffer) {
	t.Helper()
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	return &Prog{
		Runtime: &coreutils.Runtime{
			Stdin:      strings.NewReader(""),
			Stdout:     stdout,
			Stderr:     stderr,
			FS:         fsx.SystemFS(""),
			WorkingDir: "/work",
		},
		news: news,
	}, stdout, stderr
}

// programFunc adapts a function to the coreutils.NewFunc signature.
func programFunc(run func(context.Context, ...string) error) coreutils.NewFunc {
	return func(*coreutils.Runtime) coreutils.Program {
		return program{run: run}
	}
}

type program struct {
	run func(context.Context, ...string) error
}

func (p program) Run(ctx context.Context, args ...string) error {
	return p.run(ctx, args...)
}
