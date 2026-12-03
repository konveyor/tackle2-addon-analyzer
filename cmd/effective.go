package main

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/konveyor/tackle2-hub/shared/api"
)

// KonveyorIO namespace for labels.
const KonveyorIO = "konveyor.io"

// RuleSetMap is a map of labels mapped to ruleSets with those labels.
type RuleSetMap map[string][]api.RuleSet

// Label formatted labels.
// Formats:
// - name
// - name=value
// - namespace/name
// - namespace/name=value
type Label string

// Namespace returns the (optional) namespace.
func (r Label) Namespace() (ns string) {
	s := string(r)
	part := strings.Split(s, "/")
	if len(part) > 1 {
		ns = part[0]
	}
	return
}

// Name returns the name.
func (r Label) Name() (n string) {
	s := string(r)
	_, s = path.Split(s)
	n = strings.Split(s, "=")[0]
	return
}

// Value returns the (optional) value.
func (r Label) Value() (v string) {
	s := string(r)
	_, s = path.Split(s)
	part := strings.SplitN(s, "=", 2)
	if len(part) == 2 {
		v = part[1]
	}
	return
}

// Eq returns true when equal.
func (r Label) Eq(other Label) (matched bool) {
	matched = r.Namespace() == other.Namespace() &&
		r.Name() == other.Name() &&
		r.Value() == other.Value()
	return
}

// RuleSelector - Label-based rule selector.
type RuleSelector struct {
	Included []string
	Excluded []string
}

// String returns string representation.
func (r *RuleSelector) String() (selector string) {
	var other, sources, targets []string
	for _, s := range r.unique(r.Included) {
		label := Label(s)
		if label.Namespace() != KonveyorIO {
			other = append(other, s)
			continue
		}
		switch label.Name() {
		case "source":
			sources = append(sources, s)
		case "target":
			targets = append(targets, s)
		default:
			other = append(other, s)
		}
	}
	var ands []string
	ands = append(ands, r.join("||", sources...))
	ands = append(ands, r.join("||", targets...))
	selector = r.join("||", other...)
	selector = r.join("||", selector, r.join("&&", ands...))
	selector = r.join("&&", selector, r.notjoin("||", r.unique(r.Excluded)...))
	return
}

// join clauses.
func (r *RuleSelector) join(operator string, operands ...string) (joined string) {
	var packed []string
	for _, s := range operands {
		if len(s) > 0 {
			packed = append(packed, s)
		}
	}
	switch len(packed) {
	case 0:
	case 1:
		joined = strings.Join(packed, operator)
	default:
		joined = "(" + strings.Join(packed, operator) + ")"
	}
	return
}

// notjoin joins clauses and injects `!` prefix.
func (r *RuleSelector) notjoin(operator string, operands ...string) (joined string) {
	var packed []string
	for _, s := range operands {
		if len(s) > 0 {
			packed = append(packed, s)
		}
	}
	switch len(packed) {
	case 0:
	case 1:
		joined = "!" + strings.Join(packed, operator)
	default:
		joined = "!(" + strings.Join(packed, operator) + ")"
	}
	return
}

// unique returns unique strings.
func (r *RuleSelector) unique(in []string) (out []string) {
	mp := make(map[string]int)
	for _, s := range in {
		if _, found := mp[s]; !found {
			out = append(out, s)
			mp[s] = 0
		}
	}
	return
}

type ruleSetLabels api.RuleSet

func (r *ruleSetLabels) GetLabels() []string {
	m := map[string]bool{}
	for _, rule := range r.Rules {
		for _, l := range rule.Labels {
			m[l] = true
		}
	}
	return slices.Sorted(maps.Keys(m))
}

var knownProviders = map[string][]string{
	"builtin": {"file", "filecontent", "hasTags", "xml", "xmlPublicID", "json", "citations", "codeattribute", "filename", "legacydependencyrequired"},
	"java":    {"referenced", "dependency"},
	"go":      {"referenced", "dependency"},
	"python":  {"referenced"},
	"nodejs":  {"referenced"},
	"csharp":  {"referenced"},
	"yq":      {"k8sResourceMatched"},
}
