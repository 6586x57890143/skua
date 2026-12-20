package fair

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// joinRow is the button that puts someone with no team on one.
func joinRow() discord.ActionRowComponent {
	return discord.NewActionRow(withEmoji(discord.NewPrimaryButton("join a team", id+":join"), "fair_present"))
}

// canJoin is whether s takes people putting themselves on a team at now.
func (s server) canJoin(now time.Time) bool { return s.dealt && !s.over(now) }

// join is the join a team button: whoever presses it with no team goes
// where players are shortest.
func (m *Module) join(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s := m.server(guild)
	switch {
	case !m.live(guild):
		return errShut
	case !s.dealt:
		return core.Tell("the teams haven't been picked yet. that happens before the fair opens")
	case !s.canJoin(m.now()):
		return core.Tell("the fair is over")
	case e.User().Bot:
		return core.Tell("bots don't play")
	}
	// A team role given by hand and not yet seen by the sweep is a team.
	if mem := e.Member(); mem != nil {
		for i, t := range s.teams {
			if t.role != 0 && slices.Contains(mem.RoleIDs, t.role) {
				return core.Tell(fmt.Sprintf("you're already on team **%s**", stalls[i].name))
			}
		}
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	say := func(color int, body string) error {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(color, Name, "your team", body))
	}
	m.placing.Lock()
	at, err := m.placeOne(ctx, guild, user)
	m.placing.Unlock()
	if told, ok := errors.AsType[core.Tell](err); ok {
		return say(brand.ColorWarn, told.Error())
	}
	if err != nil {
		return err
	}
	t := s.teams[at]
	said := fmt.Sprintf("you're on team **%s**. your team talks in <#%s>", stalls[at].name, t.channel)
	if !m.giveRole(ctx, guild, user, at, t.role) {
		said += "\n-# skua gives you the role in a few minutes"
	}
	if t.channel != 0 && m.live(guild) {
		if err := m.send(ctx, guild, t.channel, brand.Card(brand.ColorOK, Name, "a new teammate", fmt.Sprintf("<@%s> joined the team", user))); err != nil {
			m.log.Warn("fair: telling a team of a joiner", "guild", guild, "err", err)
		}
	}
	m.redraw(guild)
	return say(brand.ColorOK, said)
}

// giveRole gives a joiner their team's role and notes it, or leaves it for
// the sweep and says so.
func (m *Module) giveRole(ctx context.Context, guild, user snowflake.ID, at int, role snowflake.ID) bool {
	r, _ := m.client()
	if r == nil || role == 0 || !m.live(guild) || m.guard.Allow(guild, guard.FairRole) != nil {
		return false
	}
	err := r.AddMemberRole(guild, user, role, rest.WithCtx(ctx), rest.WithReason("fair: joined a team"))
	m.guard.Done(guild, err)
	if err != nil {
		m.log.Warn("fair: giving a joiner their role", "guild", guild, "err", err)
		return false
	}
	if err := savePlaced(ctx, m.db, guild, []placed{{user: user, stall: at, worn: true, at: m.now()}}); err != nil {
		m.log.Warn("fair: noting a joiner's role", "guild", guild, "err", err)
	}
	return true
}

const (
	// playingFor is how far back somebody played to count as playing, and
	// joinSlack how many more people than the smallest a team may have and
	// still take a joiner, so one quiet team doesn't take them all.
	playingFor = 72 * time.Hour
	joinSlack  = 5
)

// playing is how many at each stall pranked, cleaned up or did anything at
// the fair since.
func playing(ctx context.Context, db DB, guild snowflake.ID, since time.Time) (out [Stalls]int, err error) {
	rows, err := db.Query(ctx, `select m.stall, count(*) from fair_member m where m.guild_id = $1 and not m.out and not m.gone and (
		exists (select 1 from fair_prank p where p.guild_id = m.guild_id and p.user_id = m.user_id and p.at > $2)
		or exists (select 1 from fair_prank p where p.guild_id = m.guild_id and p.cleaned_by = m.user_id and p.cleaned_at > $2)
		or exists (select 1 from fair_deed d where d.guild_id = m.guild_id and d.user_id = m.user_id and d.at > $2)) group by m.stall`, int64(guild), since)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var at, n int
		if err := rows.Scan(&at, &n); err != nil {
			return out, err
		}
		if at >= 0 && at < Stalls {
			out[at] = n
		}
	}
	return out, rows.Err()
}

// shortest is the team a joiner goes to: whoever presses the button means
// to play, so it's the one with the fewest playing, then the fewest people,
// then drawn.
func shortest(size, keen [Stalls]int, r *rand.Rand) int {
	least := slices.Min(size[:])
	best := -1
	for _, i := range r.Perm(Stalls) {
		if size[i] > least+joinSlack {
			continue
		}
		if best < 0 || cmp.Or(cmp.Compare(keen[i], keen[best]), cmp.Compare(size[i], size[best])) < 0 {
			best = i
		}
	}
	return best
}

// placeOne puts user on the team that needs players most, and keeps it. m.placing
// is held, so neither another join nor a sweep deals them at the same time.
func (m *Module) placeOne(ctx context.Context, guild, user snowflake.ID) (int, error) {
	rows, err := loadPlaced(ctx, m.db, guild)
	if err != nil {
		return 0, err
	}
	if was, ok := rows[user]; ok {
		if was.out {
			return 0, core.Tell("an admin took you off your team, so ask one to put you back")
		}
		return 0, core.Tell(fmt.Sprintf("you're already on team **%s**", stalls[was.stall].name))
	}
	n, err := heads(ctx, m.db, guild)
	if err != nil {
		return 0, err
	}
	keen, err := playing(ctx, m.db, guild, m.now().Add(-playingFor))
	if err != nil {
		return 0, err
	}
	at := shortest(n, keen, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	return at, savePlaced(ctx, m.db, guild, []placed{{user: user, stall: at, at: m.now()}})
}
