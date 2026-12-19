package fair

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// Mischief: from the teams being picked until the fair opens, teams prank
// each other. Each team channel has one prank card: the newest prank still
// on their stall with the team that pulled it, never the person, what else
// is on it and what their own team pulled. A new prank puts the card up
// again at the bottom of the channel, so there's only ever one. Nothing
// scores: it's bragging rights, named when the fair opens.

const (
	prankEvery  = 2 * time.Hour // one prank a person this often
	prankCap    = 6             // pranks a team takes an hour, from everyone
	prankNoteAt = 80            // a taunt's length
)

// kits is each team's side of a prank: what it pranks with, and the thing
// at its stall it's proudest of, which is what gets pranked.
var kits = [Stalls]struct{ with, pride string }{
	{"half-licked candy canes", "striped awning"},
	{"headless gingerbread men", "gumdrop roof"},
	{"soggy cookie crumbs", "cookie jar"},
	{"reindeer poop", "sleigh"},
	{"snowglobe glitter", "big glass dome"},
	{"dirty slush", "frosted windows"},
	{"unwashed stockings", "fireplace"},
	{"itchy pine needles", "golden star"},
	{"prickly holly", "front door"},
}

// pranks is what a team can do to another. did is the prank, with the
// pranksters' stuff (%[1]s) and the victims' pride (%[2]s); after is how it
// goes for the victims, which is the annoying part.
var pranks = []struct{ label, did, after string }{
	{"bury it", "buried %[2]s under a mountain of %[1]s",
		"digging it out will take all night, and every time someone reaches the bottom, more arrive"},
	{"swap it", "swapped %[2]s for a copy made entirely of %[1]s",
		"from across the square it looks fine. up close it is very obviously %[1]s, and customers keep pointing at it"},
	{"decorate it", "decorated %[2]s with %[1]s. tastefully, they insist",
		"a little card next to it says \"you're welcome\""},
	{"glue it", "covered %[2]s in %[1]s, stuck on with something that smells like eggnog",
		"it doesn't come off. it's sticky. it is, somehow, still warm"},
	{"build a snowman", "built a snowman out of %[1]s right next to %[2]s",
		"it has a stern expression, nobody saw it go up, and it seems to face whoever is looking at it"},
	{"hide it", "hid %[2]s and left a trail of %[1]s to follow",
		"the trail goes around the square twice and ends where it started. three of you have followed it already"},
	{"hire carolers", "paid carolers to sing about %[1]s next to %[2]s until sunrise",
		"they only know one verse. they have been asked to stop. they were paid in advance"},
	{"send a parcel", "mailed %[2]s a huge parcel full of %[1]s",
		"the postage was unpaid, so you paid it. the note inside says \"no returns\""},
}

// did is what from did to to's stall, as whose reads it: the victims see
// "your pride", anyone else "the X's pride".
func did(kind, from, to int, victims bool) string {
	pride := theirs(to) + " " + kits[to].pride
	if victims {
		pride = "your " + kits[to].pride
	}
	return fmt.Sprintf(pranks[kind].did, kits[from].with, pride)
}

// clip is s cut to n runes, for a menu's description.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	return s
}

// after is how a prank goes for its victims.
func after(kind, from int) string {
	return strings.ReplaceAll(pranks[kind].after, "%[1]s", kits[from].with)
}

// theirs is "the X's", or "the X'" for a plural name.
func theirs(stall int) string {
	name := stalls[stall].name
	if strings.HasSuffix(name, "s") {
		return "the " + name + "'"
	}
	return "the " + name + "'s"
}

// mischiefOn is whether s takes pranks at now: teams picked, fair not open.
func (s server) mischiefOn(now time.Time) bool { return s.dealt && now.Before(s.opens) }

func mischiefKey(stall int) string { return fmt.Sprintf("mischief:%d", stall) }

// aPrank is a prank as kept.
type aPrank struct {
	id       int64
	from, to int
	kind     int
	note     string
	at       time.Time
}

// mess is what a team's prank card says: the pranks still on its stall,
// newest first and messShows at most, how many there are and were, and
// what the team pulled itself.
type mess struct {
	standing          []aPrank
	left, taken, sent int
	last              aPrank // the newest it pulled, when sent > 0
}

