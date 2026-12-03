package main

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// TestDryRunSeededRulesets validates the dry-run parse/filter pipeline against
// the real tackle2-seed rulesets when present. Skipped otherwise (e.g. CI).
func TestDryRunSeededRulesets(t *testing.T) {
	root := os.Getenv("SEED_RULESETS")
	if root == "" {
		root = "../tackle2-hub/.run/seed-main/resources/rulesets"
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Skipf("seed rulesets not available at %s: %v", root, err)
	}
	dirs := []string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		_ = filepath.WalkDir(filepath.Join(root, e.Name()), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && filepath.Base(path) == filepath.Base(filepath.Join(root, e.Name())) {
				return nil // visit children
			}
			if d.Name() == "ruleset.yaml" {
				dirs = append(dirs, filepath.Dir(path))
			}
			return nil
		})
	}
	sort.Strings(dirs)
	dirs = uniqueStrings(dirs)
	if len(dirs) == 0 {
		t.Skipf("no seed rulesets found under %s", root)
	}

	parseFailures := []string{}
	for _, dir := range dirs {
		_, err := loadRules(DryRunSource{Dir: dir, Source: "ruleset"}, "konveyor.io/target=quarkus")
		if err != nil {
			parseFailures = append(parseFailures, dir+": "+err.Error())
		}
	}
	for _, f := range parseFailures {
		t.Logf("parse failure: %s", f)
	}
	if len(parseFailures) > 0 {
		t.Fatalf("%d seeded rulesets failed to parse with selector", len(parseFailures))
	}
}

func uniqueStrings(in []string) []string {
	out := []string{}
	var prev string
	for i, s := range in {
		if i > 0 && s == prev {
			continue
		}
		out = append(out, s)
		prev = s
	}
	return out
}

// TestDryRunSeedSelectorSweep checks how many seed rules survive for each selector we care about.
func TestDryRunSeedSelectorSweep(t *testing.T) {
	root := os.Getenv("SEED_RULESETS")
	if root == "" {
		root = "../tackle2-hub/.run/seed-main/resources/rulesets"
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Skipf("seed rulesets not available at %s: %v", root, err)
	}
	dirs := []string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		_ = filepath.WalkDir(filepath.Join(root, e.Name()), func(path string, d os.DirEntry, err error) error {
			if err == nil && d.Name() == "ruleset.yaml" {
				dirs = append(dirs, filepath.Dir(path))
			}
			return nil
		})
	}
	selectors := []string{
		"konveyor.io/target=quarkus",
		"konveyor.io/target=cloud-readiness",
		"konveyor.io/target=discovery",
		"konveyor.io/target=eap8",
		"konveyor.io/target=openjdk17",
	}
	for _, sel := range selectors {
		rulesetsKept, rulesKept, rulesetsDropped := 0, 0, 0
		for _, dir := range dirs {
			set, err := loadRules(DryRunSource{Dir: dir, Source: "ruleset"}, sel)
			if err != nil {
				t.Logf("parse error in %s: %v", dir, err)
				continue
			}
			if len(set.Rules) == 0 {
				rulesetsDropped++
				continue
			}
			rulesetsKept++
			rulesKept += len(set.Rules)
		}
		t.Logf("selector=%q rulesets=%d kept=%d rules=%d", sel, len(dirs), rulesetsKept, rulesKept)
	}
}
