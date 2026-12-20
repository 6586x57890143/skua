package fair

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/pixel"
)

// The snow: from the third night each stall has six orders a night, at
// most two from any one member until the last hours. An order throws a
// snowball at another stall, builds a wall or sends a gift. They're secret
// until the night closes, and then they all land at once.
//
// A throw takes lights off the stall it hits and puts some on the one that
// threw it, unless a wall stops it. A gift puts lights on the stall it's
// sent to, and two stalls gifting each other get twice as much, more than
// either earns throwing; but a stall that sends gifts is hit harder.

const (
	snowFrom   = 3
	truce      = 4
	orders     = 6
	eachOrders = 2
	// openOrders is how long before the close the two-each limit lifts.
	openOrders = 4 * time.Hour
	// What each lands for: a throw that hits, on both sides; a hit on a
	// stall that sent gifts; a gift, and one answered with a gift.
	hitGain, hitLoss, hitGifter = 2, 3, 4
	giftOne, giftBoth           = 2, 4
	// truceGain is what a throw on the truce night is worth to its
	// thrower, who is named for it.
	truceGain = 6
	// A stall's snow comes to no less and no more than these a night.
	snowLeast, snowMost = -12, 18
)

const (
	orderThrow  = "throw"
	orderWall   = "wall"
	orderGift   = "gift"
	orderFreeze = "freeze"
	orderPact   = "pact"
	deedOrder   = "order"
	kindSnow    = "snow"
)

// The stalls' powers from the sixth night, by where each stands.
const (
	pCanes     = iota // the first snowball their walls stop is hooked onto the gingerbread
	pGinger           // a wall stops two
	pMilk             // a gift they send is worth one more
	pReindeer         // their snowballs are never named
	pGlobes           // an hour before the close they see a rival's orders
	pFlakes           // an order freezes a rival's first two snowballs, each worth a light to them
	pStockings        // two orders they don't use carry to the next night
	pTrees            // every two orders they don't use make a wall
	pWreaths          // an order makes a pact: neither stall hits the other, and both gain a light
)

// carried is how many unused orders the stockings keep, frosts how many
// snowballs a freeze stops.
const carried, frosts = 2, 2

// powers are the stalls' powers in words.
var powers = [Stalls]string{
	"the hook: the first snowball your walls stop gets redirected at the gingerbread",
	"gingerbread walls: each wall stops two snowballs",
	"warm milk: every gift you send is worth one extra light",
	"soft hooves: nobody finds out who threw your snowballs",
	"the glass: an hour before the night ends you get to see one rival team's orders",
	"frost: one order freezes a rival's first two snowballs of the night, and you get a light for each",
	"deep stockings: up to two unused orders carry over to the next night",
	"evergreen: every two unused orders turn into a wall",
	"the pact: one order makes a pact with another team. neither of you can hit the other, and both teams get a light",
}

func hasPowers(night int) bool { return night >= powersFrom && hasSnow(night) }

func hasSnow(night int) bool { return night >= snowFrom && night <= Nights && night != christmas }

// order is one order a stall gave; hidden a throw nobody saw thrown.
type order struct {
	user   snowflake.ID
	stall  int
	kind   string
	target int
	at     time.Time
	hidden bool
}

// landed is how a night's snow came out for every stall, and what to say:
// shown is the lights as posted, without what nobody saw thrown.
type landed struct {
	lights, shown [Stalls]int
	// lines are what happened, a line a stall that did anything; named
	// whoever threw on the truce.
	lines  [Stalls][]string
	named  []snowflake.ID
	throws []order
	night  int
}

