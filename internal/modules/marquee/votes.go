package marquee

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"sync"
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
	// mostCandidates is how many films a vote is between: a gallery shows
	// five posters in a tidy row.
	mostCandidates = 5
	// voteFor is how long a vote runs when its opener doesn't say.
	voteFor = 24 * time.Hour
	// tallyEvery is the most often a vote's card is redrawn as votes come
	// in: a busy vote is redrawn once every ten seconds, not once a vote.
	tallyEvery = 10 * time.Second
	// vscheduleID is the form that schedules a vote's winner.
	vscheduleID = "marquee-vsched"
	// voteClosed is a vote that's done; voteScheduled one whose winner is
	// a night now.
	voteClosed    = "closed"
	voteScheduled = "scheduled"
)

// wantCommand is /movie want: a film onto your watchlist here, or off it.
func (m *Module) wantCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	f, err := m.filmFor(ctx, e.SlashCommandInteractionData().String("film"))
	if err != nil {
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't reach tmdb; try again in a bit"))
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), m.toggleWant(ctx, *e.GuildID(), e.User().ID, f))
}

// toggleWant puts a film on a member's watchlist or takes it off, and is
// the card that says so.
func (m *Module) toggleWant(ctx context.Context, guild, user snowflake.ID, f Film) discord.ContainerComponent {
	on, err := want(ctx, m.db, guild, user, f.ID, m.now())
	if err != nil {
		m.log.Warn("marquee: the watchlist", "err", err)
		return tellOr(err, "skua couldn't keep that; try again in a bit")
	}
	text := "✓ **" + f.Name() + "** is on your watchlist here; the most wanted go to the vote"
	if !on {
		text = "✓ **" + f.Name() + "** is off your watchlist"
	}
	return brand.Card(brand.ColorOK, "marquee", "", text)
}

// wantPress is a film card's want to see button.
func (m *Module) wantPress(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	if len(parts) != 3 {
		return core.Tell("that button is from an older skua")
	}
	fid, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return core.Tell("that button is from an older skua")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	f, err := m.film(ctx, fid)
	if err != nil {
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't reach tmdb; try again in a bit"))
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), m.toggleWant(ctx, *e.GuildID(), e.User().ID, f))
}

