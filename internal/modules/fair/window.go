package fair

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// Christmas night has no case and no snow. Each member opens one present,
// and each stall dresses its window: a few lines written to the night's
// theme, which a moderator reads before anyone else does. The windows go
// up without names, everyone votes for one not their own, and a stall's
// vote is the window most of its members chose, so a big stall weighs no
// more than a small one. Opening a present is the night's entry, as a clue
// is on the others: dressing the window or voting after it is a hand.

const (
	deedPresent = "present"
	deedWindow  = "window"
	deedVote    = "vote"
	kindWindow  = "window"
	// windowLong is the most a window says: nine of them and the vote
	// fit in one message.
	windowLong = 300
	// dressFor is how long after the opening stalls dress their windows,
	// and showAt when the windows go up and the vote opens: the hours
	// between are the moderators'.
	dressFor = 8 * time.Hour
	showAt   = 10 * time.Hour
)

// windowLights is what the three windows with the most stalls' votes win.
var windowLights = [3]int{30, 20, 10}

// themes are what a window is dressed to, one drawn for the fair.
var themes = []string{
	"the longest night",
	"a stranger at the gate",
	"what the spire saw",
	"the last ship before the ice",
	"a gift nobody asked for",
	"what the cauldron keeps",
}

// presents are what's in them, one drawn for each member.
var presents = []string{
	"a tin whistle that plays one note",
	"a pair of mittens, one a size bigger than the other",
	"a candle stub that smells of oranges",
	"a brass key to a door nobody remembers",
	"a sugared plum wrapped in a page of last year's almanac",
	"a wooden goose on wheels",
	"a pocket compass that points at the spire",
	"a ribbon in the colors of a stall that closed long ago",
	"a ledger with one line in it: owed, one favor",
	"a paper star folded from a shipping manifest",
	"a thimble of the good salt",
	"a lantern glass with a crack shaped like a river",
}

// Window states.
const (
	waiting = iota
	shown
	refused
)

func theme(secret []byte) string {
	return themes[draw(secret, "theme", christmas, 0).IntN(len(themes))]
}

func present(secret []byte, user snowflake.ID) string { return presents[presentOf(secret, user)] }

// presentOf is which of presents user's is.
func presentOf(secret []byte, user snowflake.ID) int {
	return draw(secret, "present:"+user.String(), christmas, 0).IntN(len(presents))
}

// dressBy is when the windows close to dressing, and showing when they go up.
func (s server) dressBy() time.Time { return s.opensAt(christmas).Add(dressFor) }
func (s server) showing() time.Time { return s.opensAt(christmas).Add(showAt) }

// isChristmas is whether christmas night is open at now.
func (s server) isChristmas(now time.Time) bool {
	return s.dealt && len(s.secret) > 0 && s.night(now) == christmas && now.Before(s.closesAt(christmas))
}

// christmasMember is user's stall on christmas night.
func (m *Module) christmasMember(ctx context.Context, guild, user snowflake.ID) (server, int, error) {
	s := m.server(guild)
	if !s.isChristmas(m.now()) {
		if !s.dealt || m.now().Before(s.opensAt(christmas)) {
			return s, 0, core.Tell(fmt.Sprintf("that's for christmas night, which starts <t:%d:R>", s.opensAt(christmas).Unix()))
		}
		return s, 0, core.Tell("christmas night is over")
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err == nil && !ok {
		err = core.Tell("you need to be on a team for that. /fair stall explains how to join one")
	}
	return s, at, err
}

// christmasRow is christmas night's buttons.
func christmasRow(s server, now time.Time) discord.ActionRowComponent {
	row := discord.NewActionRow(withEmoji(discord.NewPrimaryButton("open your present", id+":present"), "fair_present"))
	if now.Before(s.dressBy()) {
		row = row.AddComponents(withEmoji(discord.NewSecondaryButton("write the window", id+":dress"), "fair_window"))
	}
	return row
}

// openPresent is the open your present button.
func (m *Module) openPresent(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.christmasMember(ctx, guild, user)
	if err != nil {
		return err
	}
	if err := addDeed(ctx, m.db, guild, christmas, at, user, deedPresent, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, christmas, at, user)
	n := presentOf(s.secret, user)
	pic, err := PresentScreen(n)
	if err != nil {
		return err
	}
	const name = "present.jpg"
	alt := "your present: " + presents[n]
	msg := private(brand.Card(brand.ColorOK, Name, "your present",
		"you open it and find "+presents[n]+"\n-# do one more thing tonight, like writing your team's window or answering the trivia, and you get paid for the night",
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})))
	msg.Files = []*discord.File{discord.NewFile(name, alt, bytes.NewReader(pic))}
	return e.CreateMessage(msg)
}

