package fair

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/filter"
)

func own(at int, kind string, to int) order {
	return order{user: snowflake.ID(10 + at), stall: at, kind: kind, target: to}
}

// Each stall's power does what its line says, and none before the sixth
// night.
func TestPowers(t *testing.T) {
	for _, c := range []struct {
		name  string
		night int
		all   []order
		want  map[int]int
		line  map[int]string
	}{
		{"walls without powers", 3, []order{wall(1), throw(0, 1), throw(2, 1)}, map[int]int{1: -hitLoss}, nil},
		{"gingerbread walls", 6, []order{wall(1), throw(0, 1), throw(2, 1)}, map[int]int{1: 0, 0: 0}, nil},
		{"warm milk", 6, []order{gift(pMilk, 3)}, map[int]int{3: giftOne + 1}, nil},
		{"soft hooves", 6, []order{throw(pReindeer, 4)}, map[int]int{pReindeer: hitGain, 4: -hitLoss}, map[int]string{4: "was hit by someone"}},
		{"the hook", 6, []order{wall(pCanes), throw(4, pCanes), throw(5, pCanes)}, map[int]int{pCanes: -hitLoss, pGinger: -hitLoss}, map[int]string{pCanes: "hooked a snowball from the snowglobes onto the gingerbread"}},
		{"no hook off its own", 6, []order{wall(pCanes), throw(pGinger, pCanes)}, map[int]int{pCanes: 0, pGinger: 0}, map[int]string{pCanes: "blocked"}},
		{"no hook without a wall", 6, []order{throw(4, pCanes)}, map[int]int{pCanes: -hitLoss, pGinger: 0}, nil},
		{"frost", 6, []order{own(pFlakes, orderFreeze, 0), throw(0, 2), throw(0, 3), throw(0, 4)}, map[int]int{2: 0, 3: 0, 4: -hitLoss, pFlakes: 2}, map[int]string{pFlakes: "froze a snowball from the candy canes"}},
		{"evergreen", 6, []order{throw(0, pTrees), throw(1, pTrees), throw(2, pTrees), throw(3, pTrees)}, map[int]int{pTrees: -hitLoss}, nil},
		{"the pact", 6, []order{own(pWreaths, orderPact, 0), throw(0, pWreaths), throw(pWreaths, 0)}, map[int]int{0: 1, pWreaths: 1}, map[int]string{0: "kept the pact with the wreaths"}},
	} {
		l := land(c.night, c.all)
		for st, n := range c.want {
			if l.lights[st] != n {
				t.Errorf("%s: %s at %d, want %d (%v)", c.name, stalls[st].name, l.lights[st], n, l.lights)
			}
		}
		for st, s := range c.line {
			if got := strings.Join(l.lines[st], "; "); !strings.Contains(got, s) {
				t.Errorf("%s: %s said %q", c.name, stalls[st].name, got)
			}
		}
		if c.name == "soft hooves" && (strings.Contains(strings.Join(l.lines[4], ""), "reindeer") || !l.throws[0].hidden || len(l.lines[pReindeer]) > 0 || l.shown[pReindeer] != 0) {
			t.Error("the reindeers were seen", l.lines[pReindeer], l.shown[pReindeer])
		}
	}
	for st := range Stalls {
		if ownOrder(6, st) != "" && st != pFlakes && st != pWreaths || ownOrder(3, st) != "" {
			t.Fatal("an order of its own for", stalls[st].name)
		}
	}
}

// No power wins clearly more than its share when every stall plays at
// random: the most and least a stall makes on average stay close.
func TestPowersBalance(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const nights = 4000
	var sum [Stalls]int
	for range nights {
		var all []order
		for st := range Stalls {
			for range orders - r.IntN(3) {
				to := (st + 1 + r.IntN(Stalls-1)) % Stalls
				kinds := []string{orderThrow, orderThrow, orderWall, orderGift}
				if k := ownOrder(6, st); k != "" {
					kinds = append(kinds, k)
				}
				k := kinds[r.IntN(len(kinds))]
				if k == orderWall {
					to = -1
				}
				all = append(all, own(st, k, to))
			}
		}
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		l := land(6, all)
		for i, n := range l.lights {
			sum[i] += n
		}
	}
	lo, hi := sum[0], sum[0]
	for _, n := range sum {
		lo, hi = min(lo, n), max(hi, n)
	}
	t.Logf("each stall's average night: %v", func() []string {
		var out []string
		for i, n := range sum {
			out = append(out, fmt.Sprintf("%s %.2f", stalls[i].name, float64(n)/nights))
		}
		return out
	}())
	if float64(hi-lo)/nights > 1.5 {
		t.Fatalf("one power is worth %.2f lights a night more than another", float64(hi-lo)/nights)
	}
}

