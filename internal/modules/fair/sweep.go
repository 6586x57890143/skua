package fair

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/guard"
)

const (
	tick = 15 * time.Second
	// sweepEvery is how often skua looks for someone without a stall, and
	// retryEvery how soon she's back when roles are still owed.
	sweepEvery = 10 * time.Minute
	retryEvery = time.Minute
	// keepFor is the longest one server's turn may take: a first deal is
	// a few hundred roles at about one a second.
	keepFor    = 15 * time.Minute
	memberPage = 1000
)

// run keeps every dealt fair until ctx ends: its teams and its ladder.
func (m *Module) run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		m.turn(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// turn starts a turn in every dealt server not still busy with its last.
func (m *Module) turn(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for g, s := range m.servers {
		if !s.dealt || !m.on(g) || m.keeping[g] {
			continue
		}
		m.keeping[g] = true
		go func() {
			defer func() {
				m.mu.Lock()
				delete(m.keeping, g)
				m.mu.Unlock()
			}()
			m.keep(ctx, s)
		}()
	}
}

// keep is one server's turn: its teams when they're due, then its ladder.
func (m *Module) keep(ctx context.Context, s server) {
	ctx, cancel := context.WithTimeout(ctx, keepFor)
	defer cancel()
	now := m.now()
	m.mu.Lock()
	due := !now.Before(m.next[s.id]) && !s.over(now)
	m.mu.Unlock()
	if due {
		owed, trouble, err := m.sweep(ctx, s)
		if err != nil {
			m.log.Warn("fair: dealing", "guild", s.id, "err", err)
		}
		wait := sweepEvery
		if err != nil || owed > 0 {
			wait = retryEvery
		}
		m.mu.Lock()
		m.next[s.id], m.trouble[s.id] = m.now().Add(wait), trouble
		m.mu.Unlock()
		if err == nil && owed == 0 && trouble == "" && !s.greeted {
			m.greet(ctx, s)
		}
	}
	if err := m.hang(ctx, s.id); err != nil {
		m.log.Warn("fair: the ladder", "guild", s.id, "err", err)
	}
}

// strip is a role to take off someone who has more than one team's.
type strip struct{ user, role snowflake.ID }

// plan is what a sweep would do.
type plan struct {
	write    []placed // places to keep, new or changed
	give     []placed // places whose role isn't on them yet
	fresh    []newcomer
	strips   []strip
	loads    [Stalls]load
	standing [Stalls]int // who has each team's role now
	regulars int
	doubled  int
}

// plan compares who should have a stall with who has which role. What an
// admin did by hand wins: a role given or swapped is kept, and one taken
// off isn't given back, unless they left the server and came back.
func (m *Module) plan(ctx context.Context, s server) (plan, error) {
	var p plan
	regs, err := m.regulars(ctx, s.id)
	if err != nil {
		return p, err
	}
	rows, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return p, err
	}
	members, err := m.everyone(ctx, s.id)
	if err != nil {
		return p, err
	}
	now := m.now()
	for _, mem := range members {
		if mem.User.Bot {
			continue
		}
		user := mem.User.ID
		var held []int
		for i, t := range s.teams {
			if slices.Contains(mem.RoleIDs, t.role) {
				held = append(held, i)
				p.standing[i]++
			}
		}
		was, known := rows[user]
		is := was
		switch {
		case len(held) > 1 && known && slices.ContainsFunc(held, func(h int) bool { return h != was.stall }) && was.worn:
			// An admin put them on another team and left the old role on.
			for _, h := range held {
				if h != was.stall {
					is.stall, is.byHand, is.out = h, true, false
					break
				}
			}
		case known && slices.Contains(held, was.stall):
			is.worn, is.out = true, false
		case len(held) > 0:
			is = placed{user: user, stall: held[rand.IntN(len(held))], byHand: true, worn: true, at: now}
		case !known:
			if d := regs[user]; d > 0 {
				p.regulars++
				p.fresh = append(p.fresh, newcomer{user, d})
			}
			continue
		case was.worn && mem.JoinedAt != nil && mem.JoinedAt.After(was.at):
			is.worn, is.at = false, now
		case was.worn:
			is.out, is.worn = true, false
		}
		if len(held) > 1 {
			p.doubled++
			for _, h := range held {
				if h != is.stall {
					p.strips = append(p.strips, strip{user, s.teams[h].role})
				}
			}
		}
		if is != was {
			p.write = append(p.write, is)
		}
		if is.out {
			continue
		}
		if !is.worn {
			p.give = append(p.give, is)
		}
		if d := regs[user]; d > 0 {
			p.regulars++
			p.loads[is.stall].size++
			p.loads[is.stall].days += d
		}
	}
	return p, nil
}

// everyone is every member of guild.
func (m *Module) everyone(ctx context.Context, guild snowflake.ID) ([]discord.Member, error) {
	r, _ := m.client()
	if r == nil {
		return nil, errBooting
	}
	var out []discord.Member
	var after snowflake.ID
	for {
		page, err := r.GetMembers(guild, memberPage, after, rest.WithCtx(ctx))
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < memberPage {
			return out, nil
		}
		for _, mem := range page {
			after = max(after, mem.User.ID)
		}
	}
}

