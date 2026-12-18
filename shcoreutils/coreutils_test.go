package shcoreutils

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	turtle "charm.land/turtle/coreutils"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

func runScript(t *testing.T, dir, script string) (string, error) {
	t.Helper()
	var in bytes.Buffer
	var out strings.Builder
	r, err := interp.New(
		interp.Dir(dir),
		interp.StdIO(&in, &out, &out),
		interp.ExecHandlers(New()),
	)
	if err != nil {
		t.Fatalf("failed to create interpreter: %v", err)
	}
	program, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		t.Fatalf("failed to parse command %q: %v", script, err)
	}
	err = r.Run(t.Context(), program)
	return out.String(), err
}

func runScriptSplit(t *testing.T, dir, script string) (stdout, stderr string, code int, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	r, err := interp.New(
		interp.Dir(dir),
		interp.StdIO(nil, &outBuf, &errBuf),
		interp.ExecHandlers(New()),
	)
	if err != nil {
		t.Fatalf("failed to create interpreter: %v", err)
	}
	program, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		t.Fatalf("failed to parse command %q: %v", script, err)
	}
	err = r.Run(t.Context(), program)
	if err != nil {
		if status, ok := errors.AsType[interp.ExitStatus](err); ok {
			return outBuf.String(), errBuf.String(), int(status), nil
		}
		return outBuf.String(), errBuf.String(), -1, err
	}
	return outBuf.String(), errBuf.String(), 0, nil
}

func TestWithPriority(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires executable shell scripts")
	}
	t.Parallel()
	binDir := t.TempDir()
	systemCat := filepath.Join(binDir, "cat")
	if err := os.WriteFile(systemCat, []byte("#!/bin/sh\necho system\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name     string
		priority Priority
		script   string
		want     string
	}{
		{"turtle", PriorityTurtle, "printf 'hello\\n' | cat", "hello\n"},
		{"system", PrioritySystem, "cat", "system\n"},
		{"auto", PriorityAuto, "cat", "system\n"},
		{"nested system", PrioritySystem, "printf 'x\\n' | xargs cat", "system\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var in bytes.Buffer
			var out strings.Builder
			r, err := interp.New(
				interp.Dir(t.TempDir()),
				interp.Env(expand.ListEnviron("PATH="+binDir)),
				interp.StdIO(&in, &out, &out),
				interp.ExecHandlers(New(WithPriority(test.priority))),
			)
			if err != nil {
				t.Fatalf("failed to create interpreter: %v", err)
			}
			program, err := syntax.NewParser().Parse(strings.NewReader(test.script), "")
			if err != nil {
				t.Fatalf("failed to parse: %v", err)
			}
			if err := r.Run(t.Context(), program); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out.String() != test.want {
				t.Errorf("got: %q, want: %q", out.String(), test.want)
			}
		})
	}
}

func TestPriorityWindowsIncompatible(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific")
	}
	t.Parallel()
	for _, name := range []string{"expand", "find", "sort", "timeout"} {
		h := &handler{priority: PrioritySystem}
		if h.preferSystem(name, t.TempDir(), expand.ListEnviron()) {
			t.Errorf("%q should always run as Turtle on Windows", name)
		}
	}
}

// utilities that don't treat a leading -- argument as an option error
var badOptionUnsupported = map[string]bool{
	"expr":   true,
	"time":   true,
	"unlink": true,
	"yes":    true,
}

func TestExecHandlerUsageError(t *testing.T) {
	t.Parallel()
	for coreUtil := range commandBuilders {
		if badOptionUnsupported[coreUtil] {
			continue
		}
		t.Run(coreUtil, func(t *testing.T) {
			t.Parallel()
			out, err := runScript(t, t.TempDir(), coreUtil+" --badoption")
			code, ok := errors.AsType[interp.ExitStatus](err)
			if !ok || code == 0 {
				t.Fatalf("expected non-zero exit status for command %q, got: %v", coreUtil, err)
			}
			if !strings.Contains(out, "Try '"+coreUtil+" --help'") {
				t.Errorf("expected usage hint for command %q, got: %q", coreUtil, out)
			}
		})
	}
}

func TestExecHandlerErrorNotFatal(t *testing.T) {
	t.Parallel()
	out, err := runScript(t, t.TempDir(), "rm does-not-exist || echo recovered")
	if err != nil {
		t.Fatalf("expected Run to succeed, got: %v", err)
	}
	// The error message printed by rm varies by platform; only check
	// that the script recovered after it.
	got := out
	if !strings.HasPrefix(got, "rm: ") || !strings.HasSuffix(got, "\nrecovered\n") {
		t.Fatalf("expected an rm error followed by %q, got: %q", "recovered", got)
	}
}

