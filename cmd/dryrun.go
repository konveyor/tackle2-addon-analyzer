package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-logr/logr"
	"go.lsp.dev/uri"
	"gopkg.in/yaml.v2"

	liberr "github.com/jortel/go-utils/error"
	"github.com/konveyor/analyzer-lsp/engine"
	"github.com/konveyor/analyzer-lsp/engine/labels"
	"github.com/konveyor/analyzer-lsp/parser"
	"github.com/konveyor/analyzer-lsp/provider"
	"github.com/konveyor/tackle2-hub/shared/api"
)

// DryRunRule is one effective rule in the dump.
type DryRunRule struct {
	RuleSet string   `yaml:"ruleset" json:"ruleset"`
	Dir     string   `yaml:"dir" json:"dir"`
	RuleID  string   `yaml:"ruleID" json:"ruleID"`
	Name    string   `yaml:"name,omitempty" json:"name,omitempty"`
	Message string   `yaml:"message,omitempty" json:"message,omitempty"`
	Labels  []string `yaml:"labels,omitempty" json:"labels,omitempty"`
}

// DryRunRuleSet is a source directory and the rules that survived selection.
type DryRunRuleSet struct {
	Dir    string       `yaml:"dir" json:"dir"`
	Name   string       `yaml:"name" json:"name"`
	Source string       `yaml:"source" json:"source"`
	Labels []string     `yaml:"labels,omitempty" json:"labels,omitempty"`
	Rules  []DryRunRule `yaml:"rules" json:"rules"`
}

// DryRunSource classifies a rules directory by origin.
type DryRunSource struct {
	Dir    string
	Source string
}

// DryRunReport is the effective-rules dump for a profile.
type DryRunReport struct {
	Profile  DryRunProfile   `yaml:"profile" json:"profile"`
	Labels   DryRunLabels    `yaml:"labels" json:"labels"`
	Selector string          `yaml:"selector" json:"selector"`
	RuleSets []DryRunRuleSet `yaml:"rulesets" json:"rulesets"`
	Skipped  []DryRunSkipped `yaml:"skipped,omitempty" json:"skipped,omitempty"`
}

// DryRunSkipped records a ruleset that was fetched but produced no runnable rules.
type DryRunSkipped struct {
	Dir    string `yaml:"dir" json:"dir"`
	Name   string `yaml:"name" json:"name"`
	Reason string `yaml:"reason" json:"reason"`
}

// DryRunProfile is the profile id/name being dried-run.
type DryRunProfile struct {
	ID   uint   `yaml:"id" json:"id"`
	Name string `yaml:"name" json:"name"`
}

// DryRunLabels lists the include/exclude labels used for selection.
type DryRunLabels struct {
	Included []string `yaml:"included,omitempty" json:"included,omitempty"`
	Excluded []string `yaml:"excluded,omitempty" json:"excluded,omitempty"`
}

// capabilityProviderClient satisfies the parser API with a static capability list.
type capabilityProviderClient struct {
	caps []provider.Capability
}

func (p capabilityProviderClient) Capabilities() []provider.Capability { return p.caps }
func (p capabilityProviderClient) ProviderInit(ctx context.Context, configs []provider.InitConfig) ([]provider.InitConfig, error) {
	return configs, nil
}
func (p capabilityProviderClient) Init(ctx context.Context, log logr.Logger, cfg provider.InitConfig) (provider.ServiceClient, provider.InitConfig, error) {
	return nil, cfg, nil
}
func (p capabilityProviderClient) Prepare(ctx context.Context, conditionsByCap []provider.ConditionsByCap) error {
	return nil
}
func (p capabilityProviderClient) Evaluate(ctx context.Context, capability string, conditionInfo []byte) (provider.ProviderEvaluateResponse, error) {
	return provider.ProviderEvaluateResponse{}, nil
}
func (p capabilityProviderClient) Stop() {}
func (p capabilityProviderClient) GetDependencies(ctx context.Context) (map[uri.URI][]*provider.Dep, error) {
	return nil, nil
}
func (p capabilityProviderClient) GetDependenciesDAG(ctx context.Context) (map[uri.URI][]provider.DepDAGItem, error) {
	return nil, nil
}
func (p capabilityProviderClient) NotifyFileChanges(ctx context.Context, changes ...provider.FileChange) error {
	return nil
}

// fakeProviders returns a static all-providers-attached capability map.
func fakeProviders() map[string]provider.InternalProviderClient {
	out := map[string]provider.InternalProviderClient{}
	for name, caps := range knownProviders {
		pc := make([]provider.Capability, 0, len(caps))
		for _, capability := range caps {
			pc = append(pc, provider.Capability{Name: capability})
		}
		out[name] = capabilityProviderClient{caps: pc}
	}
	return out
}