// watchlistCommand is /movie watchlist: the server's most wanted films.
func (m *Module) watchlistCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	ws, err := watchlist(ctx, m.db, *e.GuildID(), 10)
	if err != nil {
		return err
	}
	if len(ws) == 0 {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorInfo, "marquee", "watchlist",
			"nothing on it yet. /movie want puts a film on it, or the want to see button on any film's card"))
	}
	var lines []string
	var first Film
	for i, w := range ws {
		f, err := m.film(ctx, w.film)
		if err != nil {
			f = Film{ID: w.film, Title: "a film"}
		}
		if i == 0 {
			first = f
		}
		l := fmt.Sprintf("%d. **%s**", i+1, f.Name())
		if a := about(f); a != "" {
			l += " · " + a
		}
		l += fmt.Sprintf("\n-# %d %s · put there by <@%s>", w.wants, plural(w.wants, "wants it", "want it"), w.first)
		lines = append(lines, l)
	}
	card := discord.NewContainer(
		withPoster(head("watchlist")+"\nwhat the server wants to see, most wanted first", first),
		divider(),
		discord.NewTextDisplay(strings.Join(lines, "\n")),
		discord.NewActionRow(discord.NewPrimaryButton("vote on the top "+strconv.Itoa(min(len(ws), mostCandidates)), id+":voteontop").WithEmoji(emojiOf("mq_ballot"))),
	).WithAccentColor(brand.ColorInfo)
	_, err = m.client().UpdateInteractionResponse(e.ApplicationID(), e.Token(), discord.MessageUpdate{
		Components: &[]discord.LayoutComponent{card}, Flags: new(discord.MessageFlagIsComponentsV2), AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	return err
}

// canRun is whether whoever pressed or ran it hosts here or is an admin.
func (m *Module) canRun(i discord.Interaction, guild, user snowflake.ID) bool {
	return (m.Admin != nil && m.Admin(i)) || m.isHost(guild, user)
}

// voteCommand is /movie vote: a vote between the films given, or the top
// of the watchlist.
func (m *Module) voteCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	if !m.canRun(e, guild, user) {
		return core.Tell("only hosts and admins open votes; anyone can put films on the watchlist with /movie want")
	}
	d := e.SlashCommandInteractionData()
	now := m.now()
	closes := now.Add(voteFor)
	if typed := d.String("closes"); typed != "" {
		rd, ok := once(typed, now, when.Zone(zoneOf(ctx, m.db, user)))
		if !ok || rd.At.Sub(now) < time.Minute || rd.At.Sub(now) > 30*24*time.Hour {
			return core.Tell("pick when it closes: in 2h, tomorrow 8pm, within a month")
		}
		closes = rd.At
	}
	var picked []string
	for _, o := range []string{"a", "b", "c", "d", "e"} {
		if v := d.String(o); v != "" {
			picked = append(picked, v)
		}
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return m.answer(ctx, e.ApplicationID(), e.Token(), m.startVote(ctx, guild, user, picked, closes))
}

// voteOnTop is the watchlist's button: a vote on its top films, a day long.
func (m *Module) voteOnTop(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	if !m.canRun(e, guild, user) {
		return core.Tell("only hosts and admins open votes")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return m.answer(ctx, e.ApplicationID(), e.Token(), m.startVote(ctx, guild, user, nil, m.now().Add(voteFor)))
}

// startVote opens a vote between picked films (as a member typed or picked
// them), or the watchlist's top when none, and posts its card in the movie
// channel. It's the card that answers whoever opened it.
func (m *Module) startVote(ctx context.Context, guild, opener snowflake.ID, picked []string, closes time.Time) discord.ContainerComponent {
	s := m.settingsOf(guild)
	if s.channel == 0 {
		return brand.Card(brand.ColorWarn, "marquee", "", "an admin needs to pick the movie channel on marquee's /help page first")
	}
	var films []Film
	seen := map[int64]bool{}
	add := func(f Film) {
		if !seen[f.ID] && len(films) < mostCandidates {
			seen[f.ID] = true
			films = append(films, f)
		}
	}
	for _, p := range picked {
		f, err := m.filmFor(ctx, p)
		if err != nil {
			return tellOr(err, "skua couldn't reach tmdb; try again in a bit")
		}
		add(f)
	}
	if len(picked) == 0 {
		ws, err := watchlist(ctx, m.db, guild, mostCandidates)
		if err != nil {
			return tellOr(err, "skua couldn't read the watchlist")
		}
		for _, w := range ws {
			if f, err := m.film(ctx, w.film); err == nil {
				add(f)
			}
		}
	}
	if len(films) < 2 {
		return brand.Card(brand.ColorWarn, "marquee", "", "a vote needs two films or more: pick them, or put more on the watchlist with /movie want")
	}
	if err := m.guard.Allow(guild, guard.MessageSend); err != nil {
		return brand.Card(brand.ColorWarn, "marquee", "", "skua has posted too much here this hour; try again in a bit")
	}
	ids := make([]int64, len(films))
	for i, f := range films {
		ids[i] = f.ID
	}
	v, err := openVote(ctx, m.db, vote{guild: guild, channel: s.channel, opener: opener, closes: closes, films: ids})
	if err != nil {
		return tellOr(err, "skua couldn't keep that vote")
	}
	msg, err := m.client().CreateMessage(s.channel, discord.MessageCreate{
		Components: []discord.LayoutComponent{voteCard(v, films, nil)}, Flags: discord.MessageFlagIsComponentsV2, AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	m.guard.Report(guild, guard.Struggling(err))
	if err != nil {
		// Never seen, it closes now with no winner.
		_, _ = closeVote(ctx, m.db, v.id, 0)
		return tellOr(err, "skua couldn't post in <#"+s.channel.String()+">; she needs to see it and send messages there")
	}
	if err := setVoteCard(ctx, m.db, v.id, msg.ID); err != nil {
		m.log.Warn("marquee: keeping a vote's card", "err", err)
	}
	v.card = msg.ID
	m.holdVote(v)
	return brand.Card(brand.ColorOK, "marquee", "", fmt.Sprintf("✓ the vote between %d films is up in <#%s>, closing %s", len(films), s.channel, stamp(closes)))
}

// voteCard is a vote as it stands: the films by their posters, the count
// for each, the ballot while it's open, the winner once it closes.
func voteCard(v vote, films []Film, counts map[int64]int) discord.ContainerComponent {
	total := 0
	for _, n := range counts {
		total += n
	}
	decided := v.state == voteClosed || v.state == voteScheduled
	what, color := "vote", brand.ColorInfo
	title := "### what's next?"
	if decided {
		what, color = "voted", brand.ColorOK
		title = "### nobody voted"
		for _, f := range films {
			if f.ID == v.winner {
				title = "### " + f.Name() + " won"
			}
		}
	}
	var lines []string
	for i, f := range films {
		n := counts[f.ID]
		l := fmt.Sprintf("%d. **%s**", i+1, f.Name())
		if a := about(f); a != "" {
			l += "\n-# " + a
		}
		l += "\n" + bar(n, total) + " " + strconv.Itoa(n)
		if decided && f.ID == v.winner {
			l += " " + brand.Mention("mq_star")
		}
		lines = append(lines, l)
	}
	tail := fmt.Sprintf("-# closes %s · one vote each, change it any time · %d %s so far", stamp(v.closes), total, plural(total, "vote", "votes"))
	if decided {
		tail = fmt.Sprintf("-# closed with %d %s", total, plural(total, "vote", "votes"))
	}
	if v.state == voteScheduled {
		tail += " · scheduled"
	}
	// Open, every film's poster; decided, the winner's still, full width.
	items := make([]discord.MediaGalleryItem, 0, len(films))
	for _, f := range films {
		if decided && v.winner != 0 {
			if b := f.BackdropURL(); b != "" && f.ID == v.winner {
				items = append(items, discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: b}, Description: "a still from " + f.Name()})
			}
			continue
		}
		if p := f.PosterURL(); p != "" {
			items = append(items, discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: p}, Description: f.Name() + " poster"})
		}
	}
	parts := []discord.ContainerSubComponent{discord.NewTextDisplay(head(what) + "\n" + title)}
	if len(items) > 0 {
		parts = append(parts, discord.NewMediaGallery(items...))
	}
	parts = append(parts, discord.NewTextDisplay(strings.Join(lines, "\n")), divider(), discord.NewTextDisplay(tail))
	vid := strconv.FormatInt(v.id, 10)
	if decided {
		if v.state == voteClosed && v.winner != 0 {
			parts = append(parts, discord.NewActionRow(discord.NewPrimaryButton("schedule it", id+":vsched:"+vid).WithEmoji(emojiOf("mq_clap"))))
		}
		return discord.NewContainer(parts...).WithAccentColor(color)
	}
	opts := make([]discord.StringSelectMenuOption, 0, len(films))
	for i, f := range films {
		opts = append(opts, discord.StringSelectMenuOption{Label: clip(f.Name(), 100), Value: strconv.FormatInt(f.ID, 10), Description: strconv.Itoa(i + 1)})
	}
	parts = append(parts,
		discord.NewActionRow(discord.NewStringSelectMenu(id+":ballot:"+vid, "your vote", opts...)),
		discord.NewActionRow(discord.NewSecondaryButton("close it now", id+":vclose:"+vid)),
	)
	return discord.NewContainer(parts...).WithAccentColor(color)
}

