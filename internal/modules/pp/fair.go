package pp

import (
	"context"

	"github.com/disgoorg/snowflake/v2"
)

// The midwinter fair pays its players out of the contest fund, a night at
// a time, so the fund runs down to nothing by its last night. Like a
// grant, it's a member's season room it comes out of, and it never mints:
// what a night can't pay stays in the fund for the nights after it.

// reasonFair is a night of the fair's pay: out of the contest fund (user 0,
// inputs which fair, the night and how many were paid), into a purse
// (inputs which fair and the night).
const reasonFair = "fair"

// fairNight is a night of one fair: fairs are told apart by the day they
// opened, so next year's night 1 isn't this year's.
type fairNight struct{ fair, night int64 }

// FairShare is a member's weight in a night's pay.
type FairShare struct {
	User   snowflake.ID
	Weight int64
}

// FairPaid is what a member was paid, in whole pp.
type FairPaid struct {
	User snowflake.ID
	PP   int64
}

// PayFair pays night of the fair that opened on day fair in guild: the
// contest fund over the nights left to pay, this one among them, split by
// weight, each member at most FairNight pot days and what their season's
// grant room has left. It pays a night once: done is true when it already
// was, or when pp is off in guild, and nothing is paid. It returns once
// the pay is in the database, so a receipt is never for pay that isn't.
func (m *Module) PayFair(ctx context.Context, guild snowflake.ID, fair int64, night, left int, shares []FairShare) (paid []FairPaid, done bool, err error) {
	if !m.enabled(guild) {
		return nil, true, nil
	}
	key := fairNight{fair, int64(night)}
	if done, err = m.fairPaid(ctx, guild, key); err != nil || done {
		return nil, done, err
	}
	today := DayOf(m.now())
	season, _ := m.st.bal().Season(today)
	pot := m.st.pot()
	s := m.st.server(guild)
	s.mu.Lock()
	if s.fairNights[key] {
		s.mu.Unlock()
		return nil, true, nil
	}
	pays := fairSplit(s.fund/int64(max(left, 1)), shares, func(user snowflake.ID) int64 {
		room := Rules.GrantSeason * pot
		if mem, ok := s.members[user]; ok && mem.grantSeason == season {
			room -= mem.granted
		}
		return min(Rules.FairNight*pot, max(room, 0))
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
		s.append(p.User, today, reasonFair, p.PP, []int64{fair, int64(night)})
		sum += p.PP
		paid = append(paid, FairPaid{p.User, p.PP / unit})
	}
	s.fund -= sum
	s.treasury -= sum
	// The fund's row is written even for a night that paid nobody: it's
	// what says the night is done.
	s.append(0, today, reasonFair, -sum, []int64{fair, int64(night), int64(len(pays))})
	s.fairNights[key], s.dirty = true, true
	s.mu.Unlock()
	// Saved now, and an error said: what failed waits in memory for the
	// next save, and the fair asks again, finds it paid and posts nothing.
	if _, err := m.st.flush(ctx, m.db); err != nil {
		return nil, false, err
	}
	m.saved.Store(m.now().UnixNano())
	return paid, false, nil
}

// fairSplit is pool among shares by weight, in hundredths, each capped at
// what room says the member may have, in whole pp. Nobody is paid nothing.
func fairSplit(pool int64, shares []FairShare, room func(snowflake.ID) int64) []FairPaid {
	var total int64
	for _, sh := range shares {
		total += max(sh.Weight, 0)
	}
	var out []FairPaid
	if total == 0 || pool <= 0 {
		return out
	}
	for _, sh := range shares {
		if sh.Weight <= 0 {
			continue
		}
		got := min(pool*sh.Weight/total, room(sh.User))
		if got -= got % unit; got > 0 {
			out = append(out, FairPaid{sh.User, got})
		}
	}
	return out
}

// fairPaid is whether a night's pay is in guild's ledger already, written
// or waiting to be.
func (m *Module) fairPaid(ctx context.Context, guild snowflake.ID, key fairNight) (bool, error) {
	s := m.st.server(guild)
	s.mu.Lock()
	if s.fairNights == nil {
		s.fairNights = map[fairNight]bool{}
	}
	for _, e := range s.pending {
		if e.user == 0 && e.reason == reasonFair && len(e.inputs) > 1 && (fairNight{e.inputs[0], e.inputs[1]}) == key {
			s.fairNights[key] = true
		}
	}
	done := s.fairNights[key]
	s.mu.Unlock()
	if done || m.db == nil {
		return done, nil
	}
	var on bool
	err := queryOne(ctx, m.db, `select exists(select 1 from pp_ledger where guild_id = $1 and user_id = 0 and reason = 'fair' and inputs[1] = $2 and inputs[2] = $3)`,
		[]any{int64(guild), key.fair, key.night}, &on)
	if on {
		s.mu.Lock()
		s.fairNights[key] = true
		s.mu.Unlock()
	}
	return on, err
}
