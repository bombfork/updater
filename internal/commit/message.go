// Package commit writes the commit messages of dependency updates.
package commit

import (
	"fmt"
	"strings"

	"github.com/bombfork/updater/internal/packager"
)

// The Conventional Commits types of dependency updates: Type in general, and
// CIType when only the CI of the repository uses what was updated, which is
// no reason to release it.
const (
	Type   = "deps"
	CIType = "ci"
)

// typeOf returns the commit type for changes.
func typeOf(changes []packager.Change) string {
	for _, c := range changes {
		if !c.CI {
			return Type
		}
	}
	return CIType
}

// CompatibleMessage is the commit message for the compatible updates of one
// instance: a generic subject, then what changed, direct dependencies first
// and indirect ones in a list of their own. Changes are listed in the order
// given, which puts platform requirements at the top.
func CompatibleMessage(instance packager.Instance, changes []packager.Change) string {
	var direct, indirect []packager.Change
	for _, c := range changes {
		if c.Indirect {
			indirect = append(indirect, c)
		} else {
			direct = append(direct, c)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s(%s): bump %s deps\n", typeOf(changes), instance.Scope(), instance.Packager)
	if len(direct) > 0 {
		b.WriteString("\n")
		writeChanges(&b, direct)
	}
	if len(indirect) > 0 {
		b.WriteString("\nIndirect:\n\n")
		writeChanges(&b, indirect)
	}
	return b.String()
}

// MajorMessage is the commit message for the update of one dependency to a
// newer major. It carries no breaking change marker: the dependency breaks,
// not what the repository ships.
func MajorMessage(instance packager.Instance, major packager.Major, changes []packager.Change) string {
	var direct, indirect []packager.Change
	for _, c := range changes {
		if c.Indirect {
			indirect = append(indirect, c)
		} else {
			direct = append(direct, c)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s(%s): bump %s to %s\n", typeOf(changes), instance.Scope(), major.Dependency, major.To)
	if len(direct) > 0 {
		b.WriteString("\n")
		writeChanges(&b, direct)
	}
	if len(indirect) > 0 {
		b.WriteString("\nIndirect:\n\n")
		writeChanges(&b, indirect)
	}
	return b.String()
}

func writeChanges(b *strings.Builder, changes []packager.Change) {
	for _, c := range changes {
		switch {
		case c.From == "":
			fmt.Fprintf(b, "- %s %s (added)\n", c.Name, c.To)
		case c.To == "":
			fmt.Fprintf(b, "- %s %s (removed)\n", c.Name, c.From)
		default:
			fmt.Fprintf(b, "- %s %s -> %s\n", c.Name, c.From, c.To)
		}
	}
}