// bar is a share of the votes as ten cells.
func bar(n, total int) string {
	full := 0
	if total > 0 {
		full = (n*10 + total/2) / total
	}
	return strings.Repeat("▰", full) + strings.Repeat("▱", 10-full)
}

// winner is the film with the most votes; a tie goes to the most wanted on
// the watchlist, and past that to the vote's own hash, so every skua picks
// the same. 0 when nobody voted.
func winner(v vote, counts, wantsOf map[int64]int) int64 {
	var best int64
	rank := func(f int64) (int, int, uint64) {
		h := fnv.New64a()
		_, _ = fmt.Fprintf(h, "%d:%d", v.id, f)
		return counts[f], wantsOf[f], h.Sum64()
	}
	for _, f := range v.films {
		if counts[f] == 0 {
			continue
		}
		if best == 0 {
			best = f
			continue
		}
		bc, bw, bh := rank(best)
		c, w, h := rank(f)
		if c > bc || c == bc && (w > bw || w == bw && h < bh) {
			best = f
		}
	}
	return best
}

// ballot is a vote's select: a member's vote, kept and counted.
func (m *Module) ballot(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	d, ok := e.Data.(discord.StringSelectMenuInteractionData)
	if len(parts) != 3 || !ok || len(d.Values) != 1 {
		return core.Tell("that select is from an older skua")
	}
	vid, err := strconv.ParseInt(parts[2], 10, 64)
	fid, ferr := strconv.ParseInt(d.Values[0], 10, 64)
	if err != nil || ferr != nil {
		return core.Tell("that select is from an older skua")
	}
	ok, err = cast(ctx, m.db, vid, e.User().ID, fid)
	if err != nil {
		return err
	}
	if !ok {
		return core.Tell("that vote is closed")
	}
	m.retally(vid)
	return e.CreateMessage(discord.MessageCreate{
		Components:      []discord.LayoutComponent{brand.Card(brand.ColorOK, "marquee", "", "✓ your vote's in; change it any time before it closes")},
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		AllowedMentions: core.NoPings(),
	})
}