// dress is the dress the window button.
func (m *Module) dress(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.christmasMember(ctx, guild, user)
	if err != nil {
		return err
	}
	if !m.now().Before(s.dressBy()) {
		return core.Tell("writing time for the windows is over")
	}
	w, ok, err := windowOf(ctx, m.db, guild, at)
	if err != nil {
		return err
	}
	if ok && w.state == shown {
		return core.Tell("a moderator already approved your team's window, so it can't be changed")
	}
	return e.Modal(discord.ModalCreate{
		CustomID: id + ":dress",
		Title:    "the window",
		Components: []discord.LayoutComponent{discord.NewLabel("tonight's theme: "+theme(s.secret), discord.TextInputComponent{
			CustomID: "window", Style: discord.TextInputStyleParagraph, Required: true, MaxLength: windowLong, Value: w.body,
			Placeholder: "a few lines for your team's window, written together. this replaces what's there now",
		})},
	})
}

// dressed is the window form.
func (m *Module) dressed(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.christmasMember(ctx, guild, user)
	if err != nil {
		return err
	}
	if !m.now().Before(s.dressBy()) {
		return core.Tell("writing time for the windows is over")
	}
	text := strings.TrimSpace(e.Data.Text("window"))
	if text == "" || len([]rune(text)) > windowLong {
		return core.Tell(fmt.Sprintf("a window can be up to %d characters", windowLong))
	}
	v := m.Screen.Check(text)
	if v.Block != "" {
		return core.Tell("skua won't put that in a window")
	}
	ok, err := dressWindow(ctx, m.db, guild, at, user, v.Text)
	if err != nil {
		return err
	}
	if !ok {
		return core.Tell("a moderator already approved your team's window, so it can't be changed")
	}
	if err := addDeed(ctx, m.db, guild, christmas, at, user, deedWindow, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, christmas, at, user)
	// The reply first: the picture and its upload can take longer than an
	// interaction waits.
	if err := e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("✓ it's saved. a moderator checks it before the windows go up <t:%d:R>", s.showing().Unix()),
		Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()}); err != nil {
		return err
	}
	if ch := s.teams[at].channel; ch != 0 {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
		defer cancel()
		card, pic, err := windowCard(fmt.Sprintf("<@%s> wrote the window", user), v.Text)
		if err == nil {
			err = m.sendFile(ctx, guild, ch, card, pic)
		}
		if err != nil {
			m.log.Warn("fair: telling a stall of its window", "guild", guild, "err", err)
		}
	}
	return nil
}

// The moderators' side: one window at a time from /help.

// nextWindow is the oldest window waiting, with its buttons.
func (m *Module) nextWindow(ctx context.Context, guild snowflake.ID) (discord.ContainerComponent, error) {
	ws, err := loadWindows(ctx, m.db, guild)
	if err != nil {
		return discord.ContainerComponent{}, err
	}
	n := 0
	var next *window
	for i, w := range ws {
		if w.state == waiting {
			n++
			if next == nil || w.at.Before(next.at) {
				next = &ws[i]
			}
		}
	}
	if next == nil {
		return brand.Card(brand.ColorIdle, Name, "the windows", "there are none waiting"), nil
	}
	row := discord.NewActionRow(
		discord.NewSuccessButton("approve", fmt.Sprintf("%s:winok:%d:%d", id, next.stall, next.at.UnixMilli())),
		discord.NewDangerButton("reject", fmt.Sprintf("%s:winno:%d:%d", id, next.stall, next.at.UnixMilli())),
	)
	return brand.Card(brand.ColorNotice, Name, "the windows", fmt.Sprintf("the **%s** window, %d waiting\n>>> %s", stalls[next.stall].name, n, next.body), row), nil
}

