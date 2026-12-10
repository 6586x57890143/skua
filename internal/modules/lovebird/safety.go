package lovebird

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// reasons are what a member can say is wrong. "block" reports nothing.
var reasons = []choice{
	{"block", "nothing's wrong, just keep us apart"},
	{"minor", "they're under 18"},
	{"photos", "those photos aren't of them"},
	{"explicit", "something sexual or graphic"},
	{"harassment", "they're harassing me or someone else"},
	{"other", "something else"},
}

// grave is what hides a profile on one member's word until a moderator has
// looked; anything else takes holdAt members.
var grave = map[string]bool{"minor": true, "photos": true, "explicit": true}

const holdAt = 2

// someone is safetyForm's target when the member names them by Discord
// account instead of opening it from their card.
const someone = "someone"

func safetyForm(them string) discord.ModalCreate {
	f := modal("block or report", "safety:"+them)
	if them == someone {
		f.Title = "report someone"
		f.Components = append(f.Components, labelled("who?", "someone you matched with here, even if they're gone from your list", discord.UserSelectMenuComponent{CustomID: "who", MaxValues: 1, Required: true}))
	}
	f.Components = append(f.Components,
		labelled("what's going on?", "any of these keeps you two apart here; they aren't told", radios("reason", reasons, "", true)),
		labelled("anything a moderator should know", "they see this, not who wrote it", input("note", "", "", maxNote, discord.TextInputStyleParagraph, false)),
	)
	return f
}

// accused is who a report is about, or nil when there's nobody p could
// report: somebody whose card they were dealt, or by name, somebody they
// matched with. parted is the two being blocked already.
func (m *Module) accused(ctx context.Context, p *profile, d discord.ModalSubmitInteractionData, arg string) (o *profile, parted bool, err error) {
	if arg == someone {
		c, _ := d.Component("who")
		u, ok := c.(discord.UserSelectMenuComponent)
		if !ok || len(u.Values) != 1 {
			return nil, false, core.Tell("say who it's about")
		}
		o, err = m.book.mine(ctx, p.guild, u.Values[0])
	} else {
		pid, ok := parseID(arg)
		if !ok {
			return nil, false, errOld
		}
		o, err = m.book.byID(ctx, p.guild, pid)
	}
	var mine, theirs *card
	if err == nil {
		mine, err = m.book.card(ctx, p, o.id)
	}
	if err == nil && arg == someone {
		theirs, err = m.book.card(ctx, o, p.id)
	}
	if errors.Is(err, errNone) || err == nil && arg == someone && (mine.Verdict != liked || theirs.Verdict != liked) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	set, err := m.book.blocks(ctx, p.guild)
	return o, m.book.blocked(set, p.guild, p.User, o.User), err
}

// report outlasts a block, so nobody gets out of one by unmatching first.
// What it says back is the same whether the other blocked them, erased
// themselves or was never here, and once two are parted a report alone no
// longer hides a profile: it would be a way to get back at whoever blocked.
func (m *Module) report(ctx context.Context, e *events.ModalSubmitInteractionCreate, v visitor, p *profile, arg string) error {
	reason := chosen(e.Data, "reason", reasons)
	if reason == "" {
		return core.Tell("say what's going on")
	}
	o, parted, err := m.accused(ctx, p, e.Data, arg)
	if err != nil {
		return err
	}
	quiet := o == nil || parted || arg == someone
	lead := "✓ blocked; you won't see each other here again"
	if o != nil {
		// Apart first: whatever fails after this, they're safe from each other.
		if err := m.book.block(ctx, p.guild, p.User, o.User, m.now()); err != nil {
			return err
		}
	}
	if o != nil && reason != "block" {
		// Kept as written: a report quoting a slur has to be able to.
		note := strings.TrimSpace(e.Data.Text("note"))
		if r := []rune(note); len(r) > maxNote {
			note = string(r[:maxNote])
		}
		n, state, news, err := m.book.file(ctx, o, p.User, reason, note, grave[reason] && !parted, m.now())
		if err != nil {
			return fmt.Errorf("%w: %w", core.Tell("you're blocked from each other, but the report didn't go through; tell an admin"), err)
		}
		lead = "✓ reported and blocked; a moderator will look at it"
		// Saying it again changes the report, not how many cards staff get.
		if !news {
			m.log.Info("lovebird: a report was changed", "guild", o.guild)
		} else if err := m.alert(ctx, e.Client().Rest, o, reason, n, state); err != nil {
			m.log.Error("lovebird: a report didn't reach the staff channel", "guild", o.guild, "err", err)
			lead = "✓ reported and blocked, but skua couldn't post in the staff channel; tell an admin there's one waiting on lovebird's /help page"
		}
	}
	if quiet {
		lead = "✓ sent. if you met them here and they haven't left, you're kept apart and a moderator sees any report. if it's urgent, tell an admin too"
	}
	if p.state != open {
		return m.matches(ctx, v, p, lead, "")
	}
	return m.deck(ctx, v, p, lead, nil)
}

