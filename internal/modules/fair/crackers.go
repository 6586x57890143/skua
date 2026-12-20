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
	{"the more you take, the more you leave behind. what are they?", "footsteps", [3]string{"breaths", "photographs", "secrets"}},
	{"what has a neck but no head?", "a bottle", [3]string{"a river", "a coin", "a needle"}},
	{"what gets wetter the more it dries?", "a towel", [3]string{"a candle", "a river", "a cloud"}},
	{"what has a face and two hands, but no arms or legs?", "a clock", [3]string{"a coin", "a mountain", "a mirror"}},
	{"what can you catch but never throw?", "a cold", [3]string{"a shadow", "an echo", "a promise"}},
	{"what's white when it's dirty and black when it's clean?", "a blackboard", [3]string{"a chimney", "a shadow", "a coal scuttle"}},
	{"what goes up a chimney down, but can't go down a chimney up?", "an umbrella", [3]string{"smoke", "a ladder", "a candle"}},
	{"i'm tall when i'm young and short when i'm old. what am i?", "a candle", [3]string{"a tree", "a giraffe", "a mountain"}},
	{"what has one eye but can't see?", "a needle", [3]string{"a camera", "an owl", "a lighthouse"}},
	{"what runs but never walks, and has a mouth but never talks?", "a river", [3]string{"a clock", "a road", "a fire"}},
	{"what has many teeth but can't bite?", "a comb", [3]string{"a shark", "a mouth", "a wolf"}},
	{"what can you keep after giving it to someone?", "your word", [3]string{"a gift", "a coin", "a ring"}},
	{"what's always in front of you but can't be seen?", "the future", [3]string{"the horizon", "your nose", "the past"}},
	{"what has a head and a tail but no body?", "a coin", [3]string{"a snake", "a match", "a fox"}},
	{"what kind of room has no doors or windows?", "a mushroom", [3]string{"a ballroom", "a cloakroom", "a darkroom"}},
	{"what fills a room but takes up no space?", "light", [3]string{"smoke", "water", "a carpet"}},
	{"what has words but never speaks?", "a book", [3]string{"a parrot", "a bell", "a choir"}},
	{"forward i'm heavy, backward i'm not. what am i?", "a ton", [3]string{"a sack", "a stone", "a pound"}},
	{"what goes up but never comes down?", "your age", [3]string{"a kite", "a balloon", "the sun"}},
	{"what has to be broken before you can use it?", "an egg", [3]string{"a bell", "a key", "a lantern"}},
	{"what travels the world while staying in a corner?", "a stamp", [3]string{"a compass", "a globe", "a spider"}},
	{"the more of it there is, the less you see. what is it?", "darkness", [3]string{"light", "a window", "a lamp"}},
	{"what has legs but never walks?", "a table", [3]string{"a spider", "a goose", "a heron"}},
	{"feed it and it lives, give it a drink and it dies. what is it?", "fire", [3]string{"a plant", "a goldfish", "a sponge"}},
	{"what gets bigger the more you take away?", "a hole", [3]string{"a pile", "a cake", "a snowball"}},
	{"what's so fragile that saying its name breaks it?", "silence", [3]string{"glass", "ice", "a bauble"}},
	{"what's yours, but used by others far more than you?", "your name", [3]string{"your coat", "your voice", "your shadow"}},
	{"what comes once in a minute, twice in a moment and never in a thousand years?", "the letter m", [3]string{"the letter o", "a breath", "a blink"}},
	{"what has a bed but never sleeps?", "a river", [3]string{"a cat", "a baby", "a goose"}},
	{"what can you break without touching it?", "a promise", [3]string{"a mirror", "an icicle", "a cracker"}},
	{"what wears a coat in winter and pants in summer?", "a dog", [3]string{"a snowman", "a scarecrow", "a tree"}},
	{"a box without hinges, key or lid, yet golden treasure inside is hid. what is it?", "an egg", [3]string{"a locket", "a chest", "a purse"}},
	{"thirty white horses on a red hill: first they champ, then they stamp, then they stand still. what are they?", "teeth", [3]string{"snow on a roof", "sheep", "clouds at sunset"}},
	{"voiceless it cries, wingless flutters, toothless bites, mouthless mutters. what is it?", "the wind", [3]string{"a bat", "a bird", "a bell"}},
	{"it can't be seen, can't be felt, can't be heard, can't be smelt. it lies behind stars and under hills, and empty holes it fills. what is it?", "the dark", [3]string{"a mountain", "a star", "a river"}},
	{"alive without breath, as cold as death, never thirsty, ever drinking, in mail that's never clinking. what is it?", "a fish", [3]string{"a knight", "an icicle", "a stone"}},
	{"this thing all things devours: birds, beasts, trees, flowers; gnaws iron, bites steel, grinds hard stones to meal. what is it?", "time", [3]string{"fire", "a dragon", "the sea"}},
	{"what has keys but can't open a single lock?", "a piano", [3]string{"a jailer", "a map", "a castle"}},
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
		return s, 0, 0, core.Tell("the small games only run while a night of the fair is on")
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err == nil && !ok {
		err = core.Tell("you need to be on a team for that. /fair stall explains how to join one")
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
	// A riddle lost with a reload is read again from the same button.
	var puzzle int
	err = m.db.QueryRow(ctx, `select puzzle from fair_cracker where guild_id = $1 and night = $2 and puller = $3 and state in ($4, $5) order by id desc limit 1`,
		int64(guild), night, int64(user), waiting2, pulled).Scan(&puzzle)
	switch {
	case err == nil:
		return e.CreateMessage(riddleCard(puzzle))
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	ch := s.teams[stall].channel
	if ch == 0 {
		return core.Tell("your team doesn't have a channel to pull a cracker in")
	}
	// Counted and pulled under one lock, so two at once can't both take
	// the stall's last.
	m.signing.Lock()
	cid, puzzle, err := m.pullOne(ctx, s, guild, night, stall, user)
	m.signing.Unlock()
	if err != nil {
		return err
	}
	// The stall hears of it before the riddle's shown: a cracker whose
	// other end nobody can reach would hold a pull and a place all night.
	msg, err := m.sendID(ctx, guild, ch, waitingCard(user, cid))
	if err == nil {
		_, err = m.db.Exec(ctx, `update fair_cracker set channel_id = $2, message_id = $3 where id = $1`, cid, int64(ch), int64(msg))
	}
	if err != nil {
		if _, derr := m.db.Exec(context.WithoutCancel(ctx), `delete from fair_cracker where id = $1 and state = $2`, cid, waiting2); derr != nil {
			m.log.Warn("fair: dropping a cracker", "guild", guild, "err", derr)
		}
		m.log.Warn("fair: telling a stall of a cracker", "guild", guild, "err", err)
		return core.Tell("the cracker didn't work. try again in a minute")
	}
	m.touch(guild, night, stall)
	return e.CreateMessage(riddleCard(puzzle))
}

// riddleCard is the puller's end of a cracker.
func riddleCard(puzzle int) discord.MessageCreate {
	return private(brand.Card(brand.ColorNotice, Name, "your end of the cracker",
		fmt.Sprintf("a riddle falls out:\n> %s\na teammate who pulls the other end in your team channel gets the possible answers but not the riddle. tell them the riddle and they pick the answer", crackerBank[puzzle].q)))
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
		return 0, 0, core.Tell(fmt.Sprintf("you've already pulled %d crackers tonight, which is the most anyone can", crackersEach))
	}
	var seen, tonight int
	if err := m.db.QueryRow(ctx, `select count(*), count(*) filter (where night = $3) from fair_cracker where guild_id = $1 and stall = $2`,
		int64(guild), stall, night).Scan(&seen, &tonight); err != nil {
		return 0, 0, err
	}
	if tonight >= crackersAStall {
		return 0, 0, core.Tell(fmt.Sprintf("your team has already pulled its %d crackers tonight", crackersAStall))
	}
	puzzle := crackerOrder(s.secret, stall)[seen%len(crackerBank)]
	var cid int64
	err = m.db.QueryRow(ctx, `insert into fair_cracker (guild_id, night, stall, puller, puzzle) values ($1, $2, $3, $4, $5)
		on conflict do nothing returning id`, int64(guild), night, stall, int64(user), puzzle).Scan(&cid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, core.Tell("you already have a cracker waiting for someone to pull the other end")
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
		return core.Tell("that's another team's cracker")
	case c.puller == user:
		return core.Tell("someone else has to pull the other end")
	case c.other == user && c.state == pulled:
		return e.CreateMessage(answersCard(c, s.secret)) // lost with a reload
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
	err = e.CreateMessage(answersCard(c, s.secret))
	ctx = context.WithoutCancel(ctx)
	if perr := m.editMessage(ctx, guild, c.channel, c.msg, brand.Card(brand.ColorIdle, Name, "a cracker",
		fmt.Sprintf("<@%s> and <@%s> pulled a cracker. one has the riddle and the other has the answers", c.puller, c.other))); perr != nil {
		m.log.Warn("fair: a cracker's card", "guild", guild, "err", perr)
	}
	return err
}

// answersCard is the other end of a cracker: its answers, and no riddle.
func answersCard(c cracker, secret []byte) discord.MessageCreate {
	shown, _ := c.answers(secret)
	menu := discord.NewStringSelectMenu(fmt.Sprintf("%s:crack:%d", id, c.id), "which answer is right?")
	for i, a := range shown {
		menu = menu.AddOptions(discord.NewStringSelectMenuOption(a, strconv.Itoa(i)))
	}
	return private(brand.Card(brand.ColorNotice, Name, "the other end",
		fmt.Sprintf("four answers fall out but no riddle. <@%s> has the riddle, so ask them and pick one. you get one try", c.puller),
		discord.NewActionRow(menu)))
}

// takeEnd makes user the other end of cracker cid, while they have pulls
// left tonight and nobody else has.
func (m *Module) takeEnd(ctx context.Context, guild snowflake.ID, night int, cid int64, user snowflake.ID) error {
	n, err := pullsTonight(ctx, m.db, guild, night, user)
	if err != nil {
		return err
	}
	if n >= crackersEach {
		return core.Tell(fmt.Sprintf("you've already pulled %d crackers tonight, which is the most anyone can", crackersEach))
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
	m.signing.Lock()
	c, state, won, why, err := m.settleCracker(ctx, s, cid, user, pick)
	m.signing.Unlock()
	if err != nil {
		return err
	}
	if won > 0 {
		m.redraw(guild)
	}
	shown, right := c.answers(s.secret)
	var said, told string
	switch {
	case state == missed:
		said = fmt.Sprintf("not quite. the answer was **%s**", shown[right])
		told = fmt.Sprintf("<@%s> and <@%s> pulled a cracker and missed. the answer was **%s**", c.puller, c.other, shown[right])
	case won == 0:
		said = fmt.Sprintf("✓ **%s** is right, but your team's crackers have already won the most they can tonight", shown[right])
		told = fmt.Sprintf("<@%s> and <@%s> got it right: **%s**", c.puller, c.other, shown[right])
	default:
		said = fmt.Sprintf("✓ **%s** is right. the %s win %d lights%s", shown[right], stalls[c.stall].name, won, why)
		told = fmt.Sprintf("<@%s> and <@%s> got it right with **%s** and win %d lights%s", c.puller, c.other, shown[right], won, why)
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

// settleCracker answers cracker cid with pick. A right one is awarded
// before the cracker is marked: the award's key makes it once, so an
// answer lost between the two can be given again.
func (m *Module) settleCracker(ctx context.Context, s server, cid int64, user snowflake.ID, pick int) (c cracker, state, won int, why string, err error) {
	c, err = loadCracker(ctx, m.db, s.id, cid)
	switch {
	case err != nil:
		return c, 0, 0, "", err
	case c.other != user:
		return c, 0, 0, "", core.Tell("that's not your cracker")
	case c.state != pulled:
		return c, 0, 0, "", core.Tell("that cracker is already done")
	case c.night != s.smallTonight(m.now()):
		return c, 0, 0, "", core.Tell("that cracker was from a night that's over")
	}
	state = missed
	if _, right := c.answers(s.secret); pick == right {
		state = cracked
		if won, why, err = m.crackerLights(ctx, s, c); err != nil {
			return c, 0, 0, "", err
		}
	}
	_, err = m.db.Exec(ctx, `update fair_cracker set state = $3, pick = $4 where guild_id = $1 and id = $2 and state = $5`,
		int64(s.id), cid, state, pick, pulled)
	return c, state, won, why, err
}

// crackerLights gives a cracked cracker's lights: more for a pair that
// hadn't cracked one together tonight, all inside the stall's most a
// night. Tonight, not ever: over the fair a big stall has pairs to spare.
func (m *Module) crackerLights(ctx context.Context, s server, c cracker) (int, string, error) {
	var before bool
	if err := m.db.QueryRow(ctx, `select exists (select 1 from fair_cracker where guild_id = $1 and id <> $2 and state = $3 and night = $6
		and ((puller = $4 and other = $5) or (puller = $5 and other = $4)))`,
		int64(s.id), c.id, cracked, int64(c.puller), int64(c.other), c.night).Scan(&before); err != nil {
		return 0, "", err
	}
	n, why := crackerLights, ""
	if !before {
		n, why = n+crackerBonus, ", with a bonus for their first cracker together tonight"
	}
	n = boost(n, c.night)
	m.awards.Lock()
	given, err := award(ctx, m.db, s.id, light{night: c.night, stall: c.stall, user: c.other, kind: kindCracker, lights: n, note: "a cracker", key: fmt.Sprintf("cracker:%d", c.id)}, boost(crackerMost, c.night))
	m.awards.Unlock()
	if err != nil || !given {
		return 0, "", err
	}
	return n, why, nil
}
