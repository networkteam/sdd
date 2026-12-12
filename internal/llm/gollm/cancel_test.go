package gollm_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"

	gollmrunner "github.com/networkteam/sdd/internal/llm/gollm"
)

// A cancelled call ends its request at the provider too: a call that returns
// while its request keeps running holds a connection and a provider slot for
// as long as the provider takes to answer.
func TestCancelledCallEndsItsRequest(t *testing.T) {
	asked := make(chan struct{}, 1)
	ended := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[]}`))
			return
		}
		// Go's server notices a closed connection only once the handler has
		// read the request body.
		_, _ = io.Copy(io.Discard, r.Body)
		asked <- struct{}{}
		select {
		case <-r.Context().Done():
			ended <- struct{}{}
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)

	runner, err := gollmrunner.NewRunner(model.LLMConfig{Provider: "ollama", Model: "m", OllamaEndpoint: srv.URL})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	returned := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, llm.Request{UserPrompt: "title this"})
		returned <- err
	}()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the call should reach the provider")
	}
	cancel()
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the cancelled call should return the cancellation, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled call should return at once")
	}
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("the provider should see the request end when the call is cancelled")
	}
}
