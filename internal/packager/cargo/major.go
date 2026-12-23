package cargo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/bombfork/updater/internal/packager"
)

// indexURL is the sparse index of crates.io: one file per crate, one JSON
// object per published version.
const indexURL = "https://index.crates.io/"

// indexPath is where the index keeps a crate, by the length of its name.
func indexPath(name string) string {
	name = strings.ToLower(name)
	switch len(name) {
	case 1:
		return "1/" + name
	case 2:
		return "2/" + name
	case 3:
		return "3/" + name[:1] + "/" + name
	default:
		return name[:2] + "/" + name[2:4] + "/" + name
	}
}

// newest returns the highest version in the index file of a crate, leaving
// out the yanked ones and the pre-releases.
func newest(index []byte) (string, error) {
	best := ""
	scanner := bufio.NewScanner(bytes.NewReader(index))
	// A line lists the dependencies and features of a version, and can be
	// long.
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry struct {
			Version string `json:"vers"`
			Yanked  bool   `json:"yanked"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return "", fmt.Errorf("parse the crates.io index: %w", err)
		}
		v := "v" + entry.Version
		if entry.Yanked || !semver.IsValid(v) || semver.Prerelease(v) != "" {
			continue
		}
		if best == "" || semver.Compare(v, "v"+best) > 0 {
			best = entry.Version
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read the crates.io index: %w", err)
	}
	if best == "" {
		return "", fmt.Errorf("the crates.io index lists no usable version")
	}
	return best, nil
}

// latestFromIndex asks the crates.io index for the newest version of a
// crate.
func latestFromIndex(ctx context.Context, name string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL+indexPath(name), nil)
	if err != nil {
		return "", err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("crates.io index: %s for %s", response.Status, name)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	return newest(body)
}

// Majors implements packager.MajorUpdater. A crate the workspace depends on
// has a major to propose when the newest version on crates.io is on another
// line of versions than the locked one: another major, or another minor for
// a 0.x crate.
//
// The update itself is done by cargo-edit, which is therefore required: a
// Cargo instance without it is an error, not an instance without majors.
// Staying quiet would let a repository miss every major without a sign.
func (p *Packager) Majors(ctx context.Context, root string, instance packager.Instance) ([]packager.Major, error) {
	if _, err := p.Runner.Run(ctx, dirOf(root, instance), "cargo", "upgrade", "--version"); err != nil {
		return nil, fmt.Errorf("majors of %s: cargo-edit is required for the major updates of crates and `cargo upgrade` is not available: install it where updater runs, with `cargo install cargo-edit` or the cargo:cargo-edit tool of mise (%w)", instance.Scope(), err)
	}
	found, err := p.crates(ctx, root, instance)
	if err != nil {
		return nil, fmt.Errorf("majors of %s: %w", instance.Scope(), err)
	}
	latest := p.Latest
	if latest == nil {
		latest = latestFromIndex
	}

	// A crate required directly on two lines of versions is proposed once,
	// from the older one.
	from := map[string]string{}
	for _, c := range found {
		if c.indirect || !c.cratesIO {
			continue
		}
		if known, seen := from[c.name]; !seen || semver.Compare("v"+c.version, "v"+known) < 0 {
			from[c.name] = c.version
		}
	}

	var majors []packager.Major
	for name, version := range from {
		newestVersion, err := latest(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("majors of %s: %s: %w", instance.Scope(), name, err)
		}
		if line(newestVersion) != line(version) && semver.Compare("v"+newestVersion, "v"+version) > 0 {
			majors = append(majors, packager.Major{Dependency: name, From: line(version), To: line(newestVersion)})
		}
	}
	sort.Slice(majors, func(i, j int) bool { return majors[i].Dependency < majors[j].Dependency })
	return majors, nil
}

// UpdateMajor implements packager.MajorUpdater with `cargo upgrade` from
// cargo-edit, which rewrites the requirement wherever Cargo.toml writes it
// (a member, the workspace, a target, the development dependencies) and
// updates the lock file.
func (p *Packager) UpdateMajor(ctx context.Context, root string, instance packager.Instance, major packager.Major) error {
	_, err := p.Runner.Run(ctx, dirOf(root, instance),
		"cargo", "upgrade", "--incompatible", "allow", "--package", major.Dependency)
	if err != nil {
		return fmt.Errorf("update %s to %s in %s: %w", major.Dependency, major.To, instance.Scope(), err)
	}
	return nil
}
