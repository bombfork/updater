package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bombfork/updater/internal/rolling"
)

// result is one instance in the "results" step output.
type result struct {
	Scope   string `json:"scope"`
	Action  string `json:"action"`
	Changes int    `json:"changes"`
	// Major is the dependency and the major it moves to, for a major update.
	Major string `json:"major,omitempty"`
	// Number and URL are those of the pull request, when there is one.
	Number int    `json:"number,omitempty"`
	URL    string `json:"url,omitempty"`
}

// stepOutputs formats the outputs of a run for GITHUB_OUTPUT:
//
//   - opened: the URLs of the pull requests opened by this run, one per line,
//   - pull-requests: the URLs of all the pull requests left open, one per line,
//   - results: every instance as a JSON array.
func stepOutputs(outcomes []rolling.InstanceOutcome) (string, error) {
	var opened, open []string
	results := make([]result, 0, len(outcomes))
	for _, o := range outcomes {
		r := result{
			Scope:   o.Instance.Scope(),
			Action:  string(o.Action),
			Changes: len(o.Changes),
			Number:  o.Number,
			URL:     o.URL,
		}
		if o.Major != nil {
			r.Major = o.Major.Dependency + "@" + o.Major.To
		}
		results = append(results, r)
		if o.URL == "" || o.Action == rolling.Closed {
			continue
		}
		open = append(open, o.URL)
		if o.Action == rolling.Created {
			opened = append(opened, o.URL)
		}
	}
	encoded, err := json.Marshal(results)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	writeOutput(&b, "opened", strings.Join(opened, "\n"))
	writeOutput(&b, "pull-requests", strings.Join(open, "\n"))
	writeOutput(&b, "results", string(encoded))
	return b.String(), nil
}

// outputDelimiter ends a value in GITHUB_OUTPUT. It only has to be absent
// from the values, which are URLs and JSON.
const outputDelimiter = "__UPDATER_OUTPUT_END__"

// writeOutput uses the delimiter form, the one that accepts several lines.
func writeOutput(b *strings.Builder, name, value string) {
	fmt.Fprintf(b, "%s<<%s\n", name, outputDelimiter)
	if value != "" {
		b.WriteString(value + "\n")
	}
	b.WriteString(outputDelimiter + "\n")
}
