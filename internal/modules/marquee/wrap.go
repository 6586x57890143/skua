package marquee

import (
	"context"
	"errors"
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
	"github.com/6586x57890143/skua/internal/guard"
)

// The enjoyer role skua makes when an admin picked none: red carpet, gold.
const (
	enjoyerName   = "real ass movie enjoyer"
	enjoyerGold   = 0xF2C14E
	enjoyerCarpet = 0xC2185B
)

// rateChoices are /movie log's ratings, ★★★★★ down to ½.
func rateChoices() []discord.ApplicationCommandOptionChoiceString {
	out := make([]discord.ApplicationCommandOptionChoiceString, 0, 10)
	for h := 10; h >= 1; h-- {
		out = append(out, discord.ApplicationCommandOptionChoiceString{Name: halfStars(h), Value: strconv.Itoa(h)})
	}
	return out
}

// here is what a server made of a film: its rating and how often it showed
// it, or "" when neither.
func here(avg float64, rated, shown int) string {
	var parts []string
	if rated > 0 {
		parts = append(parts, fmt.Sprintf("**here** %s %.1f · %d rated", stars(avg), avg, rated))
	}
	if shown > 0 {
		parts = append(parts, "shown "+strconv.Itoa(shown)+"×")
	}
	return strings.Join(parts, " · ")
}

// lbMembers is a film's rating among the server's linked letterboxd
// members, or "".
func lbMembers(avg float64, n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("**letterboxd here** %s %.1f · %d %s", stars(avg), avg, n, plural(n, "member", "members"))
}