// land works out a night's orders, in the order they were given.
func land(night int, all []order) landed {
	l := landed{night: night}
	pw := night >= powersFrom
	var walls, used, frozen [Stalls]int
	var gave, pact [Stalls][Stalls]bool
	for _, o := range all {
		used[o.stall]++
		switch o.kind {
		case orderWall:
			walls[o.stall]++
		case orderGift:
			gave[o.stall][o.target] = true
		case orderPact:
			pact[o.stall][o.target], pact[o.target][o.stall] = true, true
		case orderFreeze:
			frozen[o.target] += frosts
		}
	}
	if pw {
		walls[pGinger] *= 2
		walls[pTrees] += max(orders-used[pTrees], 0) / 2
	}
	var sent [Stalls]bool
	for i := range Stalls {
		sent[i] = slices.Contains(gave[i][:], true)
	}
	note := func(i int, s string) { l.lines[i] = append(l.lines[i], s) }
	var unseen [Stalls]int
	hooked := false
	for _, o := range all {
		switch o.kind {
		case orderThrow:
			o.hidden = pw && o.stall == pReindeer
			from := "the " + stalls[o.stall].name
			if o.hidden {
				from = "someone"
			}
			if frozen[o.stall] > 0 {
				frozen[o.stall]--
				l.lights[pFlakes]++
				note(pFlakes, "froze a snowball from "+from)
				continue
			}
			if pact[o.stall][o.target] {
				if !o.hidden {
					note(o.stall, "kept the pact with the "+stalls[o.target].name)
				}
				continue
			}
			if pw && o.target == pCanes && !hooked && o.stall != pGinger && walls[pCanes] > 0 {
				hooked = true
				walls[pCanes]--
				note(pCanes, "hooked a snowball from "+from+" onto the gingerbread")
				o.target = pGinger
			}
			l.throws = append(l.throws, o)
			if walls[o.target] > 0 {
				walls[o.target]--
				note(o.target, "blocked a snowball from "+from)
				continue
			}
			gain, loss := hitGain, hitLoss
			if sent[o.target] {
				loss = hitGifter
			}
			switch {
			case night == truce:
				gain = truceGain
				l.named = append(l.named, o.user)
				note(o.stall, fmt.Sprintf("<@%s> threw at the %s in the truce", o.user, stalls[o.target].name))
			case o.hidden:
				unseen[o.stall] += gain
				note(o.target, "was hit by someone")
			default:
				note(o.stall, "hit the "+stalls[o.target].name)
			}
			l.lights[o.stall] += gain
			l.lights[o.target] -= loss
		case orderGift:
			n := giftOne
			if gave[o.target][o.stall] {
				n = giftBoth
			}
			if pw && o.stall == pMilk {
				n++
			}
			if night == truce {
				n *= 2
			}
			l.lights[o.target] += n
			note(o.stall, "sent the "+stalls[o.target].name+" a gift")
		case orderPact:
			l.lights[o.stall]++
			l.lights[o.target]++
			note(o.stall, "made a pact with the "+stalls[o.target].name)
		}
	}
	for i := range l.lights {
		l.shown[i] = min(max(l.lights[i]-unseen[i], snowLeast), snowMost)
		l.lights[i] = min(max(l.lights[i], snowLeast), snowMost)
	}
	return l
}

// orderForm is a member's orders card: what their stall has ordered so
// far tonight, and the choice of another while they have one.
func orderForm(s server, night, at int, user snowflake.ID, mine []order, now time.Time, most int) discord.ContainerComponent {
	var lines []string
	own := 0
	for _, o := range mine {
		lines = append(lines, "<@"+o.user.String()+"> "+say(o))
		if o.user == user {
			own++
		}
	}
	left := most - len(mine)
	lifted := !now.Before(s.closesAt(night).Add(-openOrders))
	body := "your team hasn't given any orders tonight"
	if len(lines) > 0 {
		body = strings.Join(lines, "\n")
	}
	body += fmt.Sprintf("\n-# %s left for your team tonight. they all land when the night ends, <t:%d:R>, and only your team can see them until then", plural(left, "order", "orders"), s.closesAt(night).Unix())
	if night == truce {
		body += ". it's the truce: gifts count double, and anyone who throws gets a lot of lights but is named for it"
	}
	if hasPowers(night) {
		body += "\n-# your team's power: " + powers[at]
	}
	var more []discord.ContainerSubComponent
	switch {
	case left <= 0:
	case own >= eachOrders && !lifted:
		body += fmt.Sprintf(". you've given your two orders, and the limit goes away <t:%d:R>", s.closesAt(night).Add(-openOrders).Unix())
	default:
		opts := []discord.StringSelectMenuOption{discord.NewStringSelectMenuOption("build a wall", orderWall).WithDescription("blocks one snowball thrown at your team")}
		for i, st := range stalls {
			if i != at {
				opts = append(opts, discord.NewStringSelectMenuOption("throw a snowball at the "+st.name, orderThrow+"."+strconv.Itoa(i)))
			}
		}
		for i, st := range stalls {
			if i != at {
				opts = append(opts, discord.NewStringSelectMenuOption("send the "+st.name+" a gift", orderGift+"."+strconv.Itoa(i)))
			}
		}
		if kind := ownOrder(night, at); kind != "" && (kind != orderPact || !slices.ContainsFunc(mine, func(o order) bool { return o.kind == orderPact })) {
			for i := range stalls {
				if i != at {
					opts = append(opts, discord.NewStringSelectMenuOption(say(order{kind: kind, target: i}), kind+"."+strconv.Itoa(i)))
				}
			}
		}
		more = append(more, discord.NewActionRow(discord.NewStringSelectMenu(fmt.Sprintf("%s:order:%d", id, night), "give an order (you can't undo this)", opts...)))
	}
	return brand.Card(brand.ColorNotice, Name, fmt.Sprintf("night %d's snowball fight", night), body, more...)
}