// standing is a reported profile's state for staff.
func standing(state string) string {
	switch state {
	case open:
		return "still in the deck"
	case held:
		return "hidden for now"
	}
	return "not in the deck"
}

// alert tells the staff channel there's something to look at and nothing
// about who: a channel keeps its history, and a profile shouldn't be in it.
func (m *Module) alert(ctx context.Context, r rest.Rest, o *profile, reason string, n int, state string) error {
	if err := m.guard.Allow(o.guild, guard.MessageSend); err != nil {
		return err
	}
	embed, files := brand.Embed(brand.ColorWarn, "lovebird: a profile was reported", "")
	inline := true
	embed.Fields = []discord.EmbedField{
		{Name: "profile", Value: standing(state), Inline: &inline}, {Name: "reports", Value: strconv.Itoa(n), Inline: &inline}, {Name: "reason", Value: label(reasons, reason)},
	}
	embed.Footer = &discord.EmbedFooter{Text: "lovebird · open it only if you're going to deal with it"}
	_, err := r.CreateMessage(m.settingsOf(o.guild).mods, discord.MessageCreate{
		Embeds: []discord.Embed{embed}, Files: files, AllowedMentions: core.NoPings(),
		Components: []discord.LayoutComponent{discord.NewActionRow(discord.NewPrimaryButton("review", custom("review", o.id.String())))},
	}, rest.WithCtx(ctx))
	m.guard.Done(o.guild, err)
	return err
}

// moderate is an admin dealing with a report. A profile opens only while
// it has one, and every look is logged by who looked.
//
// seen is a mark of the reports the moderator was shown. Clearing is
// refused once there's another, which they haven't read.
func (m *Module) moderate(ctx context.Context, e *events.ComponentInteractionCreate, verb, arg, seen string) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can look at a report")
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
		return core.Tell("that one's about you; another admin has to look at it")
	}
	list, mark, err := m.book.reports(ctx, o)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errSettled
	}
	m.log.Info("lovebird: a moderator on a report", "guild", o.guild, "profile", o.id.String(), "moderator", e.User().ID, "did", verb)
	switch verb {
	case "clear":
		if err := m.book.settle(ctx, o, seen); err != nil {
			return err
		}
		return e.UpdateMessage(page("report", "✓ cleared. if it was hidden, they can open it again from their nest").update(), rest.WithCtx(ctx))
	case "remove":
		// Barred before erased, so a failure between leaves them out.
		if err := m.book.bar(ctx, o.guild, o.User, m.now().AddDate(2, 0, 0)); err != nil {
			return err
		}
		if err := m.book.erase(ctx, o.id); err != nil {
			return err
		}
		return e.UpdateMessage(page("report", "✓ erased, and <@"+o.User.String()+"> can't join again for two years\n-# /lovebird-unbar undoes that. if someone may be under 18 or in danger, report it to discord as well").update(), rest.WithCtx(ctx))
	}
	photos, err := m.book.album(ctx, o, true)
	if err != nil {
		return err
	}
	s := page("report", "this is <@"+o.User.String()+">")
	s.color = brand.ColorWarn
	// Every reason is counted, and the newest few notes shown: Discord
	// takes 4000 characters a message.
	var t strings.Builder
	for _, why := range reasons {
		n := 0
		for _, r := range list {
			if r.reason == why.key {
				n++
			}
		}
		if n > 0 {
			fmt.Fprintf(&t, "▸ %s · %d\n", why.label, n)
		}
	}
	notes := 0
	for _, r := range list {
		if r.note != "" && notes < 4 {
			notes++
			t.WriteString(quote(r.note) + "\n")
		}
	}
	s.text(strings.TrimSuffix(t.String(), "\n"))
	s.gallery(photos, true) // a reported picture opens only on purpose
	s.who(o)
	if o.laid() {
		s.told(o)
	}
	s.add(discord.NewActionRow(discord.NewSuccessButton("nothing wrong", custom("clear", arg, mark)), discord.NewDangerButton("erase and bar", custom("remove", arg))))
	return e.CreateMessage(s.create(), rest.WithCtx(ctx))
}

