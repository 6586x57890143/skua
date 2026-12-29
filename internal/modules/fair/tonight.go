package fair

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/pixel"
)

// The tonight card is a team's one card for a night: every game it can
// play together, how far it's got with each and the buttons for them. It
// goes up in the team's channel as the night opens, is brought up to date
// as they play, moves back to the bottom when it's talked over, and closes
// with the answers.

const (
	// tonightEvery is how soon a team's card is brought up to date again:
	// a busy team would otherwise have it edited with every press.
	tonightEvery = time.Minute
	tonightPic   = "tonight.webp"
	// crowd is how many of a team's players stand at its stall at most.
	crowd = 6
)

// drawn is a tonight card as it was last put up.
type drawn struct {
	at time.Time
	// face is what the clock alone changes on it, pic what its picture
	// shows and said all of it, so an edit that changes nothing isn't sent.
	face, pic, said string
	// touched is whether somebody played since.
	touched bool
}

func tonightKey(night, stall int) string { return fmt.Sprintf("tonight:%d:%d", night, stall) }

// touch has a team's tonight card brought up to date at a turn of the clock.
func (m *Module) touch(guild snowflake.ID, night, stall int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := caseKey{guild, night, stall}
	d := m.tonights[k]
	d.touched = true
	m.tonights[k] = d
}

// tonightFace is what the clock changes on night's card.
func (m *Module) tonightFace(s server, night int, now time.Time) string {
	open := s.opensAt(night)
	round, _, ringing := s.bells(night, now)
	return fmt.Sprint(round, ringing, now.Before(open.Add(predictOpen)), now.Before(open.Add(secondAfter)), now.Before(open.Add(deckAfter)),
		night == christmas && now.Before(s.dressBy()), night == christmas && now.Before(s.showing()), now.Before(s.closesAt(night)), m.stepDone(s.id, fmt.Sprintf("predictend:%d", night)))
}

// tonightClock keeps every team's card for night: up while it's open, up to
// date until its results are old news.
func (m *Module) tonightClock(ctx context.Context, s server, night int, now time.Time) {
	open, shut := s.opensAt(night), s.closesAt(night)
	if now.Before(open) || now.Sub(shut) >= resultsFor {
		return
	}
	for i, t := range s.teams {
		if t.channel == 0 {
			continue
		}
		// One that couldn't go up while the night was open still goes up with
		// the answers.
		m.step(ctx, s.id, fmt.Sprintf("open:%d:%d", night, i), func() error { return m.postTonight(ctx, s, night, i) })
		if now.Before(shut) {
			if _, up, err := loadPost(ctx, m.db, s.id, tonightKey(night, i)); err == nil && m.buried(ctx, t.channel, up, now) {
				if err := m.postTonight(ctx, s, night, i); err != nil {
					m.log.Warn("fair: moving a tonight card down", "guild", s.id, "err", err)
				}
			}
		}
		m.mu.Lock()
		d := m.tonights[caseKey{s.id, night, i}]
		m.mu.Unlock()
		if now.Sub(d.at) < tonightEvery || !d.touched && d.face == m.tonightFace(s, night, now) {
			continue
		}
		if err := m.editTonight(ctx, s, night, i, now); err != nil {
			m.log.Warn("fair: a tonight card", "guild", s.id, "err", err)
		}
	}
}

// buried is whether someone wrote under message up in channel, asked at
// most once every bumpEvery.
func (m *Module) buried(ctx context.Context, channel, up snowflake.ID, now time.Time) bool {
	r, _ := m.client()
	if up == 0 || r == nil {
		return false
	}
	m.mu.Lock()
	due := now.Sub(m.bumped[channel]) >= bumpEvery
	if due {
		m.bumped[channel] = now
	}
	m.mu.Unlock()
	if !due {
		return false
	}
	last, err := r.GetMessages(channel, 0, 0, 0, 1, rest.WithCtx(ctx))
	return err == nil && len(last) > 0 && last[0].ID != up
}

