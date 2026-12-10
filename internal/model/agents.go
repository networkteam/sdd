package model

import (
	"fmt"
	"path/filepath"
	"strings"
)

// AgentTarget identifies an agent harness SDD renders skills and registers MCP
// servers for (20261210-161436-d-tac-a3m).
type AgentTarget string

const (
	AgentClaude      AgentTarget = "claude"
	AgentCodex       AgentTarget = "codex"
	AgentAntigravity AgentTarget = "antigravity"
)

// DefaultAgentTarget is the target used when nothing is specified.
const DefaultAgentTarget = AgentClaude

// DefaultSupportedAgents is the supported_agents value written on a fresh init
// when the operator makes no other selection.
var DefaultSupportedAgents = []AgentTarget{AgentClaude}

// KnownAgentTargets lists every target sdd can render, in the order the
// `sdd init` multi-select presents them.
var KnownAgentTargets = []AgentTarget{AgentClaude, AgentCodex, AgentAntigravity}

// SkillStampPlacement selects where RenderSkillFile writes sdd-version and
// sdd-content-hash in SKILL.md frontmatter.
type SkillStampPlacement string

const (
	// StampTopLevel places stamps at the top level of frontmatter (Claude Code).
	StampTopLevel SkillStampPlacement = "top-level"

	// StampMetadata nests stamps under metadata: to conform to the open Agent
	// Skills standard.
	StampMetadata SkillStampPlacement = "metadata"
)

// SkillRenderProfile names which template profile a target renders. Targets
// sharing a skill directory use the same profile so they render identical bytes.
type SkillRenderProfile string

const (
	SkillProfileClaude      SkillRenderProfile = "claude"
	SkillProfileAgentSkills SkillRenderProfile = "agent-skills"
)

// MCPRegBase identifies which root directory an MCP registration file lives under.
type MCPRegBase string

const (
	MCPRegRepo MCPRegBase = "repo"
	MCPRegHome MCPRegBase = "home"
)

// MCPRegArtifact declares one config file and its merge function for an agent.
type MCPRegArtifact struct {
	Base  MCPRegBase
	Sub   []string
	Merge func(existing []byte) (merged []byte, changed bool, err error)
}

// AgentDescriptor centralizes every artifact an agent target depends on:
// project and user skill directories, frontmatter stamp placement, skill render
// profile, and project-scope MCP registration files (20261210-161436-d-tac-a3m).
type AgentDescriptor struct {
	Target          AgentTarget
	ProjectSkillSub []string
	UserSkillSub    []string
	StampPlacement  SkillStampPlacement
	RenderProfile   SkillRenderProfile
	MCPArtifacts    []MCPRegArtifact
}

var agentDescriptors = []AgentDescriptor{
	{
		Target:          AgentClaude,
		ProjectSkillSub: []string{".claude", "skills"},
		UserSkillSub:    []string{".claude", "skills"},
		StampPlacement:  StampTopLevel,
		RenderProfile:   SkillProfileClaude,
		MCPArtifacts: []MCPRegArtifact{
			{Base: MCPRegRepo, Sub: []string{".mcp.json"}, Merge: MergeClaudeMCPJSON},
			{Base: MCPRegRepo, Sub: []string{".claude", "settings.json"}, Merge: MergeClaudeSettingsAllow},
		},
	},
	{
		Target:          AgentCodex,
		ProjectSkillSub: []string{".agents", "skills"},
		UserSkillSub:    []string{".agents", "skills"},
		StampPlacement:  StampMetadata,
		RenderProfile:   SkillProfileAgentSkills,
		MCPArtifacts: []MCPRegArtifact{
			{Base: MCPRegRepo, Sub: []string{".codex", "config.toml"}, Merge: MergeCodexConfigTOML},
		},
	},
	{
		Target:          AgentAntigravity,
		ProjectSkillSub: []string{".agents", "skills"},
		UserSkillSub:    []string{".gemini", "config", "skills"},
		StampPlacement:  StampMetadata,
		RenderProfile:   SkillProfileAgentSkills,
		MCPArtifacts: []MCPRegArtifact{
			{Base: MCPRegRepo, Sub: []string{".agents", "plugins", "sdd", "plugin.json"}, Merge: MergeAntigravityPluginJSON},
			{Base: MCPRegRepo, Sub: []string{".agents", "plugins", "sdd", "mcp_config.json"}, Merge: MergeAntigravityMCPJSON},
			{Base: MCPRegHome, Sub: []string{".gemini", "antigravity-cli", "settings.json"}, Merge: MergeAntigravitySettingsAllow},
		},
	},
}

