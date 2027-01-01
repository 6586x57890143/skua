package marquee

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	"github.com/6586x57890143/skua/internal/when"
)

const (
	// slack is how long a night runs past its film: settling in, the
	// credits, the talk after.
	slack = 20 * time.Minute
	// guessRuntime is a film's length when TMDB doesn't know it.
	guessRuntime = 2 * time.Hour
	// synopsis is the most of a film's synopsis a card shows: TMDB's run a
	// few hundred characters, so in practice all of it.
	synopsis = 1500
	// leastAhead is how soon a night may start after it's scheduled.
	leastAhead = time.Minute
)

// runtime is how long f runs.
func runtime(f Film) time.Duration {
	if f.Runtime <= 0 {
		return guessRuntime
	}
	return time.Duration(f.Runtime) * time.Minute
}

// length is a runtime as a card says it: "1h 52m".
func length(minutes int) string {
	if minutes <= 0 {
		return ""
	}
	if minutes < 60 {
		return strconv.Itoa(minutes) + "m"
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}

// about is a film's facts line: "dir. Name · 1h 52m · drama, crime".
func about(f Film) string {
	var parts []string
	if f.Director != "" {
		parts = append(parts, "dir. "+f.Director)
	}
	if l := length(f.Runtime); l != "" {
		parts = append(parts, l)
	}
	if len(f.Genres) > 0 {
		g := f.Genres
		if len(g) > 3 {
			g = g[:3]
		}
		parts = append(parts, strings.Join(g, ", "))
	}
	return strings.Join(parts, " · ")
}

// head is a card's first line: marquee's emoji, its name and what the
// card is, as brand.Card writes it.
func head(what string) string {
	h := "**marquee** · " + what
	if e := brand.Mention("mod_marquee"); e != "" {
		h = e + " " + h
	}
	return h
}

// filmHead is a film's title block beside its poster: the card's head, the
// title and tagline, then its facts and cast. Discord sets a section's
// texts as separate paragraphs, the thumbnail to their right.
func filmHead(what string, f Film) discord.ContainerSubComponent {
	title := "## " + f.Name()
	if f.Tagline != "" {
		title += "\n-# " + clip(f.Tagline, 120)
	}
	facts := about(f)
	if len(f.Cast) > 0 {
		if facts != "" {
			facts += "\n"
		}
		facts += "**with** " + strings.Join(f.Cast, ", ")
	}
	if r := ratings(f); r != "" {
		if facts != "" {
			facts += "\n"
		}
		facts += r
	}
	texts := []discord.SectionSubComponent{discord.NewTextDisplay(head(what)), discord.NewTextDisplay(title)}
	if facts != "" {
		texts = append(texts, discord.NewTextDisplay(facts))
	}
	if p := f.ArtURL(); p != "" {
		return discord.NewSection(texts...).WithAccessory(discord.NewThumbnail(p).WithDescription(f.Name()))
	}
	var b strings.Builder
	for i, t := range texts {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(t.(discord.TextDisplayComponent).Content)
	}
	return discord.NewTextDisplay(b.String())
}

// still is a film's backdrop, full width, or nil when it has none.
func still(f Film) []discord.ContainerSubComponent {
	b := f.BackdropURL()
	if b == "" {
		return nil
	}
	return []discord.ContainerSubComponent{discord.NewMediaGallery(discord.MediaGalleryItem{
		Media: discord.UnfurledMediaItem{URL: b}, Description: "a still from " + f.Name(),
	})}
}

// withPoster is text beside the film's poster, or the text alone.
func withPoster(text string, f Film) discord.ContainerSubComponent {
	if p := f.ArtURL(); p != "" {
		return discord.NewSection(discord.NewTextDisplay(text)).WithAccessory(discord.NewThumbnail(p).WithDescription(f.Name()))
	}
	return discord.NewTextDisplay(text)
}

// links are a film's link buttons: letterboxd, to log it there, and the
// trailer.
func links(f Film) []discord.ActionRowSubComponent {
	out := []discord.ActionRowSubComponent{discord.NewLinkButton("log on letterboxd", f.Letterboxd()).WithEmoji(emojiOf("mq_diary"))}
	if t := f.TrailerURL(); t != "" {
		out = append(out, discord.NewLinkButton("trailer", t))
	}
	return out
}

// divider is a thin rule between a card's parts.
func divider() discord.ContainerSubComponent { return discord.NewSmallSeparator().WithDivider(true) }

// filmCard is /movie film: everything about one film, and what this
// server made of it, when it has.
func filmCard(f Film, standing string) discord.ContainerComponent {
	parts := []discord.ContainerSubComponent{filmHead("film", f)}
	parts = append(parts, still(f)...)
	if f.Overview != "" {
		parts = append(parts, discord.NewTextDisplay(clip(f.Overview, synopsis)))
	}
	if standing != "" {
		parts = append(parts, divider(), discord.NewTextDisplay(standing))
	}
	if f.Score > 0 {
		parts = append(parts, divider(), discord.NewTextDisplay("-# film data and art from tmdb, ratings from letterboxd and tmdb"))
	}
	row := append(links(f), discord.NewSecondaryButton("want to see", id+":want:"+strconv.FormatInt(f.ID, 10)).WithEmoji(emojiOf("mq_ballot")))
	parts = append(parts, discord.NewActionRow(row...))
	return discord.NewContainer(parts...).WithAccentColor(brand.ColorInfo)
}

// nightSection is a night in short: the film, when and who, by its poster.
func nightSection(n night, f Film) discord.ContainerSubComponent {
	text := "### " + f.Name() + "\n" + stamp(n.start) + "\n**host** <@" + n.host.String() + ">"
	if n.voice != 0 {
		text += " · **in** <#" + n.voice.String() + ">"
	}
	if a := about(f); a != "" {
		text += "\n-# " + a
	}
	return withPoster(text, f)
}

// nightCard is a night's card in the movie channel, as it stands now: the
// film beside its poster, its still, what it's about, then when and who,
// then the buttons. A night over loses its controls; one called off its
// still too.
func nightCard(n night, f Film, guild snowflake.ID, roleButton snowflake.ID) discord.ContainerComponent {
	what, color := "movie night", brand.ColorInfo
	when := "**starts** " + stamp(n.start)
	switch n.state {
	case live:
		what, color = "now showing", brand.ColorOK
		when = "**started** <t:" + strconv.FormatInt(n.start.Unix(), 10) + ":R> · **ends about** <t:" + strconv.FormatInt(n.end.Unix(), 10) + ":t>"
	case done:
		what = "shown"
		when = "**shown** <t:" + strconv.FormatInt(n.start.Unix(), 10) + ":D>"
	case cancelled:
		what, color = "called off", brand.ColorNotice
		when = "**was** ~~<t:" + strconv.FormatInt(n.start.Unix(), 10) + ":f>~~"
	case missed:
		what, color = "missed", brand.ColorNotice
		when = "**was** <t:" + strconv.FormatInt(n.start.Unix(), 10) + ":D> · skua was away and couldn't start it"
	}
	who := "**host** <@" + n.host.String() + ">"
	if n.voice != 0 {
		who += " · **in** <#" + n.voice.String() + ">"
	}
	if n.thread != 0 {
		who += " · **talk** <#" + n.thread.String() + ">"
	}
	parts := []discord.ContainerSubComponent{filmHead(what, f)}
	if n.state != cancelled && n.state != missed {
		parts = append(parts, still(f)...)
		if f.Overview != "" && (n.state == scheduled || n.state == live) {
			parts = append(parts, discord.NewTextDisplay(clip(f.Overview, synopsis)))
		}
	}
	parts = append(parts, divider(), discord.NewTextDisplay(when+"\n"+who))
	row := links(f)
	if n.event != 0 && (n.state == scheduled || n.state == live) {
		row = append(row, discord.NewLinkButton("event", "https://discord.com/events/"+guild.String()+"/"+n.event.String()))
	}
	if roleButton != 0 && (n.state == scheduled || n.state == live) {
		row = append(row, discord.NewSecondaryButton("ping me", id+":role:"+roleButton.String()).WithEmoji(emojiOf("mq_bell")))
	}
	parts = append(parts, discord.NewActionRow(row...))
	nid := strconv.FormatInt(n.id, 10)
	switch n.state {
	case scheduled:
		parts = append(parts, discord.NewActionRow(
			discord.NewPrimaryButton("start now", id+":night:"+nid+":start").WithEmoji(emojiOf("mq_clap")),
			discord.NewSecondaryButton("move", id+":night:"+nid+":move"),
			discord.NewDangerButton("call off", id+":night:"+nid+":cancel"),
		))
	case live:
		parts = append(parts, discord.NewActionRow(discord.NewSecondaryButton("end", id+":night:"+nid+":end")))
	}
	return discord.NewContainer(parts...).WithAccentColor(color)
}

// pings is the roles a night pings: its host's and the movie role.
func (m *Module) pings(n night) []snowflake.ID {
	var out []snowflake.ID
	if r := m.hostRole(n.guild, n.host); r != 0 {
		out = append(out, r)
	}
	if r := m.settingsOf(n.guild).movieRole; r != 0 && (len(out) == 0 || out[0] != r) {
		out = append(out, r)
	}
	return out
}

// pingLine is the roles as a line that pings them, and the mentions that
// let it ping exactly those and nobody else.
func pingLine(roles []snowflake.ID, text string) (string, *discord.AllowedMentions) {
	var b strings.Builder
	for _, r := range roles {
		b.WriteString("<@&" + r.String() + "> ")
	}
	b.WriteString(text)
	return b.String(), &discord.AllowedMentions{Parse: []discord.AllowedMentionType{}, Roles: roles}
}

// buttonRole is the role a night's ping me button hands out: the host's,
// or else the movie role.
func (m *Module) buttonRole(n night) snowflake.ID {
	if r := m.hostRole(n.guild, n.host); r != 0 {
		return r
	}
	return m.settingsOf(n.guild).movieRole
}

// schedule is /movie night.
func (m *Module) schedule(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	d := e.SlashCommandInteractionData()
	s := m.settingsOf(guild)
	if s.channel == 0 {
		return core.Tell("an admin needs to pick the movie channel on marquee's /help page first")
	}
	admin := m.Admin != nil && m.Admin(e)
	host := user
	if u, ok := d.OptUser("host"); ok && u.ID != user {
		if !admin {
			return core.Tell("only admins can schedule a night for someone else")
		}
		host = u.ID
	}
	if !admin && !m.isHost(guild, user) {
		return core.Tell("only hosts schedule nights; an admin makes you one with /movie host")
	}
	tz := when.Known(d.String("zone"))
	if d.String("zone") != "" && tz == "" {
		return core.Tell("skua doesn't know that timezone; pick one from the list")
	}
	if tz == "" {
		tz = zoneOf(ctx, m.db, user)
	}
	now := m.now()
	rd, ok := once(d.String("when"), now, when.Zone(tz))
	if !ok {
		return core.Tell("skua can't read that as one time; try fri 8pm or 7 dec 20:30")
	}
	if rd.At.Sub(now) < leastAhead || rd.At.Sub(now) > when.HorizonYr {
		return core.Tell("pick a time between a minute and a year from now")
	}
	var voice snowflake.ID
	if c, ok := d.OptChannel("voice"); ok {
		voice = c.ID
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	f, err := m.filmFor(ctx, d.String("film"))
	if err != nil {
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't reach tmdb; try again in a bit"))
	}
	_, card := m.nightMade(ctx, guild, host, f, rd.At, voice)
	return m.answer(ctx, e.ApplicationID(), e.Token(), card)
}

// nightMade makes a night and announces it. It's the night's id, 0 when it
// couldn't be made, and the card that answers whoever asked: /movie night,
// or a vote's winner scheduled from its card.
func (m *Module) nightMade(ctx context.Context, guild, host snowflake.ID, f Film, start time.Time, voice snowflake.ID) (int64, discord.ContainerComponent) {
	s := m.settingsOf(guild)
	n, err := insertNight(ctx, m.db, night{guild: guild, host: host, film: f.ID, start: start, end: start.Add(runtime(f) + slack), voice: voice, channel: s.channel})
	if err != nil {
		m.log.Warn("marquee: keeping a night", "err", err)
		return 0, tellOr(err, "skua couldn't keep that night; try again in a bit")
	}
	n, err = m.announce(ctx, n, f)
	if err != nil {
		// The card never went out: nobody knows of this night, so it isn't one.
		if _, cerr := claim(ctx, m.db, n.id, scheduled, cancelled, m.now()); cerr != nil {
			m.log.Warn("marquee: calling off a night that couldn't be posted", "err", cerr)
		}
		return 0, tellOr(err, "skua couldn't post in <#"+s.channel.String()+">; she needs to see it and send messages there")
	}
	m.hold(n)
	// Shown, it's off the watchlist.
	if err := unwatch(ctx, m.db, guild, f.ID); err != nil {
		m.log.Warn("marquee: clearing a watchlist film", "err", err)
	}
	text := "✓ **" + f.Name() + "** is on for " + stamp(n.start) + ", card in <#" + s.channel.String() + ">"
	if n.event == 0 {
		text += "\n-# no event: skua needs manage events to make one"
	}
	return n.id, brand.Card(brand.ColorOK, "marquee", "", text)
}

// announce posts a night's card with its pings and makes its event.
func (m *Module) announce(ctx context.Context, n night, f Film) (night, error) {
	r := m.client()
	if r == nil {
		return n, errors.New("marquee: not connected")
	}
	if err := m.guard.Allow(n.guild, guard.MessageSend); err != nil {
		return n, core.Tell("skua has posted too much here this hour; try again in a bit")
	}
	line, mentions := pingLine(m.pings(n), "")
	parts := []discord.LayoutComponent{nightCard(n, f, n.guild, m.buttonRole(n))}
	if line = strings.TrimSpace(line); line != "" {
		parts = append([]discord.LayoutComponent{discord.NewTextDisplay(line)}, parts...)
	}
	msg, err := r.CreateMessage(n.channel, discord.MessageCreate{
		Components: parts, Flags: discord.MessageFlagIsComponentsV2, AllowedMentions: mentions,
	}, rest.WithCtx(ctx))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil {
		if forbidden(err) {
			return n, core.Tell("skua can't post in <#" + n.channel.String() + ">; she needs to see it and send messages there")
		}
		return n, err
	}
	n.card = msg.ID
	n.event = m.makeEvent(ctx, n, f)
	if err := setPosted(ctx, m.db, n.id, n.card, n.event); err != nil {
		// Untracked, the card and event would sit there with nothing to
		// start or end them: take them down, and the night isn't one.
		m.takeDown(n)
		return n, err
	}
	if n.event != 0 {
		// The card first went out before its event existed: now it links it.
		m.redraw(ctx, n, f)
	}
	return n, nil
}

// makeEvent makes a night's server event, its cover the film's backdrop,
// and is its id, or 0 when skua can't.
func (m *Module) makeEvent(ctx context.Context, n night, f Film) snowflake.ID {
	r := m.client()
	if err := m.guard.Allow(n.guild, guard.EventWrite); err != nil {
		return 0
	}
	ev := discord.GuildScheduledEventCreate{
		Name:               clip(f.Name(), 100),
		Description:        clip(eventText(f), 1000),
		PrivacyLevel:       discord.ScheduledEventPrivacyLevelGuildOnly,
		ScheduledStartTime: n.start,
		ScheduledEndTime:   &n.end,
		EntityType:         discord.ScheduledEventEntityTypeExternal,
		EntityMetaData:     &discord.EntityMetaData{Location: "the movie channel"},
	}
	if n.voice != 0 {
		ev.EntityType, ev.ChannelID, ev.EntityMetaData = discord.ScheduledEventEntityTypeVoice, n.voice, nil
	}
	if b := tmdbImage(f.Backdrop, "w1280"); b != "" {
		if art, err := m.tmdb.art(ctx, b); err == nil {
			ev.Image = discord.NewIconRaw(discord.IconTypeJPEG, cover(art))
		} else {
			m.log.Warn("marquee: fetching an event's cover", "err", err)
		}
	}
	made, err := r.CreateGuildScheduledEvent(n.guild, ev, rest.WithCtx(ctx), rest.WithReason("marquee: a movie night"))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil {
		if forbidden(err) {
			m.note(n.guild, "skua needs manage events to put movie nights in the server's events")
		} else {
			m.log.Warn("marquee: making an event", "guild", n.guild, "err", err)
		}
		return 0
	}
	return made.ID
}

// eventText is an event's description: the film's facts and synopsis.
func eventText(f Film) string {
	text := about(f)
	if f.LBRating > 0 {
		text += fmt.Sprintf("\n%s %.1f on letterboxd", stars(f.LBRating), f.LBRating)
	}
	if f.Overview != "" {
		text += "\n\n" + f.Overview
	}
	return text + "\n\n" + f.Letterboxd()
}

// eventStatus moves a night's event on, if it has one.
func (m *Module) eventStatus(ctx context.Context, n night, status discord.ScheduledEventStatus) {
	if n.event == 0 {
		return
	}
	if err := m.guard.Allow(n.guild, guard.EventWrite); err != nil {
		return
	}
	_, err := m.client().UpdateGuildScheduledEvent(n.guild, n.event, discord.GuildScheduledEventUpdate{Status: &status}, rest.WithCtx(ctx), rest.WithReason("marquee: the night moved on"))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil && !gone(err) {
		m.log.Warn("marquee: moving an event on", "guild", n.guild, "err", err)
	}
}

// redraw edits a night's card to how the night stands. A card someone
// deleted stays deleted.
func (m *Module) redraw(ctx context.Context, n night, f Film) {
	if n.card == 0 {
		return
	}
	if err := m.guard.Allow(n.guild, guard.MessageSend); err != nil {
		return
	}
	_, err := m.client().UpdateMessage(n.channel, n.card, discord.MessageUpdate{
		Components:      &[]discord.LayoutComponent{nightCard(n, f, n.guild, m.buttonRole(n))},
		AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil && !gone(err) {
		m.log.Warn("marquee: redrawing a card", "guild", n.guild, "err", err)
	}
}

// begin starts a night: pings again, opens the thread, sets the event live.
func (m *Module) begin(ctx context.Context, n night) error {
	f, err := m.film(ctx, n.film)
	if err != nil {
		f = Film{ID: n.film, Title: "the film"}
	}
	// Started early, from the card: the night runs from now, not from when
	// it was planned.
	now := m.now()
	start, end := n.start, n.end
	early := now.Before(start)
	if early {
		start, end = now, now.Add(runtime(f)+slack)
	}
	n, err = claimStart(ctx, m.db, n.id, now, start, end)
	if err != nil {
		return err
	}
	m.hold(n)
	m.eventStatus(ctx, n, discord.ScheduledEventStatusActive)
	if early {
		m.eventEnd(ctx, n)
	}
	where := ""
	if n.voice != 0 {
		where = " in <#" + n.voice.String() + ">"
	}
	line, mentions := pingLine(m.pings(n), brand.Mention("mq_clap")+" **"+f.Name()+"** is starting"+where)
	if m.guard.Allow(n.guild, guard.MessageSend) == nil {
		create := discord.MessageCreate{Content: strings.TrimSpace(line), AllowedMentions: mentions}
		if n.card != 0 {
			create.MessageReference = &discord.MessageReference{MessageID: &n.card, FailIfNotExists: false}
		}
		_, err := m.client().CreateMessage(n.channel, create, rest.WithCtx(ctx))
		m.guard.Report(n.guild, guard.Struggling(err))
		if err != nil {
			m.log.Warn("marquee: the start ping", "guild", n.guild, "err", err)
		}
	}
	if n.card != 0 && n.thread == 0 && m.guard.Allow(n.guild, guard.MessageSend) == nil {
		th, err := m.client().CreateThreadFromMessage(n.channel, n.card, discord.ThreadCreateFromMessage{
			Name: clip(f.Name(), 80) + " (spoilers)", AutoArchiveDuration: discord.AutoArchiveDuration1w,
		}, rest.WithCtx(ctx), rest.WithReason("marquee: the night's talk"))
		m.guard.Report(n.guild, guard.Struggling(err))
		switch {
		case err == nil:
			n.thread = th.ID()
			if err := setThread(ctx, m.db, n.id, n.thread); err != nil {
				m.log.Warn("marquee: keeping a thread", "err", err)
			}
		case forbidden(err):
			m.note(n.guild, "skua needs create public threads in the movie channel to open a night's thread")
		default:
			m.log.Warn("marquee: opening a thread", "guild", n.guild, "err", err)
		}
	}
	m.redraw(ctx, n, f)
	return nil
}

// finish ends a night that ran: the event is done and the card says shown.
// A night that never started (skua was away through it) ends quietly.
func (m *Module) finish(ctx context.Context, n night) error {
	from, to := n.state, done
	switch from {
	case live:
	case scheduled:
		to = missed
	default:
		return errGone
	}
	n, err := claim(ctx, m.db, n.id, from, to, m.now())
	if err != nil {
		return err
	}
	m.drop(n.id)
	status := discord.ScheduledEventStatusCompleted
	if from == scheduled {
		// Discord only lets an event that never started be cancelled.
		status = discord.ScheduledEventStatusCancelled
	}
	m.eventStatus(ctx, n, status)
	f, err := m.film(ctx, n.film)
	if err != nil {
		f = Film{ID: n.film, Title: "the film"}
	}
	m.redraw(ctx, n, f)
	if to == done {
		m.wrapUp(ctx, n, f)
	} else {
		m.tally(n.id)
	}
	return nil
}

// callOff cancels a night that hasn't started, and its event unless the
// event is what was cancelled.
func (m *Module) callOff(ctx context.Context, n night, event bool) error {
	n, err := claim(ctx, m.db, n.id, scheduled, cancelled, m.now())
	if err != nil {
		return err
	}
	m.drop(n.id)
	m.tally(n.id)
	if event {
		m.eventStatus(ctx, n, discord.ScheduledEventStatusCancelled)
	}
	f, err := m.film(ctx, n.film)
	if err != nil {
		f = Film{ID: n.film, Title: "the film"}
	}
	m.redraw(ctx, n, f)
	return nil
}

// control is a night's own buttons, for its host and the server's admins.
func (m *Module) control(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	if len(parts) != 4 {
		return core.Tell("that button is from an older skua")
	}
	nid, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return core.Tell("that button is from an older skua")
	}
	n, err := getNight(ctx, m.db, nid)
	if err != nil || n.guild != *e.GuildID() {
		return core.Tell("skua has no such night")
	}
	if e.User().ID != n.host && (m.Admin == nil || !m.Admin(e)) {
		return core.Tell("only the night's host or an admin can do that")
	}
	if parts[3] == "move" {
		if n.state != scheduled {
			return core.Tell("that night already started")
		}
		return e.Modal(discord.ModalCreate{
			CustomID: moveID + ":" + parts[2],
			Title:    "move this night",
			Components: []discord.LayoutComponent{
				discord.NewLabel("when", discord.TextInputComponent{CustomID: "when", Style: discord.TextInputStyleShort, Required: true, MaxLength: 100, Placeholder: "fri 8pm or 7 dec 20:30"}).WithDescription(zoneNote(zoneOf(ctx, m.db, n.host))),
			},
		})
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if !m.take(n.id) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorNotice, "marquee", "", "skua is already moving that night on"))
	}
	defer m.release(n.id)
	var text string
	switch parts[3] {
	case "start":
		err, text = m.begin(ctx, n), "✓ started"
	case "end":
		err, text = m.finish(ctx, n), "✓ ended"
	case "cancel":
		err, text = m.callOff(ctx, n, true), "✓ called off"
	default:
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(nil, "that button is from an older skua"))
	}
	if errors.Is(err, errGone) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorNotice, "marquee", "", "that night already moved on"))
	}
	if err != nil {
		return err
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "", text))
}

