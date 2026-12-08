package bridge

import (
	"context"
	"time"
)

const (
	catalogMaxAge     = 30 * time.Minute
	catalogRetryDelay = 5 * time.Minute
)

func (p *Plugin) startCatalogSync() {
	p.catalogLifecycle.Lock()
	defer p.catalogLifecycle.Unlock()
	if p.catalogCancel != nil || p.callHost == nil {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	p.catalogCancel, p.catalogDone = cancel, done
	go func() {
		defer close(done)
		// Registration can return before the host credential manager is ready.
		startup := time.NewTimer(time.Second)
		defer startup.Stop()
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		retry := make(map[string]catalogRetry)
		var rateLimitedUntil time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-startup.C:
			case <-tick.C:
			case <-p.catalogWake:
			}
			if ctx.Err() == nil && !time.Now().Before(rateLimitedUntil) {
				rateLimitedUntil = p.syncDueCatalogs(ctx, retry)
			}
		}
	}()
}

func (p *Plugin) stopCatalogSync() {
	p.catalogLifecycle.Lock()
	defer p.catalogLifecycle.Unlock()
	if p.catalogCancel != nil {
		p.catalogCancel()
		<-p.catalogDone
		p.catalogCancel = nil
		p.catalogDone = nil
	}
}

func (p *Plugin) wakeCatalogSync() {
	select {
	case p.catalogWake <- struct{}{}:
	default:
	}
}

type catalogRetry struct {
	until         time.Time
	bindingExpiry time.Time
}

func (p *Plugin) syncDueCatalogs(ctx context.Context, retry map[string]catalogRetry) time.Time {
	bindings, err := p.catalogBindings()
	if err != nil {
		return time.Time{}
	}
	now := time.Now()
	for index, backoff := range retry {
		if !now.Before(backoff.until) {
			delete(retry, index)
		}
	}
	for _, binding := range bindings {
		if ctx.Err() != nil {
			break
		}
		backoff := retry[binding.index]
		if !backoff.bindingExpiry.Equal(binding.expires) {
			backoff = catalogRetry{}
		}
		if !catalogDue(binding.catalog, backoff.until, now) {
			continue
		}
		if !p.catalogFetch.TryLock() {
			break
		}
		_, status, err := p.syncModelCatalog(ctx, binding.index)
		p.catalogFetch.Unlock()
		if err != nil {
			retry[binding.index] = catalogRetry{until: time.Now().Add(catalogRetryDelay), bindingExpiry: binding.expires}
		}
		if status == 429 {
			return retry[binding.index].until
		}
	}
	return time.Time{}
}

func catalogDue(snapshot *modelSnapshot, retry, now time.Time) bool {
	return !now.Before(retry) && (snapshot == nil || !now.Before(snapshot.FetchedAt.Add(catalogMaxAge)))
}
