package marquee

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

const (
	// early is how long before a night's start sitting in its channel
	// counts: settling in is coming.
	early = 10 * time.Minute
	// mostSample is the longest gap one sample counts, so a stall (a sleep,
	// a slow tick) can't count an hour nobody saw.
	mostSample = time.Minute
)

// need is how long a member has to sit in for a night to count: half the
// film, or of what ran of it when the night ended early, an hour at most.
func need(n night, ended time.Time) int {
	ran := n.end.Sub(n.start) - slack
	if early := ended.Sub(n.start); early < ran {
		ran = early
	}
	half := int(ran / 2 / time.Second)
	return min(max(half, 60), 3600)
}

// sit is where a member sits now, nil channel for nowhere.
func (m *Module) sit(guild, user snowflake.ID, channel *snowflake.ID, bot bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bot {
		m.bots[user] = true
		return
	}
	if channel == nil {
		delete(m.seats[guild], user)
		return
	}
	if m.seats[guild] == nil {
		m.seats[guild] = map[snowflake.ID]snowflake.ID{}
	}
	m.seats[guild][user] = *channel
}

// rawGuild is the slice of a GUILD_CREATE marquee reads: who's in voice, and
// which of them are bots.
type rawGuild struct {
	ID          snowflake.ID `json:"id"`
	VoiceStates []struct {
		UserID    snowflake.ID  `json:"user_id"`
		ChannelID *snowflake.ID `json:"channel_id"`
	} `json:"voice_states"`
	Members []struct {
		User struct {
			ID  snowflake.ID `json:"id"`
			Bot bool         `json:"bot"`
		} `json:"user"`
	} `json:"members"`
}

// seated takes a server's voice channels as they stand when skua joins it.
// The payload is shared with every other module reading it: read through
// ReadAt, which leaves its offset where it was.
func (m *Module) seated(payload io.Reader) error {
	r, ok := payload.(*bytes.Reader)
	if !ok {
		return nil
	}
	var g rawGuild
	if err := json.NewDecoder(io.NewSectionReader(r, 0, r.Size())).Decode(&g); err != nil {
		return err
	}
	bots := map[snowflake.ID]bool{}
	for _, mem := range g.Members {
		if mem.User.Bot {
			bots[mem.User.ID] = true
		}
	}
	m.mu.Lock()
	m.seats[g.ID] = map[snowflake.ID]snowflake.ID{}
	for id := range bots {
		m.bots[id] = true
	}
	m.mu.Unlock()
	for _, vs := range g.VoiceStates {
		if !bots[vs.UserID] {
			m.sit(g.ID, vs.UserID, vs.ChannelID, false)
		}
	}
	return nil
}

// sample counts the time since the last sample to everyone sitting in a
// night's channel: from early before it starts until it ends.
func (m *Module) sample(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gap := min(now.Sub(m.sampled), mostSample)
	m.sampled = now
	if gap <= 0 {
		return
	}
	for _, n := range m.nights {
		if n.voice == 0 || now.Before(n.start.Add(-early)) || !now.Before(n.end) {
			continue
		}
		for user, ch := range m.seats[n.guild] {
			if ch != n.voice || m.bots[user] {
				continue
			}
			if m.watch[n.id] == nil {
				m.watch[n.id] = map[snowflake.ID]int{}
			}
			m.watch[n.id][user] += int(gap / time.Second)
		}
	}
}

// keepWatch writes every open night's counts, so a restart goes on from
// them.
func (m *Module) keepWatch(ctx context.Context) error {
	m.mu.Lock()
	pending := make(map[int64]map[snowflake.ID]int, len(m.watch))
	for nid, w := range m.watch {
		if _, open := m.nights[nid]; open {
			pending[nid] = maps.Clone(w)
		}
	}
	m.mu.Unlock()
	for nid, w := range pending {
		if err := keepSeen(ctx, m.db, nid, w); err != nil {
			return err
		}
	}
	return nil
}

// resume reads back what was counted of each open night before a restart,
// once per night, and adds it to what's been counted since.
func (m *Module) resume(ctx context.Context) error {
	m.mu.Lock()
	var nids []int64
	for nid, n := range m.nights {
		if !m.resumed[nid] && n.voice != 0 {
			m.resumed[nid] = true
			nids = append(nids, nid)
		}
	}
	m.mu.Unlock()
	for _, nid := range nids {
		w, err := seenOf(ctx, m.db, nid)
		if err != nil {
			return err
		}
		m.mu.Lock()
		if len(w) > 0 {
			if m.watch[nid] == nil {
				m.watch[nid] = map[snowflake.ID]int{}
			}
			for u, sec := range w {
				m.watch[nid][u] += sec
			}
		}
		m.mu.Unlock()
	}
	return nil
}

// tally is a night's counts, taken off the clock.
func (m *Module) tally(nid int64) map[snowflake.ID]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.watch[nid]
	delete(m.watch, nid)
	return w
}
