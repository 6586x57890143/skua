package fair

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// The crackers: a member pulls one end of a cracker and finds a riddle in
// it. The stall's channel hears there's a cracker waiting, and the
// stall-mate who pulls the other end finds four answers and no riddle. The
// one with the riddle can't answer and the one with the answers doesn't
// know the question, so they talk, and the one with the answers has one
// try. A pair that has never cracked one together earns a little more,
// so a stall does best when everyone pairs with everyone.

const (
	crackerLights = 3
	crackerBonus  = 1
	// crackersAStall is how many crackers a stall pulls a night: ten
	// nights of them never come back round to a riddle it's heard, and
	// crackersEach is how many a member may be an end of, so it takes
	// three to pull them all.
	crackersAStall = 3
	crackersEach   = 2
	crackerMost    = crackersAStall * (crackerLights + crackerBonus)
)

// Cracker states.
const (
	waiting2 = iota // one end pulled
	pulled          // both ends: the answers are out
	cracked
	missed
	stale // the night closed on it
)

// riddle is a cracker's: its question, and its answers, the right first.
type riddle struct {
	q     string
	right string
	wrong [3]string
}

var crackerBank = []riddle{
	{"the more you take, the more you leave behind. what are they?", "footsteps", [3]string{"snowflakes", "crumbs", "presents"}},
	{"what has a neck but no head?", "a bottle", [3]string{"a scarf", "a snowman", "a candle"}},
	{"what gets wetter the more it dries?", "a towel", [3]string{"a sponge", "a mitten", "a sock"}},
	{"what has a face and two hands, but no arms or legs?", "a clock", [3]string{"a snowman", "a puppet", "a mirror"}},
	{"what can you catch but never throw?", "a cold", [3]string{"a snowball", "a ball", "a bouquet"}},
	{"what's white when it's dirty and black when it's clean?", "a blackboard", [3]string{"a chimney", "a coal sack", "a stove"}},
	{"what goes up a chimney down, but can't go down a chimney up?", "an umbrella", [3]string{"smoke", "santa", "soot"}},
	{"i'm tall when i'm young and short when i'm old. what am i?", "a candle", [3]string{"a tree", "a stocking", "a carol"}},
	{"what has one eye but can't see?", "a needle", [3]string{"a carrot", "a button", "a mitten"}},
	{"what runs but never walks, and has a mouth but never talks?", "a river", [3]string{"a sleigh", "a clock", "a fire"}},
	{"what has many teeth but can't bite?", "a comb", [3]string{"a snowman", "a wreath", "a mitten"}},
	{"what can you keep after giving it to someone?", "your word", [3]string{"a snowflake", "a candle", "a gift"}},
	{"what's always in front of you but can't be seen?", "the future", [3]string{"the north", "the snow", "the spire"}},
	{"what has a head and a tail but no body?", "a coin", [3]string{"a sleigh", "a ribbon", "a stocking"}},
	{"what kind of room has no doors or windows?", "a mushroom", [3]string{"a cellar", "a chimney", "a stall"}},
	{"what fills a room but takes up no space?", "light", [3]string{"smoke", "snow", "a tree"}},
	{"what has words but never speaks?", "a book", [3]string{"a bell", "a parrot", "a lantern"}},
	{"forward i'm heavy, backward i'm not. what am i?", "a ton", [3]string{"a sack", "a log", "a bell"}},
	{"what goes up but never comes down?", "your age", [3]string{"a kite", "a snowball", "a sleigh"}},
	{"what has to be broken before you can use it?", "an egg", [3]string{"a bell", "a key", "a lantern"}},
	{"what month has twenty-eight days?", "all of them", [3]string{"february", "none", "december"}},
	{"what travels the world while staying in a corner?", "a stamp", [3]string{"a compass", "a sleigh", "a map"}},
	{"the more of it there is, the less you see. what is it?", "darkness", [3]string{"light", "ice", "glass"}},
	{"what has legs but never walks?", "a table", [3]string{"a reindeer", "a goose", "a skater"}},
	{"feed it and it lives, give it a drink and it dies. what is it?", "fire", [3]string{"a plant", "a goose", "a cat"}},
	{"what gets bigger the more you take away?", "a hole", [3]string{"a snowball", "a pile", "a fire"}},
	{"what's so fragile that saying its name breaks it?", "silence", [3]string{"glass", "ice", "a bauble"}},
	{"what's yours, but used by others far more than you?", "your name", [3]string{"your coat", "your stall", "your sleigh"}},
	{"what comes once in a minute, twice in a moment and never in a thousand years?", "the letter m", [3]string{"a bell", "a breath", "a star"}},
	{"what has a bed but never sleeps?", "a river", [3]string{"a cat", "a baby", "a goose"}},
	{"what can you break without touching it?", "a promise", [3]string{"a bauble", "an icicle", "a cracker"}},
	{"what wears a coat in winter and pants in summer?", "a dog", [3]string{"a snowman", "a scarf", "a tree"}},
	{"a box without hinges, key or lid, yet golden treasure inside is hid. what is it?", "an egg", [3]string{"a nut", "a present", "a pie"}},
	{"thirty white horses on a red hill: first they champ, then they stamp, then they stand still. what are they?", "teeth", [3]string{"snow on a roof", "sheep", "candles"}},
	{"voiceless it cries, wingless flutters, toothless bites, mouthless mutters. what is it?", "the wind", [3]string{"a ghost", "a bat", "a fire"}},
	{"it can't be seen or felt, heard or smelt. it lies behind stars and under hills. what is it?", "the dark", [3]string{"the wind", "time", "snow"}},
	{"alive without breath, as cold as death, never thirsty, ever drinking, in mail that's never clinking. what is it?", "a fish", [3]string{"a knight", "an icicle", "a stone"}},
	{"this thing all things devours: birds, beasts, trees, flowers. what is it?", "time", [3]string{"winter", "fire", "the sea"}},
}

