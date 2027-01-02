// Package actions is the packager for the GitHub Actions a repository
// references in its workflows, which it keeps pinned to commits. A repository
// is a single instance.
//
// No tool manages these pins, so this packager reads and rewrites the
// workflow files itself and asks GitHub for the tags of each action.
package actions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bombfork/updater/internal/packager"
)

// Name is the packager name used in commit scopes and configuration.
const Name = "actions"

// Tag is a tag of an action repository and the commit it points at.
type Tag struct {
	Name string
	SHA  string
}

// Packager updates the actions pinned in workflow files.
type Packager struct {
	// Tags lists the tags of a GitHub repository given as "owner/name".
	Tags func(ctx context.Context, repo string) ([]Tag, error)
	// Releases returns when the recent releases of a repository were
	// published, by tag. It is only asked when a minimum age is set.
	Releases func(ctx context.Context, repo string) (map[string]time.Time, error)
	// CommitDate returns the date of a commit of a repository. It is only
	// asked for tags without release, when a minimum age is set.
	CommitDate func(ctx context.Context, repo, sha string) (time.Time, error)
	// Now replaces the clock in tests.
	Now func() time.Time

	// minimumAge is how long ago a tag must have been released to be
	// moved to, and exempt the patterns of the actions it does not apply
	// to. See WithMinimumAge.
	minimumAge time.Duration
	exempt     []string
	// dates and commits remember what Releases and CommitDate answered.
	dates   map[string]map[string]time.Time
	commits map[string]time.Time
}

// Name implements packager.Packager.
func (*Packager) Name() string { return Name }

// patterns locate the files that reference actions, relative to the
// repository root: workflows, and the composite actions the repository
// defines.
var patterns = []string{
	".github/workflows/*.yml",
	".github/workflows/*.yaml",
	".github/actions/*/action.yml",
	".github/actions/*/action.yaml",
	"action.yml",
	"action.yaml",
}

// ciDir holds what only the CI of the repository uses. The other files that
// reference actions are composite actions, which the repository ships.
const ciDir = ".github/"

// generatedMarker is found at the top of files written by a tool, such as
// the workflow of releaser. Their pins belong to that tool.
const generatedMarker = "Do not edit by hand"

// files returns the files to manage, relative to root, with their lines.
func files(root string) (map[string][]string, error) {
	found := map[string][]string{}
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if err != nil {
			return nil, err
		}
		for _, path := range matches {
			// The path comes from the fixed patterns above.
			content, err := os.ReadFile(path) //nolint:gosec
			if err != nil {
				return nil, err
			}
			lines := strings.Split(string(content), "\n")
			if isGenerated(lines) {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil, err
			}
			found[filepath.ToSlash(rel)] = lines
		}
	}
	return found, nil
}

func isGenerated(lines []string) bool {
	for i, line := range lines {
		if i == 5 {
			break
		}
		if strings.Contains(line, generatedMarker) {
			return true
		}
	}
	return false
}

// usesRe matches a `uses:` line that references an action of another
// repository. Groups: 1 what precedes the reference, 2 the repository, 3 the
// path inside it, 4 the ref, 5 the closing quote, 6 the start of a trailing
// comment, 7 its first word, 8 the rest of the line.
var usesRe = regexp.MustCompile(`^(\s*(?:-\s+)?uses:\s*['"]?)([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)((?:/[^@\s'"]+)?)@([^\s'"#]+)(['"]?)(\s*#\s*)?(\S+)?(.*)$`)

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// pin is one managed reference to an action.
type pin struct {
	// action is the repository and the path inside it, as written.
	action string
	repo   string
	// tag is the version the reference stands for: the ref itself, or the
	// comment that follows a commit SHA.
	tag string
	// sha is the commit the reference is pinned to, empty for a tag
	// reference.
	sha string
}

// version is how a pin shows in a snapshot. The commit is part of it: a tag
// such as v6 moves, and a pin that follows it changes without changing tag.
func (p pin) version() string {
	if p.sha == "" {
		return p.tag
	}
	return p.tag + " " + p.sha[:7]
}

// parsePin reads the reference of a `uses:` line. It reports false for lines
// that are not references, and for references updater cannot follow: a
// branch, or a commit without the tag it stands for.
func parsePin(line string) (pin, []string, bool) {
	m := usesRe.FindStringSubmatch(line)
	if m == nil {
		return pin{}, nil, false
	}
	p := pin{action: m[2] + m[3], repo: m[2]}
	switch ref, comment := m[4], m[7]; {
	case shaRe.MatchString(ref):
		// A commit made of digits only would read as a version.
		if !isVersion(comment) {
			return pin{}, nil, false
		}
		p.tag, p.sha = comment, ref
	case isVersion(ref):
		p.tag = ref
	default:
		return pin{}, nil, false
	}
	return p, m, true
}

// Detect implements packager.Packager. The repository is one instance as soon
// as a file pins an action.
func (*Packager) Detect(root string) ([]packager.Instance, error) {
	found, err := files(root)
	if err != nil {
		return nil, fmt.Errorf("detect pinned actions: %w", err)
	}
	for _, lines := range found {
		for _, line := range lines {
			if _, _, ok := parsePin(line); ok {
				return []packager.Instance{{Packager: Name, Dir: "."}}, nil
			}
		}
	}
	return nil, nil
}

