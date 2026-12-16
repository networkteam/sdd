package cliapp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/networkteam/sdd/internal/cliout"
	"github.com/networkteam/sdd/internal/cliout/tui"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/application/types"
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
	app, project, identity, err := buildLocalStoreApplication(ctx, cmd)
	if err != nil {
		return err
	}
	review, err := app.ActorPins(ctx, identity, project, sdd.ActorPinsRequest{EntryID: cmd.Args().First()})
	if err != nil {
		return err
	}
	if !tui.HasPinCandidates(review.PinReview) {
		presenters.RenderResultLine(cmd.Writer, "No matching actors to pin.", "")
		return nil
	}
	if !cliout.IsTerminalReader(cmd.Reader) || !cliout.IsTerminalWriter(cmd.Writer) {
		return errors.New("actors resolve requires an interactive terminal")
	}
	show := func(q query.ShowQuery) ([]types.ShownEntry, error) {
		result, err := app.Show(ctx, identity, project, sdd.ShowRequest{IDs: q.IDs, UpDepth: q.UpDepth, DownDepth: q.DownDepth, Branch: review.Target.Branch, Revision: review.Revision})
		return result.Entries, err
	}
	changes, err := tui.RunActorReview(cmd.Reader, cmd.Writer, review.PinReview, show)
	if errors.Is(err, tui.ErrPromptCancelled) {
		presenters.RenderResultLine(cmd.Writer, "No changes made.", "")
		return nil
	}
	if err != nil {
		return err
	}
	result, err := app.ResolveActors(ctx, identity, project, sdd.ResolveActorsRequest{Target: review.Target, RequestID: rand.Text(), Changes: changes})
	if err != nil {
		return err
	}
	message := "Updated 1 actor pin."
	if result.Pins != 1 {
		message = fmt.Sprintf("Updated %d actor pins.", result.Pins)
	}
	presenters.RenderResultLine(cmd.Writer, message, "")
	return nil
}