// claimTonight notes a team's card as drawn now, before what it says is
// read: whoever plays after that marks it again. It returns what it was.
func (m *Module) claimTonight(s server, night, stall int, now time.Time) drawn {
	face := m.tonightFace(s, night, now)
	m.mu.Lock()
	defer m.mu.Unlock()
	k := caseKey{s.id, night, stall}
	was := m.tonights[k]
	m.tonights[k] = drawn{at: now, face: face, pic: was.pic, said: was.said}
	return was
}

// shown notes what a team's card says now and its picture shows.
func (m *Module) shown(guild snowflake.ID, t tonight, said string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := caseKey{guild, t.night, t.stall}
	d := m.tonights[k]
	d.pic, d.said = t.scene(), said
	m.tonights[k] = d
}

// says is everything t's card depends on.
func (t tonight) says(face string) string { return fmt.Sprintf("%+v %s", t, face) }

// postTonight puts a team's card up at the bottom of its channel and takes
// down the one before.
func (m *Module) postTonight(ctx context.Context, s server, night, stall int) (err error) {
	m.boards[stall].Lock()
	defer m.boards[stall].Unlock()
	defer func() {
		// The card that's still up may be behind.
		if err != nil {
			m.touch(s.id, night, stall)
		}
	}()
	now := m.now()
	m.claimTonight(s, night, stall, now)
	said := m.tonightFace(s, night, now)
	t, err := m.loadTonight(ctx, s, night, stall)
	if err != nil {
		return err
	}
	pic, err := StallScreen(stall, t.bulbs, t.players)
	if err != nil {
		return err
	}
	ch, key := s.teams[stall].channel, tonightKey(night, stall)
	was, old, err := loadPost(ctx, m.db, s.id, key)
	if err != nil {
		return err
	}
	msg, err := m.sendOn(ctx, guard.FairBoard, s.id, ch, m.tonightCard(s, t), discord.NewFile(tonightPic, t.alt(), bytes.NewReader(pic)))
	if err != nil {
		return err
	}
	if err := savePost(ctx, m.db, s.id, key, ch, msg); err != nil {
		// It went up, but skua won't know it again: take it down, and the
		// one before stays the team's card, or the next try puts one up.
		m.throwOut(s.id, post{ch, msg})
		return err
	}
	m.shown(s.id, t, t.says(said))
	if old != 0 {
		m.throwOut(s.id, post{was, old})
	}
	return nil
}

// editTonight brings a team's card up to date where it is. Its picture is
// only sent again when what it shows changed: an edit that leaves the
// attachments out keeps the one that's there.
func (m *Module) editTonight(ctx context.Context, s server, night, stall int, now time.Time) error {
	m.boards[stall].Lock()
	defer m.boards[stall].Unlock()
	ch, msg, err := loadPost(ctx, m.db, s.id, tonightKey(night, stall))
	if err != nil {
		return err
	}
	was := m.claimTonight(s, night, stall, now)
	if msg == 0 {
		return nil
	}
	fail := func(err error) error {
		m.touch(s.id, night, stall)
		return err
	}
	t, err := m.loadTonight(ctx, s, night, stall)
	if err != nil {
		return fail(err)
	}
	said := t.says(m.tonightFace(s, night, now))
	if said == was.said {
		return nil
	}
	u := discord.NewMessageUpdateV2(m.tonightCard(s, t))
	if t.scene() != was.pic {
		pic, err := StallScreen(stall, t.bulbs, t.players)
		if err != nil {
			return fail(err)
		}
		u = edited(m.tonightCard(s, t), discord.NewFile(tonightPic, t.alt(), bytes.NewReader(pic)))
	}
	if err := m.editOn(ctx, guard.FairBoard, s.id, ch, msg, u); err != nil {
		return fail(err)
	}
	m.shown(s.id, t, said)
	return nil
}

