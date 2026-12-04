package main

import (
	"os"
	"path"
	"testing"

	"gopkg.in/yaml.v3"
)

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func loadDryRun(t *testing.T, dirs []string, included, excluded []string) DryRunReport {
	t.Helper()
	r := RuleSelector{Included: included, Excluded: excluded}
	selectorExpr := r.String()
	seen := map[string]bool{}
	var uniq []string
	for _, d := range dirs {
		if !seen[d] {
			seen[d] = true
			uniq = append(uniq, d)
		}
	}
	rpt := DryRunReport{
		Profile:  DryRunProfile{ID: 1, Name: "p"},
		Labels:   DryRunLabels{Included: included, Excluded: excluded},
		Selector: selectorExpr,
	}
	for _, dir := range uniq {
		set, err := loadRules(DryRunSource{Dir: dir, Source: "test"}, selectorExpr)
		if err != nil {
			t.Fatalf("loadRules(%s): %v", dir, err)
		}
		if len(set.Rules) == 0 {
			continue
		}
		rpt.RuleSets = append(rpt.RuleSets, set)
	}
	return rpt
}

func containsRule(rpt DryRunReport, id string) bool {
	for _, s := range rpt.RuleSets {
		for _, r := range s.Rules {
			if r.RuleID == id {
				return true
			}
		}
	}
	return false
}

func TestDryRunExpandsTargetLikeInclude(t *testing.T) {
	root := t.TempDir()
	rs := path.Join(root, "ruleset.yaml")
	writeFile(t, rs, "name: test\nlabels:\n  - konveyor.io/include=always\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - guava\n  message: boom\n  when:\n    builtin.file:\n      pattern: \"*.go\"\n")

	rpt := loadDryRun(t, []string{root}, []string{"guava"}, nil)
	if !containsRule(rpt, "r1") {
		b, _ := yaml.Marshal(rpt)
		t.Fatalf("rule missing:\n%s", b)
	}
}

func TestDryRunExcludedDrops(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - guava\n  message: boom\n  when:\n    builtin.file:\n      pattern: \"*.go\"\n")

	rpt := loadDryRun(t, []string{root}, []string{"guava"}, []string{"guava"})
	if containsRule(rpt, "r1") {
		t.Fatalf("rule should be excluded")
	}
}

func TestDryRunIncludeAlwaysBypassesSelector(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\nlabels:\n  - konveyor.io/include=always\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - guava\n  message: boom\n  when:\n    builtin.file:\n      pattern: \"*.go\"\n")

	rpt := loadDryRun(t, []string{root}, []string{"unrelated"}, nil)
	if !containsRule(rpt, "r1") {
		t.Fatalf("include=always rule should survive unrelated include selector")
	}
}

func TestDryRunSourceTargetGrouping(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: src\n  description: x\n  labels:\n    - konveyor.io/source=java\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.java\"\n- ruleID: tgt\n  description: x\n  labels:\n    - konveyor.io/target=quarkus\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.java\"\n")

	// Only a source include: source clause group is OR (no target group; target absent), so src passes, tgt does not.
	rpt := loadDryRun(t, []string{root}, []string{"konveyor.io/source=java"}, nil)
	if !containsRule(rpt, "src") {
		t.Fatalf("source rule should be kept")
	}

	// Source and target combine as AND groups in the selector: a rule matching neither group is excluded.
	rpt = loadDryRun(t, []string{root}, []string{"konveyor.io/source=java", "konveyor.io/target=quarkus"}, nil)
	if containsRule(rpt, "src") || containsRule(rpt, "tgt") {
		b, _ := yaml.Marshal(rpt)
		t.Fatalf("expected both rules to fail the AND-grouped selector:\n%s", b)
	}
	rpt = loadDryRun(t, []string{root}, []string{"konveyor.io/source=java", "konveyor.io/target=other"}, nil)
	if containsRule(rpt, "tgt") {
		t.Fatalf("tgt should be excluded by wrong target selection version/name")
	}
}

func TestDryRunVersionRangeMatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: x\n  labels:\n    - konveyor.io/target=eap7+\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n")
	rpt := loadDryRun(t, []string{root}, []string{"konveyor.io/target=eap8"}, nil)
	if !containsRule(rpt, "r1") {
		t.Fatalf("eap8 should match eap7+")
	}
	rpt = loadDryRun(t, []string{root}, []string{"konveyor.io/target=eap6"}, nil)
	if containsRule(rpt, "r1") {
		t.Fatalf("eap6 should not match eap7+")
	}
}

