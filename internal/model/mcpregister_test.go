package model_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestMergeClaudeMCPJSON_FreshWritesSDDServerWithAlwaysLoad(t *testing.T) {
	out, changed, err := model.MergeClaudeMCPJSON(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("fresh .mcp.json should report changed")
	}
	var root struct {
		MCPServers map[string]struct {
			Type       string   `json:"type"`
			Command    string   `json:"command"`
			Args       []string `json:"args"`
			AlwaysLoad bool     `json:"alwaysLoad"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}
	sdd, ok := root.MCPServers["sdd"]
	if !ok {
		t.Fatalf("mcpServers.sdd missing:\n%s", out)
	}
	if sdd.Type != "stdio" || sdd.Command != "sdd" || len(sdd.Args) != 1 || sdd.Args[0] != "serve" {
		t.Errorf("unexpected sdd server shape: %+v", sdd)
	}
	if !sdd.AlwaysLoad {
		t.Error("sdd server should carry alwaysLoad:true to skip deferred-schema loading")
	}
}

func TestMergeClaudeMCPJSON_AddsToExistingPreservingOtherServers(t *testing.T) {
	existing := []byte(`{"mcpServers":{"other":{"command":"otherbin","args":["run"]}}}`)
	out, changed, err := model.MergeClaudeMCPJSON(existing)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("adding sdd to a file without it should report changed")
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	if _, ok := root.MCPServers["other"]; !ok {
		t.Errorf("existing 'other' server was dropped:\n%s", out)
	}
	if _, ok := root.MCPServers["sdd"]; !ok {
		t.Errorf("sdd server not added:\n%s", out)
	}
}

func TestMergeClaudeMCPJSON_ExistingSDDLeftUntouched(t *testing.T) {
	existing := []byte(`{"mcpServers":{"sdd":{"command":"custom-sdd","args":["serve","--flag"]}}}`)
	out, changed, err := model.MergeClaudeMCPJSON(existing)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an existing sdd entry must be left untouched (user owns it)")
	}
	if string(out) != string(existing) {
		t.Errorf("output should be byte-identical to input, got:\n%s", out)
	}
}

func TestMergeClaudeMCPJSON_MalformedServersErrors(t *testing.T) {
	if _, _, err := model.MergeClaudeMCPJSON([]byte(`{"mcpServers":"nope"}`)); err == nil {
		t.Fatal("expected an error when mcpServers is not an object")
	}
}

func TestMergeClaudeSettingsAllow_FreshAndAppendAndNoop(t *testing.T) {
	// Fresh file.
	out, changed, err := model.MergeClaudeSettingsAllow(nil)
	if err != nil || !changed {
		t.Fatalf("fresh settings should change: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(string(out), "mcp__sdd__*") {
		t.Errorf("fresh settings missing the allow glob:\n%s", out)
	}

	// Append to existing, preserving other keys and existing allow entries.
	existing := []byte(`{"permissions":{"allow":["Bash(sdd *)"]},"worktree":{"baseRef":"head"}}`)
	out, changed, err = model.MergeClaudeSettingsAllow(existing)
	if err != nil || !changed {
		t.Fatalf("append should change: changed=%v err=%v", changed, err)
	}
	var root struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
		Worktree map[string]any `json:"worktree"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	if root.Worktree["baseRef"] != "head" {
		t.Errorf("worktree key not preserved:\n%s", out)
	}
	if len(root.Permissions.Allow) != 2 || root.Permissions.Allow[0] != "Bash(sdd *)" || root.Permissions.Allow[1] != "mcp__sdd__*" {
		t.Errorf("allow list should append the glob after existing entries, got %v", root.Permissions.Allow)
	}

	// Already present → no change.
	_, changed, err = model.MergeClaudeSettingsAllow(out)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("a settings file already carrying the glob must not change")
	}
}

func TestMergeCodexConfigTOML_FreshForwardsSSHAuthSock(t *testing.T) {
	out, changed, err := model.MergeCodexConfigTOML(nil)
	if err != nil || !changed {
		t.Fatalf("fresh config.toml should change: changed=%v err=%v", changed, err)
	}
	s := string(out)
	for _, want := range []string{"[mcp_servers.sdd]", `command = "sdd"`, `args = ["serve"]`, `env_vars = ["SSH_AUTH_SOCK"]`} {
		if !strings.Contains(s, want) {
			t.Errorf("fresh config.toml missing %q:\n%s", want, s)
		}
	}
}

func TestMergeCodexConfigTOML_AppendsPreservingExisting(t *testing.T) {
	existing := []byte("[mcp_servers.other]\ncommand = \"x\"\n")
	out, changed, err := model.MergeCodexConfigTOML(existing)
	if err != nil || !changed {
		t.Fatalf("append should change: changed=%v err=%v", changed, err)
	}
	s := string(out)
	if !strings.Contains(s, "[mcp_servers.other]") {
		t.Errorf("existing table dropped:\n%s", s)
	}
	if !strings.Contains(s, "[mcp_servers.sdd]") {
		t.Errorf("sdd table not appended:\n%s", s)
	}
	// A blank line must separate the appended block from prior content.
	if !strings.Contains(s, "command = \"x\"\n\n[mcp_servers.sdd]") {
		t.Errorf("appended block not separated by a blank line:\n%s", s)
	}
}

func TestMergeCodexConfigTOML_ExistingHeaderLeftUntouched(t *testing.T) {
	existing := []byte("# my config\n[mcp_servers.sdd]\ncommand = \"custom\"\n")
	out, changed, err := model.MergeCodexConfigTOML(existing)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an existing [mcp_servers.sdd] table must be left untouched")
	}
	if string(out) != string(existing) {
		t.Errorf("output should be byte-identical to input, got:\n%s", out)
	}
}

