package lovebird

import (
	"context"
	"errors"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// Every photo is looked at by a person before another member can see it,
// even as pixel art. book.photos is what holds that: it gives nothing
// unchecked, and every screen another member sees is made from it.

// refusals are why a moderator turns photos down, as the owner reads it.
var refusals = []choice{
	{"person", "it isn't clearly a photo of one person"},
	{"else", "it looks like somebody else"},
	{"child", "there's someone under 18 in it"},
	{"explicit", "it's sexual or shows too much"},
	{"gross", "it's violent, gross or hateful"},
	{"private", "it gives away an address, a number or the like"},
}

// maxRefused is how often before they can't send more: the check mustn't
// become a way to make staff look at things.
const maxRefused = 3

// develops tells the staff channel there are photos to check, and nothing
// about whose.
func (m *Module) develops(ctx context.Context, r rest.Rest, p *profile) error {
	if err := m.guard.Allow(p.guild, guard.MessageSend); err != nil {
		return err
	}
	embed, files := brand.Embed(brand.ColorLove, "lovebird: photos to check", "nobody else sees them until one of you has")
	_, err := r.CreateMessage(m.settingsOf(p.guild).mods, discord.MessageCreate{
		Embeds: []discord.Embed{embed}, Files: files, AllowedMentions: core.NoPings(),
		Components: []discord.LayoutComponent{discord.NewActionRow(discord.NewPrimaryButton("check them", custom("check", p.id.String())))},
	}, rest.WithCtx(ctx))
	m.guard.Done(p.guild, err)
	return err
}

// check is an admin going through somebody's new photos. They see the name
// and age on the profile, which the photos have to be believable for, and
// not the Discord account. batch is the upload they were shown: a decision
// about any other is refused.
func (m *Module) check(ctx context.Context, e *events.ComponentInteractionCreate, verb, arg, batch, why string) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can check photos")
	}
	pid, ok := parseID(arg)
	if !ok {
		return errOld
	}
	o, err := m.book.byID(ctx, *e.GuildID(), pid)
	if errors.Is(err, errNone) {
		return core.Tell("that profile is gone")
	}
	if err != nil {
		return err
	}
	if o.User == e.User().ID {
		return core.Tell("those are yours; another admin has to check them")
	}
	m.log.Info("lovebird: a moderator on photos", "guild", o.guild, "profile", o.id.String(), "moderator", e.User().ID, "did", verb)
	done := func(text string) error { return e.UpdateMessage(page("photos", text).update(), rest.WithCtx(ctx)) }
	switch verb {
	case "fine":
		if err := m.book.approve(ctx, o.id, batch); err != nil {
			return err
		}
		return done("✓ they're up")
	case "refuse":
		if label(refusals, why) == "" {
			return errOld
		}
		if err := m.book.refuse(ctx, o, batch, why); err != nil {
			return err
		}
		return done("✓ deleted, and they'll see why: " + label(refusals, why))
	case "illegal":
		// Only over the photos they were shown.
		if _, now, err := m.book.unseen(ctx, o); err != nil {
			return err
		} else if now == "" || now != batch {
			return errSwapped
		}
		// Barred before erased, so a failure between leaves them out.
		if err := m.book.bar(ctx, o.guild, o.User, m.now().AddDate(2, 0, 0)); err != nil {
			return err
		}
		if err := m.book.erase(ctx, o.id); err != nil {
			return err
		}
		return done("✓ erased, and <@" + o.User.String() + "> can't join again for two years\n! if it was sexual and may have been of someone under 18, report that account to discord and the police now. don't save it or send it to anyone")
	}
	photos, batch, err := m.book.unseen(ctx, o)
	if err != nil {
		return err
	}
	if len(photos) == 0 {
		return core.Tell("those are already dealt with")
	}
	text := "someone with no name yet"
	if o.basics() {
		text = "**" + plain(o.Name) + "**, says they're " + strconv.Itoa(o.Age)
	}
	s := page("photos to check", text+"\n-# yes to clear, clothed photos that could be of one adult that age. if you're not sure, turn them down; they can send others")
	notes, err := m.book.doubts(ctx, o)
	if err != nil {
		return err
	}
	for i, d := range notes {
		if l := label(doubts, d); l != "" {
			s.text("! photo " + strconv.Itoa(i+1) + " " + l)
		}
	}
	s.gallery(photos, true) // opened only on purpose
	menu := discord.NewStringSelectMenu(custom("refuse", arg, batch), "turn them down because")
	for _, c := range refusals {
		menu.Options = append(menu.Options, discord.NewStringSelectMenuOption(c.label, c.key))
	}
	s.add(discord.NewActionRow(menu), discord.NewActionRow(
		discord.NewSuccessButton("they're fine", custom("fine", arg, batch)),
		discord.NewDangerButton("illegal: erase and bar", custom("illegal", arg, batch)),
	))
	return e.CreateMessage(s.create(), rest.WithCtx(ctx))
}