// joined is lines, the empty ones left out.
func joined(lines ...string) string {
	var out []string
	for _, l := range lines {
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// halfStars is a rating as a member picks it: ½ to ★★★★★.
func halfStars(h int) string {
	return stars(float64(h) / 2)
}

// rateMenu is the wrap card's rating select.
func rateMenu(nid int64, f Film) discord.ContainerSubComponent {
	opts := make([]discord.StringSelectMenuOption, 0, 10)
	for h := 10; h >= 1; h-- {
		o := discord.StringSelectMenuOption{Label: halfStars(h), Value: strconv.Itoa(h)}
		if e := brand.ComponentEmoji("mq_star"); e != nil && h == 10 {
			o.Emoji = e
		}
		opts = append(opts, o)
	}
	return discord.NewActionRow(discord.NewStringSelectMenu(id+":rate:"+strconv.FormatInt(nid, 10), "rate "+clip(f.Name(), 80), opts...))
}

// wrapCard is a night's after-the-credits card: who came, what the server
// thinks so far, the rating select and what changed for the enjoyers.
func wrapCard(n night, f Film, cameBy []snowflake.ID, avg float64, rated int, gained, lost []snowflake.ID, diary []diaryLine) discord.ContainerComponent {
	text := head("after the credits") + "\n### " + f.Name()
	if len(cameBy) > 0 {
		text += "\n" + brand.Mention("mq_ticket") + " **came** " + mentions(cameBy) + " · " + strconv.Itoa(len(cameBy))
	} else if n.voice != 0 {
		text += "\n-# nobody sat through enough of it in <#" + n.voice.String() + "> to count"
	}
	if h := here(avg, rated, 0); h != "" {
		text += "\n" + h
	}
	if l := logged(diary); l != "" {
		text += "\n" + l
	}
	if r := ratings(f); r != "" {
		text += "\n" + r
	}
	parts := []discord.ContainerSubComponent{withPoster(strings.TrimSpace(text), f)}
	if lines := enjoyerLines(gained, lost); lines != "" {
		parts = append(parts, divider(), discord.NewTextDisplay(lines))
	}
	parts = append(parts, divider(), discord.NewTextDisplay("-# how was it? rate it here, and log it on letterboxd"),
		rateMenu(n.id, f), discord.NewActionRow(links(f)[0]))
	return discord.NewContainer(parts...).WithAccentColor(brand.ColorInfo)
}

func mentions(us []snowflake.ID) string {
	out := make([]string, len(us))
	for i, u := range us {
		out[i] = "<@" + u.String() + ">"
	}
	return strings.Join(out, " ")
}

// enjoyerLines are who became an enjoyer and who let it lapse.
func enjoyerLines(gained, lost []snowflake.ID) string {
	var lines []string
	icon := brand.Mention("mq_enjoyer")
	if icon == "" {
		icon = "✦"
	}
	if len(gained) > 0 {
		lines = append(lines, icon+" "+mentions(gained)+" "+plural(len(gained), "is a real ass movie enjoyer now", "are real ass movie enjoyers now"))
	}
	if len(lost) > 0 {
		lines = append(lines, "-# "+mentions(lost)+" let it lapse · coming back earns it again")
	}
	return strings.Join(lines, "\n")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// wrapUp is a night that ran to its end: what everyone sat through is
// written, who counts as an enjoyer recounted, and the wrap card posted.
func (m *Module) wrapUp(ctx context.Context, n night, f Film) {
	seconds := m.tally(n.id)
	if n.voice != 0 {
		if err := keepSeen(ctx, m.db, n.id, seconds); err != nil {
			m.log.Warn("marquee: keeping who came", "night", n.id, "err", err)
		}
		// From every count kept of it, this skua's and any other's.
		if err := settle(ctx, m.db, n.id, need(n, m.now())); err != nil {
			m.log.Warn("marquee: settling who came", "night", n.id, "err", err)
		}
	}
	cameBy, err := came(ctx, m.db, n.id)
	if err != nil {
		m.log.Warn("marquee: reading who came", "night", n.id, "err", err)
	}
	var gained, lost []snowflake.ID
	if n.voice != 0 {
		gained, lost = m.recount(ctx, n.guild)
	}
	avg, rated, _, _ := standing(ctx, m.db, n.guild, n.film)
	diary, _ := diaryFor(ctx, m.db, n.guild, n.film, n.start)
	if m.guard.Allow(n.guild, guard.MessageSend) != nil {
		return
	}
	create := discord.MessageCreate{
		Components:      []discord.LayoutComponent{wrapCard(n, f, cameBy, avg, rated, gained, lost, diary)},
		Flags:           discord.MessageFlagIsComponentsV2,
		AllowedMentions: core.NoPings(),
	}
	if n.card != 0 {
		create.MessageReference = &discord.MessageReference{MessageID: &n.card, FailIfNotExists: false}
	}
	msg, err := m.client().CreateMessage(n.channel, create, rest.WithCtx(ctx))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil {
		m.log.Warn("marquee: posting a wrap card", "guild", n.guild, "err", err)
		return
	}
	if err := setWrap(ctx, m.db, n.id, msg.ID, gained, lost); err != nil {
		m.log.Warn("marquee: keeping a wrap card", "err", err)
	}
}

// recount gives the enjoyer role to whoever now holds the streak and takes
// it from whoever skua gave it who no longer does. She never takes it from
// someone an admin gave it to.
func (m *Module) recount(ctx context.Context, guild snowflake.ID) (gained, lost []snowflake.ID) {
	s := m.settingsOf(guild)
	now, err := streak(ctx, m.db, guild, s.need, s.of)
	if err != nil {
		m.log.Warn("marquee: counting the streak", "err", err)
		return nil, nil
	}
	had, err := enjoyers(ctx, m.db, guild)
	if err != nil {
		m.log.Warn("marquee: reading enjoyers", "err", err)
		return nil, nil
	}
	for u := range now {
		if _, has := had[u]; !has {
			gained = append(gained, u)
		}
	}
	for u := range had {
		if !now[u] {
			lost = append(lost, u)
		}
	}
	// Made only when someone earns it; a lapse takes back the role it gave.
	var role snowflake.ID
	if len(gained) > 0 {
		if role, err = m.enjoyerRole(ctx, guild); err != nil {
			m.note(guild, "skua couldn't make the enjoyer role: she needs manage roles, or an admin picks one below")
			gained = nil
		}
	}
	slices.Sort(gained)
	slices.Sort(lost)
	if len(gained)+len(lost) == 0 {
		return nil, nil
	}
	at := m.now()
	keep := func(users []snowflake.ID, on bool) []snowflake.ID {
		var done []snowflake.ID
		for _, u := range users {
			if m.guard.Allow(guild, guard.MemberRole) != nil {
				break
			}
			opts := []rest.RequestOpt{rest.WithCtx(ctx), rest.WithReason("marquee: the movie night streak")}
			// A lapse takes back the role it gave, even after an admin
			// picked another.
			r := role
			if !on {
				r = had[u]
			}
			var err error
			if on {
				err = m.client().AddMemberRole(guild, u, r, opts...)
			} else {
				err = m.client().RemoveMemberRole(guild, u, r, opts...)
			}
			m.guard.Report(guild, guard.Struggling(err))
			switch {
			case err == nil, !on && gone(err):
				// Taken, or already gone with its role or its member.
			case on && unknownRole(err):
				// The role was deleted: the next recount makes another.
				m.forgetEnjoyerRole(ctx, guild, r)
				continue
			default:
				if forbidden(err) {
					m.note(guild, "skua can't hand out the enjoyer role: she needs manage roles above it")
				}
				m.log.Warn("marquee: the enjoyer role", "guild", guild, "err", err)
				continue
			}
			if err := setEnjoyer(ctx, m.db, guild, u, r, on, at); err != nil {
				m.log.Warn("marquee: keeping an enjoyer", "err", err)
				continue
			}
			done = append(done, u)
		}
		return done
	}
	return keep(gained, true), keep(lost, false)
}

// enjoyerRole is the server's enjoyer role: the one an admin picked, or the
// one skua makes the first time someone earns it, in red carpet and gold
// where the server's boosts allow a gradient and an icon.
func (m *Module) enjoyerRole(ctx context.Context, guild snowflake.ID) (snowflake.ID, error) {
	if r := m.settingsOf(guild).enjoyerRole; r != 0 {
		return r, nil
	}
	if err := m.guard.Allow(guild, guard.RoleWrite); err != nil {
		return 0, err
	}
	none := discord.Permissions(0)
	create := discord.RoleCreate{Name: enjoyerName, Permissions: &none, Hoist: true, Colors: discord.RoleColors{PrimaryColor: enjoyerGold}}
	if g, err := m.client().GetGuild(guild, false, rest.WithCtx(ctx)); err == nil {
		if slices.Contains(g.Features, discord.GuildFeatureEnhancedRoleColors) {
			carpet := enjoyerCarpet
			create.Colors.SecondaryColor = &carpet
		}
		if slices.Contains(g.Features, discord.GuildFeatureRoleIcons) {
			create.Icon = enjoyerIcon()
		}
	}
	made, err := m.client().CreateRole(guild, create, rest.WithCtx(ctx), rest.WithReason("marquee: for whoever comes to movie nights most"))
	m.guard.Report(guild, guard.Struggling(err))
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	s, ok := m.set[guild]
	if !ok {
		s = defaults()
	}
	s.enjoyerRole = made.ID
	m.set[guild] = s
	m.mu.Unlock()
	return made.ID, saveSettings(ctx, m.db, guild, s)
}

// forgetEnjoyerRole drops a deleted enjoyer role from the settings, so the
// next recount makes another.
func (m *Module) forgetEnjoyerRole(ctx context.Context, guild, role snowflake.ID) {
	m.mu.Lock()
	s, ok := m.set[guild]
	if !ok || s.enjoyerRole != role {
		m.mu.Unlock()
		return
	}
	s.enjoyerRole = 0
	m.set[guild] = s
	m.mu.Unlock()
	if err := saveSettings(ctx, m.db, guild, s); err != nil {
		m.log.Warn("marquee: forgetting a deleted role", "err", err)
	}
}

// unknownRole is Discord's 404 for a role that no longer exists.
func unknownRole(err error) bool {
	re, ok := errors.AsType[*rest.Error](err)
	return ok && re.Code == 10011
}

// enjoyerIcon is the role's icon: skua's mq_enjoyer art.
func enjoyerIcon() *discord.Icon {
	for _, e := range brand.Emojis() {
		if e.Key == "mq_enjoyer" {
			return discord.NewIconRaw(discord.IconTypePNG, e.PNG)
		}
	}
	return nil
}

// rated is the wrap card's select: a member's rating of the night's film.
func (m *Module) rated(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	d, ok := e.Data.(discord.StringSelectMenuInteractionData)
	if len(parts) != 3 || !ok || len(d.Values) != 1 {
		return core.Tell("that select is from an older skua")
	}
	nid, err := strconv.ParseInt(parts[2], 10, 64)
	half, herr := strconv.Atoi(d.Values[0])
	if err != nil || herr != nil || half < 1 || half > 10 {
		return core.Tell("that select is from an older skua")
	}
	n, err := getNight(ctx, m.db, nid)
	if err != nil || n.guild != *e.GuildID() {
		return core.Tell("skua has no such night")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := rate(ctx, m.db, n.guild, e.User().ID, n.film, half, n.id, m.now()); err != nil {
		return err
	}
	f, err := m.film(ctx, n.film)
	if err != nil {
		f = Film{ID: n.film, Title: "the film"}
	}
	m.rewrap(ctx, n, f)
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "",
		"✓ you gave **"+f.Name()+"** "+halfStars(half)+"\n-# it's logged here; log it on letterboxd too",
		discord.NewActionRow(links(f)[0])))
}

// rewrap redraws a wrap card with the server's rating as it stands.
func (m *Module) rewrap(ctx context.Context, n night, f Film) {
	if n.wrap == 0 || m.guard.Allow(n.guild, guard.MessageSend) != nil {
		return
	}
	cameBy, err := came(ctx, m.db, n.id)
	if err != nil {
		return
	}
	gained, lost, err := changes(ctx, m.db, n.id)
	if err != nil {
		return
	}
	avg, rated, _, _ := standing(ctx, m.db, n.guild, n.film)
	diary, err := diaryFor(ctx, m.db, n.guild, n.film, n.start)
	if err != nil {
		return
	}
	_, err = m.client().UpdateMessage(n.channel, n.wrap, discord.MessageUpdate{
		Components:      &[]discord.LayoutComponent{wrapCard(n, f, cameBy, avg, rated, gained, lost, diary)},
		AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil && !gone(err) {
		m.log.Warn("marquee: redrawing a wrap card", "err", err)
	}
}
