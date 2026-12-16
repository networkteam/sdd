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
		{Name: "resolve", ArgsUsage: "[entry-id]", Usage: "Pin actors to existing entries or correct pins on one entry", Action: withWriteGate(resolveActors)},
	}}
}

func resolveActors(ctx context.Context, cmd *cli.Command) error {
	if cmd.NArg() > 1 || cmd.NArg() == 1 && cmd.Args().First() == "" {
		return errors.New("usage: sdd actors resolve [entry-id]")
	}
	dir, err := resolveGraphDir(cmd)
	if err != nil {
		return err
	}
	f, err := newReadFinder()
	if err != nil {
		return err
	}
	g, err := f.CurrentGraph(dir)
	if err != nil {
		return err
	}
	graph := f.OnGraph(g)
	review, err := graph.ActorPins(query.ActorPinsQuery{EntryID: cmd.Args().First()})
	if err != nil {
		return err
	}
	if len(review.Rows) == 0 {
		fmt.Fprintln(cmd.Writer, "No matching actors to pin.")
		return nil
	}
	if !cliout.IsTerminalReader(cmd.Reader) || !cliout.IsTerminalWriter(cmd.Writer) {
		return errors.New("actors resolve requires an interactive terminal")
	}
	changes, err := tui.RunActorReview(cmd.Reader, cmd.Writer, review, graph.Show)
	if errors.Is(err, tui.ErrPromptCancelled) {
		fmt.Fprintln(cmd.Writer, "No changes made.")
		return nil
	}
	if err != nil {
		return err
	}
	h := handlers.New(handlers.Options{GraphDir: dir, Reader: f, Committer: git.CLI{}})
	if err := h.ResolveActors(ctx, command.ResolveActorsCmd{Changes: changes}); err != nil {
		return err
	}
	if len(changes) == 1 {
		fmt.Fprintln(cmd.Writer, "Updated 1 actor pin.")
	} else {
		fmt.Fprintf(cmd.Writer, "Updated %d actor pins.\n", len(changes))
	}
	return nil
}