// windowQueue is the windows button on /help.
func (m *Module) windowQueue(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can check the windows")
	}
	if err := m.windowsUp(*e.GuildID()); err != nil {
		return err
	}
	card, err := m.nextWindow(ctx, *e.GuildID())
	if err != nil {
		return err
	}
	return e.CreateMessage(private(card))
}

// judgeWindow is put it up and turn it down: args are the stall and when
// its window was dressed, so a window changed since it was read waits.
func (m *Module) judgeWindow(ctx context.Context, e *events.ComponentInteractionCreate, args []string, pass bool) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can check the windows")
	}
	if len(args) != 2 {
		return errOld
	}
	stall, err1 := strconv.Atoi(args[0])
	at, err2 := strconv.ParseInt(args[1], 10, 64)
	if err1 != nil || err2 != nil || stall < 0 || stall >= Stalls {
		return errOld
	}
	guild := *e.GuildID()
	if err := m.windowsUp(guild); err != nil {
		return err
	}
	state := refused
	if pass {
		state = shown
	}
	ok, err := judge(ctx, m.db, guild, stall, time.UnixMilli(at), state)
	if err != nil {
		return err
	}
	s := m.server(guild)
	if ok && !pass && s.teams[stall].channel != 0 {
		body := "a moderator rejected your team's window"
		if m.now().Before(s.dressBy()) {
			body += fmt.Sprintf(". write a new one before <t:%d:t>", s.dressBy().Unix())
		}
		if err := m.send(ctx, guild, s.teams[stall].channel, brand.Card(brand.ColorWarn, Name, "the window", body)); err != nil {
			m.log.Warn("fair: telling a stall its window was turned down", "guild", guild, "err", err)
		}
	}
	card, err := m.nextWindow(ctx, guild)
	if err != nil {
		return err
	}
	return e.UpdateMessage(discord.NewMessageUpdateV2(card))
}

// windowsUp refuses reading windows once they've gone up: a window passed
// later would change the numbers the vote was posted with.
func (m *Module) windowsUp(guild snowflake.ID) error {
	if s := m.server(guild); s.dealt && !m.now().Before(s.showing()) {
		return core.Tell("the windows are already up, so they can't be changed")
	}
	return nil
}

// gallery is the windows passed, in the order they go up: drawn, so it
// says nothing of whose is whose.
func gallery(secret []byte, ws []window) []window {
	var out []window
	for _, w := range ws {
		if w.state == shown {
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b window) int { return a.stall - b.stall })
	r := draw(secret, "window", christmas, 0)
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// showWindows puts the windows up in the fair channel and opens the vote.
func (m *Module) showWindows(ctx context.Context, s server) error {
	ws, err := loadWindows(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	up := gallery(s.secret, ws)
	if len(up) < 2 {
		return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorIdle, Name, "the windows", "not enough teams wrote a window tonight to hold a vote"))
	}
	var lines []string
	var shots []discord.MediaGalleryItem
	var files []*discord.File
	menu := discord.NewStringSelectMenu(id+":vote", "vote for a window")
	for i, w := range up {
		lines = append(lines, fmt.Sprintf("**window %d**\n>>> %s", i+1, w.body))
		menu = menu.AddOptions(discord.NewStringSelectMenuOption(fmt.Sprintf("window %d", i+1), strconv.Itoa(i+1)))
		pic, err := WindowScreen(w.body)
		if err != nil {
			return err
		}
		name, alt := fmt.Sprintf("window%d.jpg", i+1), fmt.Sprintf("window %d: %s", i+1, w.body)
		shots = append(shots, discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
		files = append(files, discord.NewFile(name, alt, bytes.NewReader(pic)))
	}
	body := fmt.Sprintf("the teams wrote their windows on **%s**. vote for your favorite that isn't your own team's until <t:%d:t>. each team's vote goes to the window most of its members picked, and the three windows with the most team votes win %d, %d and %d lights",
		theme(s.secret), s.closesAt(christmas).Unix(), windowLights[0], windowLights[1], windowLights[2])
	cards := []discord.ContainerSubComponent{discord.NewMediaGallery(shots...)}
	for part := range slices.Chunk(lines, 3) {
		cards = append(cards, discord.NewTextDisplay(strings.Join(part, "\n")))
	}
	cards = append(cards, discord.NewActionRow(menu))
	return m.sendFile(ctx, s.id, s.channel, brand.Card(brand.ColorNotice, Name, "the windows", body, cards...), files...)
}

// windowCard is a window as a card: who dressed it, and its picture with
// what it says written in the frost.
func windowCard(head, body string) (discord.ContainerComponent, *discord.File, error) {
	pic, err := WindowScreen(body)
	if err != nil {
		return discord.ContainerComponent{}, nil, err
	}
	const name = "window.jpg"
	alt := "a team's window: " + body
	return brand.Card(brand.ColorNotice, Name, "the window", head+"\n>>> "+body,
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})), discord.NewFile(name, alt, bytes.NewReader(pic)), nil
}