// messShows is how many pranks a card spells out, the first in full.
const messShows = 4

func loadMess(ctx context.Context, db DB, guild snowflake.ID, stall int) (mess, error) {
	var b mess
	rows, err := db.Query(ctx, `select id, from_stall, to_stall, kind, note, at from fair_prank
		where guild_id = $1 and to_stall = $2 and cleaned_by = 0 order by at desc, id desc limit $3`, int64(guild), stall, messShows)
	if err != nil {
		return b, err
	}
	b.standing, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (p aPrank, err error) {
		err = r.Scan(&p.id, &p.from, &p.to, &p.kind, &p.note, &p.at)
		return p, err
	})
	if err != nil {
		return b, err
	}
	b.standing = slices.DeleteFunc(b.standing, func(p aPrank) bool { return !p.real() })
	if err := db.QueryRow(ctx, `select count(*) filter (where to_stall = $2 and cleaned_by = 0), count(*) filter (where to_stall = $2), count(*) filter (where from_stall = $2)
		from fair_prank where guild_id = $1`, int64(guild), stall).Scan(&b.left, &b.taken, &b.sent); err != nil || b.sent == 0 {
		return b, err
	}
	err = db.QueryRow(ctx, `select id, from_stall, to_stall, kind, at from fair_prank where guild_id = $1 and from_stall = $2 order by at desc, id desc limit 1`, int64(guild), stall).
		Scan(&b.last.id, &b.last.from, &b.last.to, &b.last.kind, &b.last.at)
	if err == nil && !b.last.real() {
		b.sent = 0
	}
	return b, err
}

// real is whether p's teams and kind are ones skua knows.
func (p aPrank) real() bool {
	return p.from >= 0 && p.from < Stalls && p.to >= 0 && p.to < Stalls && p.kind >= 0 && p.kind < len(pranks)
}

// mischiefCard is a team's one prank card. pic is whether the newest
// prank's picture goes with it.
func mischiefCard(s server, stall int, b mess, pic bool) discord.ContainerComponent {
	var top, more []string
	switch {
	case len(b.standing) > 0:
		p := b.standing[0]
		top = append(top, fmt.Sprintf("**pranked by the %s** <t:%d:R>\nthe %s %s\n%s", stalls[p.from].name, p.at.Unix(), stalls[p.from].name, did(p.kind, p.from, p.to, true), after(p.kind, p.from)))
		if p.note != "" {
			// As code, so a link, a mention or markdown in it is only text.
			top = append(top, fmt.Sprintf("-# they left a note: `%s`", strings.ReplaceAll(p.note, "`", "'")))
		}
		if len(b.standing) > 1 {
			more = append(more, "**also on your stall**")
			for _, p := range b.standing[1:] {
				more = append(more, "- the "+stalls[p.from].name+" "+did(p.kind, p.from, p.to, true))
			}
			if n := b.left - len(b.standing); n > 0 {
				more = append(more, fmt.Sprintf("-# and %d more", n))
			}
		}
	case b.taken > 0:
		top = append(top, fmt.Sprintf("✓ your stall is clean. your team has cleaned up %s", plural(b.taken, "prank", "pranks")))
	default:
		top = append(top, "nobody has pranked your team yet")
	}
	if b.sent > 0 {
		more = append(more, fmt.Sprintf("**your team pulled** %d. the latest one %s", b.sent, did(b.last.kind, b.last.from, b.last.to, false)))
	} else {
		more = append(more, "**your team pulled** none so far")
	}
	more = append(more, fmt.Sprintf("-# anyone on your team can prank another team with %s, once every two hours. they see your team's name, never yours. it ends when the fair opens <t:%d:R>", kits[stall].with, s.opens.Unix()))
	row := discord.NewActionRow(withEmoji(discord.NewPrimaryButton("pull a prank", id+":prank"), "fair_snowball"))
	if len(b.standing) > 0 {
		row = row.AddComponents(discord.NewSecondaryButton("clean it up", fmt.Sprintf("%s:clean:%d", id, b.standing[0].id)))
	}
	if b.taken > 0 {
		row = row.AddComponents(discord.NewSecondaryButton("who pulled these (admins)", fmt.Sprintf("%s:pranksby:%d", id, stall)))
	}
	if !pic {
		return brand.Card(brand.ColorNotice, Name, "prank the other teams", strings.Join(append(top, more...), "\n"), row)
	}
	return brand.Card(brand.ColorWarn, Name, "prank the other teams", strings.Join(top, "\n"),
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + prankPic}, Description: prankAlt(b.standing[0])}),
		discord.NewTextDisplay(strings.Join(more, "\n")), row)
}