// DescribeAgent returns the centralized artifact descriptor for target.
func DescribeAgent(target AgentTarget) (AgentDescriptor, error) {
	for _, d := range agentDescriptors {
		if d.Target == target {
			return d, nil
		}
	}
	return AgentDescriptor{}, fmt.Errorf("unsupported agent target: %q", target)
}

// ParseAgentTarget validates s against KnownAgentTargets, returning the typed
// value or an error naming the valid set.
func ParseAgentTarget(s string) (AgentTarget, error) {
	for _, t := range KnownAgentTargets {
		if string(t) == s {
			return t, nil
		}
	}
	names := make([]string, len(KnownAgentTargets))
	for i, t := range KnownAgentTargets {
		names[i] = string(t)
	}
	return "", fmt.Errorf("unknown agent target %q (known: %s)", s, strings.Join(names, ", "))
}

// SkillInstallDir returns the absolute directory where skills install for a
// given agent target and scope.
func SkillInstallDir(target AgentTarget, scope Scope, repoRoot, userHome string) (string, error) {
	desc, err := DescribeAgent(target)
	if err != nil {
		return "", err
	}

	switch scope {
	case ScopeUser:
		if userHome == "" {
			return "", fmt.Errorf("user home is required for user scope")
		}
		return filepath.Join(append([]string{userHome}, desc.UserSkillSub...)...), nil
	case ScopeProject:
		if repoRoot == "" {
			return "", fmt.Errorf("repo root is required for project scope")
		}
		return filepath.Join(append([]string{repoRoot}, desc.ProjectSkillSub...)...), nil
	default:
		return "", fmt.Errorf("unknown scope: %q", scope)
	}
}

// DeduplicateSkillTargets returns targets preserving order with at most one
// representative per resolved skill install directory. Targets sharing a
// directory use the same render profile, so installing or scanning orphans once
// avoids redundant writes.
func DeduplicateSkillTargets(targets []AgentTarget, scope Scope, repoRoot, userHome string) ([]AgentTarget, error) {
	seen := make(map[string]bool, len(targets))
	out := make([]AgentTarget, 0, len(targets))
	for _, t := range targets {
		dir, err := SkillInstallDir(t, scope, repoRoot, userHome)
		if err != nil {
			return nil, err
		}
		if seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, t)
	}
	return out, nil
}

// DroppedSkillTargets returns one representative per skill directory that was
// owned by recorded targets and is no longer needed by any target in effective.
// Shared directories still depended on by a remaining target are skipped.
func DroppedSkillTargets(recorded, effective []AgentTarget, scope Scope, repoRoot, userHome string) ([]AgentTarget, error) {
	keepDirs := make(map[string]bool, len(effective))
	for _, t := range effective {
		dir, err := SkillInstallDir(t, scope, repoRoot, userHome)
		if err != nil {
			return nil, err
		}
		keepDirs[dir] = true
	}

	seen := make(map[string]bool, len(recorded))
	var out []AgentTarget
	for _, t := range recorded {
		dir, err := SkillInstallDir(t, scope, repoRoot, userHome)
		if err != nil {
			return nil, err
		}
		if keepDirs[dir] || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, t)
	}
	return out, nil
}
