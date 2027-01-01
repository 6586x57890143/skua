package fair

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// The nightly case: each stall gets its own, drawn from the fair's secret,
// and each member who takes a clue sees one only they can. The team pools
// them, one files an answer and another countersigns it.

const (
	// tries is how many countersigned answers a stall has a night.
	tries = 3
	// secondAfter is when everyone may take a second clue, and deckAfter
	// when the whole deck is open, so a small team still gets there.
	secondAfter = 6 * time.Hour
	deckAfter   = 18 * time.Hour
	// handLights is what each of the first hands members of a stall earn
	// for taking part in a night: two different things in it.
	handLights, hands = 3, 4
	// christmas is the night without a case.
	christmas = 5
	// late is the first night that counts half again.
	late = 6
)

// caseLights is a solved case's worth by the try it took.
var caseLights = [tries]int{40, 25, 10}

// caseWorth is a case solved on try, nothing past the last.
func caseWorth(try int) int {
	if try < 1 || try > tries {
		return 0
	}
	return caseLights[try-1]
}

const (
	kindCase = "case"
	kindHand = "hand"
	deedClue = "clue"
	deedFile = "file"
	deedSign = "sign"
)

// boost is n lights as night counts them, a loss as much as a gain.
func boost(n, night int) int {
	if n < 0 {
		return -boost(-n, night)
	}
	if night >= late {
		return (n*3 + 1) / 2
	}
	return n
}

// hasCase is whether night has a case.
func hasCase(night int) bool { return night >= 1 && night <= Nights && night != christmas }

func levelOf(night int) level {
	if night == 1 {
		return easy
	}
	return full
}

// opensAt and closesAt are night's hours.
func (s server) opensAt(night int) time.Time {
	return s.opens.Add(time.Duration(night-1) * 24 * time.Hour)
}
func (s server) closesAt(night int) time.Time { return s.opensAt(night).Add(nightLong) }

// tonight is the night whose case is open at now, or 0.
func (s server) tonight(now time.Time) int {
	n := s.night(now)
	if !s.dealt || len(s.secret) == 0 || !hasCase(n) || !now.Before(s.closesAt(n)) {
		return 0
	}
	return n
}

// theCase is a night's case for a stall, and the words it's told in.
type theCase struct {
	puzzle
	cast cast
	// lie is the lying witness's clue, -1 for none.
	lie int
	// whole is every clue of a split case, the stall's third in clues;
	// partners the stalls holding the rest.
	whole    []clue
	partners []int
	// rest is the partners' clues, until joined puts them in the deck.
	rest   []clue
	joined bool
	// decoy is the true clue a forgery takes the place of, last in the
	// deck so it's dealt last, -1 on a night without forgeries; labels
	// the number each clue is shown by, so the deck's order says nothing.
	decoy  int
	labels []int
	// forged is the clue a rival slipped in, -1 for none, and from whom.
	forged, from int
}

// truth is the case as a team could know it whole: a split one's every
// clue, no decoy. A forgery has to stay findable against it.
func (c theCase) truth() puzzle {
	p := c.puzzle
	switch {
	case c.whole != nil:
		p.clues = c.whole
	case c.decoy >= 0:
		p.clues = c.clues[:c.decoy]
	}
	return p
}

// order is the deck in the order it's dealt: by the numbers its clues are
// shown by, so a decoy last in the deck isn't dealt last.
func (c theCase) order() []int {
	out := make([]int, len(c.clues))
	for n := range out {
		out[c.label(n)-1] = n
	}
	return out
}

// at is the case once the stall has taken held different clues of it: with
// all of its own third of a split one out, the partners' open to it too, so
// a team isn't stuck behind partners who don't play. They go after its own,
// whose numbers stay as they were.
func (c theCase) at(held int) theCase {
	if c.rest == nil || held < len(c.clues) {
		return c
	}
	c.clues, c.labels = slices.Clone(c.clues), slices.Clone(c.labels)
	for _, k := range c.rest {
		c.clues = append(c.clues, k)
		c.labels = append(c.labels, len(c.clues))
	}
	c.rest, c.joined = nil, true
	return c
}