// sweep deals whoever has no stall and gives every role owed. owed is how
// many are still to give, and trouble what an admin has to mend first.
func (m *Module) sweep(ctx context.Context, s server) (owed int, trouble string, err error) {
	// Looked at every time: a role deleted or given new powers since must
	// not be handed out, nor read as everyone having had it taken off.
	bad, err := m.look(ctx, s)
	if err != nil {
		return 0, "", err
	}
	if len(bad) > 0 {
		return 0, bad[0], nil
	}
	p, err := m.plan(ctx, s)
	if err != nil {
		return 0, "", err
	}
	now := m.now()
	for user, at := range deal(p.loads, p.fresh, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))) {
		is := placed{user: user, stall: at, at: now}
		p.write, p.give = append(p.write, is), append(p.give, is)
	}
	// Kept before any role is given: a restart from here on gives the rest.
	if err := savePlaced(ctx, m.db, s.id, p.write); err != nil {
		return 0, "", err
	}
	r, _ := m.client()
	write := func(do func() error) error {
		if err := m.guard.Allow(s.id, guard.FairRole); err != nil {
			return err
		}
		err := do()
		m.guard.Done(s.id, err)
		return err
	}
	owed = len(p.give) + len(p.strips)
	for _, x := range p.strips {
		err := write(func() error {
			return r.RemoveMemberRole(s.id, x.user, x.role, rest.WithCtx(ctx), rest.WithReason("fair: one team each"))
		})
		if err != nil && !status(err, http.StatusNotFound) {
			return owed, "", later(err)
		}
		owed--
	}
	for _, is := range p.give {
		err := write(func() error {
			return r.AddMemberRole(s.id, is.user, s.teams[is.stall].role, rest.WithCtx(ctx), rest.WithReason("fair: dealt a stall"))
		})
		switch {
		case status(err, http.StatusNotFound):
			// They left between the list and now.
			err = dropPlaced(ctx, m.db, s.id, is.user)
		case err == nil:
			is.worn = true
			err = savePlaced(ctx, m.db, s.id, []placed{is})
		}
		if err != nil {
			return owed, "", later(err)
		}
		owed--
	}
	if len(p.give) > 0 {
		m.log.Info("fair: dealt", "guild", s.id, "gave", len(p.give))
	}
	return owed, "", nil
}

// later is err, or nil when it's only the guard asking skua to wait: what
// is owed is given at the next turn.
func later(err error) error {
	if errors.Is(err, guard.ErrRateLimited) || errors.Is(err, guard.ErrCircuitOpen) {
		return nil
	}
	return err
}

func status(err error, code int) bool {
	re, ok := errors.AsType[*rest.Error](err)
	return ok && re.Response != nil && re.Response.StatusCode == code
}

// greet tells each team it's a team and the server that the fair is on,
// once, after the first deal.
func (m *Module) greet(ctx context.Context, s server) {
	first, err := claimGreeting(ctx, m.db, s.id)
	if err != nil {
		m.log.Warn("fair: telling the stalls", "guild", s.id, "err", err)
		return
	}
	m.change(s.id, false, func(s *server) { s.greeted = true })
	if !first {
		return
	}
	n, err := heads(ctx, m.db, s.id)
	if err != nil {
		m.log.Warn("fair: counting the stalls", "guild", s.id, "err", err)
	}
	open := fmt.Sprintf("the fair opens <t:%d:F>", s.opens.Unix())
	if !m.now().Before(s.opens) {
		open = "the fair is open"
	}
	for i, t := range s.teams {
		body := fmt.Sprintf("this is the **%s** stall, and the %d of you run it. %s. every night brings something a team has to work out together, and what you get right puts lights on the stall. nobody can do it alone, so talk to each other here\n-# the ladder is in <#%s>",
			stalls[i].name, n[i], open, s.channel)
		if err := m.send(ctx, s.id, t.channel, brand.Card(brand.ColorNotice, Name, stalls[i].name, body)); err != nil {
			m.log.Warn("fair: telling a stall", "guild", s.id, "stall", stalls[i].key, "err", err)
		}
	}
	if s.calls == 0 {
		return
	}
	body := "the midwinter fair comes to the pot square, with nine stalls and a team at each. she's dealt everyone who's been about lately a stall of their own. " + open +
		"\n-# no stall yet? be about on three days out of fourteen and she finds you one when the third is over"
	card := brand.Card(brand.ColorNotice, Name, "the teams are dealt", body, mineRow(discord.NewPrimaryButton))
	if err := m.send(ctx, s.id, s.calls, card); err != nil {
		m.log.Warn("fair: telling the server", "guild", s.id, "err", err)
	}
}

// mineRow is the button that tells whoever presses it their stall.
func mineRow(button func(label, customID string) discord.ButtonComponent) discord.ActionRowComponent {
	return discord.NewActionRow(button("which stall is mine", id+":mine"))
}
