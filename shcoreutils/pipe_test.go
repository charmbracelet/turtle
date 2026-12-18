package shcoreutils

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

const sigpipeExit = 141

func runPipeline(t *testing.T, dir, script string) (stdout, stderr string, code int, err error) {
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

func TestBrokenPipePipeline(t *testing.T) {
	t.Parallel()

	// Exceed 1 MiB so pipelines overflow even 64 KiB-page Linux pipe buffers.
	var sb strings.Builder
	for i := range 50000 {
		fmt.Fprintf(&sb, "line-%06d-0123456789\n", i)
	}
	bigContent := sb.String()

	t.Run("pipelines stay silent and match GNU exit status", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			script   string
			wantOut  string
			wantCode int
		}{
			{"cat", "cat big.txt | head -1", "line-000000-0123456789\n", 0},
			{"cat pipefail", "set -o pipefail; cat big.txt | head -1", "line-000000-0123456789\n", sigpipeExit},
			{"cat -n pipefail", "set -o pipefail; cat -n big.txt | head -1", "     1\tline-000000-0123456789\n", sigpipeExit},
			{"grep", "grep -n 0 big.txt | head -1", "1:line-000000-0123456789\n", 0},
			{"grep pipefail", "set -o pipefail; grep -n 0 big.txt | head -1", "1:line-000000-0123456789\n", sigpipeExit},
			{"grep line-by-line pipefail", "set -o pipefail; grep -n '.*' big.txt | head -1", "1:line-000000-0123456789\n", sigpipeExit},
			{"sort", "sort big.txt | head -1", "line-000000-0123456789\n", 0},
			{"sort pipefail", "set -o pipefail; sort big.txt | head -1", "line-000000-0123456789\n", sigpipeExit},
			{"seq pipefail", "set -o pipefail; seq 200000 | head -1", "1\n", sigpipeExit},
			{"yes pipefail", "set -o pipefail; yes | head -1", "y\n", sigpipeExit},
			{"sed pipefail", "set -o pipefail; sed -n p big.txt | head -1", "line-000000-0123456789\n", sigpipeExit},
			{"tr pipefail", "set -o pipefail; tr a-z A-Z < big.txt | head -1", "LINE-000000-0123456789\n", sigpipeExit},
			{"dd pipefail", "set -o pipefail; dd if=big.txt | head -1", "line-000000-0123456789\n", sigpipeExit},
			{"nl pipefail", "set -o pipefail; nl big.txt | head -1", "     1\tline-000000-0123456789\n", sigpipeExit},
			{"multi-stage infinite yes cat", "set -o pipefail; yes | cat | head -1", "y\n", sigpipeExit},
			{"multi-stage infinite yes cat -n", "set -o pipefail; yes | cat -n | head -1", "     1\ty\n", sigpipeExit},
			{"multi-stage infinite yes grep", "set -o pipefail; yes | grep -n y | head -1", "1:y\n", sigpipeExit},
			{"multi-stage infinite yes tr", "set -o pipefail; yes | tr y Y | head -1", "Y\n", sigpipeExit},
			{"multi-stage infinite yes sed", "set -o pipefail; yes | sed -n p | head -1", "y\n", sigpipeExit},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				workDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(workDir, "big.txt"), []byte(bigContent), 0o644); err != nil {
					t.Fatal(err)
				}
				stdout, stderr, code, err := runPipeline(t, workDir, tc.script)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if code != tc.wantCode {
					t.Errorf("exit code = %d, want %d (stderr = %q)", code, tc.wantCode, stderr)
				}
				if stdout != tc.wantOut {
					t.Errorf("stdout = %q, want %q", stdout, tc.wantOut)
				}
				if stderr != "" {
					t.Errorf("stderr = %q, want empty", stderr)
				}
			})
		}
	})

	t.Run("diagnostics before pipe break are preserved", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(workDir, "big.txt"), []byte(bigContent), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code, err := runPipeline(t, workDir, "set -o pipefail; cat missing.txt big.txt | head -1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if code != sigpipeExit {
			t.Errorf("exit code = %d, want %d", code, sigpipeExit)
		}
		if stdout != "line-000000-0123456789\n" {
			t.Errorf("stdout = %q, want first line", stdout)
		}
		if !strings.HasPrefix(stderr, "cat: missing.txt:") {
			t.Errorf("stderr = %q, want missing.txt error", stderr)
		}
		if strings.Contains(stderr, "write error") || strings.Contains(stderr, "broken pipe") {
			t.Errorf("stderr = %q, should not contain broken pipe error", stderr)
		}
	})

	t.Run("tee modes handle broken pipes", func(t *testing.T) {
		t.Parallel()
		t.Run("tee default", func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(workDir, "big.txt"), []byte(bigContent), 0o644); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code, err := runPipeline(t, workDir, "set -o pipefail; tee out.txt < big.txt | head -1")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if code != sigpipeExit {
				t.Errorf("exit code = %d, want %d (stderr = %q)", code, sigpipeExit, stderr)
			}
			if stdout != "line-000000-0123456789\n" {
				t.Errorf("stdout = %q, want first line", stdout)
			}
			if stderr != "" {
				t.Errorf("stderr = %q, want empty", stderr)
			}
		})
		t.Run("tee -p", func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(workDir, "big.txt"), []byte(bigContent), 0o644); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code, err := runPipeline(t, workDir, "set -o pipefail; tee -p out.txt < big.txt | head -1")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if code != 0 {
				t.Errorf("exit code = %d, want 0 (stderr = %q)", code, stderr)
			}
			if stdout != "line-000000-0123456789\n" {
				t.Errorf("stdout = %q, want first line", stdout)
			}
			if stderr != "" {
				t.Errorf("stderr = %q, want empty", stderr)
			}
			gotFile, err := os.ReadFile(filepath.Join(workDir, "out.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if string(gotFile) != bigContent {
				t.Errorf("out.txt length = %d, want %d", len(gotFile), len(bigContent))
			}
		})
		t.Run("tee --output-error=warn", func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(workDir, "big.txt"), []byte(bigContent), 0o644); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code, err := runPipeline(t, workDir, "set -o pipefail; tee --output-error=warn out.txt < big.txt | head -1")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if stdout != "line-000000-0123456789\n" {
				t.Errorf("stdout = %q, want first line", stdout)
			}
			if !strings.HasPrefix(stderr, "tee: standard output:") {
				t.Errorf("stderr = %q, want tee standard output warning", stderr)
			}
			gotFile, err := os.ReadFile(filepath.Join(workDir, "out.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if string(gotFile) != bigContent {
				t.Errorf("out.txt length = %d, want %d", len(gotFile), len(bigContent))
			}
		})
	})
}