// tonight is everything a team's card says.
type tonight struct {
	night, stall int
	over         bool
	// lights are the team's tonight, place where that puts it tonight and
	// overall; bulbs how many of its stall's are lit.
	lights, place, overall int
	bulbs, players         int

	// The mystery.
	clues, used int
	solved      bool
	worth       int

	guesses []guess

	tags, opens int
	opened      bool
	wrong       int // the last wrong guess at what's in it, -1 for none

	crackers, cracked int

	orders int

	// The bells while they ring: how many answered, and the round's card in
	// the fair channel.
	answered int
	flock    snowflake.ID

	predicted int
	call      [2]int
	calledFor int // what the calls won, -1 until they're settled
}

func (m *Module) loadTonight(ctx context.Context, s server, night, stall int) (tonight, error) {
	t := tonight{night: night, stall: stall, over: !m.now().Before(s.closesAt(night)), calledFor: -1, wrong: -1}
	lights, err := nightLights(ctx, m.db, s.id, night)
	if err != nil {
		return t, err
	}
	sum, err := totals(ctx, m.db, s.id)
	if err != nil {
		return t, err
	}
	t.lights, t.bulbs = lights[stall], bright(sum[stall], slices.Max(sum[:]))
	for _, st := range standings(lights) {
		if st.stall == stall {
			t.place = st.place
		}
	}
	for _, st := range standings(sum) {
		if st.stall == stall {
			t.overall = st.place
		}
	}
	g := int64(s.id)
	if err := m.db.QueryRow(ctx, `select count(distinct user_id), count(distinct n) filter (where kind = $4) from fair_deed where guild_id = $1 and night = $2 and stall = $3`,
		g, night, stall, deedClue).Scan(&t.players, &t.clues); err != nil {
		return t, err
	}
	if hasCase(night) {
		if t.used, t.solved, err = triesUsed(ctx, m.db, s.id, night, stall); err != nil {
			return t, err
		}
		t.worth = boost(caseWorth(t.used), night)
	}
	if t.guesses, err = loadGuesses(ctx, m.db, s.id, night, stall); err != nil {
		return t, err
	}
	if err := m.db.QueryRow(ctx, `select count(distinct tag) from fair_tag where guild_id = $1 and night = $2 and stall = $3`, g, night, stall).Scan(&t.tags); err != nil {
		return t, err
	}
	tried, opened, err := parcelTried(ctx, m.db, s, night, stall)
	if err != nil {
		return t, err
	}
	t.opens, t.opened = len(tried), opened
	if len(tried) > 0 && !opened {
		t.wrong = tried[len(tried)-1]
	}
	if err := m.db.QueryRow(ctx, `select count(*), count(*) filter (where state = $4) from fair_cracker where guild_id = $1 and night = $2 and stall = $3`,
		g, night, stall, cracked).Scan(&t.crackers, &t.cracked); err != nil {
		return t, err
	}
	if err := m.db.QueryRow(ctx, `select count(*) from fair_order where guild_id = $1 and night = $2 and stall = $3`, g, night, stall).Scan(&t.orders); err != nil {
		return t, err
	}
	if round, _, ringing := s.bells(night, m.now()); ringing {
		if err := m.db.QueryRow(ctx, `select count(*) from fair_bell where guild_id = $1 and night = $2 and round = $3 and stall = $4`, g, night, round, stall).Scan(&t.answered); err != nil {
			return t, err
		}
		if _, t.flock, err = loadPost(ctx, m.db, s.id, bellKey(night, round)); err != nil {
			return t, err
		}
	}
	picks, err := loadPicks(ctx, m.db, s.id, night)
	if err != nil {
		return t, err
	}
	t.call = calls(picks)[stall]
	if err := m.db.QueryRow(ctx, `select count(distinct user_id) from fair_predict where guild_id = $1 and night = $2 and stall = $3`, g, night, stall).Scan(&t.predicted); err != nil {
		return t, err
	}
	if m.stepDone(s.id, fmt.Sprintf("predictend:%d", night)) {
		if err := m.db.QueryRow(ctx, `select coalesce(sum(lights), 0) from fair_light where guild_id = $1 and key = $2`, g, predictKey(night, stall)).Scan(&t.calledFor); err != nil {
			return t, err
		}
	}
	return t, nil
}

