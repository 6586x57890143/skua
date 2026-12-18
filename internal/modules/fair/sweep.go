package fair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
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

// run keeps every fair until ctx ends: a dealt one's teams, and the
// ladder, which counts down to the opening before the deal.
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

// turn starts a turn in every server with a ladder or teams, not still
// busy with its last.
func (m *Module) turn(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for g, s := range m.servers {
		if !s.dealt && s.channel == 0 || !m.on(g) || m.keeping[g] {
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
	m.regreet(ctx, s)
	m.mu.Lock()
	due := s.dealt && !now.Before(m.next[s.id]) && !s.over(now)
	m.mu.Unlock()
	if due {
		owed, trouble, err := m.sweep(ctx, s.id)
		wait := sweepEvery
		switch {
		case status(err, http.StatusForbidden):
			trouble = "discord won't let skua give out the team roles. she tries again every ten minutes"
		case err != nil:
			trouble, wait = "something went wrong talking to discord. she tries again in a minute", retryEvery
		case owed > 0:
			wait = retryEvery
		}
		if err != nil {
			m.log.Warn("fair: dealing", "guild", s.id, "err", err)
		}
		if err == nil && owed == 0 && trouble == "" {
			trouble = m.greet(ctx, s.id)
		}
		m.mu.Lock()
		m.next[s.id], m.trouble[s.id] = m.now().Add(wait), trouble
		m.mu.Unlock()
	}
	if !m.live(s.id) {
		return
	}
	m.clock(ctx, m.server(s.id))
	if err := m.hang(ctx, s.id); err != nil {
		m.log.Warn("fair: the ladder", "guild", s.id, "err", err)
	}
}

// strip is the roles to take off someone who has more than one team's,
// and the place they keep.
type strip struct {
	is    placed
	roles []snowflake.ID
}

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
		delete(rows, user)
		is := was
		rejoined := mem.JoinedAt != nil && mem.JoinedAt.After(was.at)
		switch {
		case known && was.worn && len(held) > 1 && slices.Contains(held, was.stall):
			// An admin put them on another team and left the old role on.
			// worn is only true once nothing else is, so a role skua still
			// owes taking off is never read as this.
			is.stall, is.byHand = held[0], true
			if held[0] == was.stall {
				is.stall = held[1]
			}
		case known && slices.Contains(held, was.stall):
		case len(held) > 0:
			is = placed{user: user, stall: held[rand.IntN(len(held))], byHand: true, at: now}
		case !known:
			if d := regs[user]; d > 0 {
				p.regulars++
				p.fresh = append(p.fresh, newcomer{user, d})
			}
			continue
		case was.worn && !rejoined:
			is.out = true
		}
		on := slices.Contains(held, is.stall)
		is.worn, is.gone = on && len(held) == 1, false
		if on {
			is.out = false
		}
		if known && rejoined {
			is.at = now
		}
		if len(held) > 1 {
			p.doubled++
			x := strip{is: is}
			for _, h := range held {
				if h != is.stall {
					x.roles = append(x.roles, s.teams[h].role)
				}
			}
			p.strips = append(p.strips, x)
		}
		if is != was {
			p.write = append(p.write, is)
		}
		if is.out {
			continue
		}
		if !on {
			p.give = append(p.give, is)
		}
		if d := regs[user]; d > 0 {
			p.regulars++
			p.loads[is.stall].size++
			p.loads[is.stall].days += d
		}
	}
	// Whoever is left of the rows isn't in the server any more.
	for _, was := range rows {
		if !was.gone {
			was.gone, was.worn = true, false
			p.write = append(p.write, was)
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
func (m *Module) sweep(ctx context.Context, guild snowflake.ID) (owed int, trouble string, err error) {
	s, bad, err := m.look(ctx, guild)
	if err != nil {
		return 0, "", err
	}
	if len(bad) > 0 {
		return 0, bad[0], nil
	}
	// Held until the deal is saved: a join in between would deal someone
	// the sweep is dealing too.
	m.placing.Lock()
	placing := true
	defer func() {
		if placing {
			m.placing.Unlock()
		}
	}()
	p, err := m.plan(ctx, s)
	if err != nil {
		return 0, "", err
	}
	// Looked at again after the members: a role deleted while they were
	// listed must not read as everyone having had it taken off.
	again, bad, err := m.look(ctx, guild)
	if err != nil {
		return 0, "", err
	}
	if len(bad) > 0 {
		return 0, bad[0], nil
	}
	if again.teams != s.teams {
		return 1, "", nil
	}
	now := m.now()
	for user, at := range deal(p.loads, p.fresh, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))) {
		is := placed{user: user, stall: at, at: now}
		p.write, p.give = append(p.write, is), append(p.give, is)
	}
	// Kept before any role is given: a restart from here on gives the rest.
	if err := savePlaced(ctx, m.db, guild, p.write); err != nil {
		return 0, "", err
	}
	m.placing.Unlock()
	placing = false
	r, _ := m.client()
	// write is one role given or taken, and left is whether they've left
	// the server since the list. A role that's unknown is an error: whoever
	// waits for it keeps their place.
	write := func(do func() error) (left bool, err error) {
		if err := m.guard.Allow(guild, guard.FairRole); err != nil {
			return false, err
		}
		err = do()
		m.guard.Done(guild, err)
		if re, ok := errors.AsType[*rest.Error](err); ok && re.Code == rest.JSONErrorCodeUnknownMember {
			return true, nil
		}
		return false, err
	}
	owed = len(p.give) + len(p.strips)
	settle := func(is placed, left bool) error {
		is.worn, is.gone = !left, left
		owed--
		return savePlaced(ctx, m.db, guild, []placed{is})
	}
	for _, x := range p.strips {
		left := false
		for _, role := range x.roles {
			if !m.live(guild) {
				return owed, "", nil
			}
			left, err = write(func() error {
				return r.RemoveMemberRole(guild, x.is.user, role, rest.WithCtx(ctx), rest.WithReason("fair: one team each"))
			})
			if err != nil {
				return owed, "", later(err)
			}
		}
		if err := settle(x.is, left); err != nil {
			return owed, "", err
		}
	}
	for _, is := range p.give {
		if !m.live(guild) {
			return owed, "", nil
		}
		left, err := write(func() error {
			return r.AddMemberRole(guild, is.user, s.teams[is.stall].role, rest.WithCtx(ctx), rest.WithReason("fair: dealt a stall"))
		})
		if err != nil {
			return owed, "", later(err)
		}
		if err := settle(is, left); err != nil {
			return owed, "", err
		}
	}
	if len(p.give) > 0 {
		m.log.Info("fair: dealt", "guild", guild, "gave", len(p.give))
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

// greet tells each team it's a team and the server that the teams are
// dealt, each once. One that fails is told at the next sweep, and the
// server once there's a channel for it; trouble is the last that failed.
func (m *Module) greet(ctx context.Context, guild snowflake.ID) (trouble string) {
	s := m.server(guild)
	if s.greeted == 1<<(Stalls+1)-1 {
		return ""
	}
	n, err := heads(ctx, m.db, guild)
	if err != nil {
		m.log.Warn("fair: counting the stalls", "guild", guild, "err", err)
		return ""
	}
	for who := 0; who <= Stalls; who++ {
		bit := 1 << who
		ch, card := s.greeting(who, n, m.now())
		if s.greeted&bit != 0 || ch == 0 || !m.live(guild) {
			continue
		}
		msg, err := m.sendID(ctx, guild, ch, card)
		if err != nil {
			m.log.Warn("fair: telling of the deal", "guild", guild, "channel", ch, "err", err)
			trouble = "she couldn't post in <#" + ch.String() + ">. she tries again every ten minutes"
			continue
		}
		m.change(guild, false, func(s *server) { s.greeted |= bit })
		if err := greeted(ctx, m.db, guild, bit); err != nil {
			m.log.Warn("fair: noting who was told", "guild", guild, "err", err)
		}
		if err := savePost(ctx, m.db, guild, greetKey(who), ch, msg); err != nil {
			m.log.Warn("fair: keeping a greeting", "guild", guild, "err", err)
		}
	}
	return trouble
}

// greetKey is where the greeting of a stall, or of the server at Stalls,
// is kept so it can be edited later.
func greetKey(who int) string { return fmt.Sprintf("greet:%d", who) }

// greeting is where the greeting of a stall, or of the server at Stalls,
// goes and what it says. n is how many are at each stall.
func (s server) greeting(who int, n [Stalls]int, now time.Time) (snowflake.ID, discord.ContainerComponent) {
	open := fmt.Sprintf("the fair starts <t:%d:F>", s.opens.Unix())
	if !now.Before(s.opens) {
		open = "the fair is running now"
	}
	if who == Stalls {
		return s.calls, brand.Card(brand.ColorNotice, Name, "the teams are picked",
			"the midwinter fair is here: nine teams playing over ten nights and new year's eve. everyone who's been active lately is on a team now. "+open+
				"\n-# not on a team? press the button and you can join one", mineRow(discord.NewPrimaryButton))
	}
	return s.teams[who].channel, brand.Card(brand.ColorNotice, Name, "team "+stalls[who].name,
		fmt.Sprintf("welcome to team **%s**. there are %d of you. %s. every night there's something your team has to work out together, and every right answer puts lights on your stall. nobody can do it alone, so talk it through here\n-# the leaderboard is in <#%s>",
			stalls[who].name, n[who], open, s.channel))
}

// regreet edits the greetings already up to say what greeting says now,
// once a boot, so new words reach cards that were posted before them. A
// team's that can't be found is sent again.
func (m *Module) regreet(ctx context.Context, s server) {
	m.mu.Lock()
	done := m.fresh[s.id]
	m.fresh[s.id] = true
	m.mu.Unlock()
	if done || s.greeted == 0 || s.over(m.now()) {
		return
	}
	n, err := heads(ctx, m.db, s.id)
	if err != nil {
		m.log.Warn("fair: counting the stalls", "guild", s.id, "err", err)
		return
	}
	for who := 0; who <= Stalls; who++ {
		if s.greeted&(1<<who) == 0 {
			continue
		}
		to, card := s.greeting(who, n, m.now())
		ch, msg, err := loadPost(ctx, m.db, s.id, greetKey(who))
		if err == nil && msg == 0 {
			ch, msg, err = m.adopt(ctx, s, who)
		}
		switch {
		case err == nil && msg == 0 && who < Stalls && to != 0:
			// Not found, or skua can't read the channel's history: the team
			// gets the greeting again. The server's channel is left be.
			if msg, err = m.sendID(ctx, s.id, to, card); err == nil {
				err = savePost(ctx, m.db, s.id, greetKey(who), to, msg)
			}
		case err == nil:
			err = m.editMessage(ctx, s.id, ch, msg, card)
		}
		if err != nil {
			m.log.Warn("fair: refreshing a greeting", "guild", s.id, "who", who, "err", err)
		}
	}
}

// adopt finds a greeting sent before greetings were kept, among the last
// hundred messages in its channel, and keeps it.
// ponytail: only for the greetings of december 2026; drop it after the fair.
func (m *Module) adopt(ctx context.Context, s server, who int) (snowflake.ID, snowflake.ID, error) {
	r, self := m.client()
	ch, _ := s.greeting(who, [Stalls]int{}, m.now())
	if r == nil || ch == 0 {
		return 0, 0, nil
	}
	mark := "the teams are dealt"
	if who < Stalls {
		mark = "this is the **" + stalls[who].name + "** stall"
	}
	msgs, err := r.GetMessages(ch, 0, 0, 0, 100, rest.WithCtx(ctx))
	if err != nil {
		return 0, 0, err
	}
	for _, g := range msgs {
		if b, _ := json.Marshal(g.Components); g.Author.ID == self && strings.Contains(string(b), mark) {
			return ch, g.ID, savePost(ctx, m.db, s.id, greetKey(who), ch, g.ID)
		}
	}
	return 0, 0, nil
}

// mineRow is the button that tells whoever presses it their stall.
func mineRow(button func(label, customID string) discord.ButtonComponent) discord.ActionRowComponent {
	return discord.NewActionRow(button("which team am i on", id+":mine"))
}
