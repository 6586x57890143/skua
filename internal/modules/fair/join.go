package fair

import (
	"context"
	"fmt"
	"math/rand/v2"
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
// where the teams are shortest, as the sweep would put them.
func (m *Module) join(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s := m.server(guild)
	switch {
	case !s.canJoin(m.now()) && !s.dealt:
		return core.Tell("the teams haven't been picked yet. that happens before the fair opens")
	case !s.canJoin(m.now()):
		return core.Tell("the fair is over")
	case e.User().Bot:
		return core.Tell("bots don't play")
	}
	m.setup.Lock()
	at, err := m.placeOne(ctx, guild, user)
	m.setup.Unlock()
	if err != nil {
		return err
	}
	t := s.teams[at]
	said := fmt.Sprintf("✓ you're on team **%s**. your team talks in <#%s>", stalls[at].name, t.channel)
	r, _ := m.client()
	if r == nil || t.role == 0 {
		said += "\n-# skua gives you the role in a few minutes"
	} else if err := m.guard.Allow(guild, guard.FairRole); err != nil {
		said += "\n-# skua gives you the role in a few minutes"
	} else {
		err := r.AddMemberRole(guild, user, t.role, rest.WithCtx(ctx), rest.WithReason("fair: joined a team"))
		m.guard.Done(guild, err)
		if err != nil {
			m.log.Warn("fair: giving a joiner their role", "guild", guild, "err", err)
			said += "\n-# skua gives you the role in a few minutes"
		} else if err := savePlaced(ctx, m.db, guild, []placed{{user: user, stall: at, worn: true, at: m.now()}}); err != nil {
			m.log.Warn("fair: noting a joiner's role", "guild", guild, "err", err)
		}
	}
	if t.channel != 0 {
		if err := m.send(ctx, guild, t.channel, brand.Card(brand.ColorOK, Name, "a new teammate", fmt.Sprintf("<@%s> joined the team", user))); err != nil {
			m.log.Warn("fair: telling a team of a joiner", "guild", guild, "err", err)
		}
	}
	m.redraw(guild)
	return e.CreateMessage(discord.MessageCreate{Content: said, Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// placeOne puts user on the team the sweep would, and keeps it. m.setup is
// held, so two joins at once can't both read the same shortest team.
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
	var loads [Stalls]load
	for i, size := range n {
		loads[i].size = size
	}
	at := deal(loads, []newcomer{{user, 1}}, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))[user]
	return at, savePlaced(ctx, m.db, guild, []placed{{user: user, stall: at, at: m.now()}})
}