// scene is what the card's picture shows.
func (t tonight) scene() string { return fmt.Sprint(t.bulbs, min(t.players, crowd)) }

func (t tonight) alt() string {
	return fmt.Sprintf("the %s stall at night in the snow, with %s at it", stalls[t.stall].name, plural(t.players, "person", "people"))
}

// tonightCard is a team's card as t has it: what's on and its picture, then
// each game with how far it's got and its button next to it.
func (m *Module) tonightCard(s server, t tonight) discord.ContainerComponent {
	now, n := m.now(), t.night
	color := brand.ColorNotice
	head := nightSays[n]
	if t.over {
		color, head = brand.ColorIdle, fmt.Sprintf("night %d is over", n)
	}
	if t.lights > 0 {
		head += fmt.Sprintf("\n**%s** tonight, %s tonight and %s overall", lit(t.lights), ordinal(t.place), ordinal(t.overall))
	}
	round, start, ringing := s.bells(n, now)
	_, long, worth := rounds(n)
	if round >= 0 && !ringing {
		head += fmt.Sprintf("\n**the bells** ring <t:%d:R> in <#%d>, for %d minutes. count the geese for up to %s", start.Unix(), s.channel, int(long.Minutes()), lit(worth[0]))
	}
	if !t.over {
		head += fmt.Sprintf("\n-# it ends <t:%d:R>. play in any order, whenever you're around. any two things get you paid", s.closesAt(n).Unix())
	}
	extras := []discord.ContainerSubComponent{
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + tonightPic}, Description: t.alt()}),
	}
	// part is one game, its button beside it while there's still something
	// to press.
	part := func(body string, open bool, b discord.ButtonComponent) {
		extras = append(extras, discord.NewSmallSeparator())
		if t.over || !open {
			extras = append(extras, discord.NewTextDisplay(body))
			return
		}
		extras = append(extras, discord.NewSection(discord.NewTextDisplay(body)).WithAccessory(b))
	}
	// The bells come first while they ring, as they won't wait.
	if ringing {
		part(t.bells(s, start.Add(long)), true, bellButton(n, round))
		extras = append(extras, discord.NewSmallSeparator())
	}
	if hasCase(n) {
		extras = append(extras, discord.NewTextDisplay(t.mystery(s, m.caseFor(s, n, t.stall).at(t.clues))))
		if !t.over {
			extras = append(extras, caseRows(n)...)
		}
	}
	if n == christmas {
		extras = append(extras, discord.NewTextDisplay(t.christmas(s, now)))
		if !t.over {
			extras = append(extras, christmasRow(s, now))
		}
	}
	if hasSnow(n) {
		part(t.snow(), true, orderButton())
	}
	_, found := wordLines(n, s.wordOf(n, t.stall), t.guesses)
	part(t.word(s), !found, wordButton())
	part(t.parcel(s), !t.opened && t.opens < parcelTries, tagButton())
	part(t.pulls(), t.crackers < crackersAStall, crackerButton())
	part(t.predictions(s, now), now.Before(s.opensAt(n).Add(predictOpen)), predictButton())
	return brand.Card(color, Name, fmt.Sprintf("night %d for the %s", n, stalls[t.stall].name), head, extras...)
}

