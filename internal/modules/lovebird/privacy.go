package lovebird

import (
	"context"
	"errors"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/intents"
)

// privateID leads the custom ID of everything a member does with their own
// data.
const privateID = "lovebird-privacy"

func private(verb string) string { return privateID + ":" + verb }

// within is private from one of lovebird's own screens, so the way back is
// to lovebird. From /privacy it never is: lovebird may be off or elsewhere.
func within(verb string) string { return private(verb) + ":in" }

// Privacy is /privacy: seeing, copying and erasing what lovebird keeps. It
// is a module of its own with no page in /help, so no server can switch it
// off: a member's right to their data can't depend on lovebird being on,
// set up, or in an age-restricted channel.
type Privacy struct{ m *Module }

// Privacy is the module that goes beside m.
func (m *Module) Privacy() *Privacy { return &Privacy{m} }

func (*Privacy) Name() string               { return "privacy" }
func (*Privacy) Want() intents.Want         { return intents.Want{} }
func (*Privacy) Perms() discord.Permissions { return 0 }

func (x *Privacy) Commands() []core.Command {
	return []core.Command{{
		Create: discord.SlashCommandCreate{
			Name: "privacy", Description: "see, copy or erase what lovebird keeps about you here",
			Contexts: []discord.InteractionContextType{discord.InteractionContextTypeGuild},
		},
		Tier: core.Public,
		Run: func(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
			if e.GuildID() == nil {
				return core.Tell("that only works in a server")
			}
			p, err := x.m.book.mine(ctx, *e.GuildID(), e.User().ID)
			if err != nil && !errors.Is(err, errNone) {
				return err
			}
			return e.CreateMessage(x.m.privacy(p, private, false).create(), rest.WithCtx(ctx))
		},
	}}
}

func (x *Privacy) Components() []core.Component {
	return []core.Component{{ID: privateID, Run: x.press}}
}

func (x *Privacy) press(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if e.GuildID() == nil {
		return core.Tell("that only works in a server")
	}
	m := x.m
	show := func(s screen) error { return e.UpdateMessage(s.update(), rest.WithCtx(ctx)) }
	p, err := m.book.mine(ctx, *e.GuildID(), e.User().ID)
	if err != nil && !errors.Is(err, errNone) {
		return err
	}
	_, verb, _ := strings.Cut(e.Data.CustomID(), ":")
	verb, in := strings.CutSuffix(verb, ":in")
	link := private
	if in {
		link = within
	}
	switch {
	case verb == "notice":
		return show(m.notice(p, link, in))
	case p == nil || verb == "show":
		return show(m.privacy(p, link, in))
	case verb == "export":
		return m.export(ctx, e, p)
	case verb == "erase":
		return show(eraseScreen(link))
	case verb == "erased":
		if err := m.forget(ctx, p); err != nil {
			return err
		}
		return show(page("", "✓ it's all gone: your profile, your photos, your likes and your matches"))
	}
	return errOld
}
