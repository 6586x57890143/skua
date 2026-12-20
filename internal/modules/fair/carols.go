package fair

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// The carols: three times a night the fair channel hears a question about
// christmas somewhere in the world. Each stays open for most of a third of
// the night, so a stall in one part of the world hears every one, every
// member answers on their own, and a stall's answer is the one most of its
// members gave: a stall that's split, or level between two, has none. Ten
// guessing don't beat three who talked it over first.

const (
	carolsANight = 3
	carolLights  = 3
	// carolLong is how long one stays open: its third of the night, less
	// a gap either side.
	carolLong = nightLong/carolsANight - 2*carolGap
	carolGap  = 10 * time.Minute
)

// carol is a question and its answers, the right one first.
type carol struct {
	q     string
	right string
	wrong [3]string
}

// carolBank is every carol, drawn in an order of the fair's own.
var carolBank = []carol{
	{"which carol was first sung in 1818, in a church in oberndorf, austria?", "silent night", [3]string{"o holy night", "joy to the world", "the first noel"}},
	{"how does sinterklaas arrive in the netherlands each november?", "by steamboat", [3]string{"by sleigh", "by train", "by hot air balloon"}},
	{"what do catalan children feed for weeks, then beat with sticks until it gives presents?", "a log", [3]string{"a straw goat", "a clay pig", "a paper star"}},
	{"which swedish town builds a giant straw goat every christmas that someone tries to burn, though nobody's allowed to?", "gävle", [3]string{"uppsala", "malmö", "kiruna"}},
	{"what's given on the fifth day of christmas, in the song?", "five gold rings", [3]string{"five geese a-laying", "five calling birds", "five maids a-milking"}},
	{"what do many families in japan eat for christmas dinner?", "kfc", [3]string{"sushi", "pizza", "roast goose"}},
	{"which of santa's reindeer is named for thunder?", "donner", [3]string{"blitzen", "comet", "cupid"}},
	{"krampus, who comes for naughty children, is from the folklore of where?", "the alps", [3]string{"scandinavia", "spain", "ireland"}},
	{"in italy, who brings presents on the night before epiphany, on a broom?", "la befana", [3]string{"la principessa", "santa lucia", "nonna neve"}},
	{"what's hung on ukrainian christmas trees, after a folk tale about a poor widow?", "a spider's web", [3]string{"a pickle", "a fish", "a bird's nest"}},
	{"where does the poinsettia come from?", "mexico", [3]string{"brazil", "spain", "egypt"}},
	{"what was the name of scrooge's dead partner?", "jacob marley", [3]string{"bob cratchit", "mr fezziwig", "tiny tim"}},
	{"saint nicholas was a bishop in myra. what country is myra in now?", "turkey", [3]string{"greece", "italy", "finland"}},
	{"in iceland, what eats anyone who got no new clothes for christmas?", "a cat", [3]string{"a troll", "a goat", "a raven"}},
	{"how many yule lads come down from the icelandic mountains?", "thirteen", [3]string{"seven", "nine", "twelve"}},
	{"what is a bûche de noël?", "a cake like a log", [3]string{"a candle", "a carol", "a hat"}},
	{"which country sends london the christmas tree in trafalgar square every year?", "norway", [3]string{"sweden", "denmark", "canada"}},
	{"how many dishes are on the table at a polish christmas eve supper?", "twelve", [3]string{"four", "twenty", "five"}},
	{"what is wassail?", "a hot spiced drink", [3]string{"a carol book", "a sweet bread", "a dance"}},
	{"in the nutcracker, the sugar plum fairy rules what land?", "the land of sweets", [3]string{"the snow kingdom", "the mouse kingdom", "the frozen sea"}},
	{"who wrote the music for the nutcracker?", "tchaikovsky", [3]string{"mozart", "bach", "vivaldi"}},
	{"in the christmas truce of 1914, what did soldiers play in no man's land?", "football", [3]string{"cricket", "chess", "cards"}},
	{"in australia, christmas falls in which season?", "summer", [3]string{"winter", "spring", "autumn"}},
	{"what do children in spain leave out for the three kings to fill?", "their shoes", [3]string{"stockings", "sacks", "bowls"}},
	{"on what date does saint nicholas fill german children's boots?", "6 december", [3]string{"24 december", "1 december", "13 december"}},
	{"where do girls wear crowns of candles for saint lucia's day?", "sweden", [3]string{"spain", "ireland", "greece"}},
	{"what is panettone?", "a sweet bread", [3]string{"a carol", "a candle", "a cheese"}},
	{"counting marley, how many ghosts visit scrooge?", "four", [3]string{"three", "five", "two"}},
	{"rudolph was made up in 1939 for a booklet given away by which shop?", "montgomery ward", [3]string{"macy's", "sears", "harrods"}},
	{"in 'twas the night before christmas, how many reindeer pull the sleigh?", "eight", [3]string{"nine", "six", "twelve"}},
	{"whose feast is the day after christmas?", "saint stephen's", [3]string{"saint nicholas's", "saint lucia's", "saint andrew's"}},
	{"christmas island, in the indian ocean, belongs to which country?", "australia", [3]string{"indonesia", "the uk", "india"}},
	{"what is the star lantern hung at christmas in the philippines called?", "a parol", [3]string{"a piñata", "a barong", "a sampaguita"}},
	{"what do las posadas, nine nights in mexico, act out?", "mary and joseph seeking a room", [3]string{"the kings' journey", "the shepherds' watch", "the flight into egypt"}},
	{"who wrote messiah, with its hallelujah chorus?", "handel", [3]string{"bach", "haydn", "beethoven"}},
	{"how many sundays of advent are there before christmas?", "four", [3]string{"three", "two", "six"}},
	{"what's the traditional christmas tree decoration said to bring luck in germany, though few germans have heard of it?", "a glass pickle", [3]string{"a glass bird", "a tin star", "a walnut"}},
	{"in the carol, what did good king wenceslas look out on?", "the feast of stephen", [3]string{"the frozen river", "christmas morning", "the new year"}},
	{"where does the twelve days' partridge sit?", "in a pear tree", [3]string{"in an apple tree", "on a holly bush", "in a fir tree"}},
}

