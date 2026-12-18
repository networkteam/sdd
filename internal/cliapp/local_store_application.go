package cliapp

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/urfave/cli/v3"

	"github.com/networkteam/sdd/internal/repos"
	sdd "github.com/networkteam/sdd/pkg/application"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

// buildLocalStoreApplication composes the application over the local checkout
// for commands that need neither language models nor a search index.
func buildLocalStoreApplication(ctx context.Context, cmd *cli.Command) (*sdd.Application, sdd.ProjectID, sdd.RequestIdentity, error) {
	graphDir, err := resolveGraphDir(cmd)
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	sddDir, err := resolveSDDDir()
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	cfg, err := loadConfig()
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	if cfg == nil || cfg.DefaultBranch == "" {
		return nil, "", sdd.RequestIdentity{}, fmt.Errorf("default_branch is required in .sdd/config.yaml")
	}
	locations, err := repos.DefaultLocations()
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	storeLocations, err := resolveSessionLocations(sddDir, cfg, locations)
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	project := sessionStoreProject(cfg)
	graph, err := localadapter.NewFilesystemGraphStore(localadapter.FilesystemGraphStoreOptions{Project: project, GraphDir: graphDir})
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	sessions, err := localadapter.NewFilesystemSessionStore(storeLocations...)
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	blobs, err := localadapter.NewFilesystemStagedBlobStore(storeLocations...)
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	targets, err := localadapter.NewRepositoryTargets(project, filepath.Dir(sddDir), locations.ConfigPath)
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	registry, _, err := defaultRepos()
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	runner := pkgllm.RunnerFunc(func(context.Context, pkgllm.Request) (pkgllm.Result, error) {
		return pkgllm.Result{}, fmt.Errorf("this command does not execute language models")
	})
	options := sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: project, DisplayName: filepath.Base(filepath.Dir(sddDir))}, DefaultBranch: cfg.DefaultBranch,
		Graph:   localadapter.BranchReadStore{GraphStore: graph, Branches: targets, DefaultBranch: cfg.DefaultBranch},
		Targets: targets, Base: targets, Branches: targets, Dependencies: cfg.Dependencies, LLM: runner,
	}
	if cmd.String("graph-dir") != "" {
		// A checkout override must select the same directory for reads and writes.
		checkout := filepath.Dir(sddDir)
		rel, err := filepath.Rel(checkout, graphDir)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, "", sdd.RequestIdentity{}, fmt.Errorf("graph directory must be inside the checkout: %s", graphDir)
		}
		branch, err := targets.BaseBranch(ctx)
		if err != nil {
			return nil, "", sdd.RequestIdentity{}, err
		}
		git := localadapter.GitFinalizer{Checkout: checkout, GraphDir: rel, Branch: branch}
		selected, err := localadapter.NewFilesystemGraphStore(localadapter.FilesystemGraphStoreOptions{Project: project, GraphDir: graphDir, Branch: branch, PublicationGit: &git})
		if err != nil {
			return nil, "", sdd.RequestIdentity{}, err
		}
		options.Graph = selected
		options.Targets = sdd.FixedTargetAcquirer{Target: sdd.MutationTarget{Project: project, Branch: branch}, Graph: selected, Finalizers: []sdd.MutationFinalizer{git}}
	}
	runtime, err := sdd.NewProjectRuntime(options)
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	access := &localRuntimeAccess{project: project, participant: cfg.Participant, runtime: runtime, dependencies: localDependencies(registry, cfg, runner, nil)}
	application, err := sdd.NewApplication(sdd.ApplicationOptions{Access: access, Sessions: sessions, StagedBlobs: blobs})
	if err != nil {
		return nil, "", sdd.RequestIdentity{}, err
	}
	identity := sdd.RequestIdentity{Subject: "local"}
	return application, project, identity, nil
}
