package shoutout

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/modules/fix"
)

func (m *Module) Commands() []core.Command {
	least, longest, long := 1, most, 60
	account := discord.ApplicationCommandOptionString{Name: "account", Description: "the x account, like @name", Required: true, MaxLength: &long}
	return []core.Command{{
		Create: discord.SlashCommandCreate{
			Name:        name,
			Description: "post about an x account every few hours",
			Contexts:    []discord.InteractionContextType{discord.InteractionContextTypeGuild},
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "add", Description: "shout out an account, or change one you have", Options: []discord.ApplicationCommandOption{
					account,
					discord.ApplicationCommandOptionChannel{Name: "channel", Description: "where the card goes", Required: true, ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews}},
					discord.ApplicationCommandOptionInt{Name: "every", Description: "how many hours between cards", Required: true, MinValue: &least, MaxValue: &longest},
				}},
				discord.ApplicationCommandOptionSubCommand{Name: "remove", Description: "stop shouting out an account", Options: []discord.ApplicationCommandOption{account}},
				discord.ApplicationCommandOptionSubCommand{Name: "list", Description: "the accounts this server shouts out"},
			},
		},
		Tier: core.Admin,
		Run:  m.command,
	}}
}

func (m *Module) command(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if e.GuildID() == nil {
		return core.Tell("shoutout only works in a server")
	}
	d := e.SlashCommandInteractionData()
	sub := ""
	if d.SubCommandName != nil {
		sub = *d.SubCommandName
	}
	if sub == "list" {
		return m.list(ctx, e)
	}
	account, ok := fix.XHandle(d.String("account"))
	if !ok {
		return core.Tell("that isn't an x account; use its @name or the address of its profile")
	}
	if sub == "remove" {
		return m.remove(ctx, e, account)
	}
	return m.add(ctx, e, account)
}

func reply(color int, body string) discord.MessageCreate {
	msg := discord.NewMessageCreateV2(brand.Card(color, name, "", body)).WithAllowedMentions(core.NoPings())
	msg.Flags |= discord.MessageFlagEphemeral
	return msg
}

// add posts the first card before anything is kept, so an account x
// doesn't have or a channel skua can't post in is said straight away.
func (m *Module) add(ctx context.Context, e *events.ApplicationCommandInteractionCreate, account string) error {
	d := e.SlashCommandInteractionData()
	guild, hours := *e.GuildID(), min(max(d.Int("every"), 1), most)
	have, err := load(ctx, m.db, guild)
	if err != nil {
		return err
	}
	s := shout{guild: guild, account: account, channel: d.Channel("channel").ID, hours: hours, next: m.now().Add(time.Duration(hours) * time.Hour)}
	var was shout
	for _, h := range have {
		if h.account == account {
			was = h
		}
	}
	if was.account == "" && len(have) >= perGuild {
		return core.Tell(fmt.Sprintf("a server can shout out %d accounts; remove one first", perGuild))
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	r := e.Client().Rest
	m.spawn(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postBy)
		defer cancel()
		color, body := brand.ColorOK, fmt.Sprintf("✓ %s goes up in <#%s> every %s\n-# the first card is up now", at(account), s.channel, core.Duration(time.Duration(hours)*time.Hour))
		if err := m.post(ctx, r, s, was, save); err != nil {
			m.log.Warn("shoutout: a first card", "guild", guild, "account", account, "err", err)
			if was.account == "" {
				m.forget(key{guild, account})
			}
			color, body = brand.ColorError, "✗ "+why(err)+", so nothing changed"
		}
		if _, err := r.UpdateInteractionResponse(e.ApplicationID(), e.Token(), discord.NewMessageUpdateV2(brand.Card(color, name, "", body)).WithAllowedMentions(core.NoPings()), rest.WithCtx(ctx)); err != nil {
			m.log.Warn("shoutout: answering", "guild", guild, "err", err)
		}
	})
	return nil
}

func (m *Module) forget(k key) {
	m.mu.Lock()
	delete(m.failed, k)
	m.mu.Unlock()
}

func (m *Module) remove(ctx context.Context, e *events.ApplicationCommandInteractionCreate, account string) error {
	guild := *e.GuildID()
	s, ok, err := drop(ctx, m.db, guild, account)
	if err != nil {
		return err
	}
	if !ok {
		return core.Tell("this server doesn't shout out @" + account)
	}
	m.forget(key{guild, account})
	r := e.Client().Rest
	m.spawn(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postBy)
		defer cancel()
		m.takeDown(ctx, r, s)
	})
	return e.CreateMessage(reply(brand.ColorOK, "✓ skua won't shout out "+at(account)+" any more"))
}

func (m *Module) list(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	have, err := load(ctx, m.db, *e.GuildID())
	if err != nil {
		return err
	}
	if len(have) == 0 {
		return e.CreateMessage(reply(brand.ColorIdle, "no accounts yet. add one with /shoutout add"))
	}
	var lines []string
	for _, s := range have {
		lines = append(lines, fmt.Sprintf("%s in <#%s> every %s, next <t:%d:R>", at(s.account), s.channel, core.Duration(time.Duration(s.hours)*time.Hour), s.next.Unix()))
	}
	return e.CreateMessage(reply(brand.ColorInfo, strings.Join(lines, "\n")))
}
