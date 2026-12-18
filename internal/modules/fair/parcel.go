package fair

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// The parcel: each night every stall finds one wrapped parcel on its
// counter, with three tags tied to it. A member reads one tag, never more,
// so it takes three members to read them all, and together they say which
// of the presents is inside. No two tags give it away, and all three
// always do, and nobody opens it until all three have been read. A stall
// has two tries.

// item is something a parcel can hold: a present, by the one word it goes
// by, and what's true of it.
type item struct {
	name string
	art  int // which of presentArt draws it
	is   facts
	// vague is what its picture leaves open to argument: the candle stands
	// in a metal stick, the plum sits on paper. It fits a tag on that fact
	// either way, and its own parcels never carry one.
	vague facts
}

// facts is what's true of an item, one bit a fact.
type facts uint16

const (
	metal facts = 1 << iota
	cloth
	paper
	twice // its name has a double letter
	long  // its name is seven letters or more
	early // its name starts with a letter from a to m
	endsE // its name ends in e
	hasS  // its name has an s in it
	hasL  // its name has an l in it
	allFacts
)

// says is what a tag tied to a parcel says about a fact, true or false of
// what's inside.
var says = map[facts][2]string{
	metal: {"it isn't made of metal", "it's made of metal"},
	cloth: {"it isn't wool or cloth", "it's wool or cloth"},
	paper: {"it isn't made of paper", "it's made of paper"},
	twice: {"its name has no double letter", "its name has a double letter"},
	long:  {"its name is shorter than seven letters", "its name is seven letters or more"},
	early: {"its name starts with a letter from n to z", "its name starts with a letter from a to m"},
	endsE: {"its name doesn't end in e", "its name ends in e"},
	hasS:  {"there's no s in its name", "there's an s in its name"},
	hasL:  {"there's no l in its name", "there's an l in its name"},
}

// items are what a parcel can hold. What's true of a name is worked out
// from it, so it can't be wrong.
var items = func() []item {
	out := []item{
		{"whistle", 0, metal, metal}, {"mittens", 1, cloth, 0}, {"candle", 2, 0, metal}, {"key", 3, metal, 0},
		{"plum", 4, 0, paper}, {"goose", 5, 0, 0}, {"compass", 6, metal, 0}, {"ribbon", 7, cloth, 0},
		{"ledger", 8, paper, paper}, {"star", 9, paper, paper}, {"thimble", 10, metal, 0}, {"lantern", 11, metal, metal},
	}
	for i, it := range out {
		n := it.name
		for k := 1; k < len(n); k++ {
			if n[k] == n[k-1] {
				out[i].is |= twice
			}
		}
		if len(n) >= 7 {
			out[i].is |= long
		}
		if n[0] <= 'm' {
			out[i].is |= early
		}
		if n[len(n)-1] == 'e' {
			out[i].is |= endsE
		}
		if strings.ContainsRune(n, 's') {
			out[i].is |= hasS
		}
		if strings.ContainsRune(n, 'l') {
			out[i].is |= hasL
		}
	}
	return out
}()

// tag is one fact about a parcel's item and whether it holds.
type tag struct {
	fact facts
	yes  bool
}

func (t tag) String() string {
	if t.yes {
		return says[t.fact][1]
	}
	return says[t.fact][0]
}

// fits is the items every tag in ts is true of.
func fits(ts ...tag) []int {
	var out []int
	for i, it := range items {
		ok := true
		for _, t := range ts {
			if it.vague&t.fact == 0 && (it.is&t.fact != 0) != t.yes {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, i)
		}
	}
	return out
}

// truth is the tag about fact for item i.
func truth(i int, fact facts) tag { return tag{fact, items[i].is&fact != 0} }

// tripleSets is triples of every item, worked out once.
var tripleSets = sync.OnceValue(func() [][][3]tag {
	out := make([][][3]tag, len(items))
	for i := range items {
		out[i] = triples(i)
	}
	return out
})

// parcelAnswers is what a parcel may hold: the items three tags settle in
// three ways or more, so a parcel's tags don't give away what's in it by
// being the only ones there are. The rest stand in the lineup all the same.
var parcelAnswers = sync.OnceValue(func() []int {
	var out []int
	for i, ts := range tripleSets() {
		if len(ts) >= 3 {
			out = append(out, i)
		}
	}
	return out
})

// parcelFor is stall's parcel on night: what's in it, and its three tags
// in the order they're read.
func parcelFor(secret []byte, night, stall int) (int, [3]tag) {
	r := draw(secret, "parcel", night, stall)
	as := parcelAnswers()
	a := as[r.IntN(len(as))]
	ts := tripleSets()[a]
	t := ts[r.IntN(len(ts))]
	r.Shuffle(len(t), func(i, j int) { t[i], t[j] = t[j], t[i] })
	return a, t
}