// carolOf is night's carol k for s: the question and its four answers in
// the order they're shown, with which is right.
func (s server) carolOf(night, k int) (carol, [4]string, int) {
	order := draw(s.secret, "carols", 0, 0).Perm(len(carolBank))
	c := carolBank[order[((night-1)*carolsANight+k)%len(carolBank)]]
	all := [4]string{c.right, c.wrong[0], c.wrong[1], c.wrong[2]}
	var shown [4]string
	right := 0
	for i, j := range draw(s.secret, "carolopts", night, k).Perm(4) {
		shown[i] = all[j]
		if j == 0 {
			right = i
		}
	}
	return c, shown, right
}

// carolAt is when night's carol k rings: the start of its third of the
// night, closing before the next does.
func (s server) carolAt(night, k int) time.Time {
	return s.opensAt(night).Add(time.Duration(k)*(nightLong/carolsANight) + carolGap)
}

// nextCarol is the carol open at now or the next to ring tonight, and
// whether there's one.
func (s server) nextCarol(now time.Time) (time.Time, bool) {
	n := s.night(now)
	if !hasSmall(n) {
		return time.Time{}, false
	}
	for k := range carolsANight {
		if at := s.carolAt(n, k); now.Before(at.Add(carolLong)) {
			return at, true
		}
	}
	return time.Time{}, false
}

func carolKey(night, k int) string { return fmt.Sprintf("carol:%d:%d", night, k) }

// ringCarol posts a carol in the fair channel.
func (m *Module) ringCarol(ctx context.Context, s server, night, k int) error {
	c, shown, _ := s.carolOf(night, k)
	pic, err := CarolScreen(c.q, fmt.Sprintf("night %d", night))
	if err != nil {
		return err
	}
	row := discord.NewActionRow()
	for i, a := range shown {
		row = row.AddComponents(discord.NewSecondaryButton(a, fmt.Sprintf("%s:carol:%d:%d:%d", id, night, k, i)))
	}
	end := s.carolAt(night, k).Add(carolLong)
	name := "carol.jpg"
	if bytes.HasPrefix(pic, []byte("RIFF")) {
		name = "carol.webp"
	}
	alt := "christmas trivia: " + c.q
	card := brand.Card(brand.ColorNotice, Name, fmt.Sprintf("christmas trivia, %d of %d tonight", k+1, carolsANight),
		fmt.Sprintf("**%s**\neveryone answers, and your team's answer is the one most of you pick, so agree on it in your team channel first. every team that gets it right wins %d lights\n-# it ends <t:%d:R>", c.q, boost(carolLights, night), end.Unix()),
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt}), row)
	msg, err := m.sendID(ctx, s.id, s.channel, card, discord.NewFile(name, alt, bytes.NewReader(pic)))
	if err != nil {
		return err
	}
	return savePost(ctx, m.db, s.id, carolKey(night, k), s.channel, msg)
}