// caseNow is caseFor with what the stall has opened of it so far.
func (m *Module) caseNow(ctx context.Context, s server, night, stall int) (theCase, error) {
	c := m.caseFor(s, night, stall)
	if c.rest == nil {
		return c, nil
	}
	count, err := holders(ctx, m.db, s.id, night, stall)
	return c.at(len(count)), err
}

// label is the number clue n is shown by.
func (c theCase) label(n int) int {
	if n < len(c.labels) {
		return c.labels[n]
	}
	return n + 1
}

type caseKey struct {
	guild        snowflake.ID
	night, stall int
}

// caseFor is the case s has at stall on night, drawn once and kept, with
// the clue a rival forged into it.
func (m *Module) caseFor(s server, night, stall int) theCase {
	k := caseKey{s.id, night, stall}
	m.mu.Lock()
	c, ok := m.cases[k]
	f, forged := m.forged[k]
	m.mu.Unlock()
	if !ok {
		c = drawCase(s.secret, night, stall)
		m.mu.Lock()
		m.cases[k] = c
		m.mu.Unlock()
	}
	if forged && c.decoy >= 0 {
		if !f.drawn {
			f.clue, f.ok = forgery(s.secret, c, night, stall)
			f.drawn = true
			m.mu.Lock()
			m.forged[k] = f
			m.mu.Unlock()
		}
		if f.ok {
			c.clues = slices.Clone(c.clues)
			c.clues[c.decoy] = f.clue
			c.forged, c.from = c.decoy, f.from
		}
	}
	return c
}

// forged is a clue a rival slipped into a stall's case, drawn when first
// asked for.
type forged struct {
	from      int
	clue      clue
	drawn, ok bool
}

// drawCase is night's case at stall, from the fair's secret.
func drawCase(secret []byte, night, stall int) theCase {
	l := levelOf(night)
	sv := newSolver(l.size)
	c := theCase{lie: -1, forged: -1, decoy: -1}
	switch night {
	case splitNight:
		g, pos := groupOf(secret, stall)
		c.puzzle = split(l, sv, draw(secret, "split", night, g))
		c.cast = newCast(l.size, draw(secret, "cast", night, g))
		c.whole, c.clues = c.clues, third(c.clues, pos)
		for i, k := range c.whole {
			if i%3 != pos {
				c.rest = append(c.rest, k)
			}
		}
		// Each of the three gets its own of the spare true clues.
		c.more = c.more[min(pos, len(c.more)):]
		for _, st := range groups(secret)[g] {
			if st != stall {
				c.partners = append(c.partners, st)
			}
		}
	case liarNight:
		c.puzzle, c.lie = withLiar(l, sv, draw(secret, "case", night, stall))
	default:
		c.puzzle = newPuzzle(l, sv, draw(secret, "case", night, stall))
	}
	if night != splitNight {
		c.cast = newCast(l.size, draw(secret, "cast", night, stall))
	}
	if night >= forgeFrom {
		c.addDecoy(sv)
		labels := draw(secret, "labels", night, stall).Perm(len(c.clues))
		for i := range labels {
			labels[i]++
		}
		c.labels = labels
	}
	return c
}

// addDecoy puts a true clue the case doesn't need last in its deck, for a
// forgery to take the place of: one that settles nothing with another.
func (c *theCase) addDecoy(sv *solver) {
	truth := c.truth()
	for _, d := range c.more {
		// On the split night the stall's own third with it still mustn't
		// settle the case.
		alone := c.whole == nil || sv.another(append(slices.Clone(c.clues), d), c.answer)
		for _, a := range truth.clues {
			if !alone {
				break
			}
			if !sv.another([]clue{a, d}, c.answer) {
				alone = false
			}
		}
		if alone {
			c.clues = append(slices.Clone(c.clues), d)
			c.decoy = len(c.clues) - 1
			return
		}
	}
}

