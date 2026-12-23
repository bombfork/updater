package packager

import (
	"context"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestWithout(t *testing.T) {
	environment := []string{"PATH=/bin", "GH_TKN_APP_ID=1", "GH_TKN_APP_PRIVATE_KEY=secret", "GITHUB_TOKEN=t", "GH_TKNX=kept?"}

	got := without(environment, []string{"GH_TKN_"})
	if want := []string{"PATH=/bin", "GITHUB_TOKEN=t", "GH_TKNX=kept?"}; !reflect.DeepEqual(got, want) {
		t.Errorf("without() = %q, want %q", got, want)
	}
}

func TestExecRunnerHidesVariables(t *testing.T) {
	if _, err := exec.LookPath("env"); err != nil {
		t.Skip("env command not available")
	}
	t.Setenv("GH_TKN_APP_PRIVATE_KEY", "secret")
	t.Setenv("UPDATER_TEST_KEPT", "visible")

	plain, err := ExecRunner{}.Run(context.Background(), t.TempDir(), "env")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plain), "GH_TKN_APP_PRIVATE_KEY=secret") {
		t.Error("a plain runner must pass the whole environment")
	}

	filtered, err := ExecRunner{Without: []string{"GH_TKN_"}}.Run(context.Background(), t.TempDir(), "env")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(filtered), "GH_TKN_") {
		t.Errorf("the command still sees a hidden variable:\n%s", filtered)
	}
	if !strings.Contains(string(filtered), "UPDATER_TEST_KEPT=visible") {
		t.Error("the command lost a variable that was not hidden")
	}
}
