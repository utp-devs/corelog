package jobs

import (
	"context"
	"sort"
	"strings"
)

// NameSet is a set of job or rule names, usually read from a comma separated environment variable.
type NameSet map[string]bool

// ParseNames reads a comma separated list of names. Blanks are ignored, names are trimmed and lower-cased, so an
// empty value gives an empty set.
func ParseNames(raw string) NameSet {
	set := NameSet{}
	for _, part := range strings.Split(raw, ",") {
		if name := strings.ToLower(strings.TrimSpace(part)); name != "" {
			set[name] = true
		}
	}
	return set
}

// Has reports whether name is in the set. A nil set has no names.
func (s NameSet) Has(name string) bool { return s[name] }

// Sorted lists the names in alphabetical order, for logs.
func (s NameSet) Sorted() []string {
	out := make([]string, 0, len(s))
	for name := range s {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Rule is one named step of a job that runs several independent cleanups.
type Rule struct {
	Name string
	Run  func(ctx context.Context) error
}

// RunRules runs the rules in order and skips the ones whose name is in disabled. It stops at the first error,
// like a job with several steps always did, so the steps after a failed one do not run.
func RunRules(ctx context.Context, disabled NameSet, rules ...Rule) error {
	for _, rule := range rules {
		if disabled.Has(rule.Name) {
			continue
		}
		if err := rule.Run(ctx); err != nil {
			return err
		}
	}
	return nil
}
