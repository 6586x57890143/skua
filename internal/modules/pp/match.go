package pp

import (
	"context"

	"github.com/disgoorg/snowflake/v2"
)

// The midwinter fair's match: on its last morning the pot mints, once,
// FairMatch percent of what the fair paid out of the contest fund, never
// past what the fund may hold, and pays it the way a night is paid, each
// member up to their season's grant room. Only what's paid is minted.

// reasonMatch is the match: into a purse (inputs which fair), and the pot's
// row of it (user 0, nothing moved; inputs which fair, how many were paid
// and what was minted), which says it's done.
const reasonMatch = "match"

// MatchFair pays the match of the fair that opened on day fair in guild
// among shares. done is true when it was paid already, or pp is off in
// guild.
func (m *Module) MatchFair(ctx context.Context, guild snowflake.ID, fair int64, shares []FairShare) (paid []FairPaid, done bool, err error) {
	if !m.enabled(guild) {
		return nil, true, nil
	}
	if done, err = m.matched(ctx, guild, fair); err != nil || done {
		return nil, done, err
	}
	fairPaid, err := m.fairPaidOut(ctx, guild, fair)
	if err != nil {
		return nil, false, err
	}
	today := DayOf(m.now())
	season, _ := m.st.bal().Season(today)
	pot := m.st.pot()
	s := m.st.server(guild)
	s.mu.Lock()
	if s.fairMatched[fair] {
		s.mu.Unlock()
		return nil, true, nil
	}
	pool := min(fairPaid*Rules.FairMatch/100, Rules.FundHold*Rules.Prize(m.st.bal()))
	pays := fairSplit(pool, shares, func(user snowflake.ID) int64 {
		room := Rules.GrantSeason * pot
		if mem, ok := s.members[user]; ok && mem.grantSeason == season {
			room -= mem.granted
		}
		return max(room, 0)
	})
	var sum int64
	for _, p := range pays {
		mem := m.st.member(s, guild, p.User, today)
		if mem.grantSeason != season {
			mem.grantSeason, mem.granted = season, 0
		}
		mem.purse += p.PP
		mem.granted += p.PP
		mem.dirty = true
		s.append(p.User, today, reasonMatch, p.PP, []int64{fair})
		sum += p.PP
		paid = append(paid, FairPaid{p.User, p.PP / unit})
	}
	s.seasonMint += sum
	s.append(0, today, reasonMatch, 0, []int64{fair, int64(len(pays)), sum})
	s.fairMatched[fair], s.dirty = true, true
	s.mu.Unlock()
	if _, err := m.st.flush(ctx, m.db); err != nil {
		return nil, false, err
	}
	m.saved.Store(m.now().UnixNano())
	return paid, false, nil
}

// matched is whether fair's match is in guild's ledger, written or waiting.
func (m *Module) matched(ctx context.Context, guild snowflake.ID, fair int64) (bool, error) {
	s := m.st.server(guild)
	s.mu.Lock()
	if s.fairMatched == nil {
		s.fairMatched = map[int64]bool{}
	}
	for _, e := range s.pending {
		if e.user == 0 && e.reason == reasonMatch && len(e.inputs) > 0 && e.inputs[0] == fair {
			s.fairMatched[fair] = true
		}
	}
	done := s.fairMatched[fair]
	s.mu.Unlock()
	if done || m.db == nil {
		return done, nil
	}
	var on bool
	err := queryOne(ctx, m.db, `select exists(select 1 from pp_ledger where guild_id = $1 and user_id = 0 and reason = 'match' and inputs[1] = $2)`, []any{int64(guild), fair}, &on)
	if on {
		s.mu.Lock()
		s.fairMatched[fair] = true
		s.mu.Unlock()
	}
	return on, err
}

// fairPaidOut is what fair paid into purses in guild, in hundredths.
func (m *Module) fairPaidOut(ctx context.Context, guild snowflake.ID, fair int64) (int64, error) {
	s := m.st.server(guild)
	s.mu.Lock()
	var sum int64
	for _, e := range s.pending {
		if e.user != 0 && e.reason == reasonFair && len(e.inputs) > 0 && e.inputs[0] == fair {
			sum += e.delta
		}
	}
	s.mu.Unlock()
	if m.db == nil {
		return sum, nil
	}
	var written int64
	err := queryOne(ctx, m.db, `select coalesce(sum(delta), 0)::bigint from pp_ledger where guild_id = $1 and user_id <> 0 and reason = 'fair' and inputs[1] = $2`, []any{int64(guild), fair}, &written)
	return sum + written, err
}