// mystery is the night's case as far as the team has got with it.
func (t tonight) mystery(s server, c theCase) string {
	if t.over {
		out := fmt.Sprintf("**the mystery** the answer was **%s**", c.cast.answer(c.answer))
		switch {
		case t.solved:
			out += fmt.Sprintf("\n✓ solved on the %s try for %s", ordinal(t.used), lit(t.worth))
		case t.used > 0:
			out += "\nnot solved, in " + plural(t.used, "try", "tries")
		default:
			out += "\nnobody answered"
		}
		return out + reveals(c)
	}
	if t.solved {
		return fmt.Sprintf("**the mystery**\n✓ solved on the %s try for %s", ordinal(t.used), lit(t.worth))
	}
	if t.used >= tries {
		return fmt.Sprintf("**the mystery**\nall three tries are used. the answer goes up here <t:%d:R>", s.closesAt(t.night).Unix())
	}
	names := func(kind int) string {
		var out []string
		for _, w := range c.cast[kind] {
			out = append(out, w.name)
		}
		return strings.Join(out, ", ")
	}
	worth := make([]string, tries)
	for i, n := range caseLights {
		worth[i] = strconv.Itoa(boost(n, t.night))
	}
	open := s.opensAt(t.night)
	later := fmt.Sprintf(". you can take a second clue from <t:%d:t> and all of them from <t:%d:t>", open.Add(secondAfter).Unix(), open.Add(deckAfter).Unix())
	if c.joined {
		later = ""
	}
	return fmt.Sprintf("**the mystery** one of these birds stole something. work out who, where, with what and when. everyone can take a clue that only they see, so share yours here. then one of you submits an answer and another confirms it\n"+
		"**suspects** %s\n**places** %s\n**things** %s\n**hours** %s%s\n"+
		"-# %d of %d clues taken. %s left, for %s lights%s",
		names(who), names(where), names(what), names(when), twist(c, t.night),
		min(t.clues, len(c.clues)), len(c.clues), plural(tries-t.used, "try", "tries"), strings.Join(worth[t.used:], ", "), later)
}

// reveals is what was false in a night's clues.
func reveals(c theCase) string {
	var out string
	if c.lie >= 0 {
		out += fmt.Sprintf("\nclue %d was the lying witness: %s", c.label(c.lie), c.cast.tell(c.clues[c.lie]))
	}
	if c.forged >= 0 {
		out += fmt.Sprintf("\nclue %d was a fake planted by the %s: %s", c.label(c.forged), stalls[c.from].name, c.cast.tell(c.clues[c.forged]))
	}
	return out
}

// christmas is christmas night's own part.
func (t tonight) christmas(s server, now time.Time) string {
	out := "**christmas night** there's no mystery. everyone has a present to open"
	if now.Before(s.dressBy()) {
		return out + fmt.Sprintf(", and your team writes a few lines for its window on the theme **%s** until <t:%d:t>", theme(s.secret), s.dressBy().Unix())
	}
	if now.Before(s.showing()) {
		return out + fmt.Sprintf(". the windows go up in <#%s> at <t:%d:t>", s.channel, s.showing().Unix())
	}
	return out + ", and the windows are in <#" + s.channel.String() + ">"
}

// word is the frosted word so far.
func (t tonight) word(s server) string {
	answer := s.wordOf(t.night, t.stall)
	body, done := wordLines(t.night, answer, t.guesses)
	switch {
	case t.over && !done:
		return fmt.Sprintf("**the frosted word** it was **%s**", answer)
	case len(t.guesses) == 0:
		return "**the frosted word** guess a five-letter word together. six guesses for the team, two each at most"
	}
	return "**the frosted word**" + body
}

// parcel is how far the parcel has got.
func (t tonight) parcel(s server) string {
	in, _ := parcelFor(s.secret, t.night, t.stall)
	switch {
	case t.opened:
		return fmt.Sprintf("**the parcel**\n✓ you opened it and found the **%s**, for %s", items[in].name, lit(boost(parcelLights[min(t.opens, parcelTries)-1], t.night)))
	case t.over || t.opens >= parcelTries:
		return fmt.Sprintf("**the parcel** it wasn't opened. it had the **%s** in it", items[in].name)
	case t.tags < 3:
		return fmt.Sprintf("**the parcel** work out what's inside from its three tags. each of you can read one\n-# %d of 3 tags read, so it needs %s", t.tags, plural(3-t.tags, "more person", "more people"))
	}
	not := ""
	if t.wrong >= 0 {
		not = fmt.Sprintf("it isn't the %s. ", items[t.wrong].name)
	}
	return fmt.Sprintf("**the parcel** all three tags are read. compare them, then anyone who read one can open it\n-# %s%s left", not, plural(parcelTries-t.opens, "try", "tries"))
}

