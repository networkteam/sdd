package cliapp

import (
	"context"
	"errors"
	"fmt"

	"github.com/networkteam/sdd/internal/cliout"
	"github.com/networkteam/sdd/internal/cliout/tui"
	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/git"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/query"
	"github.com/urfave/cli/v3"
)

func actorsCmd() *cli.Command {
	return &cli.Command{Name: "actors", Usage: "Manage actor attribution", Commands: []*cli.Command{
		{Name: "resolve", Usage: "Review and apply actor pins on existing entries", Action: withWriteGate(resolveActors)},
	}}
}

func resolveActors(ctx context.Context, cmd *cli.Command) error {
	if !cliout.IsTerminalReader(cmd.Reader) || !cliout.IsTerminalWriter(cmd.Writer) {
		return errors.New("actors resolve requires an interactive terminal")
	}
	dir, err := resolveGraphDir(cmd)
	if err != nil {
		return err
	}
	f, err := newReadFinder()
	if err != nil {
		return err
	}
	review, err := f.ActorPins(query.ActorPinsQuery{GraphDir: dir})
	if err != nil {
		return err
	}
	changes, err := tui.RunActorReview(cmd.Reader, cmd.Writer, review)
	if errors.Is(err, tui.ErrPromptCancelled) {
		fmt.Fprintln(cmd.Writer, "No changes made.")
		return nil
	}
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Fprintln(cmd.Writer, "No actor fields to resolve.")
		return nil
	}
	h := handlers.New(handlers.Options{GraphDir: dir, Reader: f, Committer: git.CLI{}})
	if err := h.ResolveActors(ctx, command.ResolveActorsCmd{Changes: changes}); err != nil {
		return err
	}
	fmt.Fprintf(cmd.Writer, "Applied %d actor pins.\n", len(changes))
	return nil
}
