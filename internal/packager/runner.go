package packager

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Runner runs the commands of a packager. Implementations other than
// ExecRunner exist for tests.
type Runner interface {
	// Run executes name with args in dir and returns its standard output.
	Run(ctx context.Context, dir string, name string, args ...string) ([]byte, error)
}

// ExecRunner runs commands as child processes.
type ExecRunner struct {
	// Without lists prefixes of environment variables the commands do not
	// get. Empty means the whole environment of updater.
	Without []string
}

// Run implements Runner. On failure the error carries what the command wrote
// to standard error.
func (r ExecRunner) Run(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	// The command line comes from packager implementations, not from user
	// input.
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec
	cmd.Dir = dir
	if len(r.Without) > 0 {
		cmd.Env = without(os.Environ(), r.Without)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		command := strings.Join(append([]string{name}, args...), " ")
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, fmt.Errorf("%s: %w: %s", command, err, detail)
		}
		return nil, fmt.Errorf("%s: %w", command, err)
	}
	return stdout.Bytes(), nil
}

// without returns environment with the variables whose name starts with one
// of the prefixes removed.
func without(environment, prefixes []string) []string {
	kept := make([]string, 0, len(environment))
	for _, variable := range environment {
		hidden := false
		for _, prefix := range prefixes {
			if strings.HasPrefix(variable, prefix) {
				hidden = true
				break
			}
		}
		if !hidden {
			kept = append(kept, variable)
		}
	}
	return kept
}