// forgery is the clue a rival forges into c, the same whoever asks: false
// when c can't take one a team could find.
func forgery(secret []byte, c theCase, night, stall int) (clue, bool) {
	return falseClue(c.truth(), newSolver(c.size), draw(secret, "forge", night, stall))
}

// member is who pressed, at their stall, for tonight's case: an error a
// person reads when there's none.
func (m *Module) member(ctx context.Context, guild, user snowflake.ID) (s server, night, at int, err error) {
	s = m.server(guild)
	if !s.dealt {
		return s, 0, 0, errShut
	}
	night = s.tonight(m.now())
	if night == 0 {
		return s, 0, 0, m.noCase(s)
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err != nil {
		return s, 0, 0, err
	}
	if !ok {
		return s, 0, 0, core.Tell("you need to be on a team for that. /fair stall explains how to join one")
	}
	return s, night, at, nil
}

// noCase says when the next case opens.
func (m *Module) noCase(s server) error {
	now := m.now()
	for n := 1; n <= Nights; n++ {
		if hasCase(n) && now.Before(s.opensAt(n)) {
			return core.Tell(fmt.Sprintf("there's no mystery open right now. the next one starts <t:%d:R>", s.opensAt(n).Unix()))
		}
	}
	return core.Tell("there are no more mysteries at this fair")
}

// takeClue is the take a clue button: a clue more when one is due, and
// every clue the presser holds.
func (m *Module) takeClue(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, night, at, err := m.member(ctx, guild, user)
	if err != nil {
		return err
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	c, err := m.caseNow(ctx, s, night, at)
	if err != nil {
		return err
	}
	since := m.now().Sub(s.opensAt(night))
	due := 1
	switch {
	case since >= deckAfter || c.joined:
		due = len(c.clues)
	case since >= secondAfter:
		due = 2
	}
	mine, fresh, err := m.deal(ctx, guild, night, at, user, c, due)
	if err != nil {
		return err
	}
	had := c.joined
	if c, err = m.caseNow(ctx, s, night, at); err != nil { // with a forgery that landed meanwhile
		return err
	}
	if c.joined && !had {
		// The last of the stall's own third was just taken.
		if mine, _, err = m.deal(ctx, guild, night, at, user, c, len(c.clues)); err != nil {
			return err
		}
	}
	if len(fresh) > 0 {
		m.hand(ctx, guild, night, at, user)
	}
	show := mine[len(mine)-1]
	if len(fresh) > 0 {
		show = fresh[0]
	}
	var lines []string
	for _, n := range mine {
		lines = append(lines, fmt.Sprintf("**clue %d** %s", c.label(n), c.cast.tell(c.clues[n])))
	}
	body := strings.Join(lines, "\n") + "\n-# only you can see this, so share it with your team in <#" + s.teams[at].channel.String() + ">. they can see which clues you have, but not what they say"
	switch {
	case c.joined:
		body += ". your team took all of its own clues, so you have the other two teams' as well"
	case since < secondAfter:
		body += fmt.Sprintf(". you can take a second clue <t:%d:R>", s.opensAt(night).Add(secondAfter).Unix())
	case since < deckAfter:
		body += fmt.Sprintf(". all the clues open up <t:%d:R>", s.opensAt(night).Add(deckAfter).Unix())
	}
	pic, err := c.cast.ClueScreen(c.clues[show], c.label(show), len(c.clues), night, m.Portraits)
	if err != nil {
		return err
	}
	name := "clue.jpg"
	if bytes.HasPrefix(pic, []byte("RIFF")) {
		name = "clue.webp"
	}
	alt := c.cast.tell(c.clues[show])
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	card := brand.Card(brand.ColorNotice, Name, fmt.Sprintf("your clues for night %d", night), body, gallery)
	return m.answer(ctx, e.ApplicationID(), e.Token(), card, discord.NewFile(name, alt, bytes.NewReader(pic)))
}

// holdersShown is how many of a clue's holders are named: one is enough to
// ask, and once the deck opens everyone may hold them all.
const holdersShown = 5

// whoHolds is the who has which clue button: whom to ask for one that was
// never shared. What a clue says stays with those who took it.
func (m *Module) whoHolds(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild := *e.GuildID()
	s, night, at, err := m.member(ctx, guild, e.User().ID)
	if err != nil {
		return err
	}
	c, err := m.caseNow(ctx, s, night, at)
	if err != nil {
		return err
	}
	rows, err := m.db.Query(ctx, `select n, user_id from fair_deed where guild_id = $1 and night = $2 and stall = $3 and kind = $4 order by at, user_id`, int64(guild), night, at, deedClue)
	if err != nil {
		return err
	}
	defer rows.Close()
	by := make([][]string, len(c.clues)+1) // by the number it's shown by
	for rows.Next() {
		var n int
		var u int64
		if err := rows.Scan(&n, &u); err != nil {
			return err
		}
		if n >= 0 && n < len(c.clues) {
			by[c.label(n)] = append(by[c.label(n)], fmt.Sprintf("<@%d>", u))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var lines []string
	for n, who := range by[1:] {
		said := "nobody has taken it yet"
		if len(who) > 0 {
			said = strings.Join(who[:min(len(who), holdersShown)], " ")
		}
		if more := len(who) - holdersShown; more > 0 {
			said += fmt.Sprintf(" and %d more", more)
		}
		lines = append(lines, fmt.Sprintf("**clue %d** %s", n+1, said))
	}
	body := strings.Join(lines, "\n") + "\n-# if one is missing, ask whoever has it. they can press take a clue to see it again"
	if deck := s.opensAt(night).Add(deckAfter); m.now().Before(deck) && !c.joined {
		body += fmt.Sprintf(". everyone can see them all <t:%d:R>", deck.Unix())
	}
	return e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, fmt.Sprintf("who has which clue on night %d", night), body)))
}

// deal gives user the clues due to them of c's deck: mine is every one
// they hold, fresh those just given.
func (m *Module) deal(ctx context.Context, guild snowflake.ID, night, at int, user snowflake.ID, c theCase, due int) (mine, fresh []int, err error) {
	m.signing.Lock()
	defer m.signing.Unlock()
	mine, err = held(ctx, m.db, guild, night, at, user)
	if err != nil || len(mine) >= due {
		return mine, nil, err
	}
	count, err := holders(ctx, m.db, guild, night, at)
	if err != nil {
		return mine, nil, err
	}
	fresh = next(c.order(), mine, count, due-len(mine))
	for _, n := range fresh {
		if err := addDeed(ctx, m.db, guild, night, at, user, deedClue, n); err != nil {
			return mine, nil, err
		}
	}
	return append(mine, fresh...), fresh, nil
}

// next is up to want clues of a deck dealt in order for someone holding
// mine: those the fewest of their team hold, the first in order among
// equals.
func next(order []int, mine []int, count map[int]int, want int) []int {
	var out []int
	for range want {
		best := -1
		for _, n := range order {
			if slices.Contains(mine, n) || slices.Contains(out, n) {
				continue
			}
			if best < 0 || count[n] < count[best] {
				best = n
			}
		}
		if best < 0 {
			break
		}
		out = append(out, best)
	}
	return out
}

// The filing form: four choices and a button, what's chosen so far carried
// in the custom IDs, so nothing waits on skua to remember it.

// picks is a filing in progress, -1 for a part not chosen.
type picks [4]int

func (p picks) String() string {
	return fmt.Sprintf("%d.%d.%d.%d", p[0], p[1], p[2], p[3])
}

func parsePicks(s string) (picks, bool) {
	parts := strings.Split(s, ".")
	var p picks
	if len(parts) != 4 {
		return p, false
	}
	for i, v := range parts {
		n, err := strconv.Atoi(v)
		if err != nil || n < -1 || n >= 8 {
			return p, false
		}
		p[i] = n
	}
	return p, true
}

func (p picks) whole() bool { return !slices.Contains(p[:], -1) }

var partNames = [4]string{"who did it", "where", "with what", "when"}

// form is the filing form for c on night with p chosen.
func form(c theCase, night int, p picks, left int) discord.ContainerComponent {
	var rows []discord.ContainerSubComponent
	for kind := who; kind <= when; kind++ {
		var opts []discord.StringSelectMenuOption
		for n, w := range c.cast[kind] {
			label := w.name
			if kind == when {
				label = "at " + label
			}
			o := discord.NewStringSelectMenuOption(label, strconv.Itoa(n))
			if p[kind] == n {
				o = o.WithDefault(true)
			}
			opts = append(opts, o)
		}
		rows = append(rows, discord.NewActionRow(discord.NewStringSelectMenu(fmt.Sprintf("%s:pick:%d:%d:%s", id, night, kind, p), partNames[kind], opts...)))
	}
	file := withEmoji(discord.NewPrimaryButton("submit", fmt.Sprintf("%s:file:%d:%s", id, night, p)), "pp_quill").WithDisabled(!p.whole())
	rows = append(rows, discord.NewActionRow(file))
	body := fmt.Sprintf("pick all four parts, then submit. a teammate has to confirm it before it counts\n-# %s left tonight", plural(left, "try", "tries"))
	return brand.Card(brand.ColorNotice, Name, fmt.Sprintf("submit an answer for night %d", night), body, rows...)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// openForm is the file an answer button.
func (m *Module) openForm(ctx context.Context, e *events.ComponentInteractionCreate) error {
	s, night, at, err := m.member(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	used, solved, err := triesUsed(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	if err := spent(used, solved); err != nil {
		return err
	}
	if err := m.holding(ctx, s.id, night, at, e.User().ID); err != nil {
		return err
	}
	return e.CreateMessage(discord.MessageCreate{
		Components: []discord.LayoutComponent{form(m.caseFor(s, night, at), night, picks{-1, -1, -1, -1}, tries-used)},
		Flags:      discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral, AllowedMentions: core.NoPings(),
	})
}

// holding is nil when user holds a clue of night's case: only those
// playing it can spend their team's tries, so two who aren't can't burn
// them.
func (m *Module) holding(ctx context.Context, guild snowflake.ID, night, at int, user snowflake.ID) error {
	mine, err := held(ctx, m.db, guild, night, at, user)
	if err != nil {
		return err
	}
	if len(mine) == 0 {
		return core.Tell("take a clue first. only teammates holding a clue tonight can submit or confirm an answer")
	}
	return nil
}

// spent is why a stall can't file again tonight, or nil.
func spent(used int, solved bool) error {
	switch {
	case solved:
		return core.Tell("your team already solved tonight's mystery")
	case used >= tries:
		return core.Tell("your team has used all three tries tonight")
	}
	return nil
}

// pick is one of the form's choices: the form again with it chosen.
func (m *Module) pick(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 3 {
		return errOld
	}
	night, err1 := strconv.Atoi(args[0])
	kind, err2 := strconv.Atoi(args[1])
	p, ok := parsePicks(args[2])
	vals := e.StringSelectMenuInteractionData().Values
	if err1 != nil || err2 != nil || !ok || kind < who || kind > when || len(vals) != 1 {
		return errOld
	}
	s, now, at, err := m.member(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	if now != night {
		return core.Tell("that night's mystery is over")
	}
	c := m.caseFor(s, night, at)
	n, err := strconv.Atoi(vals[0])
	if err != nil || n < 0 || n >= c.size {
		return errOld
	}
	p[kind] = n
	used, _, err := triesUsed(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	return e.UpdateMessage(discord.NewMessageUpdateV2(form(c, night, p, max(tries-used, 0))))
}

// file is the form's button: the answer goes up in the team's channel for
// someone else to countersign.
func (m *Module) file(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 2 {
		return errOld
	}
	night, err := strconv.Atoi(args[0])
	p, ok := parsePicks(args[1])
	if err != nil || !ok || !p.whole() {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, now, at, err := m.member(ctx, guild, user)
	if err != nil {
		return err
	}
	if now != night {
		return core.Tell("that night's mystery is over")
	}
	c := m.caseFor(s, night, at)
	if slices.ContainsFunc(p[:], func(n int) bool { return n >= c.size }) {
		return errOld
	}
	used, solved, err := triesUsed(ctx, m.db, guild, night, at)
	if err != nil {
		return err
	}
	if err := spent(used, solved); err != nil {
		return err
	}
	if err := m.holding(ctx, guild, night, at, user); err != nil {
		return err
	}
	ch := s.teams[at].channel
	if ch == 0 {
		return core.Tell("your team doesn't have a channel to post answers in. let an admin know")
	}
	fid, err := fileAnswer(ctx, m.db, guild, night, at, user, p)
	if err != nil {
		return err
	}
	if err := addDeed(ctx, m.db, guild, night, at, user, deedFile, 0); err != nil {
		return err
	}
	if err := e.DeferUpdateMessage(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	m.hand(ctx, guild, night, at, user)
	body := fmt.Sprintf("<@%s> wants to answer **%s**\n-# another teammate holding a clue has to confirm it before it counts", user, c.cast.answer(p))
	row := discord.NewActionRow(withEmoji(discord.NewPrimaryButton("confirm", fmt.Sprintf("%s:sign:%d", id, fid)), "pp_quill"))
	said := brand.Card(brand.ColorOK, Name, "submitted", "✓ it's posted in <#"+ch.String()+"> for a teammate to confirm")
	if err := m.send(ctx, guild, ch, brand.Card(brand.ColorNotice, Name, "an answer to confirm", body, row)); err != nil {
		m.log.Warn("fair: posting a filing", "guild", guild, "err", err)
		said = brand.Card(brand.ColorWarn, Name, "not submitted", "! skua couldn't post it in <#"+ch.String()+">. try again in a moment")
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), said)
}

// sign is the countersign button: the try counts, and how it went is
// written over the filing.
func (m *Module) sign(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 1 {
		return errOld
	}
	fid, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, night, at, err := m.member(ctx, guild, user)
	if err != nil {
		return err
	}
	f, err := loadFiling(ctx, m.db, guild, fid)
	if errors.Is(err, pgx.ErrNoRows) {
		return errOld
	}
	if err != nil {
		return err
	}
	switch {
	case f.night != night:
		return core.Tell("that night's mystery is over")
	case f.stall != at:
		return core.Tell("only the " + stalls[f.stall].name + " can confirm their answers")
	case f.user == user:
		return core.Tell("a different teammate has to confirm it")
	}
	if err := m.holding(ctx, guild, night, at, user); err != nil {
		return err
	}
	c := m.caseFor(s, night, at)
	m.signing.Lock()
	f, err = loadFiling(ctx, m.db, guild, fid)
	if err != nil {
		m.signing.Unlock()
		return err
	}
	used, solved, err := triesUsed(ctx, m.db, guild, night, at)
	if err == nil && f.signer == 0 {
		err = spent(used, solved)
	}
	var right int
	if err == nil && f.signer == 0 {
		var mine bool
		f.try, f.signer, right = used+1, user, c.right(f.answer)
		if mine, err = signFiling(ctx, m.db, fid, user, f.try, right); err == nil && !mine {
			err = core.Tell("another answer was confirmed at the same moment. press it again")
		}
	} else if err == nil {
		right = f.right
	}
	// Given again whenever a right one is pressed: its key makes it once,
	// and a try whose lights failed to land gets them on the next press.
	if err == nil && right == len(f.answer) {
		_, err = award(ctx, m.db, guild, light{night: night, stall: at, user: f.user, kind: kindCase, lights: boost(caseWorth(f.try), night), key: fmt.Sprintf("case:%d:%d", night, at)}, math.MaxInt32)
	}
	m.signing.Unlock()
	if err != nil {
		return err
	}
	if f.signer != user {
		return core.Tell("<@" + f.signer.String() + "> already confirmed it")
	}
	if err := addDeed(ctx, m.db, guild, night, at, user, deedSign, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, night, at, user)
	m.redraw(guild)
	return e.UpdateMessage(discord.NewMessageUpdateV2(signedCard(c, f, right)))
}

// signedCard is a filing once it's countersigned.
func signedCard(c theCase, f filing, right int) discord.ContainerComponent {
	body := fmt.Sprintf("<@%s> answered **%s** and <@%s> confirmed it\n", f.user, c.cast.answer(f.answer), f.signer)
	if right == len(f.answer) {
		return brand.Card(brand.ColorOK, Name, "solved", body+fmt.Sprintf("✓ all four parts right on the %s try, for **%s**", ordinal(f.try), lit(boost(caseWorth(f.try), f.night))))
	}
	body += fmt.Sprintf("**parts right** %d of 4\n-# ", right)
	if left := tries - f.try; left > 0 {
		body += plural(left, "try", "tries") + " left tonight"
	} else {
		body += "that was the last try tonight"
	}
	return brand.Card(brand.ColorWarn, Name, "not quite", body)
}

// hand pays user for taking part on night, once they've done two different
// things in it, while the stall has hands left to pay.
func (m *Module) hand(ctx context.Context, guild snowflake.ID, night, at int, user snowflake.ID) {
	defer m.touch(guild, night, at) // once the lights are written
	ok, err := tookPart(ctx, m.db, guild, night, at, user)
	if err == nil && ok {
		m.awards.Lock()
		var given bool
		n := boost(handLights, night)
		given, err = award(ctx, m.db, guild, light{night: night, stall: at, user: user, kind: kindHand, lights: n, key: fmt.Sprintf("hand:%d:%d", night, user)}, hands*n)
		m.awards.Unlock()
		if given {
			m.redraw(guild)
		}
	}
	if err != nil {
		m.log.Warn("fair: a hand", "guild", guild, "err", err)
	}
}

// caseRows is tonight's buttons.
func caseRows(night int) []discord.ContainerSubComponent {
	row := discord.NewActionRow(
		withEmoji(discord.NewPrimaryButton("take a clue", id+":clue"), "fair_clue"),
		withEmoji(discord.NewSecondaryButton("submit an answer", id+":form"), "pp_quill"),
		discord.NewSecondaryButton("who has which clue", id+":holders"),
	)
	rows := []discord.ContainerSubComponent{row}
	var more []discord.ActionRowSubComponent
	if hasEnvoys(night) {
		more = append(more, withEmoji(discord.NewSecondaryButton("send a note", id+":notes"), "pp_envelope"))
	}
	if hasForgeries(night) {
		more = append(more, discord.NewSecondaryButton("plant a fake clue", id+":forge"), discord.NewSecondaryButton("spot a fake clue", id+":name"))
	}
	if len(more) > 0 {
		rows = append(rows, discord.NewActionRow(more...))
	}
	return rows
}

// twist is what's different about night's case, for its card.
func twist(c theCase, night int) string {
	var out []string
	if c.lie >= 0 {
		out = append(out, "one of tonight's witnesses is lying. their clue won't fit with the others, so find it and ignore it")
	}
	switch {
	case c.joined:
		out = append(out, "your team took all of its own clues, so the other two teams' clues are open to you too. press **take a clue** to see them all")
	case len(c.partners) == 2:
		out = append(out, fmt.Sprintf("tonight's mystery is shared three ways. the **%s** and the **%s** have the same one, and each team holds a third of the clues. **you don't need to work with them to solve it.** once your team takes all of its own clues, theirs open to you too. trading notes just gets you there sooner", stalls[c.partners[0]].name, stalls[c.partners[1]].name))
	}
	if hasForgeries(night) {
		out = append(out, fmt.Sprintf("a rival team might plant a fake clue in your mystery. it won't fit with the others. spot it and you get %s", lit(boost(nameGain, night))))
	}
	if hasEnvoys(night) {
		out = append(out, fmt.Sprintf("your team can send %d notes a night to other teams", notes))
	}
	if len(out) == 0 {
		return ""
	}
	return "\n" + strings.Join(out, "\n")
}

// Storage.

func addDeed(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID, kind string, n int) error {
	_, err := db.Exec(ctx, `insert into fair_deed (guild_id, night, user_id, kind, n, stall) values ($1, $2, $3, $4, $5, $6) on conflict do nothing`,
		int64(guild), night, int64(user), kind, n, stall)
	return err
}

// held is the clues user took at stall on night, in the order they took
// them: someone moved mid-night starts the new stall's deck afresh.
func held(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID) ([]int, error) {
	rows, err := db.Query(ctx, `select n from fair_deed where guild_id = $1 and night = $2 and user_id = $3 and stall = $4 and kind = 'clue' order by at, n`, int64(guild), night, int64(user), stall)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// holders is how many at stall hold each clue on night.
func holders(ctx context.Context, db DB, guild snowflake.ID, night, stall int) (map[int]int, error) {
	rows, err := db.Query(ctx, `select n, count(*) from fair_deed where guild_id = $1 and night = $2 and stall = $3 and kind = 'clue' group by n`, int64(guild), night, stall)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]int{}
	for rows.Next() {
		var n, c int
		if err := rows.Scan(&n, &c); err != nil {
			return nil, err
		}
		out[n] = c
	}
	return out, rows.Err()
}

// playedSQL is whether a member's deeds on a night at a stall count as
// having played it: any two different things. Reading the parcel's tag and
// opening it are one, as nobody opens it without reading one first.
const (
	thingsSQL = `count(distinct case kind when 'parcel' then 'tag' else kind end)`
	playedSQL = thingsSQL + ` >= 2`
)

// tookPart is whether user played night at stall.
func tookPart(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `select `+playedSQL+` from fair_deed where guild_id = $1 and night = $2 and user_id = $3 and stall = $4`,
		int64(guild), night, int64(user), stall).Scan(&ok)
	return ok, err
}

// filing is an answer filed for a stall's case.
type filing struct {
	id           int64
	night, stall int
	user, signer snowflake.ID
	answer       picks
	try, right   int
}

func fileAnswer(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID, p picks) (int64, error) {
	var fid int64
	err := db.QueryRow(ctx, `insert into fair_filing (guild_id, night, stall, user_id, answer) values ($1, $2, $3, $4, $5) returning id`,
		int64(guild), night, stall, int64(user), []int16{int16(p[0]), int16(p[1]), int16(p[2]), int16(p[3])}).Scan(&fid)
	return fid, err
}

func loadFiling(ctx context.Context, db DB, guild snowflake.ID, fid int64) (filing, error) {
	f := filing{id: fid}
	var user, signer int64
	var answer []int16
	err := db.QueryRow(ctx, `select night, stall, user_id, signer, answer, try, right_n from fair_filing where id = $1 and guild_id = $2`, fid, int64(guild)).
		Scan(&f.night, &f.stall, &user, &signer, &answer, &f.try, &f.right)
	if err != nil {
		return f, err
	}
	f.user, f.signer = snowflake.ID(user), snowflake.ID(signer)
	if len(answer) != 4 {
		return f, errors.New("fair: a filing without four parts")
	}
	for i, n := range answer {
		f.answer[i] = int(n)
	}
	return f, nil
}

// signFiling countersigns a filing as try: false when it was already, or
// another of the stall's took that try first, which the database refuses
// whichever skua asks.
func signFiling(ctx context.Context, db DB, fid int64, signer snowflake.ID, try, right int) (bool, error) {
	tag, err := db.Exec(ctx, `update fair_filing set signer = $2, try = $3, right_n = $4 where id = $1 and signer = 0`, fid, int64(signer), try, right)
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "23505" {
		return false, nil
	}
	return tag.RowsAffected() == 1, err
}

// triesUsed is how many tries a stall used on night, and whether one was
// right.
func triesUsed(ctx context.Context, db DB, guild snowflake.ID, night, stall int) (used int, solved bool, err error) {
	err = db.QueryRow(ctx, `select count(*), coalesce(bool_or(right_n = 4), false) from fair_filing where guild_id = $1 and night = $2 and stall = $3 and signer <> 0`,
		int64(guild), night, stall).Scan(&used, &solved)
	return used, solved, err
}