// retally redraws a vote's card soon, at most once every tallyEvery.
func (m *Module) retally(vid int64) {
	m.mu.Lock()
	if m.tallying[vid] {
		m.mu.Unlock()
		return
	}
	m.tallying[vid] = true
	m.mu.Unlock()
	m.after(tallyEvery, func() {
		m.mu.Lock()
		delete(m.tallying, vid)
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		m.redrawVote(ctx, vid)
	})
}

// redrawVote edits a vote's card to how it stands, read fresh under the
// vote's own lock, so a slow redraw of it open never lands over it closed.
// It's whether the card now shows it (or is gone).
func (m *Module) redrawVote(ctx context.Context, vid int64) bool {
	mu, _ := m.voteEdits.LoadOrStore(vid, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	v, err := getVote(ctx, m.db, vid)
	if err != nil {
		m.log.Warn("marquee: reading a vote", "err", err)
		return false
	}
	if v.card == 0 {
		return true
	}
	if m.guard.Allow(v.guild, guard.VoteEdit) != nil {
		return false
	}
	films := m.filmsOf(ctx, v.films)
	counts, err := tally(ctx, m.db, v.id)
	if err != nil {
		m.log.Warn("marquee: counting a vote", "err", err)
		return false
	}
	_, err = m.client().UpdateMessage(v.channel, v.card, discord.MessageUpdate{
		Components: &[]discord.LayoutComponent{voteCard(v, films, counts)}, AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	m.guard.Report(v.guild, guard.Struggling(err))
	if err != nil && !gone(err) {
		m.log.Warn("marquee: redrawing a vote", "err", err)
		return false
	}
	return true
}

// filmsOf are films by id, a placeholder for one TMDB won't give.
func (m *Module) filmsOf(ctx context.Context, ids []int64) []Film {
	out := make([]Film, len(ids))
	for i, fid := range ids {
		f, err := m.film(ctx, fid)
		if err != nil {
			f = Film{ID: fid, Title: "a film"}
		}
		out[i] = f
	}
	return out
}

// endVote closes a vote with its winner and redraws its card.
func (m *Module) endVote(ctx context.Context, v vote) error {
	counts, err := tally(ctx, m.db, v.id)
	if err != nil {
		return err
	}
	wantsOf, err := wants(ctx, m.db, v.guild, v.films)
	if err != nil {
		return err
	}
	v, err = closeVote(ctx, m.db, v.id, winner(v, counts, wantsOf))
	if err != nil {
		return err
	}
	if m.redrawVote(ctx, v.id) {
		m.dropVote(v.id)
	} else {
		// Closed but not drawn so: the clock tries again until it is.
		m.holdVote(v)
	}
	return nil
}

// closePress is a vote's close it now button, for its opener and admins.
func (m *Module) closePress(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	v, err := m.voteOf(ctx, e, parts)
	if err != nil {
		return err
	}
	if e.User().ID != v.opener && (m.Admin == nil || !m.Admin(e)) {
		return core.Tell("only whoever opened the vote or an admin can close it")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := m.endVote(ctx, v); errors.Is(err, errGone) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorNotice, "marquee", "", "that vote is closed already"))
	} else if err != nil {
		return err
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "", "✓ closed"))
}

// voteOf is the vote a component names, in this server.
func (m *Module) voteOf(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) (vote, error) {
	if len(parts) != 3 {
		return vote{}, core.Tell("that button is from an older skua")
	}
	vid, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return vote{}, core.Tell("that button is from an older skua")
	}
	v, err := getVote(ctx, m.db, vid)
	if err != nil || v.guild != *e.GuildID() {
		return vote{}, core.Tell("skua has no such vote")
	}
	return v, nil
}

