package fair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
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
)

// Every clue reads as a sentence about what it names, and a picture of it
// draws.
func TestCluesRead(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, l := range []level{easy, full} {
		s := newSolver(l.size)
		for range 40 {
			p := newPuzzle(l, s, r)
			c := newCast(l.size, r)
			for i, k := range p.clues {
				said := c.tell(k)
				if said != strings.ToLower(said) || strings.Contains(said, "at at") || strings.Contains(said, "  ") {
					t.Fatalf("%q", said)
				}
				for _, th := range []thing{k.a, k.b} {
					if th.kind != thief && !strings.Contains(said, c[th.kind][th.n].name) {
						t.Fatalf("%q doesn't name %v", said, th)
					}
				}
				if cv := c.clueCanvas(k, i+1, len(p.clues), 2, func(string) image.Image { return nil }); cv == nil {
					t.Fatal("no picture")
				}
			}
			if a := c.answer(p.answer); strings.Count(a, ", ") != 3 {
				t.Fatal(a)
			}
		}
	}
	c := newCast(5, rand.New(rand.NewPCG(3, 4)))
	k := clue{says: either, a: thing{thief, 0}, b: thing{who, 1}, c: thing{who, 2}}
	if got, want := c.tell(k), "the thief was "+c[who][1].name+" or "+c[who][2].name; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	k = clue{says: apart, a: thing{where, 0}, b: thing{who, 3}}
	if got := c.tell(k); !strings.HasPrefix(got, c[who][3].name+" wasn't at ") {
		t.Fatal(got)
	}
}

func TestNightRules(t *testing.T) {
	if boost(40, 5) != 40 || boost(40, 6) != 60 || boost(25, 7) != 38 || boost(3, 10) != 5 || boost(-2, 6) != -3 || boost(-12, 6) != -18 || boost(-1, 6) != -2 {
		t.Fatal("boost")
	}
	for n, want := range map[int]bool{0: false, 1: true, 5: false, 6: true, 10: true, 11: false} {
		if hasCase(n) != want {
			t.Fatal(n)
		}
	}
	if levelOf(1) != easy || levelOf(2) != full {
		t.Fatal("levels")
	}
	got := next([]int{0, 1, 2, 3, 4}, []int{0}, map[int]int{1: 2, 2: 1, 3: 1}, 2)
	if fmt.Sprint(got) != "[4 2]" { // nobody holds 4, then the first of the least held
		t.Fatal(got)
	}
	if got := next([]int{0, 1}, []int{0, 1}, nil, 1); len(got) != 0 {
		t.Fatal(got)
	}
	if p, ok := parsePicks("1.2.-1.0"); !ok || p.whole() || p.String() != "1.2.-1.0" {
		t.Fatal(p, ok)
	}
	for _, bad := range []string{"1.2.3", "a.b.c.d", "9.0.0.0", "-2.0.0.0"} {
		if _, ok := parsePicks(bad); ok {
			t.Fatal(bad)
		}
	}
}