// form is user sending a form custom with fields.
func (fx *fixture) form(t *testing.T, user snowflake.ID, custom string, fields map[string]string) (string, error) {
	t.Helper()
	e, sent := coretest.Modal(t, custom, fields, func(p map[string]any) {
		p["member"].(map[string]any)["user"].(map[string]any)["id"] = user.String()
	})
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: fx.r}, 0, 0)
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		if m, ok := d.(discord.MessageCreate); ok {
			*sent = append(*sent, m)
		}
		return nil
	}
	err := fx.m.modal(context.Background(), e)
	return fx.said(*sent), err
}

// asAdmin is an admin user pressing custom.
func (fx *fixture) asAdmin(t *testing.T, user snowflake.ID, custom string) (string, error) {
	t.Helper()
	e, sent := coretest.Button(t, custom, func(p map[string]any) {
		admin(p)
		p["member"].(map[string]any)["user"].(map[string]any)["id"] = user.String()
	})
	var edits []string
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		switch m := d.(type) {
		case discord.MessageCreate:
			*sent = append(*sent, m)
		case discord.MessageUpdate:
			if m.Components != nil {
				edits = append(edits, coretest.Text("", *m.Components))
			}
		}
		return nil
	}
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: fx.r}, 0, 0)
	err := fx.m.press(context.Background(), e)
	return strings.TrimSpace(text(*sent) + "\n" + strings.Join(edits, "\n")), err
}

// blocks is a screen that won't carry one word.
type blocks string

func (b blocks) Check(s string) filter.Verdict {
	if strings.Contains(s, string(b)) {
		return filter.Verdict{Text: s, Block: "test"}
	}
	return filter.Verdict{Text: strings.ReplaceAll(s, "darn", "dang")}
}

var wrote = regexp.MustCompile(`fair:wrote:\d+`)

