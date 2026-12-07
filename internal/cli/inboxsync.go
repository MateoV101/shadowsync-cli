package cli

import (
	"context"
	"net/http"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/inbox"
)

type broadcastLister interface {
	ListBroadcasts(ctx context.Context, eng string, after int64, limit int) (client.BroadcastPage, error)
}

const (
	inboxEvery       = time.Minute
	inboxUnsupported = time.Hour
	inboxMaxBackoff  = 5 * time.Minute
	inboxCompact     = time.Hour
	inboxFirst       = 20
)

type inboxFetcher struct {
	root, eng string
	list      func() broadcastLister
	onLatest  func(int64)
	onNew     func(context.Context)

	saidUnsupported bool
	lastCompact     time.Time
}

func (f *inboxFetcher) run(ctx context.Context, poke, announced <-chan struct{}) {
	t := time.NewTimer(0)
	defer t.Stop()
	var notBefore time.Time
	backoff := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-poke:
		case <-announced:
			notBefore = time.Time{}
		}
		if wait := time.Until(notBefore); wait > 0 {
			t.Reset(wait)
			continue
		}
		err := f.fetch(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			backoff, notBefore = 0, time.Time{}
			t.Reset(inboxEvery)
		case client.StatusOf(err) == http.StatusNotFound:
			notBefore = time.Now().Add(inboxUnsupported)
			t.Reset(inboxUnsupported)
		default:
			backoff = min(max(backoff*2, 5*time.Second), inboxMaxBackoff)
			notBefore = time.Now().Add(backoff)
			t.Reset(backoff)
		}
	}
}

func (f *inboxFetcher) fetch(ctx context.Context) error {
	m := inbox.State(f.root)
	latest := inbox.Latest(f.root)
	after, limit := latest, client.MaxBroadcastPage
	if latest == 0 {
		after, limit = -1, inboxFirst
	}
	added := 0
	for range 50 {
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		p, err := f.list().ListBroadcasts(rctx, f.eng, after, limit)
		cancel()
		if err != nil {
			if client.StatusOf(err) == http.StatusNotFound {
				if !f.saidUnsupported {
					f.saidUnsupported = true
					logf("broadcasts: server has no broadcasts yet (checking again hourly)")
				}
				m.Latest, m.Supported = latest, false
				_ = inbox.SetState(f.root, m)
			}
			return err
		}
		items := make([]inbox.Item, 0, len(p.Broadcasts))
		for _, b := range p.Broadcasts {
			items = append(items, inbox.FromBroadcast(b))
		}
		prev := latest
		n := 0
		if latest, n, err = inbox.Append(f.root, items); err != nil {
			return err
		}
		added += n
		if after < 0 || len(p.Broadcasts) < limit || latest >= p.Latest || latest == prev {
			break
		}
		after = latest
	}
	if f.saidUnsupported {
		f.saidUnsupported = false
		logf("broadcasts: on")
	}
	m.Latest, m.Supported, m.Fetched = latest, true, time.Now().UTC().Format(time.RFC3339)
	if err := inbox.SetState(f.root, m); err != nil {
		return err
	}
	if f.onLatest != nil {
		f.onLatest(latest)
	}
	if added > 0 && f.onNew != nil {
		f.onNew(ctx)
	}

	if added > inbox.KeepItems || time.Since(f.lastCompact) > inboxCompact {
		f.lastCompact = time.Now()
		_ = inbox.Compact(f.root)
	}
	return nil
}
