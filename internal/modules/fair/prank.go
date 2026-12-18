package fair

import (
	"bytes"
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
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// Mischief: from the teams being picked until the fair opens, teams prank
// each other. A prank lands in the victim team's channel with the team that
// pulled it, never the person, and the victims can clean it up. Nothing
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

// mischiefCard is the guide in a team's channel, with the button that
// starts a prank.
func mischiefCard(s server, stall int) discord.ContainerComponent {
	return brand.Card(brand.ColorNotice, Name, "prank the other teams",
		fmt.Sprintf("until the fair opens <t:%d:R>, your team can prank the others\n"+
			"1. press **pull a prank** and pick a team\n"+
			"2. pick a prank. your team pranks with %s, and goes after whatever the other team is proudest of\n"+
			"3. leave a short note if you like\n"+
			"it shows up in their channel with your team's name on it, never yours. when your team gets pranked, anyone on it can press **clean it up**. nothing scores, but the fair card keeps count, and when the fair opens skua names the most mischievous team\n"+
			"-# one prank each every two hours, and a team can only take six an hour", s.opens.Unix(), kits[stall].with),
		discord.NewActionRow(withEmoji(discord.NewPrimaryButton("pull a prank", id+":prank"), "fair_snowball")))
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
	msg, err := m.sendID(ctx, s.id, ch, mischiefCard(s, i))
	if err != nil {
		m.log.Warn("fair: moving a mischief card down", "guild", s.id, "err", err)
		return
	}
	if err := savePost(ctx, m.db, s.id, mischiefKey(i), ch, msg); err != nil {
		m.log.Warn("fair: keeping a mischief card", "guild", s.id, "err", err)
		return
	}
	if err := m.guard.Allow(s.id, guard.FairGame); err != nil {
		return
	}
	err = r.DeleteMessage(ch, old, rest.WithCtx(ctx))
	m.guard.Done(s.id, err)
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
	p := prankOf(pid, at, to, kind, note)
	ch := s.teams[to].channel
	var files []*discord.File
	if pic, err := PrankScreen(kind, at, to); err != nil {
		m.log.Warn("fair: a prank went without its picture", "guild", guild, "err", err)
	} else {
		files = append(files, discord.NewFile(prankPic, prankAlt(p), bytes.NewReader(pic)))
	}
	msg, err := m.sendID(ctx, guild, ch, prankCard(p, files != nil), files...)
	if err != nil {
		// Never seen, so it doesn't count.
		if _, derr := m.db.Exec(ctx, `delete from fair_prank where id = $1`, pid); derr != nil {
			m.log.Warn("fair: dropping a prank that didn't land", "guild", guild, "err", derr)
		}
		return err
	}
	if _, err := m.db.Exec(ctx, `update fair_prank set channel_id = $2, message_id = $3 where id = $1`, pid, int64(ch), int64(msg)); err != nil {
		m.log.Warn("fair: keeping a prank's message", "guild", guild, "err", err)
	}
	if mine := s.teams[at].channel; mine != 0 {
		if err := m.send(ctx, guild, mine, brand.Card(brand.ColorInfo, Name, "mischief", "someone from your team "+did(kind, at, to, false))); err != nil {
			m.log.Warn("fair: telling a team of its prank", "guild", guild, "err", err)
		}
	}
	m.redraw(guild)
	return say(brand.ColorOK, fmt.Sprintf("✓ the %s have been pranked. you can pull another <t:%d:R>", stalls[to].name, m.now().Add(prankEvery).Unix()))
}

// aPrank is a prank as kept.
type aPrank struct {
	id        int64
	from, to  int
	kind      int
	note      string
	cleanedBy snowflake.ID
}

func prankOf(id int64, from, to, kind int, note string) aPrank {
	return aPrank{id: id, from: from, to: to, kind: kind, note: note}
}

// prankCard is a prank as its victims see it, cleaned up or not.
func prankCard(p aPrank, pic bool) discord.ContainerComponent {
	title := "pranked by the " + stalls[p.from].name
	who := discord.NewSecondaryButton("who pulled it (admins)", fmt.Sprintf("%s:prankby:%d", id, p.id))
	if p.cleanedBy != 0 {
		return brand.Card(brand.ColorIdle, Name, title, fmt.Sprintf("~~the %s %s~~\n✓ cleaned up by the %s", stalls[p.from].name, did(p.kind, p.from, p.to, true), stalls[p.to].name),
			discord.NewActionRow(who))
	}
	body := fmt.Sprintf("the %s %s\n%s", stalls[p.from].name, did(p.kind, p.from, p.to, true), after(p.kind, p.from))
	if p.note != "" {
		// As code, so a link, a mention or markdown in it is only text.
		body += fmt.Sprintf("\n-# they left a note: `%s`", strings.ReplaceAll(p.note, "`", "'"))
	}
	row := discord.NewActionRow(discord.NewSecondaryButton("clean it up", fmt.Sprintf("%s:clean:%d", id, p.id)), who)
	if !pic {
		return brand.Card(brand.ColorWarn, Name, title, body, row)
	}
	return brand.Card(brand.ColorWarn, Name, title, body,
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + prankPic}, Description: prankAlt(p)}), row)
}