// cracker is one, as stored.
type cracker struct {
	id                  int64
	night, stall        int
	puller, other       snowflake.ID
	puzzle, state, pick int
	channel, msg        snowflake.ID
}

// answers is a cracker's four answers in the order its holder sees them,
// and which is right.
func (c cracker) answers(secret []byte) ([4]string, int) {
	r := crackerBank[c.puzzle%len(crackerBank)]
	all := [4]string{r.right, r.wrong[0], r.wrong[1], r.wrong[2]}
	var shown [4]string
	right := 0
	for i, j := range draw(secret, "crackopts", c.night, int(c.id)).Perm(4) {
		shown[i] = all[j]
		if j == 0 {
			right = i
		}
	}
	return shown, right
}

// crackerOrder is the order a stall finds the riddles in, all fair long.
func crackerOrder(secret []byte, stall int) []int {
	return draw(secret, "crackers", 0, stall).Perm(len(crackerBank))
}

// smallNight is tonight for a member at their stall: the night, while it's
// open and has the small games.
func (m *Module) smallNight(ctx context.Context, guild, user snowflake.ID) (s server, night, stall int, err error) {
	s = m.server(guild)
	if !s.dealt {
		return s, 0, 0, errShut
	}
	night = s.smallTonight(m.now())
	if !hasSmall(night) {
		return s, 0, 0, core.Tell("the small games run while a night of the fair is open")
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err == nil && !ok {
		err = core.Tell("you need a stall for that. /fair stall says how to get one")
	}
	return s, night, at, err
}

// pullsTonight is how many crackers user has been an end of on night.
func pullsTonight(ctx context.Context, db DB, guild snowflake.ID, night int, user snowflake.ID) (int, error) {
	var n int
	err := db.QueryRow(ctx, `select count(*) from fair_cracker where guild_id = $1 and night = $2 and (puller = $3 or other = $3) and state <> $4`,
		int64(guild), night, int64(user), stale).Scan(&n)
	return n, err
}

// pull is the pull a cracker button.
func (m *Module) pull(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	s, night, stall, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	// A cracker nobody finished before its night closed is let go.
	if _, err := m.db.Exec(ctx, `update fair_cracker set state = $3 where guild_id = $1 and night <> $2 and state in ($4, $5)`,
		int64(guild), night, stale, waiting2, pulled); err != nil {
		return err
	}
	// Counted and pulled under one lock, so two at once can't both take
	// the stall's last.
	m.signing.Lock()
	cid, puzzle, err := m.pullOne(ctx, s, guild, night, stall, user)
	m.signing.Unlock()
	if err != nil {
		return err
	}
	err = e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "your end of a cracker",
		fmt.Sprintf("a riddle falls out of it:\n> %s\na stall-mate pulls the other end from your stall's channel and finds the answers, but not the riddle. tell them it, and they choose", crackerBank[puzzle].q))))
	// Then the stall hears of it, off the interaction's clock.
	ctx = context.WithoutCancel(ctx)
	if ch := s.teams[stall].channel; ch != 0 {
		msg, perr := m.sendID(ctx, guild, ch, waitingCard(user, cid))
		if perr == nil {
			_, perr = m.db.Exec(ctx, `update fair_cracker set channel_id = $2, message_id = $3 where id = $1`, cid, int64(ch), int64(msg))
		}
		if perr != nil {
			m.log.Warn("fair: telling a stall of a cracker", "guild", guild, "err", perr)
		}
	}
	return err
}