// The later nights: envoys and powers from the sixth, the lying witness on
// the seventh, forgeries from the eighth and the split case on the ninth.
func TestLaterNights(t *testing.T) {
	fx := newFixture(t)
	fx.m.Screen = blocks("password")
	for st := range Stalls {
		fx.people(10*(st+1), 3, 5, roleOf(st))
	}
	fx.dealt(t)
	pinSecret(t, fx)
	ctx := context.Background()
	s := fx.m.server(guildID)
	night := func(n int) { fx.clock = s.opensAt(n).Add(time.Minute); fx.keep() }

	if _, err := fx.act(t, 10, "fair:notes"); err == nil || !strings.Contains(err.Error(), "starts") {
		t.Fatal("a note before the fair", err)
	}
	night(3)
	if _, err := fx.act(t, 10, "fair:notes"); err == nil || !strings.Contains(err.Error(), "night 6") {
		t.Fatal("a note on night 3", err)
	}
	if _, err := fx.act(t, 10, "fair:forge"); err == nil || !strings.Contains(err.Error(), "night 8") {
		t.Fatal("a forgery on night 3", err)
	}

	// The sixth: envoys, powers and the glass.
	night(6)
	if got := fmt.Sprint(fx.r.posts[channelOf(0)]); !strings.Contains(got, "fair:notes") || !strings.Contains(got, "can send 3 notes") {
		t.Fatal(got)
	}
	if said, err := fx.act(t, 10, "fair:notes"); err != nil || !strings.Contains(said, "3 notes left") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 10, "fair:noteto:6", "1.u"); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct{ to, note, want string }{
		{"1.u", "meet at the drum, darn it", "an unsigned note"},
		{"1.s", "we gift you", "a note from the candy canes"},
		{"2.s", "and you", "a note from the candy canes"},
	} {
		if said, err := fx.form(t, snowflake.ID(10+i%2), "fair:note:6:"+c.to, map[string]string{"note": c.note}); err != nil || !strings.Contains(said, "✓") {
			t.Fatal(said, err)
		}
		if got := text(fx.r.posts[channelOf(int(c.to[0]-'0'))]); !strings.Contains(got, c.want) {
			t.Fatal(got)
		}
	}
	if got := text(fx.r.posts[channelOf(1)]); !strings.Contains(got, "dang it") || strings.Contains(got, "<@10>") {
		t.Fatal("a note carried unread, or signed with a name:", got)
	}
	if _, err := fx.form(t, 11, "fair:note:6:3.s", map[string]string{"note": "one more"}); err == nil || !strings.Contains(err.Error(), "three notes") {
		t.Fatal("a fourth note", err)
	}
	if _, err := fx.form(t, 20, "fair:note:6:0.s", map[string]string{"note": "the password is"}); err == nil || !strings.Contains(err.Error(), "won't send") {
		t.Fatal("carried what the screen blocks", err)
	}
	for _, bad := range []string{"fair:note:6:9.s", "fair:note:6:1.x", "fair:note:5:1.s"} {
		if _, err := fx.form(t, 20, bad, map[string]string{"note": "hi"}); err == nil {
			t.Fatal("took", bad)
		}
	}
	if said, _ := fx.act(t, 10, "fair:notes"); !strings.Contains(said, "0 notes left") {
		t.Fatal(said)
	}
	raw, _ := json.Marshal(fx.r.posts[channelOf(1)])
	button := wrote.FindString(string(raw))
	if _, err := fx.act(t, 20, button); err == nil {
		t.Fatal("a member saw who wrote a note")
	}
	if said, err := fx.asAdmin(t, 99, button); err != nil || !strings.Contains(said, "<@10> wrote it for the candy canes") {
		t.Fatal(said, err)
	}
	said, err := fx.act(t, 10*(pFlakes+1), "fair:orders")
	if err != nil || !strings.Contains(said, "frost") {
		t.Fatal(said, err)
	}
	if form := fmt.Sprint(orderForm(s, 6, pFlakes, 60, nil, fx.clock, orders)); !strings.Contains(form, "freeze.0") || strings.Contains(fmt.Sprint(orderForm(s, 6, 0, 10, nil, fx.clock, orders)), "freeze.") {
		t.Fatal("frost is the snowflakes' alone")
	}
	wr := snowflake.ID(10 * (pWreaths + 1))
	if _, err := fx.act(t, wr, "fair:order:6", "pact.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.act(t, wr+1, "fair:order:6", "pact.1"); err == nil || !strings.Contains(err.Error(), "pact") {
		t.Fatal("a second pact", err)
	}
	if _, err := fx.act(t, 10, "fair:order:6", "pact.1"); err == nil {
		t.Fatal("the candy canes made a pact")
	}
	if _, err := fx.act(t, 10, "fair:order:6", "throw.4"); err != nil {
		t.Fatal(err)
	}
	fx.clock = s.closesAt(6).Add(-30 * time.Minute)
	fx.keep()
	if got := text(fx.r.posts[channelOf(pGlobes)]); !strings.Contains(got, "here are the orders") {
		t.Fatal(got)
	}
	if n, err := mostOrders(ctx, fx.db, guildID, 7, pStockings); err != nil || n != orders+carried {
		t.Fatal("the stockings kept", n, err)
	}
	if n, _ := mostOrders(ctx, fx.db, guildID, 7, 0); n != orders {
		t.Fatal(n)
	}

	// The seventh: a liar in every case, told at the close.
	night(7)
	if c := fx.m.caseFor(s, 7, 0); c.lie < 0 || !strings.Contains(text(fx.r.posts[channelOf(0)]), "witnesses is lying") {
		t.Fatal("no liar on night 7")
	}
	fx.clock = s.closesAt(7).Add(time.Minute)
	fx.keep()
	if got := fx.tonight(t, 7, 0); !strings.Contains(got, "was the lying witness") {
		t.Fatal(got)
	}

	// The eighth: forgeries.
	night(8)
	before, _ := totals(ctx, fx.db, guildID)
	if said, err := fx.act(t, 10, "fair:forge"); err != nil || !strings.Contains(said, "plant a fake clue") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 10, "fair:forgeat:8", "0"); err == nil || !strings.Contains(err.Error(), "own team") {
		t.Fatal("forged its own", err)
	}
	if said, err := fx.act(t, 10, "fair:forgeat:8", "1"); err != nil || !strings.Contains(said, "✓ it's in the gingerbread clues now") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 11, "fair:forgeat:8", "2"); err == nil {
		t.Fatal("a second forgery from one stall")
	}
	if _, err := fx.act(t, 30, "fair:forgeat:8", "1"); err == nil {
		t.Fatal("a stall took two forgeries")
	}
	// A deck whose last clue is out can't take one.
	rival := 3
	c3 := fx.m.caseFor(s, 8, rival)
	if err := addDeed(ctx, fx.db, guildID, 8, rival, 40, deedClue, c3.decoy); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.act(t, 30, "fair:forgeat:8", strconv.Itoa(rival)); err == nil || !strings.Contains(err.Error(), "seen too many") {
		t.Fatal("forged a deck already out", err)
	}
	after, _ := totals(ctx, fx.db, guildID)
	if after[0] != before[0]-forgeCost {
		t.Fatal("the forgery cost", before[0]-after[0])
	}
	c := fx.m.caseFor(s, 8, 1)
	if c.forged != c.decoy || c.from != 0 || !lies(c.truth(), c.clues[c.forged], newSolver(c.size)) {
		t.Fatalf("the forgery %+v", c)
	}
	// After a restart the forgery is still in their deck.
	m2, err := New(ctx, fx.m.log, fx.m.guard, fx.db, fx.m.regulars)
	if err != nil {
		t.Fatal(err)
	}
	fx.wire(m2)
	if c := fx.m.caseFor(s, 8, 1); c.forged < 0 {
		t.Fatal("a restart forgot the forgery")
	}
	if said, err := fx.act(t, 20, "fair:name"); err != nil || !strings.Contains(said, "one guess a night") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 30, "fair:named:8", "0"); err == nil {
		t.Fatal("took a clue numbered 0")
	}
	wrong := c.label((c.forged + 1) % len(c.clues))
	if said, err := fx.act(t, 30, "fair:named:8", strconv.Itoa(wrong)); err != nil || !strings.Contains(said, "but it was real") {
		t.Fatal(said, err)
	}
	if said, err := fx.act(t, 20, "fair:named:8", strconv.Itoa(c.label(c.forged))); err != nil || !strings.Contains(said, "the **candy canes** planted it") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 21, "fair:named:8", "1"); err == nil || !strings.Contains(err.Error(), "already made its guess") {
		t.Fatal("a second guess", err)
	}
	after, _ = totals(ctx, fx.db, guildID)
	if after[1]-before[1] < boost(nameGain, 8) {
		t.Fatal("naming it gained", after[1]-before[1])
	}
	fx.clock = s.closesAt(8).Add(time.Minute)
	fx.keep()
	if got := fx.tonight(t, 8, 1); !strings.Contains(got, "was a fake planted by the candy canes") {
		t.Fatal(got)
	}

	// The ninth: the split case.
	night(9)
	c = fx.m.caseFor(s, 9, 0)
	other := fx.m.caseFor(s, 9, c.partners[0])
	if len(c.partners) != 2 || c.answer != other.answer || len(c.whole) < len(c.clues)*2 {
		t.Fatalf("the split %+v", c)
	}
	for i := range Stalls {
		if c := fx.m.caseFor(s, 9, i); !newSolver(c.size).another(c.clues, c.answer) {
			t.Fatalf("the %s settle the split case alone", stalls[i].name)
		}
	}
	if got := text(fx.r.posts[channelOf(0)]); !strings.Contains(got, "shared three ways") || !strings.Contains(got, "don't need to work with them") {
		t.Fatal(got)
	}
	// With nobody else playing, a stall that takes all of its own third gets
	// the others', its own clues' numbers as they were.
	for n := range len(c.clues) - 1 {
		if err := addDeed(ctx, fx.db, guildID, 9, 0, snowflake.ID(500+n), deedClue, n); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := fx.m.caseNow(ctx, s, 9, 0); err != nil || got.joined {
		t.Fatal("opened a clue short", err)
	}
	all := len(c.clues) + len(c.rest)
	if said, err := fx.act(t, 10, "fair:clue"); err != nil || strings.Count(said, "**clue ") != all {
		t.Fatal(said, err)
	}
	got, err := fx.m.caseNow(ctx, s, 9, 0)
	if err != nil || !got.joined || newSolver(got.size).another(got.clues, got.answer) {
		t.Fatal("the whole deck doesn't settle it", err)
	}
	if !slices.Equal(got.labels[:len(c.labels)], c.labels) || slices.Max(got.labels) != all || all > 25 {
		t.Fatal("the numbers", got.labels, c.labels)
	}
	if said, err := fx.act(t, 11, "fair:clue"); err != nil || strings.Count(said, "**clue ") != all {
		t.Fatal("a teammate after", said, err)
	}
	if said, err := fx.act(t, 10, "fair:holders"); err != nil || strings.Contains(said, "nobody has taken it") {
		t.Fatal(said, err)
	}
	if got, _ := fx.m.caseNow(ctx, s, 9, c.partners[0]); got.joined {
		t.Fatal("it opened for a partner who took nothing")
	}
	fx.later(2 * time.Minute)
	if got := text(fx.r.posts[channelOf(0)]); !strings.Contains(got, "every clue is open") {
		t.Fatal(got)
	}
	if got := fx.tonight(t, 9, 0); !strings.Contains(got, "open to you too") || strings.Contains(got, "second clue") {
		t.Fatal(got)
	}
}

// pinSecret gives the fair a secret whose eighth night every case takes a
// forgery in: about one case in a hundred won't, and a test shouldn't fail
// on the draw.
func pinSecret(t *testing.T, fx *fixture) {
	t.Helper()
	for k := range 100 {
		secret := []byte("pinned " + strconv.Itoa(k))
		ok := true
		for st := range Stalls {
			c := drawCase(secret, 8, st)
			if _, takes := forgery(secret, c, 8, st); !takes || c.decoy < 0 {
				ok = false
				break
			}
		}
		if ok {
			if _, err := fx.db.Exec(context.Background(), `update fair_guild set secret = $2 where guild_id = $1`, int64(guildID), secret); err != nil {
				t.Fatal(err)
			}
			fx.m.change(guildID, false, func(s *server) { s.secret = secret })
			return
		}
	}
	t.Fatal("no secret takes a forgery everywhere")
}