// act is user pressing custom, or choosing values in it, and what they're
// shown: the reply, an edit to the message, or a deferred reply's answer.
func (fx *fixture) act(t *testing.T, user snowflake.ID, custom string, values ...string) (string, error) {
	t.Helper()
	e, sent := coretest.Button(t, custom, func(p map[string]any) {
		p["id"] = strconv.FormatInt(interactions.Add(1), 10)
		p["member"].(map[string]any)["user"].(map[string]any)["id"] = user.String()
		if values != nil {
			p["data"] = map[string]any{"custom_id": custom, "component_type": 3, "values": values}
		}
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
	return strings.TrimSpace(fx.said(*sent) + "\n" + strings.Join(edits, "\n")), err
}

var signs = regexp.MustCompile(`fair:sign:\d+`)

// lastSign is the countersign button on the newest post in ch.
func (fx *fixture) lastSign(t *testing.T, ch snowflake.ID) string {
	t.Helper()
	posts := fx.r.posts[ch]
	raw, _ := json.Marshal(posts[len(posts)-1])
	s := signs.FindString(string(raw))
	if s == "" {
		t.Fatal("no countersign button")
	}
	return s
}

// fileAs is user filing a for night and someone else countersigning it.
func (fx *fixture) fileAs(t *testing.T, user, signer snowflake.ID, night int, a [4]int) string {
	t.Helper()
	// Only those holding a clue can file or countersign.
	for _, u := range []snowflake.ID{user, signer} {
		if _, err := fx.act(t, u, "fair:clue"); err != nil {
			t.Fatal(err)
		}
	}
	if said, err := fx.act(t, user, fmt.Sprintf("fair:file:%d:%s", night, picks(a))); err != nil || !strings.Contains(said, "✓") {
		t.Fatal(said, err)
	}
	said, err := fx.act(t, signer, fx.lastSign(t, channelOf(0)))
	if err != nil {
		t.Fatal(err)
	}
	return said
}

func TestTheCase(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 9, 5)
	fx.dealt(t)
	a, b, c := snowflake.ID(10), snowflake.ID(11), snowflake.ID(12)

	if _, err := fx.act(t, a, "fair:clue"); err == nil || !strings.Contains(err.Error(), "starts") {
		t.Fatal("a clue before the fair", err)
	}
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	if got := text(fx.r.posts[channelOf(0)]); !strings.Contains(got, "night 1 for the candy canes") || !strings.Contains(got, "**suspects**") {
		t.Fatal(got)
	}
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "sha-256") {
		t.Fatal(got)
	}
	posts := len(fx.r.posts[channelOf(0)])
	fx.keep()
	if len(fx.r.posts[channelOf(0)]) != posts {
		t.Fatal("the case went up twice")
	}

	s := fx.m.server(guildID)
	cs := fx.m.caseFor(s, 1, 0)
	first, err := fx.act(t, a, "fair:clue")
	if err != nil || strings.Count(first, "**clue ") != 1 {
		t.Fatal(first, err)
	}
	again, _ := fx.act(t, a, "fair:clue")
	if strings.Count(again, "**clue ") != 1 || !strings.Contains(again, "take a second clue") {
		t.Fatal(again)
	}
	other, _ := fx.act(t, b, "fair:clue")
	if clueLine(other) == clueLine(first) {
		t.Fatal("two hands, one clue:", first, other)
	}
	if _, err := fx.act(t, 99, "fair:clue"); err == nil || !strings.Contains(err.Error(), "on a team") {
		t.Fatal(err)
	}

	// The form carries what's picked.
	said, err := fx.act(t, a, "fair:form")
	if err != nil || !strings.Contains(said, "3 tries left") {
		t.Fatal(said, err)
	}
	said, err = fx.act(t, a, "fair:pick:1:0:-1.-1.-1.-1", "2")
	if err != nil || !strings.Contains(said, "pick all four") {
		t.Fatal(said, err)
	}

	wrong := cs.answer
	wrong[when] = (wrong[when] + 1) % cs.size
	if _, err := fx.act(t, a, fmt.Sprintf("fair:file:1:%s", picks(wrong))); err != nil {
		t.Fatal(err)
	}
	sign := fx.lastSign(t, channelOf(0))
	if _, err := fx.act(t, a, sign); err == nil || !strings.Contains(err.Error(), "different teammate") {
		t.Fatal("signed their own", err)
	}
	if _, err := fx.act(t, 20, sign); err == nil {
		t.Fatal("another stall countersigned")
	}
	said, err = fx.act(t, b, sign)
	if err != nil || !strings.Contains(said, "**parts right** 3 of 4") || !strings.Contains(said, "2 tries left") {
		t.Fatal(said, err)
	}
	// c holds no clue yet, so can't spend the team's tries.
	if _, err := fx.act(t, c, sign); err == nil || !strings.Contains(err.Error(), "take a clue first") {
		t.Fatal(err)
	}
	if _, err := fx.act(t, c, "fair:form"); err == nil || !strings.Contains(err.Error(), "take a clue first") {
		t.Fatal(err)
	}
	if _, err := fx.act(t, c, "fair:clue"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.act(t, c, sign); err == nil || !strings.Contains(err.Error(), "already confirmed") {
		t.Fatal(err)
	}

	said = fx.fileAs(t, b, c, 1, cs.answer)
	if !strings.Contains(said, "2nd try, for **25 lights**") {
		t.Fatal(said)
	}
	sum, _ := totals(context.Background(), fx.db, guildID)
	// 25 for the case, and a hand each for a, b and c, who took clues and
	// filed or countersigned.
	if sum[0] != 25+3*handLights {
		t.Fatal(sum)
	}
	if _, err := fx.act(t, a, "fair:form"); err == nil || !strings.Contains(err.Error(), "already solved") {
		t.Fatal(err)
	}

	// The second clue, then the deck.
	fx.clock = opening.Add(secondAfter + time.Minute)
	if said, _ := fx.act(t, a, "fair:clue"); strings.Count(said, "**clue ") != 2 {
		t.Fatal(said)
	}
	fx.clock = opening.Add(deckAfter + time.Minute)
	if said, _ := fx.act(t, c, "fair:clue"); strings.Count(said, "**clue ") != len(cs.clues) {
		t.Fatal(said)
	}

	// The night closes: how every stall did, and each its answer.
	fx.clock = opening.Add(nightLong + time.Minute)
	fx.keep()
	got := text(fx.r.posts[fairCh])
	if !strings.Contains(got, "night 1 is over") || !strings.Contains(got, "**solved the mystery** the **candy canes** (2nd try)") || !strings.Contains(got, "1st the **candy canes** with 34") || !strings.Contains(got, "**night 2** starts") {
		t.Fatal(got)
	}
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, cs.cast.answer(cs.answer)) || !strings.Contains(got, "solved on the 2nd try") || strings.Contains(got, "take a clue") {
		t.Fatal(got)
	}
	if _, err := fx.act(t, a, "fair:clue"); err == nil || !strings.Contains(err.Error(), "starts") {
		t.Fatal("a clue between nights", err)
	}
	if _, err := fx.act(t, b, sign); err == nil {
		t.Fatal("countersigned a closed night")
	}
}