// Snapshot implements packager.Packager. An action pinned to the same
// version everywhere is one dependency; when files disagree, each file has
// its own. A dependency is a CI one when no file outside ciDir pins it.
func (*Packager) Snapshot(_ context.Context, root string, instance packager.Instance) (packager.Snapshot, error) {
	found, err := files(root)
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", instance.Scope(), err)
	}

	// versions[action][file] is the version of an action in a file.
	versions := map[string]map[string]string{}
	for file, lines := range found {
		for _, line := range lines {
			p, _, ok := parsePin(line)
			if !ok {
				continue
			}
			if versions[p.action] == nil {
				versions[p.action] = map[string]string{}
			}
			versions[p.action][file] = p.version()
		}
	}

	var snapshot packager.Snapshot
	for action, byFile := range versions {
		distinct := map[string]bool{}
		ci := true
		for file, v := range byFile {
			distinct[v] = true
			ci = ci && strings.HasPrefix(file, ciDir)
		}
		if len(distinct) == 1 {
			for v := range distinct {
				snapshot = append(snapshot, packager.Dependency{Name: action, Version: v, CI: ci})
			}
			continue
		}
		for file, v := range byFile {
			name := fmt.Sprintf("%s (%s)", action, filepath.Base(file))
			snapshot = append(snapshot, packager.Dependency{Name: name, Version: v, CI: strings.HasPrefix(file, ciDir)})
		}
	}
	sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].Name < snapshot[j].Name })
	return snapshot, nil
}

// UpdateCompatible implements packager.Packager. Each pin moves to the newest
// tag of the same major, or, when it follows a moving tag such as v6, to the
// commit that tag now points at. A reference written with a tag alone is
// pinned to the commit of that tag, with the tag in a comment.
func (p *Packager) UpdateCompatible(ctx context.Context, root string, instance packager.Instance, pins []string) error {
	pinned := map[string]bool{}
	for _, name := range pins {
		pinned[name] = true
	}
	return p.apply(ctx, root, instance,
		func(current pin) bool { return !pinned[current.action] },
		resolve)
}

// apply rewrites the pins of the repository that concerned selects. target
// returns what a pin should become, given the tags of its repository, and
// false to leave it alone. Tags are only asked for the pins selected.
func (p *Packager) apply(ctx context.Context, root string, instance packager.Instance, concerned func(current pin) bool, target func(tags []Tag, current pin) (pin, bool)) error {
	found, err := files(root)
	if err != nil {
		return fmt.Errorf("update %s: %w", instance.Scope(), err)
	}
	tags := map[string][]Tag{}

	for file, lines := range found {
		changed := false
		for i, line := range lines {
			current, m, ok := parsePin(line)
			if !ok || !concerned(current) {
				continue
			}
			if _, known := tags[current.repo]; !known {
				list, err := p.Tags(ctx, current.repo)
				if err != nil {
					return fmt.Errorf("update %s: tags of %s: %w", instance.Scope(), current.repo, err)
				}
				tags[current.repo] = list
			}
			usable, err := p.settled(ctx, tags[current.repo], current)
			if err != nil {
				return fmt.Errorf("update %s: %w", instance.Scope(), err)
			}
			next, ok := target(usable, current)
			if !ok || next == current {
				continue
			}

			lines[i] = rewrite(m, current, next)
			if next.tag != current.tag {
				followVersionInput(lines, i, current.tag, next.tag)
			}
			changed = true
		}
		if !changed {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(file))
		// Workflow files are not secret and keep the usual mode.
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil { //nolint:gosec
			return fmt.Errorf("update %s: %w", instance.Scope(), err)
		}
	}
	return nil
}

// rewrite returns the `uses:` line matched by m, which holds current,
// pointing at target.
func rewrite(m []string, current, target pin) string {
	reference := m[1] + m[2] + m[3] + "@" + target.sha + m[5]
	if current.sha != "" {
		// The comment already holds the tag, as its first word.
		return reference + m[6] + target.tag + m[8]
	}
	// The tag moves from the reference to a comment, in front of the one
	// the line may have.
	comment := m[7] + m[8]
	if m[7] == current.tag {
		comment = m[8]
	}
	if m[6] != "" && strings.TrimSpace(comment) != "" {
		return reference + " # " + target.tag + " " + strings.TrimLeft(comment, " \t")
	}
	return reference + " # " + target.tag
}

var (
	stepStartRe    = regexp.MustCompile(`^(\s*)-\s`)
	versionInputRe = regexp.MustCompile(`^(\s*version:\s*['"]?)([^\s'"#]+)(['"]?.*)$`)
)

// followVersionInput keeps a `version` input in step with the action. Some
// actions download the release of their own project and cannot know which
// one when they are pinned to a commit, so they take the tag as input:
// bombfork/releaser and bombfork/updater do. A `version` input of the same
// step that holds the old tag is moved to the new one.
func followVersionInput(lines []string, uses int, oldTag, newTag string) {
	// The step starts at the closest list item at or above the uses line.
	start, indent := uses, -1
	for ; start >= 0; start-- {
		if m := stepStartRe.FindStringSubmatch(lines[start]); m != nil {
			indent = len(m[1])
			break
		}
	}
	if indent < 0 {
		return
	}
	for i := start + 1; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			continue
		}
		// A line indented no more than the list item ends the step.
		if len(line)-len(strings.TrimLeft(line, " ")) <= indent {
			return
		}
		if m := versionInputRe.FindStringSubmatch(line); m != nil && m[2] == oldTag {
			lines[i] = m[1] + newTag + m[3]
		}
	}
}

// PostUpdate implements packager.Packager. Nothing depends on the pins.
func (*Packager) PostUpdate(context.Context, string, packager.Instance) error {
	return nil
}
