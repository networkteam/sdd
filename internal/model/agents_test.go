package model_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestDescribeAgent_CoversKnownTargets(t *testing.T) {
	for _, target := range model.KnownAgentTargets {
		desc, err := model.DescribeAgent(target)
		if err != nil {
			t.Fatalf("DescribeAgent(%q): %v", target, err)
		}
		if desc.Target != target {
			t.Errorf("DescribeAgent(%q).Target = %q", target, desc.Target)
		}
		if len(desc.ProjectSkillSub) == 0 || len(desc.UserSkillSub) == 0 {
			t.Errorf("DescribeAgent(%q) missing skill subpaths: %+v", target, desc)
		}
	}
	if _, err := model.DescribeAgent("unknown"); err == nil {
		t.Error("DescribeAgent(unknown) should fail")
	}
}

func TestDeduplicateSkillTargets(t *testing.T) {
	// Project scope: codex and antigravity share .agents/skills, so only one
	// representative survives while claude keeps its distinct .claude/skills.
	proj, err := model.DeduplicateSkillTargets(
		[]model.AgentTarget{model.AgentClaude, model.AgentCodex, model.AgentAntigravity},
		model.ScopeProject, "/repo", "/home",
	)
	if err != nil {
		t.Fatalf("project dedupe: %v", err)
	}
	if want := []model.AgentTarget{model.AgentClaude, model.AgentCodex}; !slices.Equal(proj, want) {
		t.Errorf("project dedupe = %v, want %v", proj, want)
	}

	// User scope: codex (~/.agents/skills) and antigravity (~/.gemini/config/skills)
	// live in distinct directories, so all three survive.
	user, err := model.DeduplicateSkillTargets(
		[]model.AgentTarget{model.AgentClaude, model.AgentCodex, model.AgentAntigravity},
		model.ScopeUser, "/repo", "/home",
	)
	if err != nil {
		t.Fatalf("user dedupe: %v", err)
	}
	if want := []model.AgentTarget{model.AgentClaude, model.AgentCodex, model.AgentAntigravity}; !slices.Equal(user, want) {
		t.Errorf("user dedupe = %v, want %v", user, want)
	}
}

func TestDroppedSkillTargets_RespectsSharedProjectDir(t *testing.T) {
	all := []model.AgentTarget{model.AgentClaude, model.AgentCodex, model.AgentAntigravity}

	// Dropping codex while antigravity remains must not prune .agents/skills.
	got, err := model.DroppedSkillTargets(all, []model.AgentTarget{model.AgentClaude, model.AgentAntigravity}, model.ScopeProject, "/repo", "/home")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("dropping codex with antigravity active: got %v, want empty", got)
	}

	// Dropping antigravity while codex remains must not prune .agents/skills.
	got, err = model.DroppedSkillTargets(all, []model.AgentTarget{model.AgentClaude, model.AgentCodex}, model.ScopeProject, "/repo", "/home")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("dropping antigravity with codex active: got %v, want empty", got)
	}

	// Dropping both codex and antigravity prunes .agents/skills once.
	got, err = model.DroppedSkillTargets(all, []model.AgentTarget{model.AgentClaude}, model.ScopeProject, "/repo", "/home")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("dropping both shared targets: got %v, want 1 representative", got)
	}
	dir, err := model.SkillInstallDir(got[0], model.ScopeProject, "/repo", "/home")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/repo", ".agents", "skills"); dir != want {
		t.Errorf("pruned dir = %q, want %q", dir, want)
	}
}