// pullOne writes user's pull of one of stall's crackers on night, while
// both have pulls left: the next riddle in the stall's order, which is
// the count of its crackers so far, so none comes round twice.
func (m *Module) pullOne(ctx context.Context, s server, guild snowflake.ID, night, stall int, user snowflake.ID) (int64, int, error) {
	n, err := pullsTonight(ctx, m.db, guild, night, user)
	if err != nil {
		return 0, 0, err
	}
	if n >= crackersEach {
		return 0, 0, core.Tell(fmt.Sprintf("you've been an end of %d crackers tonight, the most anyone can", crackersEach))
	}
	var seen, tonight int
	if err := m.db.QueryRow(ctx, `select count(*), count(*) filter (where night = $3) from fair_cracker where guild_id = $1 and stall = $2`,
		int64(guild), stall, night).Scan(&seen, &tonight); err != nil {
		return 0, 0, err
	}
	if tonight >= crackersAStall {
		return 0, 0, core.Tell(fmt.Sprintf("your stall has pulled its %d crackers tonight", crackersAStall))
	}
	puzzle := crackerOrder(s.secret, stall)[seen%len(crackerBank)]
	var cid int64
	err = m.db.QueryRow(ctx, `insert into fair_cracker (guild_id, night, stall, puller, puzzle) values ($1, $2, $3, $4, $5)
		on conflict do nothing returning id`, int64(guild), night, stall, int64(user), puzzle).Scan(&cid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, core.Tell("you have a cracker waiting for its other end already")
	}
	return cid, puzzle, err
}

// waitingCard is a cracker waiting in its stall's channel.
func waitingCard(puller snowflake.ID, cid int64) discord.ContainerComponent {
	return brand.Card(brand.ColorNotice, Name, "a cracker",
		fmt.Sprintf("<@%s> is holding one end of a cracker. whoever pulls the other end gets the answers to their riddle", puller),
		discord.NewActionRow(withEmoji(discord.NewPrimaryButton("pull the other end", fmt.Sprintf("%s:end:%d", id, cid)), "fair_cracker")))
}

func loadCracker(ctx context.Context, db DB, guild snowflake.ID, cid int64) (cracker, error) {
	var c cracker
	var p, o, ch, msg int64
	err := db.QueryRow(ctx, `select id, night, stall, puller, other, puzzle, state, pick, channel_id, message_id from fair_cracker where guild_id = $1 and id = $2`,
		int64(guild), cid).Scan(&c.id, &c.night, &c.stall, &p, &o, &c.puzzle, &c.state, &c.pick, &ch, &msg)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, errOld
	}
	c.puller, c.other, c.channel, c.msg = snowflake.ID(p), snowflake.ID(o), snowflake.ID(ch), snowflake.ID(msg)
	return c, err
}

// crackerArg is the cracker a button or menu is for.
func crackerArg(args []string) (int64, error) {
	if len(args) != 1 {
		return 0, errOld
	}
	cid, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return 0, errOld
	}
	return cid, nil
}

// otherEnd is the pull the other end button.
func (m *Module) otherEnd(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	cid, err := crackerArg(args)
	if err != nil {
		return err
	}
	guild, user := *e.GuildID(), e.User().ID
	s, night, stall, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	c, err := loadCracker(ctx, m.db, guild, cid)
	switch {
	case err != nil:
		return err
	case c.night != night:
		return core.Tell("that cracker was from a night that's over")
	case c.stall != stall:
		return core.Tell("that's another stall's cracker")
	case c.puller == user:
		return core.Tell("it takes someone else to pull the other end")
	case c.state != waiting2:
		return core.Tell("someone's pulled the other end already")
	}
	m.signing.Lock()
	err = m.takeEnd(ctx, guild, night, cid, user)
	m.signing.Unlock()
	if err != nil {
		return err
	}
	c.other, c.state = user, pulled
	shown, _ := c.answers(s.secret)
	menu := discord.NewStringSelectMenu(fmt.Sprintf("%s:crack:%d", id, cid), "which answer is it?")
	for i, a := range shown {
		menu = menu.AddOptions(discord.NewStringSelectMenuOption(a, strconv.Itoa(i)))
	}
	err = e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "the other end",
		fmt.Sprintf("four answers fall out, and no riddle. <@%s> has it: ask them, and choose. you have one try", c.puller),
		discord.NewActionRow(menu))))
	ctx = context.WithoutCancel(ctx)
	if perr := m.editMessage(ctx, guild, c.channel, c.msg, brand.Card(brand.ColorIdle, Name, "a cracker",
		fmt.Sprintf("<@%s> and <@%s> pulled a cracker. one has the riddle, the other the answers", c.puller, c.other))); perr != nil {
		m.log.Warn("fair: a cracker's card", "guild", guild, "err", perr)
	}
	return err
}