// clueLine is the first clue in a reply.
func clueLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "**clue ") {
			return l
		}
	}
	return ""
}

func TestThreeTries(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 2, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(7*24*time.Hour + time.Hour) // night 8, half again
	fx.keep()
	cs := fx.m.caseFor(fx.m.server(guildID), 8, 0)
	wrong := cs.answer
	wrong[who] = (wrong[who] + 1) % cs.size
	for i := range tries {
		said := fx.fileAs(t, 10, 11, 8, wrong)
		if i == tries-1 && !strings.Contains(said, "last try") {
			t.Fatal(said)
		}
	}
	if _, err := fx.act(t, 10, fmt.Sprintf("fair:file:8:%s", picks(cs.answer))); err == nil || !strings.Contains(err.Error(), "three tries") {
		t.Fatal(err)
	}
	if !strings.Contains(text(fx.r.posts[channelOf(0)]), "60") {
		t.Fatal("night 8's case isn't worth half again")
	}
}

// A team can see who took each of its clues, never what they say, and no
// other team's.
func TestWhoHolds(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 2, 5, roleOf(0))
	fx.people(20, 1, 5, roleOf(1))
	fx.dealt(t)
	for _, night := range []int{1, forgeFrom} { // from forgeFrom the numbers are shuffled
		s := fx.m.server(guildID)
		fx.clock = s.opensAt(night).Add(time.Minute)
		fx.keep()
		var took string
		for _, u := range []snowflake.ID{10, 20} {
			said, err := fx.act(t, u, "fair:clue")
			if err != nil {
				t.Fatal(err)
			}
			if u == 10 {
				took = clueLine(said)
			}
		}
		number, says, _ := strings.Cut(strings.TrimPrefix(took, "**clue "), "** ")
		said, err := fx.act(t, 11, "fair:holders")
		if err != nil || !strings.Contains(said, "**clue "+number+"** <@10>") {
			t.Fatal(took, said, err)
		}
		if strings.Contains(said, says) || strings.Contains(said, "<@20>") {
			t.Fatal("it says too much:", said)
		}
		clues := len(fx.m.caseFor(s, night, 0).clues)
		if got := strings.Count(said, "nobody has taken it"); got != clues-1 {
			t.Fatalf("%d of %d clues free: %s", got, clues, said)
		}
	}
	if _, err := fx.act(t, 99, "fair:holders"); err == nil || !strings.Contains(err.Error(), "on a team") {
		t.Fatal(err)
	}
	s := fx.m.server(guildID)
	for u := range 40 {
		if err := addDeed(context.Background(), fx.db, guildID, forgeFrom, 0, snowflake.ID(500+u), deedClue, 0); err != nil {
			t.Fatal(err)
		}
	}
	fx.clock = s.opensAt(forgeFrom).Add(deckAfter + time.Minute)
	if said, err := fx.act(t, 10, "fair:holders"); err != nil || !strings.Contains(said, " more") || strings.Contains(said, "everyone can see") {
		t.Fatal(said, err)
	}
}