// prankPic is the file of the picture on a prank card.
const prankPic = "prank.webp"

func prankAlt(p aPrank) string {
	return clip("the "+stalls[p.from].name+" "+did(p.kind, p.from, p.to, false), 1000)
}

// drawMischief is team i's prank card as it stands, with its picture while
// a prank is on their stall. Once the fair is open it's always the closed
// one, whoever asks.
func (m *Module) drawMischief(ctx context.Context, s server, i int) (discord.ContainerComponent, []*discord.File, error) {
	if !s.mischiefOn(m.now()) {
		return brand.Card(brand.ColorIdle, Name, "mischief before the fair", "the fair is open, so the pranks are over"), nil, nil
	}
	b, err := loadMess(ctx, m.db, s.id, i)
	if err != nil {
		return discord.ContainerComponent{}, nil, err
	}
	var files []*discord.File
	if len(b.standing) > 0 {
		p := b.standing[0]
		if pic, err := PrankScreen(p.kind, p.from, p.to); err != nil {
			m.log.Warn("fair: a prank went without its picture", "guild", s.id, "err", err)
		} else {
			files = append(files, discord.NewFile(prankPic, prankAlt(p), bytes.NewReader(pic)))
		}
	}
	return mischiefCard(s, i, b, files != nil), files, nil
}

// postMischief puts team i's prank card up at the bottom of its channel and
// takes down the one before. An error means the new one didn't go up.
func (m *Module) postMischief(ctx context.Context, s server, i int) error {
	m.boards[i].Lock()
	defer m.boards[i].Unlock()
	card, files, err := m.drawMischief(ctx, s, i)
	if err != nil {
		return err
	}
	was, old, err := loadPost(ctx, m.db, s.id, mischiefKey(i))
	if err != nil {
		return err
	}
	ch := s.teams[i].channel
	msg, err := m.sendID(ctx, s.id, ch, card, files...)
	if err != nil {
		return err
	}
	if err := savePost(ctx, m.db, s.id, mischiefKey(i), ch, msg); err != nil {
		// It went up, but skua won't know it again: the one before stays
		// the team's card.
		m.log.Warn("fair: keeping a mischief card", "guild", s.id, "err", err)
		m.throwOut(s.id, post{ch, msg})
		m.markMessy(s.id, i)
		return nil
	}
	if old != 0 {
		m.throwOut(s.id, post{was, old})
	}
	return nil
}

// markMessy has team i's prank card brought up to date at the next turn.
func (m *Module) markMessy(guild snowflake.ID, i int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messy[caseKey{guild: guild, stall: i}] = true
}

// editMischief brings team i's prank card up to date where it is. One that
// fails is tried again at the next turn.
func (m *Module) editMischief(ctx context.Context, s server, i int) (err error) {
	defer func() {
		if err != nil {
			m.markMessy(s.id, i)
		}
	}()
	m.boards[i].Lock()
	defer m.boards[i].Unlock()
	ch, msg, err := loadPost(ctx, m.db, s.id, mischiefKey(i))
	if err != nil || msg == 0 {
		return err
	}
	card, files, err := m.drawMischief(ctx, s, i)
	if err != nil {
		return err
	}
	return m.editMessage(ctx, s.id, ch, msg, card, files...)
}

