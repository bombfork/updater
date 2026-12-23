package rolling

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/update"
)

// root is what the name of every branch of updater starts with.
const root = "updater"

// reservedNames returns the names that must not be branches for updater to
// create its own. In git a name is either a branch or a prefix of branches:
// a branch "updater" leaves no room for "updater/go/compatible", and neither
// does a branch "updater/go".
func reservedNames(targets []update.Target) []string {
	names := map[string]bool{root: true}
	for _, target := range targets {
		// Every level between the root and the branches of the instance,
		// and the level its major branches sit under.
		name := root
		for _, segment := range strings.Split(target.Instance.Scope(), "/") {
			name += "/" + segment
			names[name] = true
		}
		names[strings.TrimSuffix(majorPrefix(target.Instance), "/")] = true
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	return sorted
}

// CheckBranchNames fails when a branch of the repository has a name that
// the branches of updater need as a prefix. Such a branch makes the creation
// of every branch under it fail, with an answer from GitHub that does not
// say why.
func CheckBranchNames(ctx context.Context, host Host, targets []update.Target) error {
	var blocking []string
	for _, name := range reservedNames(targets) {
		_, err := host.Branch(ctx, name)
		switch {
		case err == nil:
			blocking = append(blocking, name)
		case !errors.Is(err, github.ErrNotFound):
			return err
		}
	}
	if len(blocking) == 0 {
		return nil
	}

	quoted := make([]string, len(blocking))
	for i, name := range blocking {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	noun, verb := "a branch named", "is in the way"
	if len(blocking) > 1 {
		noun, verb = "branches named", "are in the way"
	}
	return fmt.Errorf(
		"%s %s %s: updater keeps its branches under %q, and git cannot hold a branch and other branches under its name. "+
			"Rename or delete what is listed, then run updater again",
		noun, strings.Join(quoted, ", "), verb, root+"/")
}