func TestMergeAntigravityPluginJSON(t *testing.T) {
	out, changed, err := model.MergeAntigravityPluginJSON(nil)
	if err != nil || !changed {
		t.Fatalf("fresh plugin.json should change: changed=%v err=%v", changed, err)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if root["name"] != "sdd" || root["version"] != "1.0.0" {
		t.Errorf("unexpected plugin manifest: %v", root)
	}

	existing := []byte(`{"name":"sdd","description":"custom"}`)
	out2, changed, err := model.MergeAntigravityPluginJSON(existing)
	if err != nil {
		t.Fatal(err)
	}
	if changed || string(out2) != string(existing) {
		t.Errorf("existing plugin.json must stay verbatim, changed=%v out=%s", changed, out2)
	}

	if _, _, err := model.MergeAntigravityPluginJSON([]byte("{bad")); err == nil {
		t.Error("expected error on malformed plugin.json")
	}
	if _, _, err := model.MergeAntigravityPluginJSON([]byte("null")); err == nil {
		t.Error("expected error on null plugin.json root")
	}
}

func TestMergeAntigravityMCPJSON(t *testing.T) {
	out, changed, err := model.MergeAntigravityMCPJSON(nil)
	if err != nil || !changed {
		t.Fatalf("fresh mcp_config.json should change: changed=%v err=%v", changed, err)
	}
	var root struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	sdd, ok := root.MCPServers["sdd"]
	if !ok || sdd.Command != "sdd" || len(sdd.Args) != 1 || sdd.Args[0] != "serve" {
		t.Errorf("unexpected mcpServers.sdd: %+v", sdd)
	}

	// Preserves existing other servers.
	withOther := []byte(`{"mcpServers":{"other":{"command":"x"}}}`)
	out, changed, err = model.MergeAntigravityMCPJSON(withOther)
	if err != nil || !changed {
		t.Fatalf("merge into existing: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(string(out), `"other"`) || !strings.Contains(string(out), `"sdd"`) {
		t.Errorf("expected both other and sdd servers:\n%s", out)
	}

	// Leaves existing sdd server verbatim.
	custom := []byte(`{"mcpServers":{"sdd":{"command":"custom"}}}`)
	out, changed, err = model.MergeAntigravityMCPJSON(custom)
	if err != nil || changed || string(out) != string(custom) {
		t.Errorf("existing sdd server must stay untouched: changed=%v err=%v out=%s", changed, err, out)
	}
	if _, _, err := model.MergeAntigravityMCPJSON([]byte("null")); err == nil {
		t.Error("expected error on null mcp_config.json root")
	}
}

func TestMergeAntigravitySettingsAllow(t *testing.T) {
	existing := []byte(`{"permissions":{"allow":["mcp(sdd_sdd/info)"]},"trustedWorkspaces":["/repo"]}`)
	out, changed, err := model.MergeAntigravitySettingsAllow(existing)
	if err != nil || !changed {
		t.Fatalf("append should change: changed=%v err=%v", changed, err)
	}
	var root struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
		TrustedWorkspaces []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	if len(root.TrustedWorkspaces) != 1 || root.TrustedWorkspaces[0] != "/repo" {
		t.Errorf("trustedWorkspaces lost: %v", root.TrustedWorkspaces)
	}
	if len(root.Permissions.Allow) != 2 || root.Permissions.Allow[0] != "mcp(sdd_sdd/info)" || root.Permissions.Allow[1] != "mcp(sdd_sdd/*)" {
		t.Errorf("unexpected allow list: %v", root.Permissions.Allow)
	}

	// Idempotent on repeat.
	if _, changed, err := model.MergeAntigravitySettingsAllow(out); err != nil || changed {
		t.Errorf("repeat should be no-op: changed=%v err=%v", changed, err)
	}
	if _, _, err := model.MergeAntigravitySettingsAllow([]byte("null")); err == nil {
		t.Error("expected error on null settings.json root")
	}
}

func TestMCPRegistrationTargets_Antigravity(t *testing.T) {
	targets, err := model.MCPRegistrationTargets(model.AgentAntigravity, "/repo", "/home")
	if err != nil {
		t.Fatalf("MCPRegistrationTargets: %v", err)
	}
	wantPaths := []string{
		filepath.Join("/repo", ".agents", "plugins", "sdd", "plugin.json"),
		filepath.Join("/repo", ".agents", "plugins", "sdd", "mcp_config.json"),
		filepath.Join("/home", ".gemini", "antigravity-cli", "settings.json"),
	}
	if len(targets) != len(wantPaths) {
		t.Fatalf("len(targets) = %d, want %d", len(targets), len(wantPaths))
	}
	for i, want := range wantPaths {
		if targets[i].Path != want {
			t.Errorf("targets[%d].Path = %q, want %q", i, targets[i].Path, want)
		}
	}

	if _, err := model.MCPRegistrationTargets(model.AgentAntigravity, "/repo", ""); err == nil {
		t.Error("expected error when userHome is empty for antigravity")
	}
}