// snow is how many of the team's orders are in. What they are is only told
// to whoever presses.
func (t tonight) snow() string {
	if t.over {
		return fmt.Sprintf("**the snowball fight** your team gave %d of %d orders. how they landed is in the fair channel", t.orders, orders)
	}
	return fmt.Sprintf("**the snowball fight** throw a snowball, build a wall or send a gift. other teams find out when the night ends\n-# %d of %d orders given", t.orders, orders)
}

// pulls is the night's crackers.
func (t tonight) pulls() string {
	if t.over || t.crackers >= crackersAStall {
		return fmt.Sprintf("**crackers** %d of %d pulled, %d right", t.crackers, crackersAStall, t.cracked)
	}
	return fmt.Sprintf("**crackers** one of you gets a riddle and a teammate gets the answers\n-# %d of %d pulled, %d right", t.crackers, crackersAStall, t.cracked)
}

// bells is how to answer the round that's ringing until end.
func (t tonight) bells(s server, end time.Time) string {
	where := fmt.Sprintf("<#%d>", s.channel)
	if t.flock != 0 {
		where = fmt.Sprintf("https://discord.com/channels/%d/%d/%d", s.id, s.channel, t.flock)
	}
	answers := "nobody has answered yet"
	if t.answered > 0 {
		answers = plural(t.answered, "of you has answered", "of you have answered")
	}
	return fmt.Sprintf("**the bells are ringing** count the geese in %s and answer before it ends, <t:%d:R>. your team's answer is the middle guess, so compare counts here\n-# %s", where, end.Unix(), answers)
}

// predictions is the team's calls: how many made one, then what they came
// to.
func (t tonight) predictions(s server, now time.Time) string {
	shut := s.opensAt(t.night).Add(predictOpen)
	if now.Before(shut) {
		made := "nobody has made one yet"
		if t.predicted > 0 {
			made = plural(t.predicted, "of you has made one", "of you have made one")
		}
		return fmt.Sprintf("**predictions** which other team gets the most lights tonight? your team's answer is the one most of you pick\n-# %s. they close <t:%d:R>", made, shut.Unix())
	}
	out := "**predictions** " + callLine(t.call, hasCase(t.night))
	switch {
	case t.calledFor > 0:
		out += fmt.Sprintf("\n✓ that won %s", lit(t.calledFor))
	case t.calledFor == 0 && t.call != [2]int{-1, -1}:
		out += "\nnone of it came true this time"
	}
	return out
}

// StallScreen is a team's stall close up in the snow with lit of its bulbs
// on, and players of its team standing at it.
func StallScreen(stall, lit, players int) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, prankScale)
	}
	fs := stallFrames(stall, lit, players)
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), prankScale)
}

// spots is where a team's players stand, left and right of the stall by
// turns so nobody is in front of what it sells.
var spots = [crowd]int{38, 90, 28, 100, 18, 110}

func stallFrames(stall, lit, players int) []*pixel.Canvas {
	big := pixel.New(screenW, screenH)
	big.Picture(square(), image.Point{}, 1)
	drawStall(big, 4, stalls[stall], lit)
	fs := make([]*pixel.Canvas, frames)
	for f := range fs {
		b := big.Copy()
		drawBulbs(b, 4, lit, f)
		c := pixel.New(prankW, prankH)
		c.Picture(b.SubImage(image.Rect(cutX, cutY, cutX+prankW, cutY+prankH)), image.Point{}, 1)
		for k := range min(players, crowd) {
			// Each shifts its weight now and then, and one at a time waves.
			up := 0
			if (f+k*5)%frames < frames/2 {
				up = 1
			}
			figure(c, spots[k], floor+4-up, stalls[stall].awning[k%2], false, (f/3)%crowd == k)
		}
		flakes(c, f)
		fs[f] = c
	}
	return fs
}
