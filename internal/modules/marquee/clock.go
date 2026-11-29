package marquee

import (
	"context"
	"errors"
	"time"

	"github.com/disgoorg/disgo/rest"
)

const (
	// tick is how often the clock looks for a night to move on. A night
	// starts within this of its time; Discord's own event says the minute.
	tick = 15 * time.Second
	// refillEvery reloads the open nights, which another skua during a
	// deploy may have moved on.
	refillEvery = time.Minute
)

// client is the REST skua answers with, once she's up.
func (m *Module) client() rest.Rest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rest
}

// run moves every night on at its time until ctx ends.
func (m *Module) run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	last := m.now()
	m.mu.Lock()
	m.sampled = last
	m.mu.Unlock()
	go m.feeds(ctx)
	// What was counted before a restart, before anything new is.
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	if err := m.resume(rctx); err != nil {
		m.log.Warn("marquee: reading who's watching", "err", err)
	}
	cancel()
	for {
		m.sample(m.now())
		m.due(ctx)
		m.dueVotes(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if now := m.now(); now.Sub(last) >= refillEvery {
			last = now
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := m.keepWatch(rctx); err != nil {
				m.log.Warn("marquee: keeping who's watching", "err", err)
			}
			if err := m.refill(rctx); err != nil {
				m.log.Warn("marquee: reloading nights", "err", err)
			}
			if err := m.refillVotes(rctx); err != nil {
				m.log.Warn("marquee: reloading votes", "err", err)
			}
			if err := m.resume(rctx); err != nil {
				m.log.Warn("marquee: reading who's watching", "err", err)
			}
			cancel()
		}
	}
}

// refill loads the open nights from the database.
func (m *Module) refill(ctx context.Context) error {
	ns, err := openNights(ctx, m.db)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nights = make(map[int64]night, len(ns))
	for _, n := range ns {
		m.nights[n.id] = n
	}
	return nil
}

// due moves on every night whose time has come: one start or end at a time
// per night, each in its own goroutine.
func (m *Module) due(ctx context.Context) {
	now := m.now()
	m.mu.Lock()
	var steps, reminders []night
	for _, n := range m.nights {
		if m.busy[n.id] {
			continue
		}
		s, ok := m.set[n.guild]
		if !ok {
			s = defaults()
		}
		if dueReminder(n, s, now) && !m.reminding[n.id] && now.Before(n.start) {
			m.reminding[n.id] = true
			reminders = append(reminders, n)
		}
		if (n.state == scheduled && !now.Before(n.start)) || (n.state == live && !now.Before(n.end)) {
			m.busy[n.id] = true
			steps = append(steps, n)
		}
	}
	m.mu.Unlock()
	for _, n := range reminders {
		go func() {
			defer func() {
				m.mu.Lock()
				delete(m.reminding, n.id)
				m.mu.Unlock()
			}()
			// A dm to each of up to a hundred members.
			rctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			if err := m.remindInterested(rctx, n); err != nil {
				m.log.Warn("marquee: reminding who's interested", "night", n.id, "err", err)
			}
		}()
	}
	for _, n := range steps {
		go func() {
			defer m.release(n.id)
			sctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			if err := m.step(sctx, n); err != nil && !errors.Is(err, errGone) {
				m.log.Warn("marquee: moving a night on", "night", n.id, "err", err)
			}
		}()
	}
}

// step is a due night's next move: a night skua slept through ends
// quietly rather than pinging for a film that's over.
func (m *Module) step(ctx context.Context, n night) error {
	if m.client() == nil {
		return nil
	}
	if n.state == scheduled && m.now().Before(n.end) {
		return m.begin(ctx, n)
	}
	return m.finish(ctx, n)
}

// hold keeps an open night on the clock.
func (m *Module) hold(n night) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nights[n.id] = n
}

// drop takes a night off the clock.
func (m *Module) drop(nid int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.nights, nid)
}

// take marks a night as being moved on, false when it already is.
func (m *Module) take(nid int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy[nid] {
		return false
	}
	m.busy[nid] = true
	return true
}

func (m *Module) release(nid int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.busy, nid)
}

// feeds reads linked letterboxd diaries, one at a time, until ctx ends.
func (m *Module) feeds(ctx context.Context) {
	t := time.NewTicker(feedGap)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		m.readFeeds(fctx)
		cancel()
	}
}
