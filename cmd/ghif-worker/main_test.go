package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/processing"
)

type fakeProviderReadiness struct {
	calls atomic.Int32
}

func (p *fakeProviderReadiness) Check(context.Context) error {
	if p.calls.Add(1) == 1 {
		return errors.New("provider unavailable")
	}
	return nil
}

type fakeProcessingWorker struct {
	provider  *fakeProviderReadiness
	calls     atomic.Int32
	premature atomic.Bool
	called    chan struct{}
}

func (w *fakeProcessingWorker) RunOnce(context.Context) error {
	if w.provider.calls.Load() < 2 {
		w.premature.Store(true)
	}
	if w.calls.Add(1) == 1 {
		close(w.called)
	}
	return processing.ErrNoJob
}

type discardWorkerLogger struct{}

func (discardWorkerLogger) Info(string, ...any)  {}
func (discardWorkerLogger) Error(string, ...any) {}

func TestWorkerLoopWaitsForProviderReadinessAndStopsOnCancellation(t *testing.T) {
	provider := &fakeProviderReadiness{}
	worker := &fakeProcessingWorker{provider: provider, called: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		runWorkerLoop(ctx, worker, provider, time.Millisecond, 1, discardWorkerLogger{})
		close(done)
	}()

	select {
	case <-worker.called:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("worker did not run after provider became ready")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker loop did not stop after cancellation")
	}
	if worker.premature.Load() {
		t.Fatal("worker claimed work before provider readiness")
	}
	if provider.calls.Load() < 2 {
		t.Fatalf("provider checks=%d, want initial failure and subsequent readiness", provider.calls.Load())
	}
}