// prankPic is a prank's picture's file. A cleaned card leaves it out, and
// a message whose components don't show a file doesn't either.
const prankPic = "prank.webp"

func prankAlt(p aPrank) string {
	return clip("the "+stalls[p.from].name+" "+did(p.kind, p.from, p.to, false), 1000)
}

// prankBy is a prank's who pulled it button, for admins alone.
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
	p, err := loadPrank(ctx, m.db, guild, pid)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errOld
	case err != nil:
		return err
	case !ok || at != p.to:
		return core.Tell("only the " + stalls[p.to].name + " can clean up their own stall")
	case p.cleanedBy != 0:
		return core.Tell("someone already cleaned that up")
	}
	tag, err := m.db.Exec(ctx, `update fair_prank set cleaned_by = $3, cleaned_at = now() where guild_id = $1 and id = $2 and cleaned_by = 0`, int64(guild), pid, int64(user))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.Tell("someone already cleaned that up")
	}
	p.cleanedBy = user
	m.redraw(guild)
	return e.UpdateMessage(edited(prankCard(p, false)))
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
	shut := brand.Card(brand.ColorIdle, Name, "mischief before the fair", "the fair is open, so the pranks are over")
	for i := range s.teams {
		if ch, msg, err := loadPost(ctx, m.db, s.id, mischiefKey(i)); err == nil {
			if err := m.editMessage(ctx, s.id, ch, msg, shut); err != nil {
				m.log.Warn("fair: closing a mischief card", "guild", s.id, "err", err)
			}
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

// addPrank keeps a prank, or tells why it can't be: user pulled one too
// recently, or the victims have taken their fill this hour.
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

func loadPrank(ctx context.Context, db DB, guild snowflake.ID, pid int64) (aPrank, error) {
	var p aPrank
	var cleaned int64
	err := db.QueryRow(ctx, `select id, from_stall, to_stall, kind, note, cleaned_by from fair_prank where guild_id = $1 and id = $2`, int64(guild), pid).
		Scan(&p.id, &p.from, &p.to, &p.kind, &p.note, &cleaned)
	p.cleanedBy = snowflake.ID(cleaned)
	if err == nil && (p.from < 0 || p.from >= Stalls || p.to < 0 || p.to >= Stalls || p.kind < 0 || p.kind >= len(pranks)) {
		err = pgx.ErrNoRows
	}
	return p, err
}

// mischiefClock puts the mischief card up in each team channel while the
// pranks are on, and names the most mischievous team when the fair opens.
func (m *Module) mischiefClock(ctx context.Context, s server, now time.Time) {
	if s.mischiefOn(now) {
		// Each after its team heard who's on it, the server after it heard
		// the teams are picked.
		for i, t := range s.teams {
			if t.channel == 0 || s.greeted&(1<<i) == 0 {
				continue
			}
			m.step(ctx, s.id, mischiefKey(i), func() error {
				msg, err := m.sendID(ctx, s.id, t.channel, mischiefCard(s, i))
				if err != nil {
					return err
				}
				// It went up: a card that can't be kept is better than two.
				if err := savePost(ctx, m.db, s.id, mischiefKey(i), t.channel, msg); err != nil {
					m.log.Warn("fair: keeping a mischief card", "guild", s.id, "err", err)
				}
				return nil
			})
			m.bumpMischief(ctx, s, i, now)
		}
		if s.calls != 0 && s.greeted&(1<<Stalls) != 0 {
			m.step(ctx, s.id, "mischiefcall", func() error { return m.send(ctx, s.id, s.calls, mischiefCall(s)) })
		}
		return
	}
	if !now.Before(s.opens) && now.Sub(s.opens) < resultsFor {
		m.step(ctx, s.id, "mischiefend", func() error { return m.mischiefEnd(ctx, s) })
	}
}