// A restart finds the same case.
func TestCaseIsDrawnAgain(t *testing.T) {
	secret := []byte("a secret of thirty-two bytes!!!!")
	s := server{id: guildID, secret: secret}
	m1 := &Module{cases: map[caseKey]theCase{}}
	m2 := &Module{cases: map[caseKey]theCase{}}
	a, b := m1.caseFor(s, 3, 4), m2.caseFor(s, 3, 4)
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatal("the case changed")
	}
	if fmt.Sprint(a) == fmt.Sprint(m1.caseFor(s, 3, 5)) {
		t.Fatal("two stalls, one case")
	}
}

// The database holds a stall to one countersignature a try, whichever skua
// asks, and a right answer whose lights were lost gets them on the next
// press.
func TestTriesHold(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	ctx := context.Background()
	cs := fx.m.caseFor(fx.m.server(guildID), 1, 0)
	one, _ := fileAnswer(ctx, fx.db, guildID, 1, 0, 10, picks(cs.answer))
	two, _ := fileAnswer(ctx, fx.db, guildID, 1, 0, 11, picks(cs.answer))
	if ok, err := signFiling(ctx, fx.db, one, 12, 1, 4); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := signFiling(ctx, fx.db, two, 12, 1, 4); ok || err != nil {
		t.Fatal("two first tries", ok, err)
	}
	if ok, _ := signFiling(ctx, fx.db, one, 11, 2, 4); ok {
		t.Fatal("countersigned twice")
	}
	if caseWorth(0) != 0 || caseWorth(tries+1) != 0 || caseWorth(1) != caseLights[0] {
		t.Fatal("worth")
	}
	// The first was right but its lights never landed: pressing it again
	// gives them, once.
	if _, err := fx.act(t, 12, "fair:clue"); err != nil {
		t.Fatal(err)
	}
	if said, err := fx.act(t, 12, fmt.Sprintf("fair:sign:%d", one)); err != nil || !strings.Contains(said, "solved") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 12, fmt.Sprintf("fair:sign:%d", one)); err != nil {
		t.Fatal(err)
	}
	if sum, _ := totals(ctx, fx.db, guildID); sum[0] != caseLights[0]+handLights { // 12 took a clue and countersigned
		t.Fatal(sum)
	}
}

// Someone moved to another stall mid-night takes clues from its deck.
func TestMovedMidNight(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 1, 5, roleOf(0))
	fx.people(11, 1, 5, roleOf(1))
	fx.dealt(t)
	fx.clock = opening.Add(deckAfter + time.Minute)
	fx.keep()
	if said, _ := fx.act(t, 10, "fair:clue"); strings.Count(said, "**clue ") != len(fx.m.caseFor(fx.m.server(guildID), 1, 0).clues) {
		t.Fatal(said)
	}
	fx.r.members[10].RoleIDs = []snowflake.ID{roleOf(1)}
	fx.later(sweepEvery)
	said, err := fx.act(t, 10, "fair:clue")
	if want := len(fx.m.caseFor(fx.m.server(guildID), 1, 1).clues); err != nil || strings.Count(said, "**clue ") != want {
		t.Fatal(said, err)
	}
}

func (f *fake) GetGuild(snowflake.ID, bool, ...rest.RequestOpt) (*discord.RestGuild, error) {
	return &discord.RestGuild{Guild: discord.Guild{OwnerID: 13}}, nil
}