// schedulePress is a closed vote's schedule it button: a form for when and
// where, for hosts and admins.
func (m *Module) schedulePress(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	v, err := m.voteOf(ctx, e, parts)
	if err != nil {
		return err
	}
	if !m.canRun(e, v.guild, e.User().ID) {
		return core.Tell("only hosts and admins schedule nights")
	}
	if v.winner == 0 {
		return core.Tell("that vote has no winner")
	}
	voice := discord.ChannelSelectMenuComponent{CustomID: "voice", Placeholder: "none: an event out of discord", ChannelTypes: voiceChannels, MinValues: new(0), MaxValues: 1}
	return e.Modal(discord.ModalCreate{
		CustomID: vscheduleID + ":" + parts[2],
		Title:    "schedule the winner",
		Components: []discord.LayoutComponent{
			discord.NewLabel("when", discord.TextInputComponent{CustomID: "when", Style: discord.TextInputStyleShort, Required: true, MaxLength: 100, Placeholder: "fri 8pm or 7 dec 20:30"}).
				WithDescription(zoneNote(zoneOf(ctx, m.db, e.User().ID))),
			discord.NewLabel("voice channel", voice),
		},
	})
}

// vscheduled is the schedule it form: the winner made a night, hosted by
// whoever filled it in.
func (m *Module) vscheduled(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	vid, err := strconv.ParseInt(strings.TrimPrefix(e.Data.CustomID, vscheduleID+":"), 10, 64)
	if err != nil || e.GuildID() == nil {
		return core.Tell("that form is from an older skua")
	}
	v, err := getVote(ctx, m.db, vid)
	if err != nil || v.guild != *e.GuildID() || v.winner == 0 {
		return core.Tell("skua has no such vote")
	}
	if !m.canRun(e, v.guild, e.User().ID) {
		return core.Tell("only hosts and admins schedule nights")
	}
	now := m.now()
	rd, ok := once(e.Data.Text("when"), now, when.Zone(zoneOf(ctx, m.db, e.User().ID)))
	if !ok {
		return core.Tell("skua can't read that as one time; try fri 8pm or 7 dec 20:30")
	}
	if rd.At.Sub(now) < leastAhead || rd.At.Sub(now) > when.HorizonYr {
		return core.Tell("pick a time between a minute and a year from now")
	}
	var voice snowflake.ID
	if cs, ok := e.Data.OptChannels("voice"); ok && len(cs) == 1 {
		voice = cs[0].ID
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	ok, err = claimSchedule(ctx, m.db, v.id)
	if err != nil {
		return err
	}
	if !ok {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorNotice, "marquee", "", "that winner is scheduled already"))
	}
	f, err := m.film(ctx, v.winner)
	if err != nil {
		_ = unclaimSchedule(ctx, m.db, v.id)
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't reach tmdb; try again in a bit"))
	}
	n, card := m.nightMade(ctx, v.guild, e.User().ID, f, rd.At, voice)
	if n == 0 {
		_ = unclaimSchedule(ctx, m.db, v.id)
	}
	m.redrawVote(ctx, v.id)
	return m.answer(ctx, e.ApplicationID(), e.Token(), card)
}

// holdVote keeps an open vote on the clock; dropVote takes it off.
func (m *Module) holdVote(v vote) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.votes[v.id] = v
}

func (m *Module) dropVote(vid int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.votes, vid)
}

// dueVotes closes every vote whose time has come.
func (m *Module) dueVotes(ctx context.Context) {
	now := m.now()
	m.mu.Lock()
	var due []vote
	for _, v := range m.votes {
		if (v.state == voteClosed || !now.Before(v.closes)) && !m.closing[v.id] {
			m.closing[v.id] = true
			due = append(due, v)
		}
	}
	m.mu.Unlock()
	for _, v := range due {
		go func() {
			defer func() {
				m.mu.Lock()
				delete(m.closing, v.id)
				m.mu.Unlock()
			}()
			vctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			if v.state == voteClosed {
				if m.redrawVote(vctx, v.id) {
					m.dropVote(v.id)
				}
				return
			}
			err := m.endVote(vctx, v)
			switch {
			case errors.Is(err, errGone):
				m.dropVote(v.id) // another skua closed it
			case err != nil:
				m.log.Warn("marquee: closing a vote", "vote", v.id, "err", err)
			}
		}()
	}
}

// refillVotes loads the open votes.
func (m *Module) refillVotes(ctx context.Context) error {
	vs, err := openVotes(ctx, m.db)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.votes = make(map[int64]vote, len(vs))
	for _, v := range vs {
		m.votes[v.id] = v
	}
	return nil
}