// sing is a carol's answer button.
func (m *Module) sing(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 3 {
		return errOld
	}
	night, err1 := strconv.Atoi(args[0])
	k, err2 := strconv.Atoi(args[1])
	pick, err3 := strconv.Atoi(args[2])
	if err1 != nil || err2 != nil || err3 != nil || !hasSmall(night) || k < 0 || k >= carolsANight || pick < 0 || pick > 3 {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s := m.server(guild)
	if at := s.carolAt(night, k); m.now().Before(at) || !m.now().Before(at.Add(carolLong)) {
		return core.Tell("that question is over")
	}
	stall, ok, err := place(ctx, m.db, guild, user)
	if err != nil {
		return err
	}
	if !ok {
		return core.Tell("you need to be on a team to answer. /fair stall explains how to join one")
	}
	if _, err := m.db.Exec(ctx, `insert into fair_carol (guild_id, night, k, user_id, stall, pick) values ($1, $2, $3, $4, $5, $6)
		on conflict (guild_id, night, k, user_id) do update set stall = excluded.stall, pick = excluded.pick, at = now()`,
		int64(guild), night, k, int64(user), stall, pick); err != nil {
		return err
	}
	_, shown, _ := s.carolOf(night, k)
	// The answer first: the deed and the hand are the stall's business.
	err = e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("✓ you picked **%s** for the %s. press another to change it before it ends", shown[pick], stalls[stall].name),
		Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
	ctx = context.WithoutCancel(ctx)
	if err := addDeed(ctx, m.db, guild, night, stall, user, deedCarol, k); err != nil {
		m.log.Warn("fair: a carol's deed", "guild", guild, "err", err)
	} else {
		m.hand(ctx, guild, night, stall, user)
	}
	return err
}

// chorus is each stall's answer to a carol: the pick most of its members
// gave, or -1 for a stall that gave none or was level between two.
func chorus(picks map[int][4]int) [Stalls]int {
	var out [Stalls]int
	for i := range out {
		out[i] = -1
		votes, ok := picks[i]
		if !ok {
			continue
		}
		best, level := 0, false
		for p := 1; p < 4; p++ {
			switch {
			case votes[p] > votes[best]:
				best, level = p, false
			case votes[p] == votes[best]:
				level = true
			}
		}
		if votes[best] > 0 && !level {
			out[i] = best
		}
	}
	return out
}

// carolEnd settles a carol: lights to every stall whose answer was right,
// and the card in the fair channel says what it was.
func (m *Module) carolEnd(ctx context.Context, s server, night, k int) error {
	rows, err := m.db.Query(ctx, `select stall, pick, count(*) from fair_carol where guild_id = $1 and night = $2 and k = $3 group by stall, pick`, int64(s.id), night, k)
	if err != nil {
		return err
	}
	picks := map[int][4]int{}
	for rows.Next() {
		var st, p, n int
		if err := rows.Scan(&st, &p, &n); err != nil {
			rows.Close()
			return err
		}
		if st >= 0 && st < Stalls && p >= 0 && p < 4 {
			v := picks[st]
			v[p] = n
			picks[st] = v
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ch, msg, err := loadPost(ctx, m.db, s.id, carolKey(night, k))
	if err != nil {
		return err
	}
	if msg == 0 && len(picks) == 0 {
		return nil // it never rang: skua was down the whole half hour
	}
	c, shown, right := s.carolOf(night, k)
	n := boost(carolLights, night)
	// The lights first: once they're in, the card saying so is only a card,
	// and a channel skua lost can't hold up the night's pay.
	var had []int
	m.awards.Lock()
	for st, p := range chorus(picks) {
		if p != right {
			continue
		}
		had = append(had, st)
		if _, err := award(ctx, m.db, s.id, light{night: night, stall: st, kind: kindCarol, lights: n, note: "christmas trivia", key: fmt.Sprintf("carol:%d:%d:%d", night, k, st)}, n*carolsANight); err != nil {
			m.awards.Unlock()
			return err
		}
	}
	m.awards.Unlock()
	if len(had) > 0 {
		m.redraw(s.id)
	}
	body := fmt.Sprintf("**%s**\nthe answer was **%s**. ", c.q, shown[right])
	switch {
	case len(had) == 0:
		body += "no team got it"
	case len(had) == 1:
		body += "only the " + stalls[had[0]].name + " got it and win " + strconv.Itoa(n) + " lights"
	default:
		body += stallNames(had) + " got it and win " + strconv.Itoa(n) + " lights each"
	}
	card := brand.Card(brand.ColorIdle, Name, fmt.Sprintf("christmas trivia, %d of %d tonight", k+1, carolsANight), body)
	if msg == 0 {
		_, err = m.sendID(ctx, s.id, s.channel, card)
	} else {
		err = m.editMessage(ctx, s.id, ch, msg, card)
	}
	if err != nil {
		m.log.Warn("fair: a carol's answer card", "guild", s.id, "err", err)
	}
	return nil
}

// carolLine is the fair card's line about the carols at now.
func (s server) carolLine(now time.Time) string {
	at, ok := s.nextCarol(now)
	switch {
	case !ok:
		return ""
	case now.Before(at):
		return fmt.Sprintf("\n**trivia** <t:%d:R>", at.Unix())
	}
	return fmt.Sprintf("\n**trivia** open now, until <t:%d:t>", at.Add(carolLong).Unix())
}