// takeDown deletes one of skua's own messages. One already gone is fine.
func (m *Module) takeDown(ctx context.Context, guild, ch, msg snowflake.ID) error {
	r, _ := m.client()
	if r == nil {
		return errors.New("fair: not up yet")
	}
	if err := m.guard.Allow(guild, guard.MessageDelete); err != nil {
		return err
	}
	err := r.DeleteMessage(ch, msg, rest.WithCtx(ctx))
	m.guard.Done(guild, err)
	if status(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// mischiefCall tells the server the pranks are on.
func mischiefCall(s server) discord.ContainerComponent {
	return brand.Card(brand.ColorNotice, Name, "prank the other teams",
		fmt.Sprintf("until the fair opens <t:%d:R>, the teams can prank each other. press **pull a prank** in your team channel to start one. nothing scores, but skua keeps count and names the most mischievous team when the fair opens", s.opens.Unix()))
}

// bumpEvery is how often a team's prank card is moved back to the bottom
// of its channel, when someone has written under it.
const bumpEvery = 7 * time.Minute

// bumpMischief posts a team's prank card again at the bottom of its channel
// and takes the old one down, once it has been talked over.
func (m *Module) bumpMischief(ctx context.Context, s server, i int, now time.Time) {
	ch := s.teams[i].channel
	m.mu.Lock()
	due := now.Sub(m.bumped[ch]) >= bumpEvery
	if due {
		m.bumped[ch] = now
	}
	m.mu.Unlock()
	if !due {
		return
	}
	_, old, err := loadPost(ctx, m.db, s.id, mischiefKey(i))
	r, _ := m.client()
	if err != nil || old == 0 || r == nil {
		return
	}
	last, err := r.GetMessages(ch, 0, 0, 0, 1, rest.WithCtx(ctx))
	if err != nil || len(last) == 0 || last[0].ID == old {
		return
	}
	if err := m.postMischief(ctx, s, i); err != nil {
		m.log.Warn("fair: moving a mischief card down", "guild", s.id, "err", err)
	}
}

// post is one message in a channel.
type post struct{ channel, msg snowflake.ID }

// tidies is how many old messages go at a turn, eight a minute.
const tidies = 2

// throwOut has skua's own messages taken down, a few at each turn.
func (m *Module) throwOut(guild snowflake.ID, ps ...post) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.litter[guild] = append(m.litter[guild], ps...)
}

// tidy takes down the next of the messages thrown out. One that won't go
// is tried again after the rest.
func (m *Module) tidy(ctx context.Context, guild snowflake.ID) {
	m.mu.Lock()
	n := min(tidies, len(m.litter[guild]))
	now := m.litter[guild][:n:n]
	m.litter[guild] = m.litter[guild][n:]
	m.mu.Unlock()
	for _, p := range now {
		if err := m.takeDown(ctx, guild, p.channel, p.msg); err != nil {
			m.log.Warn("fair: taking down an old message", "guild", guild, "err", err)
			m.throwOut(guild, p)
		}
	}
}

// lookForLitter throws out what pranks left behind when each had a card of
// its own, and any spare card. Only skua's own prank messages: they're
// looked for once a boot, back to each team's greeting.
// ponytail: only for december 2026; drop it after the fair.
func (m *Module) lookForLitter(ctx context.Context, s server) {
	m.mu.Lock()
	looked := m.looked[s.id]
	m.looked[s.id] = true
	m.mu.Unlock()
	if looked {
		return
	}
	for i := range s.teams {
		found, err := m.findLitter(ctx, s, i)
		if err != nil {
			// What a channel won't show stays up. The rest still goes.
			m.log.Warn("fair: looking for old prank messages", "guild", s.id, "err", err)
		}
		if len(found) > 0 {
			m.throwOut(s.id, found...)
			m.markMessy(s.id, i) // its card has the old words on it
		}
	}
}

// findLitter is team i's old prank messages, newest first.
func (m *Module) findLitter(ctx context.Context, s server, i int) ([]post, error) {
	r, self := m.client()
	ch := s.teams[i].channel
	if r == nil || ch == 0 {
		return nil, nil
	}
	_, card, err := loadPost(ctx, m.db, s.id, mischiefKey(i))
	if err != nil || card == 0 {
		return nil, err
	}
	_, since, err := loadPost(ctx, m.db, s.id, greetKey(i))
	if err != nil {
		return nil, err
	}
	const page, pages = 100, 20
	var out []post
	var before snowflake.ID
	for range pages {
		msgs, err := r.GetMessages(ch, 0, before, 0, page, rest.WithCtx(ctx))
		if err != nil {
			return out, err
		}
		for _, g := range msgs {
			before = g.ID
			// A card put up since card was read is newer than it.
			if g.Author.ID == self && g.ID > since && g.ID < card && prankLitter(g) {
				out = append(out, post{ch, g.ID})
			}
		}
		if len(msgs) < page || before <= since {
			break
		}
	}
	return out, nil
}

// prankLitter is whether g is a prank's old card, the line its pranksters
// got, or a prank card.
func prankLitter(g discord.Message) bool {
	b, _ := json.Marshal(g.Components)
	for _, mark := range []string{`"fair:prankby:`, "someone from your team ", `"fair:prank"`} {
		if strings.Contains(string(b), mark) {
			return true
		}
	}
	return false
}

// prankWho is whoever pressed, on their team, while the mischief is on.
func (m *Module) prankWho(ctx context.Context, guild, user snowflake.ID) (server, int, error) {
	s := m.server(guild)
	switch {
	case !m.live(guild):
		return s, 0, errShut
	case !s.mischiefOn(m.now()) && s.dealt:
		return s, 0, core.Tell("the fair is on, so the pranks are over")
	case !s.mischiefOn(m.now()):
		return s, 0, core.Tell("the pranks start once the teams are picked")
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err == nil && !ok {
		err = core.Tell("you need to be on a team to pull a prank")
	}
	return s, at, err
}

// openPrank is the pull a prank button: which team.
func (m *Module) openPrank(ctx context.Context, e *events.ComponentInteractionCreate) error {
	_, at, err := m.prankWho(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	// Said here, before the menu and the form, not after them.
	if err := cooling(ctx, m.db, *e.GuildID(), e.User().ID, m.now()); err != nil {
		return err
	}
	menu := discord.NewStringSelectMenu(fmt.Sprintf("%s:prankat:%d", id, at), "which team?")
	for i, st := range stalls {
		if i != at {
			menu = menu.AddOptions(discord.NewStringSelectMenuOption(st.name, strconv.Itoa(i)))
		}
	}
	return e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "pull a prank", "which team gets it?", discord.NewActionRow(menu))))
}

