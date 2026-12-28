package httpapi

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
)

func TestOfferPoller(t *testing.T) {
	var queries atomic.Int64
	started, release := make(chan struct{}), make(chan struct{})
	p := offerPoller{lookup: func(ctx context.Context, id string) (*dispatch.Offer, error) {
		if queries.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &dispatch.Offer{ID: id}, nil
	}}
	var wg sync.WaitGroup
	fetch := func() {
		defer wg.Done()
		offer, err := p.fetch(t.Context(), "first")
		if err != nil || offer == nil || offer.ID != "first" {
			t.Error("unexpected shared offer", offer, err)
		}
	}
	wg.Add(1)
	go fetch()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.fetch(ctx, "first"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	for range 8 {
		wg.Add(1)
		go fetch()
	}
	if offer, err := p.fetch(t.Context(), "second"); err != nil || offer == nil || offer.ID != "second" {
		t.Error("mixed profile data")
	}
	close(release)
	wg.Wait()
	if n := queries.Load(); n != 2 {
		t.Fatalf("expected one query per volunteer, got %d", n)
	}
}

func TestFailedPollRetries(t *testing.T) {
	calls := 0
	p := offerPoller{lookup: func(context.Context, string) (*dispatch.Offer, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("temporary failure")
		}
		return nil, nil
	}}
	if _, err := p.fetch(t.Context(), "a"); err == nil {
		t.Fatal("missing error")
	}
	if offer, err := p.fetch(t.Context(), "a"); err != nil || offer != nil || calls != 2 {
		t.Fatal("error cached")
	}
}

func TestOfferExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queries := 0
		p := offerPoller{lookup: func(context.Context, string) (*dispatch.Offer, error) {
			queries++
			if queries == 1 {
				return nil, nil
			}
			return &dispatch.Offer{ID: "new"}, nil
		}}
		for range 2 {
			if offer, err := p.fetch(t.Context(), "a"); offer != nil || err != nil {
				t.Fatal("unexpected offer")
			}
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if offer, err := p.fetch(t.Context(), "a"); err != nil || offer == nil || offer.ID != "new" {
			t.Fatal("new offer missing on next tick")
		}
	})
}