// takeEnd makes user the other end of cracker cid, while they have pulls
// left tonight and nobody else has.
func (m *Module) takeEnd(ctx context.Context, guild snowflake.ID, night int, cid int64, user snowflake.ID) error {
	n, err := pullsTonight(ctx, m.db, guild, night, user)
	if err != nil {
		return err
	}
	if n >= crackersEach {
		return core.Tell(fmt.Sprintf("you've been an end of %d crackers tonight, the most anyone can", crackersEach))
	}
	tag, err := m.db.Exec(ctx, `update fair_cracker set other = $3, state = $4 where guild_id = $1 and id = $2 and state = $5`,
		int64(guild), cid, int64(user), pulled, waiting2)
	if err == nil && tag.RowsAffected() != 1 {
		err = core.Tell("someone's pulled the other end already")
	}
	return err
}

// crack is the answer menu of a cracker.
func (m *Module) crack(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	cid, err := crackerArg(args)
	if err != nil {
		return err
	}
	vals := e.StringSelectMenuInteractionData().Values
	if len(vals) != 1 {
		return errOld
	}
	pick, err := strconv.Atoi(vals[0])
	if err != nil || pick < 0 || pick > 3 {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s := m.server(guild)
	c, err := loadCracker(ctx, m.db, guild, cid)
	switch {
	case err != nil:
		return err
	case c.other != user:
		return core.Tell("that's not your cracker")
	case c.state != pulled:
		return core.Tell("that cracker's done")
	case c.night != s.smallTonight(m.now()):
		return core.Tell("that cracker was from a night that's over")
	}
	shown, right := c.answers(s.secret)
	state := missed
	if pick == right {
		state = cracked
	}
	tag, err := m.db.Exec(ctx, `update fair_cracker set state = $3, pick = $4 where guild_id = $1 and id = $2 and state = $5 and other = $6`,
		int64(guild), cid, state, pick, pulled, int64(user))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return core.Tell("that cracker's done")
	}
	won, why := 0, ""
	if state == cracked {
		won, why, err = m.crackerLights(ctx, s, c)
		if err != nil {
			return err
		}
	}
	var said, told string
	switch {
	case state == missed:
		said = fmt.Sprintf("it was **%s**. the cracker came apart with nothing in it", shown[right])
		told = fmt.Sprintf("<@%s> and <@%s> pulled a cracker, and missed. it was **%s**", c.puller, c.other, shown[right])
	case won == 0:
		said = fmt.Sprintf("✓ **%s**. but the stall's crackers have won all they can tonight", shown[right])
		told = fmt.Sprintf("<@%s> and <@%s> cracked one: **%s**", c.puller, c.other, shown[right])
	default:
		said = fmt.Sprintf("✓ **%s**. the %s win %d%s", shown[right], stalls[c.stall].name, won, why)
		told = fmt.Sprintf("<@%s> and <@%s> cracked one: **%s**, and win %d%s", c.puller, c.other, shown[right], won, why)
	}
	err = e.CreateMessage(discord.MessageCreate{Content: said, Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
	ctx = context.WithoutCancel(ctx)
	for _, u := range []snowflake.ID{c.puller, c.other} {
		if derr := addDeed(ctx, m.db, guild, c.night, c.stall, u, deedCracker, 0); derr != nil {
			m.log.Warn("fair: a cracker's deed", "guild", guild, "err", derr)
			continue
		}
		m.hand(ctx, guild, c.night, c.stall, u)
	}
	if perr := m.editMessage(ctx, guild, c.channel, c.msg, brand.Card(brand.ColorIdle, Name, "a cracker", told)); perr != nil {
		m.log.Warn("fair: a cracker's card", "guild", guild, "err", perr)
	}
	return err
}

// crackerLights gives a cracked cracker's lights: more for a pair that
// hadn't cracked one together before, all inside the stall's most a night.
func (m *Module) crackerLights(ctx context.Context, s server, c cracker) (int, string, error) {
	var before bool
	if err := m.db.QueryRow(ctx, `select exists (select 1 from fair_cracker where guild_id = $1 and id <> $2 and state = $3
		and ((puller = $4 and other = $5) or (puller = $5 and other = $4)))`,
		int64(s.id), c.id, cracked, int64(c.puller), int64(c.other)).Scan(&before); err != nil {
		return 0, "", err
	}
	n, why := crackerLights, ""
	if !before {
		n, why = n+crackerBonus, ", with more for a first cracker together"
	}
	n = boost(n, c.night)
	m.awards.Lock()
	given, err := award(ctx, m.db, s.id, light{night: c.night, stall: c.stall, user: c.other, kind: kindCracker, lights: n, note: "a cracker", key: fmt.Sprintf("cracker:%d", c.id)}, boost(crackerMost, c.night))
	m.awards.Unlock()
	if err != nil || !given {
		return 0, "", err
	}
	m.redraw(s.id)
	return n, why, nil
}
