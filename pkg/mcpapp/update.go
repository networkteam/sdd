package mcpapp

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
)

// updateGate sends the update notice in the framing once per server, across
// sessions and connections. A call holds the notice while it composes, other
// calls frame without it meanwhile, and only a result that carries it marks it
// sent. A changed notice sends once more.
type updateGate struct {
	notifier UpdateNotifier
	mu       sync.Mutex
	sent     string
	held     string
}

type updateOfferKey struct{}

// updateOffer is the notice the call in flight holds, if any.
type updateOffer struct {
	gate   *updateGate
	notice string
}

func withUpdateOffer(ctx context.Context) (context.Context, *updateOffer) {
	offer := &updateOffer{}
	return context.WithValue(ctx, updateOfferKey{}, offer), offer
}

func (g *updateGate) notice() string {
	if g.notifier == nil {
		return ""
	}
	return g.notifier.Notice()
}

// offer returns the notice for the call in flight to frame: empty when this
// server sent it already or another call holds it.
func (g *updateGate) offer(ctx context.Context) string {
	offer, ok := ctx.Value(updateOfferKey{}).(*updateOffer)
	if !ok {
		return ""
	}
	if offer.gate != nil {
		return offer.notice
	}
	notice := g.notice()
	g.mu.Lock()
	defer g.mu.Unlock()
	if notice == "" || notice == g.sent || notice == g.held {
		return ""
	}
	g.held = notice
	offer.gate, offer.notice = g, notice
	return notice
}

// settle releases the held notice, marking it sent when the delivered result
// carries it.
func (o *updateOffer) settle(out any, failed bool) {
	if o.gate == nil {
		return
	}
	delivered := !failed && carries(out, o.notice)
	o.gate.mu.Lock()
	defer o.gate.mu.Unlock()
	if o.gate.held == o.notice {
		o.gate.held = ""
	}
	if delivered {
		o.gate.sent = o.notice
	}
}

func carries(out any, notice string) bool {
	raw, err := json.Marshal(out)
	if err != nil {
		return false
	}
	quoted, err := json.Marshal(notice)
	if err != nil {
		return false
	}
	return bytes.Contains(raw, quoted[1:len(quoted)-1])
}