// prankAt is the team picked: what to do to them.
func (m *Module) prankAt(e *events.ComponentInteractionCreate, args []string) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(vals) != 1 {
		return errOld
	}
	to, err := strconv.Atoi(vals[0])
	if err != nil || to < 0 || to >= Stalls {
		return errOld
	}
	// A modal has to open within Discord's three seconds and can't wait, so
	// nothing is read here: the team it previews comes from the menu, and
	// sending checks everything again.
	// A menu from before it carried the team still works, just without the
	// previews.
	at := -1
	if len(args) == 1 {
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 0 || n >= Stalls || to == n {
			return errOld
		}
		at = n
	}
	var opts []discord.StringSelectMenuOption
	for i, p := range pranks {
		o := discord.NewStringSelectMenuOption(p.label, strconv.Itoa(i))
		if at >= 0 {
			o = o.WithDescription(clip(did(i, at, to, false), 100))
		}
		opts = append(opts, o)
	}
	return e.Modal(discord.ModalCreate{
		CustomID: fmt.Sprintf("%s:prank:%d", id, to),
		Title:    "a prank on the " + stalls[to].name,
		Components: []discord.LayoutComponent{
			discord.NewLabel("the prank", discord.NewStringSelectMenu("kind", "what to do", opts...).WithRequired(true)),
			discord.NewLabel("a note, if you like", discord.TextInputComponent{
				CustomID: "note", Style: discord.TextInputStyleShort, MaxLength: prankNoteAt, Placeholder: "they'll see it with your team's name",
			}),
		},
	})
}

