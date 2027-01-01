package shoutout

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/modules/fix"
)

var (
	errAdmin = core.Tell("only this server's admins can change that")
	errOld   = core.Tell("that control is from an older skua; open /help again")
)

// Commands is none: it's all on the /help page.
func (*Module) Commands() []core.Command { return nil }

func (m *Module) Components() []core.Component { return []core.Component{{ID: name, Run: m.press}} }

func (m *Module) Modals() []core.Modal { return []core.Modal{{ID: name + ":add", Run: m.add}} }

// Report is the accounts this server shouts out, and the controls to add
// one or take one off.
func (m *Module) Report(guild snowflake.ID) core.Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	have := m.have[guild]
	var r core.Report
	drop := discord.StringSelectMenuComponent{CustomID: name + ":remove", Placeholder: "take an account off"}
	for _, s := range have {
		r.Notes = append(r.Notes, fmt.Sprintf("%s in <#%s> every %s, next <t:%d:R>", at(s.account), s.channel, core.Duration(time.Duration(s.hours)*time.Hour), s.next.Unix()))
		if why, ok := m.failed[key{guild, s.account}]; ok {
			r.Notes = append(r.Notes, "! "+why)
		}
		drop.Options = append(drop.Options, discord.StringSelectMenuOption{Label: "@" + s.account, Value: s.account})
	}
	r.Controls = append(r.Controls, discord.NewActionRow(discord.NewPrimaryButton("add an account", name+":add").WithDisabled(len(have) >= perGuild)))
	if len(have) > 0 {
		r.Controls = append(r.Controls, discord.NewActionRow(drop))
	}
	return r
}

// press is a control on the /help page.
func (m *Module) press(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return errAdmin
	}
	switch e.Data.CustomID() {
	case name + ":add":
		return e.Modal(form())
	case name + ":remove":
		if d, ok := e.Data.(discord.StringSelectMenuInteractionData); ok && len(d.Values) == 1 {
			return m.remove(ctx, e, d.Values[0])
		}
	}
	return errOld
}

func form() discord.ModalCreate {
	return discord.ModalCreate{
		CustomID: name + ":add",
		Title:    "shout out an x account",
		Components: []discord.LayoutComponent{
			discord.NewLabel("the x account", discord.TextInputComponent{CustomID: "account", Style: discord.TextInputStyleShort, Required: true, MaxLength: 60, Placeholder: "@name or its address"}),
			discord.NewLabel("the channel", discord.NewChannelSelectMenu("channel", "where the card goes").
				WithChannelTypes(discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews).WithRequired(true)),
			discord.NewLabel("hours between cards", discord.TextInputComponent{CustomID: "hours", Style: discord.TextInputStyleShort, Required: true, MaxLength: 3, Placeholder: "6"}).
				WithDescription(fmt.Sprintf("1 to %d. adding an account again changes its channel and hours", most)),
		},
	}
}

func reply(color int, body string) discord.MessageCreate {
	msg := discord.NewMessageCreateV2(brand.Card(color, name, "", body)).WithAllowedMentions(core.NoPings())
	msg.Flags |= discord.MessageFlagEphemeral
	return msg
}

// add is the form. It posts the first card before anything is kept, so an
// account x doesn't have or a channel skua can't post in is said straight
// away.
func (m *Module) add(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return errAdmin
	}
	account, ok := fix.XHandle(e.Data.Text("account"))
	if !ok {
		return core.Tell("that isn't an x account; use its @name or the address of its profile")
	}
	hours, err := strconv.Atoi(strings.TrimSpace(e.Data.Text("hours")))
	if err != nil || hours < 1 || hours > most {
		return core.Tell(fmt.Sprintf("the hours between cards are a number from 1 to %d", most))
	}
	channels := e.Data.Channels("channel")
	if len(channels) != 1 {
		return core.Tell("pick the channel the card goes in")
	}
	guild := *e.GuildID()
	have := m.kept(guild)
	s := shout{guild: guild, account: account, channel: channels[0].ID, hours: hours, next: m.now().Add(time.Duration(hours) * time.Hour)}
	var was shout
	if i := slices.IndexFunc(have, func(h shout) bool { return h.account == account }); i >= 0 {
		was = have[i]
	} else if len(have) >= perGuild {
		return core.Tell(fmt.Sprintf("a server can shout out %d accounts; take one off first", perGuild))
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
			m.forget(key{guild, account})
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

func (m *Module) remove(ctx context.Context, e *events.ComponentInteractionCreate, account string) error {
	guild := *e.GuildID()
	s, ok, err := drop(ctx, m.db, guild, account)
	if err != nil {
		return err
	}
	m.refresh(ctx, guild)
	if !ok {
		return core.Tell("that account is off already")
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