// triples is every three tags that settle item i and no two of which do.
func triples(i int) [][3]tag {
	var out [][3]tag
	for a := facts(1); a < allFacts; a <<= 1 {
		if items[i].vague&a != 0 {
			continue
		}
		for b := a << 1; b < allFacts; b <<= 1 {
			if items[i].vague&b != 0 {
				continue
			}
			for c := b << 1; c < allFacts; c <<= 1 {
				if items[i].vague&c != 0 {
					continue
				}
				x, y, z := truth(i, a), truth(i, b), truth(i, c)
				if len(fits(x, y, z)) == 1 && len(fits(x, y)) > 1 && len(fits(x, z)) > 1 && len(fits(y, z)) > 1 {
					out = append(out, [3]tag{x, y, z})
				}
			}
		}
	}
	return out
}

const parcelTries = 2

// parcelLights is what opening the parcel wins, on the first try and the
// second.
var parcelLights = [parcelTries]int{10, 5}

// parcelCard is the parcel on a stall's counter, posted as the night opens.
func parcelCard(night int) (discord.ContainerComponent, *discord.File, error) {
	pic, err := lineupPicture()
	if err != nil {
		return discord.ContainerComponent{}, nil, err
	}
	const name = "parcel.jpg"
	alt := "the presents a parcel might hold: " + itemNames()
	return brand.Card(brand.ColorNotice, Name, fmt.Sprintf("night %d's parcel", night),
		fmt.Sprintf("your team has a parcel with three tags on it, and it holds one of the presents below. each of you can read only one tag, so it takes three of you to work out what's inside. once all three tags are read, anyone who read one can open it. you get two tries, worth %d and then %d lights",
			boost(parcelLights[0], night), boost(parcelLights[1], night)),
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt}),
		discord.NewActionRow(withEmoji(discord.NewPrimaryButton("read a tag", id+":tag"), "fair_parcel"))), discord.NewFile(name, alt, bytes.NewReader(pic)), nil
}

func itemNames() string {
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.name
	}
	return strings.Join(names, ", ")
}

// readTag is the read a tag button: the member's one tag tonight.
func (m *Module) readTag(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, night, stall, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	tries, solved, err := parcelTried(ctx, m.db, s, night, stall)
	if err != nil {
		return err
	}
	m.signing.Lock()
	k, first, err := takeTag(ctx, m.db, guild, night, stall, user)
	m.signing.Unlock()
	if err != nil {
		return err
	}
	_, ts := parcelFor(s.secret, night, stall)
	body := fmt.Sprintf("tag %d of 3 says:\n> %s\nthe other two tags are for two of your teammates. nobody can read more than one", k+1, ts[k])
	var more []discord.ContainerSubComponent
	switch {
	case solved:
		body += "\n-# your team already opened it"
	case len(tries) >= parcelTries:
		body += "\n-# your team has used both tries"
	default:
		more = append(more, discord.NewActionRow(openMenu(night)))
	}
	err = e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "a tag on the parcel", body, more...)))
	if !first {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if derr := addDeed(ctx, m.db, guild, night, stall, user, deedTag, 0); derr != nil {
		m.log.Warn("fair: a tag's deed", "guild", guild, "err", derr)
	} else {
		m.hand(ctx, guild, night, stall, user)
	}
	if ch := s.teams[stall].channel; ch != 0 && k < 3 {
		if _, perr := m.sendID(ctx, guild, ch, brand.Card(brand.ColorIdle, Name, "the parcel", fmt.Sprintf("<@%s> read tag %d of 3", user, k+1))); perr != nil {
			m.log.Warn("fair: telling a stall of a tag", "guild", guild, "err", perr)
		}
	}
	return err
}

// openMenu is the menu that opens a parcel: what might be in it.
func openMenu(night int) discord.StringSelectMenuComponent {
	menu := discord.NewStringSelectMenu(fmt.Sprintf("%s:open:%d", id, night), "what's inside?")
	for i, it := range items {
		menu = menu.AddOptions(discord.NewStringSelectMenuOption(it.name, strconv.Itoa(i)))
	}
	return menu
}

// takeTag is the tag user reads at stall on night: the one they read
// before, or the next, round the three. first is whether it's new.
func takeTag(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID) (k int, first bool, err error) {
	var at int
	err = db.QueryRow(ctx, `select tag, stall from fair_tag where guild_id = $1 and night = $2 and user_id = $3`, int64(guild), night, int64(user)).Scan(&k, &at)
	switch {
	case err == nil && at != stall:
		return 0, false, core.Tell("you already read a tag for the " + stalls[at].name + " tonight, and you only get one")
	case err == nil:
		return k, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, false, err
	}
	var n int
	if err := db.QueryRow(ctx, `select count(*) from fair_tag where guild_id = $1 and night = $2 and stall = $3`, int64(guild), night, stall).Scan(&n); err != nil {
		return 0, false, err
	}
	k = n % 3
	_, err = db.Exec(ctx, `insert into fair_tag (guild_id, night, user_id, stall, tag) values ($1, $2, $3, $4, $5)`, int64(guild), night, int64(user), stall, k)
	return k, true, err
}