// moved is the move form: a new time for a night that hasn't started.
func (m *Module) moved(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	nid, err := strconv.ParseInt(strings.TrimPrefix(e.Data.CustomID, moveID+":"), 10, 64)
	if err != nil || e.GuildID() == nil {
		return core.Tell("that form is from an older skua")
	}
	n, err := getNight(ctx, m.db, nid)
	if err != nil || n.guild != *e.GuildID() {
		return core.Tell("skua has no such night")
	}
	if e.User().ID != n.host && (m.Admin == nil || !m.Admin(e)) {
		return core.Tell("only the night's host or an admin can move it")
	}
	now := m.now()
	// In the host's zone, whoever moves it: the night is theirs.
	rd, ok := once(e.Data.Text("when"), now, when.Zone(zoneOf(ctx, m.db, n.host)))
	if !ok {
		return core.Tell("skua can't read that as one time; try fri 8pm or 7 dec 20:30")
	}
	start := rd.At
	if start.Sub(now) < leastAhead || start.Sub(now) > when.HorizonYr {
		return core.Tell("pick a time between a minute and a year from now")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	err = m.moveTo(ctx, n, start, true)
	if errors.Is(err, errGone) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorNotice, "marquee", "", "that night already started"))
	}
	if err != nil {
		return err
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "", "✓ moved to "+stamp(start)))
}