// vote is the window select.
func (m *Module) vote(ctx context.Context, e *events.ComponentInteractionCreate) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(vals) != 1 {
		return errOld
	}
	pick, err := strconv.Atoi(vals[0])
	if err != nil {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.christmasMember(ctx, guild, user)
	if err != nil {
		return err
	}
	if m.now().Before(s.showing()) {
		return core.Tell("the windows aren't up yet")
	}
	ws, err := loadWindows(ctx, m.db, guild)
	if err != nil {
		return err
	}
	up := gallery(s.secret, ws)
	if pick < 1 || pick > len(up) {
		return errOld
	}
	if up[pick-1].stall == at {
		return core.Tell("that's your own team's window")
	}
	if err := castVote(ctx, m.db, guild, user, at, up[pick-1].stall); err != nil {
		return err
	}
	if err := addDeed(ctx, m.db, guild, christmas, at, user, deedVote, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, christmas, at, user)
	return e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("✓ you voted for window %d. vote again to change it", pick),
		Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// ballots is each stall's vote, the window most of its members chose,
// the one shown first among equals; -1 for a stall nobody voted from.
func ballots(up []window, votes map[snowflake.ID][2]int) [Stalls]int {
	order := map[int]int{}
	for i, w := range up {
		order[w.stall] = i
	}
	var count [Stalls]map[int]int
	for _, v := range votes {
		if count[v[0]] == nil {
			count[v[0]] = map[int]int{}
		}
		count[v[0]][v[1]]++
	}
	var out [Stalls]int
	for i := range out {
		out[i] = -1
		for pick, n := range count[i] {
			if _, ok := order[pick]; !ok {
				continue
			}
			if b := out[i]; b < 0 || n > count[i][b] || n == count[i][b] && order[pick] < order[b] {
				out[i] = pick
			}
		}
	}
	return out
}

// windowResults counts the stalls' votes, lights the three windows with
// the most and says whose each was.
func (m *Module) windowResults(ctx context.Context, s server) error {
	ws, err := loadWindows(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	up := gallery(s.secret, ws)
	if len(up) < 2 {
		return nil
	}
	votes, err := loadVotes(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	var got [Stalls]int
	for _, b := range ballots(up, votes) {
		if b >= 0 {
			got[b]++
		}
	}
	var lines []string
	for i, w := range up {
		place := 1
		for _, o := range up {
			if got[o.stall] > got[w.stall] {
				place++
			}
		}
		line := fmt.Sprintf("**window %d** was by the **%s**: %s", i+1, stalls[w.stall].name, plural(got[w.stall], "team vote", "team votes"))
		if place <= len(windowLights) && got[w.stall] > 0 {
			n := windowLights[place-1]
			if _, err := award(ctx, m.db, s.id, light{night: christmas, stall: w.stall, kind: kindWindow, lights: n, note: "the window", key: fmt.Sprintf("window:%d", w.stall)}, n); err != nil {
				return err
			}
			line += ", " + lit(n)
		}
		lines = append(lines, line)
	}
	m.redraw(s.id)
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, "the windows", strings.Join(lines, "\n")))
}

// christmasClock is christmas night's steps.
func (m *Module) christmasClock(ctx context.Context, s server, now time.Time) {
	if s.isChristmas(now) {
		m.step(ctx, s.id, "christmas", func() error {
			return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorNotice, Name, "christmas night",
				fmt.Sprintf("no mystery or snowball fight tonight. everyone has a present to open, and every team writes a few lines for its window on the theme **%s** until <t:%d:t>. the windows get posted here without team names <t:%d:R>", theme(s.secret), s.dressBy().Unix(), s.showing().Unix())))
		})
	}
	if show := s.showing(); !now.Before(show) && now.Before(s.closesAt(christmas)) {
		m.step(ctx, s.id, "windows", func() error { return m.showWindows(ctx, s) })
	}
	if shut := s.closesAt(christmas); !now.Before(shut) && now.Sub(shut) < resultsFor {
		m.step(ctx, s.id, "windowsend", func() error { return m.windowResults(ctx, s) })
	}
}

