package lovebird

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// intro is the one thing lovebird says out loud: a card in its channel on
// what it is, the same for everyone, with a way in. It says nothing about
// who or how many are in it.
func intro() screen {
	s := page("", "## find your bird\ndating in this server, for people 18 and over. what the button opens is only for you to see", discord.NewSmallSeparator(), discord.NewTextDisplay(strings.Join([]string{
		"**how it goes**",
		"▸ build a nest: a couple of answers, photos if you like and three eggs, two true and one a cuckoo's, which is a lie",
		fmt.Sprintf("▸ she deals you up to %d people a day. a like is secret unless it's returned", perDay),
		"▸ photos are pixel art until you call the cuckoo's egg or the two of you match",
		"▸ match and you both get each other's discord name. the rest is up to you",
	}, "\n")), discord.NewSmallSeparator(), discord.NewTextDisplay(strings.Join([]string{
		"**good to know**",
		"▸ only people with an open nest here can be dealt yours",
		"▸ a moderator checks every photo before another member sees it, and you can block or report anyone you're dealt",
		"▸ /privacy has the whole notice, and gives you a copy of your profile or erases it whenever you like",
	}, "\n")))
	s.scene(together, nil)
	s.add(discord.NewActionRow(icon(discord.NewPrimaryButton("open lovebird", custom("start")), "like")))
	return s
}

// repost is an admin wanting the card at the bottom of its channel again.
func (m *Module) repost(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can post that")
	}
	s := m.settingsOf(*e.GuildID())
	if !s.ready() {
		return core.Tell("pick both channels first, and the card goes up by itself")
	}
	if err := e.CreateMessage(page("settings", "✓ its card goes up again in <#"+s.channel.String()+">").create(), rest.WithCtx(ctx)); err != nil {
		return err
	}
	m.post(ctx, e, true)
	return nil
}

// post puts the card right off the gateway's goroutine, and says so only
// if it couldn't.
func (m *Module) post(ctx context.Context, e *events.ComponentInteractionCreate, again bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	m.work.Go(func() {
		defer cancel()
		if err := m.hangCard(ctx, e.Client().Rest, *e.GuildID(), again); err != nil {
			m.log.Warn("lovebird: posting its card", "guild", *e.GuildID(), "err", err)
			m.followUp(ctx, e, "✗ skua couldn't post lovebird's card. lovebird works without it; let her send messages, embeds and files in its channel, then press \"post its card again\" on its /help page")
		}
	})
}

// hangCard leaves guild with one card in lovebird's channel, or none while
// it's shut. again takes down one that's already right and posts a new one.
func (m *Module) hangCard(ctx context.Context, r rest.Rest, guild snowflake.ID, again bool) error {
	m.posting.Lock()
	defer m.posting.Unlock()
	s := m.settingsOf(guild)
	want := snowflake.ID(0)
	if s.ready() {
		want = s.channel
	}
	if s.cardAt == want && (want == 0 || !again) {
		return nil
	}
	var up snowflake.ID
	if want != 0 {
		c := intro()
		m.paint(ctx, &c)
		msg := c.create()
		msg.Flags = msg.Flags.Remove(discord.MessageFlagEphemeral)
		if err := m.guard.Allow(guild, guard.MessageSend); err != nil {
			return err
		}
		sent, err := r.CreateMessage(want, msg, rest.WithCtx(ctx))
		m.guard.Done(guild, err)
		if err != nil {
			return err
		}
		up = sent.ID
	}
	if err := m.keepCard(ctx, guild, up, want); err != nil {
		m.takeDown(ctx, r, guild, want, up) // or nobody would know it's ours
		return err
	}
	m.takeDown(ctx, r, guild, s.cardAt, s.card)
	return nil
}

func (m *Module) keepCard(ctx context.Context, guild, card, at snowflake.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.set[guild] // its channels may have changed since
	s.card, s.cardAt = card, at
	if err := m.book.saveSettings(ctx, guild, s); err != nil {
		return err
	}
	m.set[guild] = s
	return nil
}

// takeDown deletes an old card. One left up still opens lovebird or says
// where it is, so failing is only logged.
func (m *Module) takeDown(ctx context.Context, r rest.Rest, guild, channel, card snowflake.ID) {
	if card == 0 {
		return
	}
	err := m.guard.Allow(guild, guard.MessageDelete)
	if err == nil {
		err = r.DeleteMessage(channel, card, rest.WithCtx(ctx))
		if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMessage, rest.JSONErrorCodeUnknownChannel) {
			err = nil // somebody already did
		}
		m.guard.Done(guild, err)
	}
	if err != nil {
		m.log.Warn("lovebird: taking down an old card", "guild", guild, "err", err)
	}
}