// eventTimes moves a night's event to the night's times.
func (m *Module) eventTimes(ctx context.Context, n night) {
	if n.event == 0 || m.guard.Allow(n.guild, guard.EventWrite) != nil {
		return
	}
	_, err := m.client().UpdateGuildScheduledEvent(n.guild, n.event, discord.GuildScheduledEventUpdate{ScheduledStartTime: &n.start, ScheduledEndTime: &n.end}, rest.WithCtx(ctx), rest.WithReason("marquee: the night moved"))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil && !gone(err) {
		m.log.Warn("marquee: moving an event", "err", err)
	}
}

// once is the first one-off time text reads as: a time picked from the
// list, or one typed the way /remind reads it.
func once(text string, now time.Time, loc *time.Location) (when.Reading, bool) {
	for _, rd := range when.Read(text, now, loc) {
		if rd.Rule.Once() {
			return rd, true
		}
	}
	return when.Reading{}, false
}

// zoneNote is which zone the move form reads a time in.
func zoneNote(tz string) string {
	if tz == "" {
		return "read in utc: the host hasn't set a zone in /remind"
	}
	return "read in the host's zone, " + strings.ToLower(tz)
}

// eventEnd moves a night's event end to the night's, after it started early.
func (m *Module) eventEnd(ctx context.Context, n night) {
	if n.event == 0 || m.guard.Allow(n.guild, guard.EventWrite) != nil {
		return
	}
	_, err := m.client().UpdateGuildScheduledEvent(n.guild, n.event, discord.GuildScheduledEventUpdate{ScheduledEndTime: &n.end}, rest.WithCtx(ctx), rest.WithReason("marquee: the night started early"))
	m.guard.Report(n.guild, guard.Struggling(err))
	if err != nil && !gone(err) {
		m.log.Warn("marquee: moving an event's end", "err", err)
	}
}

// takeDown deletes a night's card and cancels its event, for a night skua
// couldn't keep.
func (m *Module) takeDown(n night) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if n.card != 0 {
		if err := m.client().DeleteMessage(n.channel, n.card, rest.WithCtx(ctx)); err != nil && !gone(err) {
			m.log.Warn("marquee: taking a card down", "err", err)
		}
	}
	m.eventStatus(ctx, n, discord.ScheduledEventStatusCancelled)
}

// forbidden is a 403: skua lacks a permission.
func forbidden(err error) bool {
	re, ok := errors.AsType[*rest.Error](err)
	return ok && re.Response != nil && re.Response.StatusCode == http.StatusForbidden
}

// gone is a 404: what skua would change was deleted.
func gone(err error) bool {
	re, ok := errors.AsType[*rest.Error](err)
	return ok && re.Response != nil && re.Response.StatusCode == http.StatusNotFound
}