// prank is a prank sent: checked, kept, then posted to both teams.
func (m *Module) prank(ctx context.Context, e *events.ModalSubmitInteractionCreate, args []string) error {
	if len(args) != 1 {
		return errOld
	}
	to, err := strconv.Atoi(args[0])
	kinds := e.Data.StringValues("kind")
	if err != nil || to < 0 || to >= Stalls {
		return errOld
	}
	if len(kinds) != 1 {
		return core.Tell("pick a prank first")
	}
	kind, err := strconv.Atoi(kinds[0])
	if err != nil || kind < 0 || kind >= len(pranks) {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, at, err := m.prankWho(ctx, guild, user)
	switch {
	case err != nil:
		return err
	case to == at:
		return core.Tell("you can't prank your own team")
	case s.teams[to].channel == 0:
		return core.Tell("the " + stalls[to].name + " don't have a channel to prank")
	}
	note := strings.TrimSpace(e.Data.Text("note"))
	if len([]rune(note)) > prankNoteAt {
		return core.Tell(fmt.Sprintf("a note can be up to %d characters", prankNoteAt))
	}
	if note != "" && m.Screen != nil && m.Screen.Check(note).Block != "" {
		return core.Tell("skua won't send that")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	say := func(color int, body string) error {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(color, Name, "pull a prank", body))
	}
	m.signing.Lock()
	pid, err := addPrank(ctx, m.db, guild, at, user, to, kind, note, m.now())
	m.signing.Unlock()
	var told core.Tell
	if errors.As(err, &told) {
		return say(brand.ColorWarn, told.Error())
	}
	if err != nil {
		return err
	}
	if err := m.postMischief(ctx, s, to); err != nil {
		// Never seen, so it doesn't count.
		if _, derr := m.db.Exec(ctx, `delete from fair_prank where id = $1`, pid); derr != nil {
			m.log.Warn("fair: dropping a prank that didn't land", "guild", guild, "err", derr)
		}
		m.markMessy(guild, to) // another prank's card may have this one on it
		return err
	}
	if err := m.editMischief(ctx, s, at); err != nil {
		m.log.Warn("fair: telling a team of its prank", "guild", guild, "err", err)
	}
	m.redraw(guild)
	return say(brand.ColorOK, fmt.Sprintf("✓ the %s have been pranked. you can pull another <t:%d:R>", stalls[to].name, m.now().Add(prankEvery).Unix()))
}

// pranksBy is a prank card's who pulled these button, for admins alone: the
// last ten pranks on the team.
func (m *Module) pranksBy(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only admins see who pulled a prank")
	}
	if len(args) != 1 {
		return errOld
	}
	stall, err := strconv.Atoi(args[0])
	if err != nil || stall < 0 || stall >= Stalls {
		return errOld
	}
	rows, err := m.db.Query(ctx, `select user_id, from_stall, kind, note, at from fair_prank where guild_id = $1 and to_stall = $2 order by at desc, id desc limit 10`, int64(*e.GuildID()), stall)
	if err != nil {
		return err
	}
	lines, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
		var user int64
		p := aPrank{to: stall}
		if err := r.Scan(&user, &p.from, &p.kind, &p.note, &p.at); err != nil || !p.real() {
			return "", err
		}
		line := fmt.Sprintf("<t:%d:R> <@%d> from the %s, %s", p.at.Unix(), user, stalls[p.from].name, pranks[p.kind].label)
		if p.note != "" {
			line += fmt.Sprintf(" `%s`", strings.ReplaceAll(p.note, "`", "'"))
		}
		return line, nil
	})
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return core.Tell("nobody has pranked this team yet")
	}
	return e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "the last pranks on the "+stalls[stall].name, strings.Join(lines, "\n"))))
}

// prankBy is the who pulled it button on a prank's card from before each
// team had only one, for admins alone.
func (m *Module) prankBy(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only admins see who pulled a prank")
	}
	if len(args) != 1 {
		return errOld
	}
	pid, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return errOld
	}
	var user int64
	var from int
	err = m.db.QueryRow(ctx, `select user_id, from_stall from fair_prank where id = $1 and guild_id = $2`, pid, int64(*e.GuildID())).Scan(&user, &from)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (from < 0 || from >= Stalls) {
		return core.Tell("skua can't find that prank anymore")
	}
	if err != nil {
		return err
	}
	return e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("<@%d> pulled it for the %s", user, stalls[from].name), Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// cleanPrank is the clean it up button: once, by one of the victims.