// queue is every profile with a report open or photos to check, for a staff card that never
// arrived or was deleted.
func (m *Module) queue(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can look at a report")
	}
	list, err := m.book.waiting(ctx, *e.GuildID())
	if err != nil {
		return err
	}
	photos, err := m.book.unchecked(ctx, *e.GuildID())
	if err != nil {
		return err
	}
	if len(list)+len(photos) == 0 {
		return e.CreateMessage(page("waiting", "✓ nothing is waiting").create(), rest.WithCtx(ctx))
	}
	s := page("waiting", "these are waiting for someone to look, oldest first")
	if len(photos) > 0 {
		menu := discord.NewStringSelectMenu(custom("check"), "photos to check")
		for i, id := range photos {
			menu.Options = append(menu.Options, discord.NewStringSelectMenuOption("photos "+strconv.Itoa(i+1), id.String()))
		}
		s.add(discord.NewActionRow(menu))
	}
	if len(list) == 0 {
		return e.CreateMessage(s.create(), rest.WithCtx(ctx))
	}
	menu := discord.NewStringSelectMenu(custom("review"), "reports")
	for _, w := range list {
		menu.Options = append(menu.Options, discord.NewStringSelectMenuOption(label(reasons, w.reason), w.id.String()).WithDescription(fmt.Sprintf("%d in all, %s", w.n, standing(w.state))))
	}
	s.add(discord.NewActionRow(menu))
	return e.CreateMessage(s.create(), rest.WithCtx(ctx))
}

func (m *Module) unbar(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if e.GuildID() == nil {
		return core.Tell("that only works in a server")
	}
	u := e.SlashCommandInteractionData().User("member")
	was, err := m.book.unbar(ctx, *e.GuildID(), u.ID)
	if err != nil {
		return err
	}
	text := "they weren't barred from lovebird"
	if was {
		m.log.Info("lovebird: a bar lifted", "guild", *e.GuildID(), "moderator", e.User().ID)
		text = "✓ <@" + u.ID.String() + "> can join lovebird again"
	}
	// Someone who gave an age under 18 is out of every server, so it's not
	// for one server's admin to say they're older.
	if m.Keeper != nil && m.Keeper(e.User().ID) {
		all, err := m.book.unbar(ctx, everywhere, u.ID)
		if err != nil {
			return err
		}
		if all {
			m.log.Info("lovebird: a bar from every server lifted", "keeper", e.User().ID)
			text = "✓ <@" + u.ID.String() + "> can join lovebird again, in any server"
		}
	}
	still, err := m.book.barred(ctx, *e.GuildID(), u.ID, m.now())
	if err != nil {
		return err
	}
	if still {
		text = "they're barred in every server, so only skua's keeper can let them back"
	}
	return e.CreateMessage(page("", text).create(), rest.WithCtx(ctx))
}

