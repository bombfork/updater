// Package config reads and writes the configuration of updater in a
// repository.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Path is where the configuration lives, relative to the repository root.
const Path = ".github/updater.yaml"

// Config is the content of the configuration file.
type Config struct {
	// Instances holds the packager instances updater manages, by scope:
	// "go", "go/tools", "mise".
	Instances map[string]Instance `yaml:"instances"`
}

// Instance is the configuration of one packager instance.
type Instance struct {
	// Disabled makes updater leave the instance alone.
	Disabled bool `yaml:"disabled,omitempty"`
	// Pin lists dependencies that are never updated.
	Pin []string `yaml:"pin,omitempty"`
	// NoMajor lists dependencies for which no major update is proposed.
	NoMajor []string `yaml:"no_major,omitempty"`
	// PostUpdate replaces the command the packager runs after an update. It
	// is run by a shell in the directory of the instance.
	PostUpdate string `yaml:"post_update,omitempty"`
	// MinimumAge is how long a version must have been released before
	// updater moves to it. Zero means no delay.
	MinimumAge Age `yaml:"minimum_age,omitempty"`
	// NoMinimumAge lists the dependencies MinimumAge does not apply to, as
	// patterns in the syntax of path.Match.
	NoMinimumAge []string `yaml:"no_minimum_age,omitempty"`
}

// Age is a duration written as a number of days or hours: "1d", "36h".
type Age time.Duration

var ageRe = regexp.MustCompile(`^([0-9]+)([dh])$`)

// UnmarshalYAML implements yaml.Unmarshaler.
func (a *Age) UnmarshalYAML(node *yaml.Node) error {
	m := ageRe.FindStringSubmatch(node.Value)
	if node.Kind != yaml.ScalarNode || m == nil {
		return fmt.Errorf("line %d: %q is not an age such as \"1d\" or \"36h\"", node.Line, node.Value)
	}
	count, err := strconv.Atoi(m[1])
	if err != nil {
		return fmt.Errorf("line %d: %q is not an age: %w", node.Line, node.Value, err)
	}
	unit := time.Hour
	if m[2] == "d" {
		unit = 24 * time.Hour
	}
	*a = Age(time.Duration(count) * unit)
	return nil
}

// Read returns the content of the configuration file of the repository at
// root, or nil when it has none.
func Read(root string) ([]byte, error) {
	// The path is the repository root joined with a fixed name.
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(Path))) //nolint:gosec
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return content, err
}

// Load reads the configuration of the repository at root. It returns nil
// when the repository has no configuration file.
func Load(root string) (*Config, error) {
	content, err := Read(root)
	if content == nil || err != nil {
		return nil, err
	}
	return Parse(content)
}

// Parse reads a configuration. Keys it does not know are errors: a typo in
// "disabled" or "pin" must not silently let updater go ahead.
func Parse(content []byte) (*Config, error) {
	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	for scope, instance := range cfg.Instances {
		if scope == "" || strings.ContainsAny(scope, " \t") || strings.HasPrefix(scope, "/") || strings.HasSuffix(scope, "/") {
			return nil, fmt.Errorf("%s: %q is not an instance scope such as \"go\" or \"go/tools\"", Path, scope)
		}
		for _, pattern := range instance.NoMinimumAge {
			if _, err := path.Match(pattern, ""); err != nil {
				return nil, fmt.Errorf("%s: %s: no_minimum_age: %q is not a valid pattern", Path, scope, pattern)
			}
		}
	}
	return &cfg, nil
}

// Status tells how updater treats an instance.
type Status int

const (
	// Managed: updater updates the instance.
	Managed Status = iota
	// Disabled: the configuration says to leave it alone.
	Disabled
	// Unknown: the configuration does not list it. updater leaves it alone
	// and proposes to add it.
	Unknown
)

// For returns the configuration of the instance with the given scope and how
// updater treats it. Without configuration every instance is managed.
func (c *Config) For(scope string) (Instance, Status) {
	if c == nil {
		return Instance{}, Managed
	}
	instance, listed := c.Instances[scope]
	switch {
	case !listed:
		return Instance{}, Unknown
	case instance.Disabled:
		return instance, Disabled
	default:
		return instance, Managed
	}
}

const header = `# Configuration of updater: https://github.com/bombfork/updater
#
# updater keeps the instances listed here up to date. An instance it detects
# that is not listed is left alone until it is added.
#
# Per instance:
#   disabled: true          leave the instance alone
#   pin: [name, ...]        dependencies that are never updated
#   no_major: [name, ...]   dependencies for which no major update is proposed
#   post_update: command    replaces what the packager runs after an update
#   minimum_age: 1d         only move to versions released at least that long
#                           ago, in days (d) or hours (h); for now on actions
#                           instances only
#   no_minimum_age: [pattern, ...]
#                           dependencies updated without that delay: a name,
#                           or a pattern such as owner/*
`

// Generate returns a configuration file that manages the given instances.
func Generate(scopes []string) ([]byte, error) {
	return Add([]byte(header+"instances: {}\n"), scopes)
}

// Add returns content with the given instances added, each with an empty
// configuration. Comments and the instances already there are kept.
func Add(content []byte, scopes []string) ([]byte, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected a mapping at the top", Path)
	}
	root := document.Content[0]
	// A mapping written "{}" would keep that form once it has entries.
	root.Style = 0

	var instances *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "instances" {
			instances = root.Content[i+1]
		}
	}
	if instances == nil {
		instances = &yaml.Node{Kind: yaml.MappingNode}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "instances"}, instances)
	}
	// "instances:" with nothing after it is a null scalar.
	if instances.Kind != yaml.MappingNode {
		if instances.Kind != yaml.ScalarNode || instances.Tag != "!!null" {
			return nil, fmt.Errorf("%s: instances must be a mapping", Path)
		}
		instances.Kind, instances.Tag, instances.Value = yaml.MappingNode, "", ""
	}

	// Same for the instances mapping.
	instances.Style = 0

	listed := map[string]bool{}
	for i := 0; i+1 < len(instances.Content); i += 2 {
		listed[instances.Content[i].Value] = true
	}
	sorted := append([]string(nil), scopes...)
	sort.Strings(sorted)
	for _, scope := range sorted {
		if listed[scope] {
			continue
		}
		listed[scope] = true
		instances.Content = append(instances.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: scope},
			&yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle},
		)
	}

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