func (m *Module) cleanPrank(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 1 {
		return errOld
	}
	pid, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	at, ok, err := place(ctx, m.db, guild, user)
	if err != nil {
		return err
	}
	p, cleaned, err := loadPrank(ctx, m.db, guild, pid)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errOld
	case err != nil:
		return err
	case !ok || at != p.to:
		return core.Tell("only the " + stalls[p.to].name + " can clean up their own stall")
	case cleaned:
		m.markMessy(guild, p.to) // the card still had it on
		return core.Tell("someone already cleaned that up")
	}
	tag, err := m.db.Exec(ctx, `update fair_prank set cleaned_by = $3, cleaned_at = now() where guild_id = $1 and id = $2 and cleaned_by = 0`, int64(guild), pid, int64(user))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		m.markMessy(guild, p.to) // the card still had it on
		return core.Tell("someone already cleaned that up")
	}
	m.redraw(guild)
	if err := e.DeferUpdateMessage(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	// A card from when each prank had its own is done with.
	_, card, err := loadPost(ctx, m.db, guild, mischiefKey(p.to))
	if err == nil && card != 0 && e.Message.ID < card {
		m.throwOut(guild, post{e.Channel().ID(), e.Message.ID})
	}
	return m.editMischief(ctx, m.server(guild), p.to)
}

// mischief is the tally so far: pranks each team pulled and took, and how
// many were cleaned up.
type mischief struct {
	pulled, took, cleaned [Stalls]int
	all, clean            int
}

func loadMischief(ctx context.Context, db DB, guild snowflake.ID) (mischief, error) {
	var t mischief
	rows, err := db.Query(ctx, `select from_stall, to_stall, cleaned_by <> 0 from fair_prank where guild_id = $1`, int64(guild))
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var from, to int
		var cleaned bool
		if err := rows.Scan(&from, &to, &cleaned); err != nil {
			return t, err
		}
		if from < 0 || from >= Stalls || to < 0 || to >= Stalls {
			continue
		}
		t.pulled[from]++
		t.took[to]++
		t.all++
		if cleaned {
			t.cleaned[to]++
			t.clean++
		}
	}
	return t, rows.Err()
}

// tops is the teams level at the most in n, none when it's all zero.
func tops(n [Stalls]int) (who []int, most int) {
	for i, v := range n {
		switch {
		case v > most:
			who, most = []int{i}, v
		case v == most && v > 0:
			who = append(who, i)
		}
	}
	return who, most
}

// line is the tally for the fair card, or nothing before the first prank.
func (t mischief) line() string {
	if t.all == 0 {
		return "\n**mischief** until it opens, the teams can prank each other from their team channels"
	}
	pulled, np := tops(t.pulled)
	took, nt := tops(t.took)
	return fmt.Sprintf("\n**mischief** most pranks: %s (%d) · most pranked: %s (%d) · cleaned up: %d of %d",
		stallNames(pulled), np, stallNames(took), nt, t.clean, t.all)
}

// mischiefEnd names the most mischievous team when the fair opens.
func (m *Module) mischiefEnd(ctx context.Context, s server) error {
	// Each team's card says it's over, so the button isn't pressed for
	// nothing. A card skua can't edit doesn't hold anything up.
	for i := range s.teams {
		if err := m.editMischief(ctx, s, i); err != nil {
			m.log.Warn("fair: closing a mischief card", "guild", s.id, "err", err)
		}
	}
	t, err := loadMischief(ctx, m.db, s.id)
	if err != nil || t.all == 0 || s.channel == 0 {
		return err
	}
	pulled, np := tops(t.pulled)
	body := fmt.Sprintf("the fair is open, so the pranks are over. %s pulled the most, %s. %d pranks in all, and %d were cleaned up",
		stallNames(pulled), plural(np, "prank", "pranks"), t.all, t.clean)
	if cleaners, nc := tops(t.cleaned); nc > 0 {
		body += fmt.Sprintf(". the tidiest were %s, who cleaned up %d", stallNames(cleaners), nc)
	}
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, "the mischief is over", body))
}

