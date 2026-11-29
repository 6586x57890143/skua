package marquee

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// eventChanged follows a night's event changed in Discord's own UI: moved,
// started, ended, cancelled or deleted. Changes skua made herself find the
// night already where the event is, and do nothing.
func (m *Module) eventChanged(ev discord.GuildScheduledEvent, deleted bool) {
	m.mu.Lock()
	var n night
	found := false
	for _, o := range m.nights {
		if o.event == ev.ID && o.guild == ev.GuildID {
			n, found = o, true
			break
		}
	}
	m.mu.Unlock()
	if !found || !m.take(n.id) {
		return
	}
	go func() {
		defer m.release(n.id)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var err error
		switch {
		case deleted || ev.Status == discord.ScheduledEventStatusCancelled:
			if n.state == scheduled {
				n.event = 0 // gone already: nothing to cancel
				err = m.callOff(ctx, n)
			}
		case ev.Status == discord.ScheduledEventStatusActive && n.state == scheduled:
			err = m.begin(ctx, n)
		case ev.Status == discord.ScheduledEventStatusCompleted && n.state == live:
			err = m.finish(ctx, n)
		case ev.Status == discord.ScheduledEventStatusScheduled && n.state == scheduled && !ev.ScheduledStartTime.Equal(n.start):
			err = m.moveTo(ctx, n, ev.ScheduledStartTime, false)
		}
		if err != nil && !errors.Is(err, errGone) {
			m.log.Warn("marquee: following an event", "night", n.id, "err", err)
		}
	}()
}

// moveTo moves a night that hasn't started to start, its event too unless
// the event is what moved.
func (m *Module) moveTo(ctx context.Context, n night, start time.Time, event bool) error {
	f, err := m.film(ctx, n.film)
	if err != nil {
		f = Film{ID: n.film, Title: "the film"}
	}
	n, err = retime(ctx, m.db, n.id, start, start.Add(runtime(f)+slack))
	if err != nil {
		return err
	}
	m.hold(n)
	if event {
		m.eventTimes(ctx, n)
	}
	m.redraw(ctx, n, f)
	return nil
}

// calendar is the next nights as an .ics file, for any calendar app.
func (m *Module) calendar(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild := *e.GuildID()
	ns, err := upcoming(ctx, m.db, guild, 25)
	if err != nil {
		return err
	}
	if len(ns) == 0 {
		return core.Tell("nothing's scheduled to put in a calendar")
	}
	var films []Film
	for _, n := range ns {
		f, err := m.film(ctx, n.film)
		if err != nil {
			f = Film{ID: n.film, Title: "a film"}
		}
		films = append(films, f)
	}
	return e.CreateMessage(discord.MessageCreate{
		Components: []discord.LayoutComponent{brand.Card(brand.ColorInfo, "marquee", "calendar",
			strconv.Itoa(len(ns))+" "+plural(len(ns), "night", "nights")+" in a file any calendar opens. it doesn't follow changes: the server's events do",
			discord.NewFileComponent("attachment://movie-nights.ics"))},
		Files:           []*discord.File{discord.NewFile("movie-nights.ics", "", strings.NewReader(ics(guild, ns, films, m.now())))},
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		AllowedMentions: core.NoPings(),
	})
}

// ics is nights as an iCalendar file (RFC 5545), times in UTC.
func ics(guild snowflake.ID, ns []night, films []Film, now time.Time) string {
	stamp := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	var b strings.Builder
	line := func(s string) {
		// Folded at 75 octets, as the format asks: a folded line's leading
		// space counts among them.
		width := 75
		for len(s) > width {
			cut := width
			for cut > 0 && (s[cut]&0xC0) == 0x80 {
				cut--
			}
			b.WriteString(s[:cut] + "\r\n ")
			s, width = s[cut:], 74
		}
		b.WriteString(s + "\r\n")
	}
	esc := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`)
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//skua//marquee//EN")
	line("X-WR-CALNAME:movie nights")
	for i, n := range ns {
		f := films[i]
		line("BEGIN:VEVENT")
		line("UID:night-" + strconv.FormatInt(n.id, 10) + "@skua.lol")
		line("DTSTAMP:" + stamp(now))
		line("DTSTART:" + stamp(n.start))
		line("DTEND:" + stamp(n.end))
		line("SUMMARY:" + esc.Replace(f.Name()))
		line("DESCRIPTION:" + esc.Replace(strings.TrimSpace(about(f)+"\n\n"+f.Overview)))
		if n.event != 0 {
			line("URL:https://discord.com/events/" + guild.String() + "/" + n.event.String())
		}
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return b.String()
}

// logCommand is /movie log: a film a member watched, here and with a
// rating if they give one.
func (m *Module) logCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	d := e.SlashCommandInteractionData()
	half := 0
	if r, ok := d.OptString("rating"); ok {
		h, err := strconv.Atoi(r)
		if err != nil || h < 1 || h > 10 {
			return core.Tell("pick a rating from the list")
		}
		half = h
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	f, err := m.filmFor(ctx, d.String("film"))
	if err != nil {
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't reach tmdb; try again in a bit"))
	}
	guild, user, now := *e.GuildID(), e.User().ID, m.now()
	if err := logWatch(ctx, m.db, guild, user, f.ID, now); err != nil {
		return err
	}
	text := "✓ logged **" + f.Name() + "**"
	if half > 0 {
		if err := rate(ctx, m.db, guild, user, f.ID, half, 0, now); err != nil {
			return err
		}
		text += " · " + halfStars(half)
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "",
		text+"\n-# log it on letterboxd too",
		discord.NewActionRow(links(f)[0])))
}

// historyCommand is /movie history: the server's last nights, one host's
// or everyone's.
func (m *Module) historyCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	guild := *e.GuildID()
	host := snowflake.ID(0)
	if u, ok := e.SlashCommandInteractionData().OptUser("host"); ok {
		host = u.ID
	}
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	ns, err := history(ctx, m.db, guild, host, 10)
	if err != nil {
		return err
	}
	nights, hours, err := totals(ctx, m.db, guild, host)
	if err != nil {
		return err
	}
	what := "history"
	if host != 0 {
		what = "history · <@" + host.String() + ">"
	}
	if len(ns) == 0 {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorInfo, "marquee", what, "nothing shown yet"))
	}
	var lines []string
	var first Film
	for i, n := range ns {
		f, err := m.film(ctx, n.film)
		if err != nil {
			f = Film{ID: n.film, Title: "a film"}
		}
		if i == 0 {
			first = f
		}
		l := fmt.Sprintf("**%s** <t:%d:d>", f.Name(), n.start.Unix())
		if host == 0 {
			l += " · <@" + n.host.String() + ">"
		}
		if n.voice != 0 {
			l += " · " + strconv.Itoa(n.came) + " came"
		}
		if n.rated > 0 {
			l += fmt.Sprintf(" · %s %.1f", stars(n.avg), n.avg)
		}
		lines = append(lines, l)
	}
	body := fmt.Sprintf("%d %s, %.0f hours of film", nights, plural(nights, "night", "nights"), hours)
	card := discord.NewContainer(
		withPoster(head(what)+"\n"+body, first),
		divider(),
		discord.NewTextDisplay(strings.Join(lines, "\n")),
	).WithAccentColor(brand.ColorInfo)
	_, err = m.client().UpdateInteractionResponse(e.ApplicationID(), e.Token(), discord.MessageUpdate{
		Components:      &[]discord.LayoutComponent{card},
		Flags:           new(discord.MessageFlagIsComponentsV2),
		AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	return err
}
