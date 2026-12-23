package golang

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

// fakeRunner records the commands it is asked to run and answers with canned
// output.
type fakeRunner struct {
	calls []string
	// outputs holds the output per command line; output is the answer to
	// the others.
	outputs map[string][]byte
	output  []byte
	err     error
}

func (f *fakeRunner) Run(_ context.Context, dir string, name string, args ...string) ([]byte, error) {
	command := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, dir+": "+command)
	if out, ok := f.outputs[command]; ok {
		return out, f.err
	}
	return f.output, f.err
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetect(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		"go.mod",
		"tools/go.mod",
		"tools/gen/go.mod",
		"vendor/example.com/dep/go.mod",
		"testdata/fixture/go.mod",
		".cache/go.mod",
		"_attic/go.mod",
		"web/node_modules/pkg/go.mod",
	} {
		writeFile(t, filepath.Join(root, path), "module example.com/m\n")
	}
	writeFile(t, filepath.Join(root, "docs/readme.md"), "no module here\n")

	got, err := New().Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []packager.Instance{
		{Packager: "go", Dir: "."},
		{Packager: "go", Dir: "tools"},
		{Packager: "go", Dir: "tools/gen"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Detect() = %+v, want %+v", got, want)
	}
}

func TestDetectNone(t *testing.T) {
	got, err := New().Detect(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("Detect() = %+v, want none", got)
	}
}

const goListOutput = `{
	"Path": "example.com/app",
	"Main": true,
	"Dir": "/src/app",
	"GoMod": "/src/app/go.mod"
}
{
	"Path": "example.com/direct",
	"Version": "v1.4.0",
	"Time": "2026-01-02T03:04:05Z"
}
{
	"Path": "example.com/indirect",
	"Version": "v0.2.1",
	"Indirect": true
}
{
	"Path": "example.com/local",
	"Replace": {
		"Path": "../local",
		"Dir": "/src/local"
	}
}
`

const goModOutput = `{
	"Module": {"Path": "example.com/app"},
	"Go": "1.21.0",
	"Toolchain": "go1.27.5",
	"Require": [{"Path": "example.com/direct", "Version": "v1.4.0"}]
}
`

func snapshotRunner(goMod string) *fakeRunner {
	return &fakeRunner{outputs: map[string][]byte{
		"go mod edit -json":             []byte(goMod),
		"go list -mod=mod -m -json all": []byte(goListOutput),
	}}
}

func TestSnapshot(t *testing.T) {
	runner := snapshotRunner(goModOutput)
	p := &Packager{Runner: runner}

	got, err := p.Snapshot(context.Background(), "/repo", packager.Instance{Packager: "go", Dir: "tools"})
	if err != nil {
		t.Fatal(err)
	}
	want := packager.Snapshot{
		{Name: "go", Version: "1.21.0", Platform: true},
		{Name: "toolchain", Version: "go1.27.5", Platform: true},
		{Name: "example.com/direct", Version: "v1.4.0"},
		{Name: "example.com/indirect", Version: "v0.2.1", Indirect: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() = %+v, want %+v", got, want)
	}
	dir := filepath.Join("/repo", "tools")
	wantCalls := []string{dir + ": go mod edit -json", dir + ": go list -mod=mod -m -json all"}
	if !reflect.DeepEqual(runner.calls, wantCalls) {
		t.Errorf("calls = %q, want %q", runner.calls, wantCalls)
	}
}

func TestSnapshotWithoutToolchainLine(t *testing.T) {
	p := &Packager{Runner: snapshotRunner(`{"Module": {"Path": "example.com/app"}, "Go": "1.21"}`)}

	got, err := p.Snapshot(context.Background(), "/repo", packager.Instance{Packager: "go", Dir: "."})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != (packager.Dependency{Name: "go", Version: "1.21", Platform: true}) || got[1].Platform {
		t.Errorf("Snapshot() = %+v, want the go line as only platform requirement", got)
	}
}

func TestSnapshotErrors(t *testing.T) {
	instance := packager.Instance{Packager: "go", Dir: "."}

	failing := &Packager{Runner: &fakeRunner{err: errors.New("boom")}}
	if _, err := failing.Snapshot(context.Background(), "/repo", instance); err == nil {
		t.Error("Snapshot() with a failing command: want an error")
	}

	garbage := &Packager{Runner: &fakeRunner{output: []byte("{not json")}}
	if _, err := garbage.Snapshot(context.Background(), "/repo", instance); err == nil {
		t.Error("Snapshot() with unparseable output: want an error")
	}
}

func TestUpdateCommands(t *testing.T) {
	tests := []struct {
		name  string
		goMod string
		pins  []string
		want  []string
	}{
		{
			name:  "pinned modules and toolchain are put back",
			goMod: `{"Go": "1.21.0", "Toolchain": "go1.27.0"}`,
			pins:  []string{"toolchain", "example.com/direct", "example.com/absent"},
			want: []string{
				// The snapshot that tells the versions to hold.
				"/repo: go mod edit -json",
				"/repo: go list -mod=mod -m -json all",
				"/repo: go mod edit -json",
				"/repo: go get -u -t ./...",
				"/repo: go get example.com/direct@v1.4.0 toolchain@go1.27.0",
				"/repo: go mod tidy",
			},
		},
		{
			name:  "a pinned go line is put back",
			goMod: `{"Go": "1.21.0"}`,
			pins:  []string{"go"},
			want: []string{
				"/repo: go mod edit -json",
				"/repo: go list -mod=mod -m -json all",
				"/repo: go mod edit -json",
				"/repo: go get -u -t ./...",
				"/repo: go get go@1.21.0",
				"/repo: go mod tidy",
			},
		},
		{
			name:  "without toolchain line",
			goMod: `{"Go": "1.21"}`,
			want: []string{
				"/repo: go mod edit -json",
				"/repo: go get -u -t ./...",
				"/repo: go mod tidy",
			},
		},
		{
			name:  "with a toolchain line",
			goMod: `{"Go": "1.21.0", "Toolchain": "go1.27.0"}`,
			want: []string{
				"/repo: go mod edit -json",
				"/repo: go get toolchain@latest",
				"/repo: go get -u -t ./...",
				"/repo: go mod tidy",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := snapshotRunner(tt.goMod)
			p := &Packager{Runner: runner}
			instance := packager.Instance{Packager: "go", Dir: "."}

			if err := p.UpdateCompatible(context.Background(), "/repo", instance, tt.pins); err != nil {
				t.Fatal(err)
			}
			if err := p.PostUpdate(context.Background(), "/repo", instance); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(runner.calls, tt.want) {
				t.Errorf("calls = %q, want %q", runner.calls, tt.want)
			}
		})
	}
}

func TestPostUpdateVendoredModule(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "vendor", "modules.txt"), "# example.com/dep v1.0.0\n")
	runner := &fakeRunner{}
	p := &Packager{Runner: runner}

	if err := p.PostUpdate(context.Background(), root, packager.Instance{Packager: "go", Dir: "."}); err != nil {
		t.Fatal(err)
	}
	want := []string{root + ": go mod tidy", root + ": go mod vendor"}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want %q", runner.calls, want)
	}
}

// Runs the real go command on a module without dependencies, which needs no
// network.
func TestSnapshotRealModule(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not available")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/empty\n\ngo 1.21\n")

	got, err := New().Snapshot(context.Background(), root, packager.Instance{Packager: "go", Dir: "."})
	if err != nil {
		t.Fatal(err)
	}
	want := packager.Snapshot{{Name: "go", Version: "1.21", Platform: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() = %+v, want %+v", got, want)
	}
}