// cooling is a Tell with a countdown when user pulled a prank less than
// prankEvery ago.
func cooling(ctx context.Context, db DB, guild, user snowflake.ID, now time.Time) error {
	var last *time.Time
	if err := db.QueryRow(ctx, `select max(at) from fair_prank where guild_id = $1 and user_id = $2`, int64(guild), int64(user)).Scan(&last); err != nil {
		return err
	}
	if last != nil && now.Before(last.Add(prankEvery)) {
		return core.Tell(fmt.Sprintf("you pulled one not long ago. your next prank is ready <t:%d:R>", last.Add(prankEvery).Unix()))
	}
	return nil
}

// addPrank keeps a prank, or tells why it can't be: user pulled one too
// recently, or the victims have taken their fill this hour.
func addPrank(ctx context.Context, db DB, guild snowflake.ID, from int, user snowflake.ID, to, kind int, note string, now time.Time) (int64, error) {
	if err := cooling(ctx, db, guild, user, now); err != nil {
		return 0, err
	}
	var taken int
	if err := db.QueryRow(ctx, `select count(*) from fair_prank where guild_id = $1 and to_stall = $2 and at > $3`,
		int64(guild), to, now.Add(-time.Hour)).Scan(&taken); err != nil {
		return 0, err
	}
	switch {
	case taken >= prankCap:
		return 0, core.Tell(fmt.Sprintf("%s stall is already a mess. try again later", theirs(to)))
	}
	var pid int64
	err := db.QueryRow(ctx, `insert into fair_prank (guild_id, from_stall, user_id, to_stall, kind, note, at) values ($1, $2, $3, $4, $5, $6, $7) returning id`,
		int64(guild), from, int64(user), to, kind, note, now).Scan(&pid)
	return pid, err
}

// loadPrank is one prank, and whether it's been cleaned up.
func loadPrank(ctx context.Context, db DB, guild snowflake.ID, pid int64) (aPrank, bool, error) {
	var p aPrank
	var cleaned bool
	err := db.QueryRow(ctx, `select id, from_stall, to_stall, kind, note, at, cleaned_by <> 0 from fair_prank where guild_id = $1 and id = $2`, int64(guild), pid).
		Scan(&p.id, &p.from, &p.to, &p.kind, &p.note, &p.at, &cleaned)
	if err == nil && !p.real() {
		err = pgx.ErrNoRows
	}
	return p, cleaned, err
}

// mischiefClock puts the mischief card up in each team channel while the
// pranks are on, and names the most mischievous team when the fair opens.
func (m *Module) mischiefClock(ctx context.Context, s server, now time.Time) {
	defer m.tidy(ctx, s.id)
	defer func() {
		for i := range s.teams {
			k := caseKey{guild: s.id, stall: i}
			m.mu.Lock()
			messy := m.messy[k]
			delete(m.messy, k)
			m.mu.Unlock()
			if messy {
				if err := m.editMischief(ctx, s, i); err != nil {
					m.log.Warn("fair: refreshing a mischief card", "guild", s.id, "err", err)
				}
			}
		}
	}()
	if s.mischiefOn(now) {
		// Each after its team heard who's on it, the server after it heard
		// the teams are picked.
		for i, t := range s.teams {
			if t.channel == 0 || s.greeted&(1<<i) == 0 {
				continue
			}
			m.step(ctx, s.id, mischiefKey(i), func() error {
				// A prank that landed first put it up already.
				if _, msg, err := loadPost(ctx, m.db, s.id, mischiefKey(i)); err != nil || msg != 0 {
					return err
				}
				return m.postMischief(ctx, s, i)
			})
			m.bumpMischief(ctx, s, i, now)
		}
		m.lookForLitter(ctx, s)
		if s.calls != 0 && s.greeted&(1<<Stalls) != 0 {
			m.step(ctx, s.id, "mischiefcall", func() error { return m.send(ctx, s.id, s.calls, mischiefCall(s)) })
		}
		return
	}
	if !now.Before(s.opens) && now.Sub(s.opens) < resultsFor {
		m.step(ctx, s.id, "mischiefend", func() error { return m.mischiefEnd(ctx, s) })
	}
}