func TestExecHandlerNilStdin(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		script string
		want   string
	}{
		{"sort; echo $?", "0\n"},
		{"grep -c foo; echo $?", "0\n1\n"},
		{"xargs echo hi", "hi\n"},
	} {
		t.Run(test.script, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			r, err := interp.New(
				interp.Dir(t.TempDir()),
				interp.StdIO(nil, &out, &out),
				interp.ExecHandlers(New()),
			)
			if err != nil {
				t.Fatalf("failed to create interpreter: %v", err)
			}
			program, err := syntax.NewParser().Parse(strings.NewReader(test.script), "")
			if err != nil {
				t.Fatalf("failed to parse: %v", err)
			}
			if err := r.Run(t.Context(), program); err != nil {
				t.Fatalf("unexpected error: %v (output %q)", err, out.String())
			}
			if out.String() != test.want {
				t.Errorf("got: %q, want: %q", out.String(), test.want)
			}
		})
	}
}

func TestExecHandlerNestedExec(t *testing.T) {
	t.Parallel()
	t.Run("coreutils", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out, err := runScript(t, dir, "printf 'hello' > f; printf 'f\\n' | xargs cat")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "hello" {
			t.Errorf("expected nested utilities to run, got: %q", out)
		}
	})
	t.Run("environment", func(t *testing.T) {
		t.Parallel()
		out, err := runScript(t, t.TempDir(), "env -i FOO=bar printenv FOO")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "bar\n" {
			t.Errorf("expected nested env overrides, got: %q", out)
		}
	})
	t.Run("null stdin", func(t *testing.T) {
		t.Parallel()
		out, err := runScript(t, t.TempDir(), "printf '' | xargs wc -l")
		if err != nil {
			t.Fatalf("unexpected error: %v (output %q)", err, out)
		}
		if strings.TrimSpace(out) != "0" {
			t.Errorf("expected nested stdin to read as empty, got: %q", out)
		}
	})
	t.Run("builtin shadow", func(t *testing.T) {
		t.Parallel()
		out, err := runScript(t, t.TempDir(), "printf 'hello\\n' | xargs")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "hello\n" {
			t.Errorf("expected xargs default utility, got: %q", out)
		}
	})
	t.Run("external chain overrides", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		var out strings.Builder
		var cmdArgs []string
		var hc interp.HandlerContext
		r, err := interp.New(
			interp.Dir(dir),
			interp.StdIO(bytes.NewBufferString("arg\n"), &out, &out),
			interp.ExecHandlers(New(), func(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
				return func(ctx context.Context, args []string) error {
					cmdArgs = slices.Clone(args)
					hc = interp.HandlerCtx(ctx)
					return nil
				}
			}),
		)
		if err != nil {
			t.Fatalf("failed to create interpreter: %v", err)
		}
		script := "env -i FOO=custom xargs /bin/echo"
		program, err := syntax.NewParser().Parse(strings.NewReader(script), "")
		if err != nil {
			t.Fatalf("failed to parse: %v", err)
		}
		if err := r.Run(t.Context(), program); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := reflect.DeepEqual(cmdArgs, []string{"/bin/echo", "arg"}); !got {
			t.Errorf("nested args: %q", cmdArgs)
		}
		if hc.Dir != dir {
			t.Errorf("nested dir: %q want %q", hc.Dir, dir)
		}
		if v := hc.Env.Get("FOO"); !v.Set || v.Str != "custom" {
			t.Errorf("nested FOO: %+v", v)
		}
		data, err := io.ReadAll(hc.Stdin)
		if err != nil || len(data) != 0 {
			t.Errorf("nested stdin should be empty, got %q err %v", data, err)
		}
	})
	t.Run("nested utility exit is not reported twice", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			script   string
			wrapper  string
			wantCode int
			wantOut  string
		}{
			{"env", "env base64 does-not-exist", "env:", 1, ""},
			{"xargs", "printf 'does-not-exist\\n' | xargs base64", "xargs:", 123, ""},
			{"xargs continues after failing batch", "printf 'does-not-exist\\nreal.txt\\n' | xargs -n 1 base64", "xargs:", 123, "aGkK\n"},
			{"nice", "nice base64 does-not-exist", "nice:", 1, ""},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "real.txt"), []byte("hi\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				stdout, stderr, code, err := runScriptSplit(t, dir, tc.script)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if code != tc.wantCode {
					t.Errorf("exit code = %d, want %d (stderr = %q)", code, tc.wantCode, stderr)
				}
				if stdout != tc.wantOut {
					t.Errorf("stdout = %q, want %q", stdout, tc.wantOut)
				}
				if !strings.HasPrefix(stderr, "base64: does-not-exist:") {
					t.Errorf("stderr = %q, want base64 diagnostic", stderr)
				}
				if strings.Contains(stderr, tc.wrapper) {
					t.Errorf("stderr = %q, unexpected %s diagnostic", stderr, tc.wrapper)
				}
			})
		}
	})
}