// A closed night pays everyone who took part by their stall's lights,
// admins and the owner aside, once, and posts the receipts.
func TestNightPays(t *testing.T) {
	fx := newFixture(t)
	boss := snowflake.ID(60)
	fx.r.roles = append(fx.r.roles, discord.Role{ID: boss, Name: "admins", Permissions: discord.PermissionAdministrator})
	fx.people(10, 2, 5, roleOf(0))
	fx.people(12, 1, 5, roleOf(0), boss)
	fx.people(13, 1, 5, roleOf(0))
	fx.people(20, 2, 5, roleOf(1))
	var calls int
	var got []Share
	var left int
	fail := true
	fx.m.Pay = func(_ context.Context, _ snowflake.ID, edition int64, night, l int, shares []Share) ([]Paid, bool, error) {
		calls++
		if edition != opening.Unix()/86400 || night != 1 {
			t.Errorf("paid fair %d night %d", edition, night)
		}
		if fail {
			fail = false
			return nil, false, errors.New("pp is away")
		}
		if calls > 2 {
			return nil, true, nil
		}
		got, left = shares, l
		var out []Paid
		for _, s := range shares {
			out = append(out, Paid{s.User, s.Weight * 10})
		}
		return out, false, nil
	}
	fx.dealt(t)
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	cs := fx.m.caseFor(fx.m.server(guildID), 1, 0)
	for _, u := range []snowflake.ID{10, 11, 12, 13, 20} {
		if _, err := fx.act(t, u, "fair:clue"); err != nil {
			t.Fatal(err)
		}
	}
	wrong := cs.answer
	wrong[who] = (wrong[who] + 1) % cs.size
	if _, err := fx.act(t, 13, fmt.Sprintf("fair:file:1:%s", picks(wrong))); err != nil {
		t.Fatal(err)
	}
	fx.fileAs(t, 10, 12, 1, cs.answer) // the admin countersigns
	// 20 files for the gingerbread and nobody countersigns: a hand is all
	// that stall wins.
	if _, err := fx.act(t, 20, fmt.Sprintf("fair:file:1:%s", picks(cs.answer))); err != nil {
		t.Fatal(err)
	}
	// An award in the hour after the close counts: pay waits for the
	// next night's opening.
	fx.clock = opening.Add(nightLong + time.Minute)
	fx.keep()
	if calls != 0 {
		t.Fatal("paid before the hour was up")
	}
	fx.clock = opening.Add(24*time.Hour + time.Minute)
	fx.keep()
	fx.later(tick) // the failure waits its minute
	if calls != 1 {
		t.Fatalf("asked %d times in a minute", calls)
	}
	fx.later(retryEvery)
	fx.later(tick)
	if calls != 2 || left != Nights {
		t.Fatalf("paid %d times, %d nights left", calls, left)
	}
	// 10 filed; 11 only took a clue; 12 is an admin, 13 the owner.
	// The stall's lights: the case and three hands, the admin's and the
	// owner's among them.
	if len(got) != 2 || got[0].User != 10 || got[0].Weight != int64(caseLights[0]+3*handLights) || got[1].User != 20 || got[1].Weight != handLights {
		t.Fatalf("%+v", got)
	}
	if s := text(fx.r.posts[channelOf(0)]); !strings.Contains(s, "night 1's pay") || !strings.Contains(s, "<@10> 490 pp") {
		t.Fatal(s)
	}
	if s := text(fx.r.posts[fairCh]); strings.Contains(s, "pay") {
		t.Fatal("the pay is the teams' own news", s)
	}
}

// Any two different things are a night played.
func TestAnyTwoThings(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	for i, c := range []struct {
		deeds []string
		want  bool
	}{
		{nil, false},
		{[]string{deedClue}, false},
		{[]string{deedClue, deedClue}, false},
		{[]string{deedClue, deedFile}, true},
		{[]string{deedCarol, deedWord}, true},
		{[]string{deedTag, deedParcel}, false},
		{[]string{deedTag, deedParcel, deedBell}, true},
		{[]string{deedPresent, deedVote}, true},
		{[]string{deedPresent}, false},
	} {
		u := snowflake.ID(500 + i)
		for n, k := range c.deeds {
			if err := addDeed(ctx, fx.db, guildID, 1, 0, u, k, n); err != nil {
				t.Fatal(err)
			}
		}
		got, err := tookPart(ctx, fx.db, guildID, 1, 0, u)
		if err != nil || got != c.want {
			t.Error(c.deeds, got, err)
		}
		all, err := tookPartAll(ctx, fx.db, guildID, 1)
		if in := slices.Contains(all, player{u, 0}); err != nil || in != c.want {
			t.Error("to be paid", c.deeds, in, err)
		}
	}
}