// Report is this server's lovebird for its admins: where it lives, and
// never how many use it, which in a small server is as good as who.
func (m *Module) Report(guild snowflake.ID) core.Report {
	s := m.settingsOf(guild)
	menu := func(key, hint string, at snowflake.ID) discord.ContainerSubComponent {
		c := discord.ChannelSelectMenuComponent{CustomID: custom("set", key), Placeholder: hint, ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText}, MinValues: new(0), MaxValues: 1}
		if at != 0 {
			c.DefaultValues = []discord.SelectMenuDefaultValue{discord.NewSelectMenuDefaultChannel(at)}
		}
		return discord.NewActionRow(c)
	}
	post := discord.NewSecondaryButton("post its card again", custom("card")).WithDisabled(!s.ready())
	r := core.Report{Controls: []discord.ContainerSubComponent{
		menu("channel", "its channel, which has to be age-restricted", s.channel), menu("mods", "where reports and photos to check go, for staff only", s.mods),
		discord.NewActionRow(discord.NewSecondaryButton("reports and photos waiting", custom("queue")), post, discord.NewSecondaryButton("photo check, for skua's keeper", custom("eye"))),
	}}
	looks := "staff"
	if m.eye.Load() != nil {
		looks = "ai, then staff"
	}
	if !s.ready() {
		r.Notes = append(r.Notes, "-# shut until it has an age-restricted channel and a staff channel: pick them below")
		return r
	}
	r.Rows = [][2]string{{"channel", "<#" + s.channel.String() + ">"}, {"reports", "<#" + s.mods.String() + ">"}, {"photos", looks}}
	return r
}

func (m *Module) setting(ctx context.Context, e *events.ComponentInteractionCreate, what string) error {
	if e.GuildID() == nil || m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can change that")
	}
	d, ok := e.Data.(discord.ChannelSelectMenuInteractionData)
	if !ok || what != "channel" && what != "mods" {
		return errOld
	}
	guild := *e.GuildID()
	var picked snowflake.ID
	if len(d.Values) == 1 {
		picked = d.Values[0]
		ch, err := e.Client().Rest.GetChannel(picked, rest.WithCtx(ctx))
		if err != nil {
			return fmt.Errorf("%w: %w", core.Tell("skua can't see that channel; let her in and pick it again"), err)
		}
		text, ok := ch.(discord.GuildTextChannel)
		if !ok || text.GuildID() != guild {
			return core.Tell("pick a text channel in this server")
		}
		if what == "channel" && !text.NSFW() {
			return core.Tell("that channel isn't age-restricted; turn that on in its settings first, then pick it again")
		}
		if what == "mods" {
			// The everyone role has the server's own ID, and what the channel
			// says of it beats what the server does.
			all, err := e.Client().Rest.GetRole(guild, guild, rest.WithCtx(ctx))
			if err != nil {
				return fmt.Errorf("%w: %w", core.Tell("skua couldn't check who sees that channel; try again"), err)
			}
			sees := all.Permissions
			if o, ok := text.PermissionOverwrites().Role(guild); ok {
				sees = sees.Remove(o.Deny).Add(o.Allow)
			}
			if sees.Has(discord.PermissionViewChannel) || all.Permissions.Has(discord.PermissionAdministrator) {
				return core.Tell("everyone can see that channel; pick one only staff can")
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, said := m.set[guild], "✓ reports go to <#"+picked.String()+">"
	if what == "mods" {
		s.mods = picked
	} else {
		s.channel, said = picked, "✓ lovebird lives in <#"+picked.String()+">"
	}
	if err := m.book.saveSettings(ctx, guild, s); err != nil {
		return err
	}
	m.set[guild] = s
	switch {
	case picked == 0:
		said = "✓ lovebird is shut until both channels are set"
	case !s.ready():
		said += "\n-# it's shut until both channels are set"
	case s.cardAt != s.channel:
		said += "\n-# a card that explains it goes up in <#" + s.channel.String() + ">"
	}
	if err := e.CreateMessage(page("settings", said).create(), rest.WithCtx(ctx)); err != nil {
		m.log.Warn("lovebird: answering a setting", "err", err)
	}
	m.post(ctx, e, false)
	return nil
}