// Storage.

type window struct {
	stall int
	user  snowflake.ID
	body  string
	state int
	at    time.Time
}

func windowOf(ctx context.Context, db DB, guild snowflake.ID, stall int) (window, bool, error) {
	ws, err := loadWindows(ctx, db, guild)
	for _, w := range ws {
		if w.stall == stall {
			return w, true, err
		}
	}
	return window{}, false, err
}

func loadWindows(ctx context.Context, db DB, guild snowflake.ID) ([]window, error) {
	rows, err := db.Query(ctx, `select stall, user_id, body, state, at from fair_window where guild_id = $1 order by stall`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []window
	for rows.Next() {
		var w window
		var u int64
		if err := rows.Scan(&w.stall, &u, &w.body, &w.state, &w.at); err != nil {
			return nil, err
		}
		w.user = snowflake.ID(u)
		out = append(out, w)
	}
	return out, rows.Err()
}

// dressWindow writes stall's window, waiting again, unless one is up.
func dressWindow(ctx context.Context, db DB, guild snowflake.ID, stall int, user snowflake.ID, body string) (bool, error) {
	tag, err := db.Exec(ctx, `insert into fair_window (guild_id, stall, user_id, body) values ($1, $2, $3, $4)
		on conflict (guild_id, stall) do update set user_id = excluded.user_id, body = excluded.body, state = 0, at = now()
		where fair_window.state <> 1`, int64(guild), stall, int64(user), body)
	return tag.RowsAffected() == 1, err
}

// judge passes or turns down stall's window as it was at at.
func judge(ctx context.Context, db DB, guild snowflake.ID, stall int, at time.Time, state int) (bool, error) {
	tag, err := db.Exec(ctx, `update fair_window set state = $3 where guild_id = $1 and stall = $2 and state = 0 and date_trunc('milliseconds', at) = $4`,
		int64(guild), stall, state, at)
	return tag.RowsAffected() == 1, err
}

func castVote(ctx context.Context, db DB, guild, user snowflake.ID, stall, pick int) error {
	_, err := db.Exec(ctx, `insert into fair_vote (guild_id, user_id, stall, pick) values ($1, $2, $3, $4)
		on conflict (guild_id, user_id) do update set stall = excluded.stall, pick = excluded.pick`, int64(guild), int64(user), stall, pick)
	return err
}

// loadVotes is everyone's vote: their stall and the stall they voted for.
func loadVotes(ctx context.Context, db DB, guild snowflake.ID) (map[snowflake.ID][2]int, error) {
	rows, err := db.Query(ctx, `select user_id, stall, pick from fair_vote where guild_id = $1`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID][2]int{}
	for rows.Next() {
		var u int64
		var v [2]int
		if err := rows.Scan(&u, &v[0], &v[1]); err != nil {
			return nil, err
		}
		if v[0] >= 0 && v[0] < Stalls {
			out[snowflake.ID(u)] = v
		}
	}
	return out, rows.Err()
}