// ownOrder is the kind of order only stall gives on night, or "".
func ownOrder(night, stall int) string {
	switch {
	case !hasPowers(night):
	case stall == pFlakes:
		return orderFreeze
	case stall == pWreaths:
		return orderPact
	}
	return ""
}

// say is an order in words.
func say(o order) string {
	switch o.kind {
	case orderWall:
		return "built a wall"
	case orderThrow:
		return "threw a snowball at the " + stalls[o.target].name
	case orderFreeze:
		return "froze the " + stalls[o.target].name + "'s first two snowballs"
	case orderPact:
		return "made a pact with the " + stalls[o.target].name
	}
	return "sent the " + stalls[o.target].name + " a gift"
}

// mostOrders is how many orders stall has on night: the stockings keep
// what they didn't use the night before.
func mostOrders(ctx context.Context, db DB, guild snowflake.ID, night, stall int) (int, error) {
	if stall != pStockings || !hasPowers(night) || !hasPowers(night-1) {
		return orders, nil
	}
	before, err := loadOrders(ctx, db, guild, night-1, stall)
	return orders + min(carried, max(orders-len(before), 0)), err
}

// snowNight is tonight, when it has snow, for whoever pressed.
func (m *Module) snowNight(ctx context.Context, guild, user snowflake.ID) (server, int, int, error) {
	s, night, at, err := m.member(ctx, guild, user)
	if err != nil {
		return s, 0, 0, err
	}
	if !hasSnow(night) {
		if night < snowFrom {
			return s, 0, 0, core.Tell(fmt.Sprintf("the snowball fight starts on night 3, <t:%d:R>", s.opensAt(snowFrom).Unix()))
		}
		return s, 0, 0, core.Tell("there's no snowball fight tonight")
	}
	return s, night, at, nil
}