// parcelTried is a stall's tries at its parcel on night, and whether one
// opened it.
func parcelTried(ctx context.Context, db DB, s server, night, stall int) ([]int, bool, error) {
	rows, err := db.Query(ctx, `select pick from fair_parcel where guild_id = $1 and night = $2 and stall = $3 order by try`, int64(s.id), night, stall)
	if err != nil {
		return nil, false, err
	}
	picks, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return nil, false, err
	}
	in, _ := parcelFor(s.secret, night, stall)
	for _, p := range picks {
		if p == in {
			return picks, true, nil
		}
	}
	return picks, false, nil
}

// openParcel is the open it menu.
func (m *Module) openParcel(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 1 {
		return errOld
	}
	night, err := strconv.Atoi(args[0])
	vals := e.StringSelectMenuInteractionData().Values
	if err != nil || len(vals) != 1 {
		return errOld
	}
	pick, err := strconv.Atoi(vals[0])
	if err != nil || pick < 0 || pick >= len(items) {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, now, stall, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	if now != night {
		return core.Tell("that parcel was from a night that's over")
	}
	var mine bool
	var read int
	err = m.db.QueryRow(ctx, `select coalesce(bool_or(user_id = $3), false), count(distinct tag) from fair_tag where guild_id = $1 and night = $2 and stall = $4`,
		int64(guild), night, int64(user), stall).Scan(&mine, &read)
	switch {
	case err != nil:
		return err
	case !mine:
		return core.Tell("read a tag first. only someone who read a tag can open the parcel")
	case read < 3:
		return core.Tell(fmt.Sprintf("%d of the 3 tags have been read. it opens once all three are read", read))
	}
	in, _ := parcelFor(s.secret, night, stall)
	m.signing.Lock()
	try, won, err := m.tryParcel(ctx, s, night, stall, user, pick, in)
	m.signing.Unlock()
	if err != nil {
		return err
	}
	if won > 0 {
		m.redraw(guild)
	}
	var said, told string
	switch {
	case won > 0:
		said = fmt.Sprintf("✓ it's the **%s**. the %s win %d lights", items[in].name, stalls[stall].name, won)
		told = fmt.Sprintf("<@%s> opened the parcel and found the **%s**, for %d lights", user, items[in].name, won)
	case try+1 < parcelTries:
		said = fmt.Sprintf("it's not the %s. your team has one try left", items[pick].name)
		told = fmt.Sprintf("<@%s> guessed the %s, but that's not it. one try left", user, items[pick].name)
	default:
		said = fmt.Sprintf("it's not the %s, and that was the last try. it was the **%s**", items[pick].name, items[in].name)
		told = fmt.Sprintf("<@%s> guessed the %s, but that's not it. the parcel had the **%s** in it", user, items[pick].name, items[in].name)
	}
	err = e.CreateMessage(discord.MessageCreate{Content: said, Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
	ctx = context.WithoutCancel(ctx)
	if derr := addDeed(ctx, m.db, guild, night, stall, user, deedParcel, 0); derr != nil {
		m.log.Warn("fair: a parcel's deed", "guild", guild, "err", derr)
	} else {
		m.hand(ctx, guild, night, stall, user)
	}
	if ch := s.teams[stall].channel; ch != 0 {
		if _, perr := m.sendID(ctx, guild, ch, brand.Card(brand.ColorIdle, Name, "the parcel", told)); perr != nil {
			m.log.Warn("fair: telling a stall of its parcel", "guild", guild, "err", perr)
		}
	}
	return err
}

// tryParcel writes a stall's try at its parcel while it has one, and says
// which try it was and what it won. A right one is awarded before the try
// is written: the award's key makes it once, so a try lost between the two
// is made again rather than leaving the lights out.
func (m *Module) tryParcel(ctx context.Context, s server, night, stall int, user snowflake.ID, pick, in int) (int, int, error) {
	tries, solved, err := parcelTried(ctx, m.db, s, night, stall)
	switch {
	case err != nil:
		return 0, 0, err
	case solved:
		return 0, 0, core.Tell("your team already opened it")
	case len(tries) >= parcelTries:
		return 0, 0, core.Tell("your team has used both tries")
	}
	won := 0
	if pick == in {
		won = boost(parcelLights[len(tries)], night)
		m.awards.Lock()
		_, err = award(ctx, m.db, s.id, light{night: night, stall: stall, user: user, kind: kindParcel, lights: won, note: "the parcel", key: fmt.Sprintf("parcel:%d:%d", night, stall)}, boost(parcelLights[0], night))
		m.awards.Unlock()
		if err != nil {
			return 0, 0, err
		}
	}
	_, err = m.db.Exec(ctx, `insert into fair_parcel (guild_id, night, stall, try, user_id, pick) values ($1, $2, $3, $4, $5, $6)`,
		int64(s.id), night, stall, len(tries), int64(user), pick)
	return len(tries), won, err
}