func TestDryRunRuleSetWithRulesetLevelLabels(t *testing.T) {
	root := t.TempDir()
	// ruleset.yaml supplies labels to its rules via parser (ruleset labels apply to rules).
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\nlabels:\n  - konveyor.io/target=quarkus\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - jakarta\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n")

	// Target label only exists at ruleset level: still selects/fires.
	rpt := loadDryRun(t, []string{root}, []string{"konveyor.io/target=quarkus"}, nil)
	if !containsRule(rpt, "r1") {
		b, _ := yaml.Marshal(rpt)
		t.Fatalf("ruleset-level target label should be enough:\n%s", b)
	}
	// Bad target value excludes.
	rpt = loadDryRun(t, []string{root}, []string{"konveyor.io/target=eap8"}, nil)
	if containsRule(rpt, "r1") {
		t.Fatalf("ruleset-level target mismatch should exclude")
	}
}

func TestDryRunRuleSetDropWhenNoRulesSurvive(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - guava\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n- ruleID: r2\n  description: bob\n  labels:\n    - guava\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n")
	rpt := loadDryRun(t, []string{root}, []string{"unrelated"}, nil)
	if len(rpt.RuleSets) != 0 {
		t.Fatalf("no rulesets should survive selector, got %d", len(rpt.RuleSets))
	}
}

func TestDryRunCustomRepoLayout(t *testing.T) {
	// Repository-backed rules are laid out as <repo root>/<path>; loadRules sees the resolved path.
	repo := t.TempDir()
	rulesDir := path.Join(repo, "stable/java/quarkus")
	writeFile(t, path.Join(rulesDir, "ruleset.yaml"), "name: repo-test\n")
	writeFile(t, path.Join(rulesDir, "rules.yaml"), "- ruleID: repo1\n  description: bob\n  labels:\n    - guava\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n")
	rpt := loadDryRun(t, []string{rulesDir}, []string{"guava"}, nil)
	if !containsRule(rpt, "repo1") {
		t.Fatalf("repo-scoped rule with guava label should be included")
	}
	if rpt.RuleSets[0].Name != "repo-test" {
		t.Fatalf("ruleset name should come from ruleset.yaml, got %q", rpt.RuleSets[0].Name)
	}
}

func TestDryRunEmptySelectorSelectedRulesetWithOnlyNonMatchingRulesDrops(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - guava\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n- ruleID: r2\n  description: bob\n  labels:\n    - guava\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n")
	rpt := loadDryRun(t, []string{root}, []string{"unrelated"}, nil)
	if len(rpt.RuleSets) != 0 {
		t.Fatalf("expected zero rulesets, got %d", len(rpt.RuleSets))
	}
}

func TestDryRunMissingWhenDropsRule(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: broken\n  description: bob\n  labels:\n    - guava\n  message: m\n")
	// loadRules should propagate parse errors; a rule with no `when` is invalid per analyzer-lsp.
	_, err := loadRules(DryRunSource{Dir: root, Source: "test"}, "guava")
	if err == nil {
		t.Fatalf("expected parse error for rule without `when`")
	}
}

func TestDryRunSeededQuarkusNamespace(t *testing.T) {
	// Fixture mirrors a real seeded ruleset (java/quarkus/200-ee-to-quarkus.windup.yaml).
	src, err := os.ReadFile("../../tackle2-hub/.run/seed-main/resources/rulesets/java/quarkus/200-ee-to-quarkus.windup.yaml")
	if err != nil {
		t.Skipf("seed ruleset not available: %v", err)
	}
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: quarkus/springboot\n")
	writeFile(t, path.Join(root, "200-ee-to-quarkus.windup.yaml"), string(src))

	rpt := loadDryRun(t, []string{root}, []string{"konveyor.io/target=quarkus"}, nil)
	if !containsRule(rpt, "ee-to-quarkus-00000") {
		b, _ := yaml.Marshal(rpt)
		t.Fatalf("expected seeded quarkus rule kept:\n%s", b)
	}
	rpt = loadDryRun(t, []string{root}, []string{"konveyor.io/target=eap8"}, nil)
	if containsRule(rpt, "ee-to-quarkus-00000") {
		t.Fatalf("quarkus target must not survive eap8 selector")
	}
}

func TestDryRunSeededSourceTargetAndClause(t *testing.T) {
	root := t.TempDir()
	writeFile(t, path.Join(root, "ruleset.yaml"), "name: test\n")
	writeFile(t, path.Join(root, "rules.yaml"), "- ruleID: r1\n  description: bob\n  labels:\n    - konveyor.io/source=java\n    - konveyor.io/target=quarkus\n  message: m\n  when:\n    builtin.file:\n      pattern: \"*.xml\"\n")
	// source && target grouping; both included, like a real target selection + discovery mode.
	rpt := loadDryRun(t, []string{root}, []string{"konveyor.io/source=java", "konveyor.io/target=quarkus"}, nil)
	if !containsRule(rpt, "r1") {
		b, _ := yaml.Marshal(rpt)
		t.Fatalf("expected r1 kept:\n%s", b)
	}
}
