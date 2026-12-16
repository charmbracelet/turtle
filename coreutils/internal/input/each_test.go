package input

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/fsx"
)

func TestEach(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name     string
		inputs   []Input
		fail     map[string]error
		cancel   bool
		wantOut  string
		wantErr  string
		wantExit bool
		wantIs   error
	}{
		{
			name:    "copies each input in order",
			inputs:  []Input{{Name: "a"}, {Stdin: true}, {Name: "b"}},
			wantOut: "A\nIN\nB\n",
		},
		{
			name:     "reports bad inputs and goes on",
			inputs:   []Input{{Name: ""}, {Name: "missing"}, {Name: "a"}, {Name: "b"}},
			fail:     map[string]error{"b": boom},
			wantOut:  "A\nB\n",
			wantErr:  "t: invalid zero-length file name\nt: missing: file does not exist\nt: b: boom\n",
			wantExit: true,
		},
		{
			name:    "stops on a write error",
			inputs:  []Input{{Name: "a"}, {Name: "b"}},
			fail:    map[string]error{"a": &output.WriteError{Err: boom}},
			wantOut: "A\n",
			wantIs:  boom,
		},
		{
			name:   "stops when the context is done",
			inputs: []Input{{Name: "a"}},
			cancel: true,
			wantIs: context.Canceled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			rt := &coreutils.Runtime{
				Stdin:  strings.NewReader("IN\n"),
				Stdout: &stdout,
				Stderr: &stderr,
				FS: fsx.MemoryFS{
					"a": {Data: []byte("A\n")},
					"b": {Data: []byte("B\n")},
				},
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancel {
				cancel()
			}
			w := output.Stdout(rt, "t")
			err := Each(ctx, rt, w, tt.inputs, func(r io.ReadCloser, in Input) error {
				if _, err := io.Copy(w, r); err != nil {
					return err
				}
				return tt.fail[in.Name]
			})
			w.Flush()

			switch {
			case tt.wantIs != nil:
				if !errors.Is(err, tt.wantIs) {
					t.Errorf("Each error = %v, want %v", err, tt.wantIs)
				}
			case tt.wantExit:
				if exitErr, ok := errors.AsType[*coreutils.ExitError](err); !ok || exitErr.Code != 1 {
					t.Errorf("Each error = %v, want exit code 1", err)
				}
			case err != nil:
				t.Errorf("Each error = %v, want nil", err)
			}
			if got := stdout.String(); got != tt.wantOut {
				t.Errorf("stdout = %q, want %q", got, tt.wantOut)
			}
			if got := stderr.String(); got != tt.wantErr {
				t.Errorf("stderr = %q, want %q", got, tt.wantErr)
			}
		})
	}
}