// openOrders is the snow orders button.
func (m *Module) openOrders(ctx context.Context, e *events.ComponentInteractionCreate) error {
	user := e.User().ID
	s, night, at, err := m.snowNight(ctx, *e.GuildID(), user)
	if err != nil {
		return err
	}
	mine, err := loadOrders(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	most, err := mostOrders(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	return e.CreateMessage(discord.MessageCreate{
		Components: []discord.LayoutComponent{orderForm(s, night, at, user, mine, m.now(), most)},
		Flags:      discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral, AllowedMentions: core.NoPings(),
	})
}

// giveOrder is a choice in the orders card.
func (m *Module) giveOrder(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(args) != 1 || len(vals) != 1 {
		return errOld
	}
	night, err := strconv.Atoi(args[0])
	if err != nil {
		return errOld
	}
	kind, target := vals[0], -1
	if k, t, ok := strings.Cut(vals[0], "."); ok {
		kind = k
		if target, err = strconv.Atoi(t); err != nil {
			return errOld
		}
	}
	guild, user := *e.GuildID(), e.User().ID
	s, now, at, err := m.snowNight(ctx, guild, user)
	if err != nil {
		return err
	}
	switch {
	case now != night:
		return core.Tell("that night's snowball fight is over")
	case kind == orderWall && target != -1, kind != orderWall && (target < 0 || target >= Stalls || target == at),
		kind != orderWall && kind != orderThrow && kind != orderGift && kind != ownOrder(night, at):
		return errOld
	}
	most, err := mostOrders(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	m.signing.Lock()
	// Checked again in the lock the snow is settled under, so an order
	// that waited past the close can't change a night already landed.
	t := m.now()
	if !t.Before(s.closesAt(night)) {
		m.signing.Unlock()
		return core.Tell("that night's snowball fight is over")
	}
	if kind == orderPact {
		given, err := loadOrders(ctx, m.db, s.id, night, at)
		if err == nil && slices.ContainsFunc(given, func(o order) bool { return o.kind == orderPact }) {
			err = core.Tell("your team already made its pact tonight")
		}
		if err != nil {
			m.signing.Unlock()
			return err
		}
	}
	given, err := addOrder(ctx, m.db, s.id, night, at, user, kind, target, most, !t.Before(s.closesAt(night).Add(-openOrders)))
	m.signing.Unlock()
	if err != nil {
		return err
	}
	if !given {
		return core.Tell("either your team is out of orders tonight or you've given your two")
	}
	if err := addDeed(ctx, m.db, guild, night, at, user, deedOrder, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, night, at, user)
	mine, err := loadOrders(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	return e.UpdateMessage(discord.NewMessageUpdateV2(orderForm(s, night, at, user, mine, m.now(), most)))
}

// settleSnow writes night's snow lights, once whatever calls it.
func (m *Module) settleSnow(ctx context.Context, s server, night int) (landed, error) {
	m.signing.Lock()
	all, err := loadOrders(ctx, m.db, s.id, night, -1)
	m.signing.Unlock()
	if err != nil || !hasSnow(night) {
		return landed{}, err
	}
	l := land(night, all)
	for i, n := range l.lights {
		if n == 0 {
			continue
		}
		if _, err := award(ctx, m.db, s.id, light{night: night, stall: i, kind: kindSnow, lights: boost(n, night), note: strings.Join(l.lines[i], "; "), key: fmt.Sprintf("snow:%d:%d", night, i)}, math.MaxInt32); err != nil {
			return l, err
		}
	}
	m.redraw(s.id)
	return l, nil
}

// snowResults posts how night's snow landed, with the picture of it.
func (m *Module) snowResults(ctx context.Context, s server, night int) error {
	l, err := m.settleSnow(ctx, s, night)
	if err != nil || len(l.throws) == 0 && l.shown == [Stalls]int{} {
		return err
	}
	var lines []string
	for i := range Stalls {
		if len(l.lines[i]) == 0 && l.shown[i] == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("**%s** %+d: %s", stalls[i].name, boost(l.shown[i], night), strings.Join(l.lines[i], ", ")))
	}
	pic, err := SnowScreen(l, fmt.Sprintf("night %d", night))
	if err != nil {
		return err
	}
	name := "snow.webp"
	alt := fmt.Sprintf("the fair as night %d's snowballs land", night)
	gallery := discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt})
	card := brand.Card(brand.ColorNotice, Name, fmt.Sprintf("night %d's snowball fight", night), strings.Join(lines, "\n"), gallery)
	return m.sendFile(ctx, s.id, s.channel, card, discord.NewFile(name, alt, bytes.NewReader(pic)))
}

// SnowScreen is the square as a night's snowballs fly: each throw an arc
// from the stall that threw it, landing on its target or a wall.
func SnowScreen(l landed, tab string) ([]byte, error) {
	if pixel.Draft.Load() {
		return pixel.Animate(nil, nil, screenScale) // the placeholder, before anything is drawn
	}
	fs := snowFrames(l, tab)
	return pixel.Animate(fs, slices.Repeat([]int{beat}, len(fs)), screenScale)
}

func snowFrames(l landed, tab string) []*pixel.Canvas {
	base := pixel.New(screenW, screenH)
	base.Picture(square(), image.Point{}, 1)
	for i := range Stalls {
		drawStall(base, at(i), stalls[i], 0)
	}
	drawShutter(base, shutter)
	base.Window(image.Rect(0, sceneH, screenW, screenH))
	k := 0
	for i := range Stalls {
		if l.shown[i] == 0 {
			continue
		}
		x, y := 8+(k%3)*125, sceneH+8+(k/3)*28
		k++
		base.Emblem(stalls[i].key, image.Pt(x, y+4))
		base.FitIn(pixel.Light, x+20, y, stalls[i].name, pixel.Ink, 96)
		ink := uint8(pixel.Green)
		if l.shown[i] < 0 {
			ink = pixel.Red
		}
		base.Print(pixel.Bold, x+20, y+12, fmt.Sprintf("%+d", boost(l.shown[i], l.night)), ink)
	}
	fs := make([]*pixel.Canvas, frames)
	for f := range fs {
		c := base.Copy()
		for k, o := range l.throws {
			// Each throw starts a beat after the one before, so they
			// don't all fly as one.
			t := float64((f+k)%frames) / float64(frames-1)
			x0, x1 := float64(3+at(o.stall)*slot+17), float64(3+at(o.target)*slot+17)
			if o.hidden {
				x0 = float64(screenW / 2)
			}
			x := x0 + (x1-x0)*t
			yy := float64(ground-44) - math.Sin(math.Pi*t)*float64(28+abs(at(o.target)-at(o.stall))*4)
			c.BigGrid(snowball, image.Pt(int(x)-3, int(yy)-3), 1)
		}
		c.Tab(image.Rect(4, 2, 140, 40), "the snow")
		c.Tab(image.Rect(screenW-12-len(tab)*8, 2, screenW-4, 40), tab)
		fs[f] = c
	}
	return fs
}

func abs(n int) int { return max(n, -n) }

// snowball is a thrown one, outlined so it shows against the sky.
var snowball = []string{
	"..kkk..",
	".kwwwk.",
	"kwwwwHk",
	"kwwwHHk",
	"kwwHHGk",
	".kHHGk.",
	"..kkk..",
}

// Storage.

// addOrder writes an order while the stall has one left and, before the
// limit lifts, the member too: false when they haven't.
func addOrder(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID, kind string, target, most int, lifted bool) (bool, error) {
	each := eachOrders
	if lifted {
		each = most
	}
	tag, err := db.Exec(ctx, `insert into fair_order (guild_id, night, stall, user_id, kind, target)
		select $1::bigint, $2::smallint, $3::smallint, $4::bigint, $5::text, $6::smallint
		where (select count(*) from fair_order where guild_id = $1 and night = $2 and stall = $3) < $7
		and (select count(*) from fair_order where guild_id = $1 and night = $2 and stall = $3 and user_id = $4) < $8`,
		int64(guild), night, stall, int64(user), kind, target, most, each)
	return tag.RowsAffected() == 1, err
}

// loadOrders is night's orders in the order given: one stall's, or every
// stall's for -1.
func loadOrders(ctx context.Context, db DB, guild snowflake.ID, night, stall int) ([]order, error) {
	rows, err := db.Query(ctx, `select user_id, stall, kind, target, at from fair_order where guild_id = $1 and night = $2 and ($3 < 0 or stall = $3) order by at, id`,
		int64(guild), night, stall)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []order
	for rows.Next() {
		var o order
		var u int64
		if err := rows.Scan(&u, &o.stall, &o.kind, &o.target, &o.at); err != nil {
			return nil, err
		}
		o.user = snowflake.ID(u)
		out = append(out, o)
	}
	return out, rows.Err()
}

// glass is the snowglobes' power: an hour before the close, one rival's
// orders so far, drawn from the fair's secret.
func (m *Module) glass(ctx context.Context, s server, night int) error {
	ch := s.teams[pGlobes].channel
	if ch == 0 {
		return nil
	}
	rival := draw(s.secret, "glass", night, 0).IntN(Stalls - 1)
	if rival >= pGlobes {
		rival++
	}
	seen, err := loadOrders(ctx, m.db, s.id, night, rival)
	if err != nil {
		return err
	}
	lines := []string{"nothing yet"}
	if len(seen) > 0 {
		lines = lines[:0]
		for _, o := range seen {
			lines = append(lines, say(o))
		}
	}
	body := fmt.Sprintf("here are the orders the **%s** have given so far tonight\n%s\n-# they land in an hour. anything they order after this won't show up here", stalls[rival].name, strings.Join(lines, "\n"))
	return m.send(ctx, s.id, ch, brand.Card(brand.ColorNotice, Name, "the glass", body))
}