// reportEffectiveRules writes effective-rules.yaml and records it on the task report.
func reportEffectiveRules(d *Data) (err error) {
	addon.Activity("[DRYRUN] computing effective rules")

	p := &api.AnalysisProfile{}
	if d.Profile.ID == 0 {
		err = fmt.Errorf("profile is required")
		return
	}
	p, err = addon.AnalysisProfile.Get(d.Profile.ID)
	if err != nil {
		return liberr.Wrap(err)
	}

	r := RuleSelector{
		Included: slices.Clone(d.Rules.Labels.Included),
		Excluded: slices.Clone(d.Rules.Labels.Excluded),
	}
	selectorExpr := r.String()
	addon.Activity("[DRYRUN] selector: %s", selectorExpr)

	// Build the set of rule directories the real analysis would load,
	// tagged by origin: git clones, uploaded buckets, or hub DB rulesets.
	// d.Rules.repositories is the authoritative repo list; hub DB ruleset
	// dirs appear only in d.Rules.rules.
	repoDirs := map[string]bool{}
	for _, dir := range d.Rules.repositories {
		repoDirs[dir] = true
	}
	dirs := []DryRunSource{}
	for _, dir := range d.Rules.rules {
		source := "ruleset"
		if repoDirs[dir] || strings.HasPrefix(filepath.ToSlash(dir), filepath.ToSlash(RuleDir)+"/repository") {
			source = "repository"
		} else if strings.HasPrefix(filepath.ToSlash(dir), filepath.ToSlash(path.Join(RuleDir, "files"))) {
			source = "files"
		}
		dirs = append(dirs, DryRunSource{Dir: dir, Source: source})
	}
	rpt := DryRunReport{
		Profile:  DryRunProfile{ID: p.ID, Name: p.Name},
		Labels:   DryRunLabels{Included: slices.Clone(d.Rules.Labels.Included), Excluded: slices.Clone(d.Rules.Labels.Excluded)},
		Selector: selectorExpr,
	}
	seen := map[string]bool{}
	for _, src := range dirs {
		if seen[src.Dir] {
			continue
		}
		seen[src.Dir] = true
		set, err := loadRules(src, selectorExpr)
		if err != nil {
			addon.Activity("[DRYRUN] skipping %s: %v", src.Dir, err)
			rpt.Skipped = append(rpt.Skipped, DryRunSkipped{Dir: src.Dir, Name: filepath.Base(filepath.Dir(src.Dir)), Reason: err.Error()})
			continue
		}
		if len(set.Rules) == 0 {
			addon.Activity("[DRYRUN] no runnable rules in %s after selection", src.Dir)
			rpt.Skipped = append(rpt.Skipped, DryRunSkipped{Dir: src.Dir, Name: set.Name, Reason: "no rules matched selector or providers"})
			continue
		}
		rpt.RuleSets = append(rpt.RuleSets, set)
	}

	pathOut := path.Join(Dir, "effective-rules.yaml")
	b, err := yaml.Marshal(rpt)
	if err != nil {
		return liberr.Wrap(err)
	}
	if err = os.WriteFile(pathOut, b, 0o600); err != nil {
		return liberr.Wrap(err)
	}

	f, err := addon.File.Post(pathOut)
	if err != nil {
		return liberr.Wrap(err)
	}
	addon.Attach(f)

	total := 0
	for _, set := range rpt.RuleSets {
		total += len(set.Rules)
	}
	addon.Result(api.Map{
		"profile": map[string]any{
			"id":   p.ID,
			"name": p.Name,
		},
		"selector": selectorExpr,
		"labels": map[string]any{
			"included": d.Rules.Labels.Included,
			"excluded": d.Rules.Labels.Excluded,
		},
		"rulesetCount": len(rpt.RuleSets),
		"ruleCount":    total,
	})
	addon.Activity("[DRYRUN] %d effective rule(s) in %d ruleset(s); attached %s", total, len(rpt.RuleSets), pathOut)
	return
}

// loadRules parses one rules directory and returns rules that survive the analyzer selector.
func loadRules(src DryRunSource, selectorExpr string) (out DryRunRuleSet, err error) {
	dir := src.Dir
	out.Dir = dir
	out.Source = src.Source
	out.Name = filepath.Base(filepath.Dir(dir))
	rp := parser.RuleParser{
		ProviderNameToClient: fakeProviders(),
		Log:                  logr.Discard(),
	}
	if selectorExpr != "" {
		rp.Selector, err = labels.NewLabelSelector[*engine.RuleMeta](selectorExpr, nil)
		if err != nil {
			err = liberr.Wrap(err)
			return
		}
	}
	ruleSets, _, _, err := rp.LoadRules(dir)
	if err != nil {
		return out, err
	}
	for _, rs := range ruleSets {
		out.Labels = rs.Labels
		for _, rule := range rs.Rules {
			msg := ""
			if rule.Perform.Message.Text != nil {
				msg = *rule.Perform.Message.Text
			}
			out.Rules = append(out.Rules, DryRunRule{
				RuleSet: rs.Name,
				Dir:     dir,
				RuleID:  rule.RuleID,
				Labels:  addLabels(rule.Labels, rs.Labels),
				Message: msg,
			})
		}
	}
	if len(ruleSets) == 1 {
		out.Name = ruleSets[0].Name
	}
	return out, nil
}

func addLabels(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range a {
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	for _, l := range b {
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}