func TestExecHandlerNestedEnvChdir(t *testing.T) {
	tests := []struct {
		name   string
		script string
		system bool
		inSub  bool
	}{
		{"-C", "env -C sub pwd -P", false, true},
		{"--chdir", "env --chdir=sub pwd -P", false, true},
		{"chained", "env -C sub env pwd -P", false, true},
		{"no chdir", "env pwd -P", false, false},
		{"system utility", "env -C sub /bin/pwd", true, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if test.system && runtime.GOOS == "windows" {
				t.Skip("requires /bin/pwd")
			}
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			out, err := runScript(t, dir, test.script)
			if err != nil {
				t.Fatalf("unexpected error: %v (output %q)", err, out)
			}
			want := dir
			if test.inSub {
				want = filepath.Join(dir, "sub")
			}
			got, err := filepath.EvalSymlinks(strings.TrimSpace(out))
			if err != nil {
				t.Fatalf("invalid directory %q: %v", out, err)
			}
			realWant, err := filepath.EvalSymlinks(want)
			if err != nil {
				t.Fatalf("invalid expected directory %q: %v", want, err)
			}
			if got != realWant {
				t.Errorf("utility ran in %q, want %q", out, want)
			}
		})
	}
	t.Run("a missing directory fails", func(t *testing.T) {
		t.Parallel()
		out, err := runScript(t, t.TempDir(), "env -C nope pwd -P")
		if code, ok := errors.AsType[interp.ExitStatus](err); !ok || int(code) != 125 {
			t.Errorf("error = %v (output %q), want exit status 125", err, out)
		}
	})
}

func TestExecHandlerEnvironment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"prefix assignment overrides export", "export FOO=old; FOO=new printenv FOO", "new\n"},
		{"prefix assignment overrides export in nested utility", "export FOO=old; printf '' | FOO=new xargs printenv FOO", "new\n"},
		{"local overrides export", "export X=1; f(){ local X=2; printenv X; }; f", "2\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			out, err := runScript(t, t.TempDir(), test.script)
			if err != nil {
				t.Fatalf("unexpected error: %v (output %q)", err, out)
			}
			if out != test.want {
				t.Errorf("got %q, want %q", out, test.want)
			}
		})
	}
	t.Run("env lists one entry per name", func(t *testing.T) {
		t.Parallel()
		out, err := runScript(t, t.TempDir(), "export FOO=old; FOO=new env")
		if err != nil {
			t.Fatalf("unexpected error: %v (output %q)", err, out)
		}
		var entries []string
		for line := range strings.SplitSeq(out, "\n") {
			if strings.HasPrefix(line, "FOO=") {
				entries = append(entries, line)
			}
		}
		if !slices.Equal(entries, []string{"FOO=new"}) {
			t.Errorf("FOO entries = %q, want [FOO=new]", entries)
		}
	})
}

func TestExecHandlerEnvironmentChanges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"export between calls", "export FOO=1; printenv FOO; export FOO=2; printenv FOO", "1\n2\n"},
		{"unset between calls", "export FOO=1; printenv FOO; unset FOO; printenv FOO || echo unset", "1\nunset\n"},
		{"unexported", "FOO=1; printenv FOO || echo unset", "unset\n"},
		{"export later", "FOO=1; printenv FOO || echo unset; export FOO; printenv FOO", "unset\n1\n"},
		{"env sees changes", "export FOO=1; env | grep ^FOO=; export FOO=2; env | grep ^FOO=", "FOO=1\nFOO=2\n"},
		{"unset local keeps outer", "export X=1; f(){ local X; printenv X; }; f", "1\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			out, err := runScript(t, t.TempDir(), test.script)
			if err != nil {
				t.Fatalf("unexpected error: %v (output %q)", err, out)
			}
			if out != test.want {
				t.Errorf("got %q, want %q", out, test.want)
			}
		})
	}
}

type stubProg func(context.Context, ...string) error

func (f stubProg) Run(ctx context.Context, args ...string) error {
	return f(ctx, args...)
}

func TestRunNestedErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")

	tests := []struct {
		name     string
		cancel   bool
		runErr   error
		wantCode int
		wantErr  error
	}{
		{"success", false, nil, 0, nil},
		{"exit error returns code and nil error", false, &turtle.ExitError{Code: 7, Err: boom}, 7, nil},
		{"unexpected error returns 1 and error", false, boom, 1, boom},
		{"canceled context returns 125 and context error", true, context.Canceled, 125, context.Canceled},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			if tc.cancel {
				cancel()
			} else {
				defer cancel()
			}

			var out, errBuf bytes.Buffer
			h := &handler{
				hc: interp.HandlerContext{
					Dir:    t.TempDir(),
					Stdout: &out,
					Stderr: &errBuf,
				},
			}
			build := func(*turtle.Runtime) turtle.Program {
				return stubProg(func(context.Context, ...string) error { return tc.runErr })
			}
			code, err := h.runNested(ctx, build, turtle.ExecOpts{Name: "stub"})
			if code != tc.wantCode {
				t.Errorf("code = %d, want %d", code, tc.wantCode)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}

	t.Run("external exec returns 125 on canceled context", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var out, errBuf bytes.Buffer
		h := &handler{
			next: func(ctx context.Context, _ []string) error { return ctx.Err() },
			hc: interp.HandlerContext{
				Dir:    t.TempDir(),
				Stdout: &out,
				Stderr: &errBuf,
			},
		}
		code, err := h.exec(ctx, turtle.ExecOpts{Name: "/bin/external"})
		if code != 125 {
			t.Errorf("code = %d, want 125", code)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})
}
