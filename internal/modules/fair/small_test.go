package fair

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core/coretest"
)

// Every parcel the fair can draw is settled by its three tags and by no
// two of them, and its tags are true of what's in it.
func TestParcelsSettle(t *testing.T) {
	if len(parcelAnswers()) < 6 {
		t.Fatal("too few things a parcel can hold", parcelAnswers())
	}
	seen := map[int]bool{}
	for k := range 200 {
		secret := []byte(fmt.Sprint("parcel ", k))
		for night := 1; night <= Nights; night++ {
			for stall := range Stalls {
				in, ts := parcelFor(secret, night, stall)
				seen[in] = true
				if got := fits(ts[:]...); !slices.Equal(got, []int{in}) {
					t.Fatal("three tags", ts, "fit", got, "not", in)
				}
				for i := range ts {
					if ts[i] != truth(in, ts[i].fact) {
						t.Fatal("a tag lies", ts[i], items[in].name)
					}
					for j := i + 1; j < 3; j++ {
						if len(fits(ts[i], ts[j])) < 2 {
							t.Fatal("two tags were enough", ts[i], ts[j])
						}
					}
				}
				if again, _ := parcelFor(secret, night, stall); again != in {
					t.Fatal("a parcel drawn twice came out different")
				}
			}
		}
	}
	// Every answer turns up. A few items never are one; those are why a
	// parcel waits for all three of its tags.
	for _, a := range parcelAnswers() {
		if !seen[a] {
			t.Fatal(items[a].name, "is never in a parcel")
		}
	}
	for _, it := range items {
		for f := facts(1); f < allFacts; f <<= 1 {
			if says[f][0] == "" || says[f][1] == "" {
				t.Fatal("a fact with nothing to say", f)
			}
		}
		if it.art < 0 || it.art >= len(presents) {
			t.Fatal(it.name, "has no picture")
		}
	}
}

// A stall's carol answer is the one most of its members gave: a stall
// that's level between two has none, so ten guessing don't beat three
// who agreed.
func TestChorus(t *testing.T) {
	got := chorus(map[int][4]int{
		0: {3, 1, 0, 0}, // most said 0
		1: {2, 2, 0, 0}, // level
		2: {0, 0, 0, 1}, // one member
		3: {4, 4, 4, 1}, // level three ways
		4: {0, 0, 0, 0},
		5: {1, 2, 2, 0}, // level at the top, not the bottom
		6: {0, 5, 4, 4},
	})
	want := [Stalls]int{0, -1, 3, -1, -1, -1, 1, -1, -1}
	if got != want {
		t.Fatal(got, want)
	}
}

// The carols each take a third of the night, never over each other, and
// close before their night does; none is asked twice.
func TestCarolsAreSpread(t *testing.T) {
	for k := range 50 {
		s := server{secret: []byte(fmt.Sprint("carols ", k)), opens: opening}
		asked := map[string]bool{}
		for night := 1; night <= Nights; night++ {
			var last time.Time
			for c := range carolsANight {
				at := s.carolAt(night, c)
				if at.Before(s.opensAt(night)) || at.Add(carolLong).After(s.closesAt(night)) {
					t.Fatal("a carol outside its night", night, c, at)
				}
				if !last.IsZero() && at.Before(last.Add(carolLong)) {
					t.Fatal("two carols at once", night, c)
				}
				last = at
				if carolLong < 6*time.Hour {
					t.Fatal("a carol too short to be heard everywhere", carolLong)
				}
				q, shown, right := s.carolOf(night, c)
				if asked[q.q] {
					t.Fatal("asked twice", q.q)
				}
				asked[q.q] = true
				if shown[right] != q.right {
					t.Fatal("the right answer moved", q.q)
				}
			}
		}
	}
}

// The banks hold no question twice and no answer twice in a question, and
// there are enough for every night without coming round again.
func TestBanks(t *testing.T) {
	if len(carolBank) < Nights*carolsANight || len(crackerBank) < Nights*crackersAStall {
		t.Fatal("a bank runs out", len(carolBank), len(crackerBank))
	}
	qs := map[string]bool{}
	check := func(q, right string, wrong [3]string) {
		if qs[q] {
			t.Fatal("twice", q)
		}
		qs[q] = true
		all := append([]string{right}, wrong[:]...)
		for i, a := range all {
			if a == "" || strings.ToLower(a) != a || slices.Contains(all[i+1:], a) {
				t.Fatal("an answer", q, a)
			}
			if len(a) > 80 {
				t.Fatal("too long for a button", a)
			}
		}
		if strings.ToLower(q) != q || !strings.HasSuffix(q, "?") {
			t.Fatal("a question", q)
		}
	}
	for _, c := range carolBank {
		check(c.q, c.right, c.wrong)
	}
	for _, r := range crackerBank {
		check(r.q, r.right, r.wrong)
	}
}

func BenchmarkParcelFor(b *testing.B) {
	secret := []byte("bench")
	parcelFor(secret, 1, 0)
	for i := range b.N {
		parcelFor(secret, 1+i%Nights, i%Stalls)
	}
}

func BenchmarkCarolOf(b *testing.B) {
	s := server{secret: []byte("bench"), opens: opening}
	for i := range b.N {
		s.carolOf(1+i%Nights, i%carolsANight)
	}
}

// do is act, for a press that has to work.
func (fx *fixture) do(t *testing.T, user snowflake.ID, custom string, values ...string) {
	t.Helper()
	if said, err := fx.act(t, user, custom, values...); err != nil {
		t.Fatal(custom, said, err)
	}
}

// lights is what kind won stall so far.
func (fx *fixture) lights(t *testing.T, kind string, stall int) int {
	t.Helper()
	var n int
	if err := fx.db.QueryRow(context.Background(), `select coalesce(sum(lights), 0) from fair_light where guild_id = $1 and stall = $2 and kind = $3`,
		int64(guildID), stall, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// edit is the text of the last edit of the newest post in ch.
func (fx *fixture) lastEdit(t *testing.T, ch snowflake.ID) string {
	t.Helper()
	msg := snowflake.ID(1000 + int(fx.r.next))
	for id := msg; id > 1000; id-- {
		if u, ok := fx.r.edited[id]; ok && u.Components != nil && fx.r.editedIn[id] == ch {
			return coretest.Text("", *u.Components)
		}
	}
	return ""
}

func TestCarols(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 2, 5, roleOf(1))
	fx.dealt(t)
	s := fx.m.server(guildID)
	at := s.carolAt(2, 1)
	_, shown, right := s.carolOf(2, 1)
	wrong := (right + 1) % 4
	button := func(p int) string { return fmt.Sprintf("fair:carol:2:1:%d", p) }

	fx.clock = at.Add(-time.Minute)
	if _, err := fx.act(t, 10, button(right)); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatal("answered before it rang", err)
	}
	fx.clock = at.Add(time.Minute)
	fx.keep()
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "christmas trivia, 2 of 3 tonight") || !strings.Contains(fmt.Sprint(fx.r.posts[fairCh]), button(right)) {
		t.Fatal(got)
	}
	if got, _ := s.news(fx.clock); !strings.Contains(got, "**trivia** open now") {
		t.Fatal("the front page doesn't say a carol is open")
	}
	// Two of the candy canes have it once one changes their mind; the
	// gingerbread are split one and one.
	for user, p := range map[snowflake.ID]int{10: right, 11: wrong, 12: wrong, 20: right, 21: wrong} {
		if said, err := fx.act(t, user, button(p)); err != nil || !strings.Contains(said, "✓ you picked **"+shown[p]+"**") {
			t.Fatal(said, err)
		}
	}
	if said, err := fx.act(t, 11, button(right)); err != nil || !strings.Contains(said, shown[right]) {
		t.Fatal("changing an answer", said, err)
	}
	if _, err := fx.act(t, 99, button(right)); err == nil || !strings.Contains(err.Error(), "on a team") {
		t.Fatal("a member with no stall answered", err)
	}
	for _, bad := range []string{"fair:carol:2:1", "fair:carol:2:9:0", "fair:carol:11:0:0", "fair:carol:2:1:4", "fair:carol:x:1:0"} {
		if _, err := fx.act(t, 10, bad); err == nil {
			t.Fatal("took", bad)
		}
	}
	fx.clock = at.Add(carolLong + time.Second)
	if _, err := fx.act(t, 12, button(right)); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatal("answered late", err)
	}
	fx.keep()
	if got := fx.lastEdit(t, fairCh); !strings.Contains(got, "answer was **"+shown[right]+"**") || !strings.Contains(got, "only the candy canes got it") {
		t.Fatal(got)
	}
	if fx.lights(t, kindCarol, 0) != carolLights || fx.lights(t, kindCarol, 1) != 0 {
		t.Fatal(fx.lights(t, kindCarol, 0), fx.lights(t, kindCarol, 1))
	}
	fx.keep() // settled once
	if fx.lights(t, kindCarol, 0) != carolLights {
		t.Fatal("paid twice")
	}

	// A card skua can't edit doesn't hold up the night: its lights are in.
	fx.clock = s.carolAt(2, 2).Add(time.Minute)
	fx.keep()
	fx.do(t, 10, fmt.Sprintf("fair:carol:2:2:%d", 0))
	fx.r.failEdit = answer(403)
	fx.clock = s.carolAt(2, 2).Add(carolLong + time.Minute)
	fx.keep()
	fx.r.failEdit = nil
	if !fx.m.carolsSettled(guildID, 2) {
		t.Fatal("a card skua couldn't edit held up the night's pay")
	}

	// A carol skua slept through says nothing when it's settled.
	before := len(fx.r.posts[fairCh])
	fx.clock = s.carolAt(3, 0).Add(carolLong + time.Minute)
	fx.keep()
	for _, p := range fx.r.posts[fairCh][before:] {
		if strings.Contains(text([]discord.MessageCreate{p}), "a carol, 1 of 3") {
			t.Fatal("a carol nobody heard was settled aloud")
		}
	}
	if !fx.m.carolsSettled(guildID, 0) {
		t.Fatal("a night without carols waits on them")
	}
}

var ends = regexp.MustCompile(`fair:end:(\d+)`)

// lastEnd is the cracker waiting in ch's newest post.
func (fx *fixture) lastEnd(t *testing.T, ch snowflake.ID) (string, int64) {
	t.Helper()
	posts := fx.r.posts[ch]
	raw, _ := json.Marshal(posts[len(posts)-1])
	m := ends.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("no cracker waiting")
	}
	cid, _ := strconv.ParseInt(m[1], 10, 64)
	return m[0], cid
}

// crackAs is user answering cracker cid, rightly or not.
func (fx *fixture) crackAs(t *testing.T, user snowflake.ID, cid int64, rightly bool) (string, error) {
	t.Helper()
	c, err := loadCracker(context.Background(), fx.db, guildID, cid)
	if err != nil {
		t.Fatal(err)
	}
	_, right := c.answers(fx.m.server(guildID).secret)
	if !rightly {
		right = (right + 1) % 4
	}
	return fx.act(t, user, fmt.Sprintf("fair:crack:%d", cid), strconv.Itoa(right))
}

func TestCrackers(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 4, 5, roleOf(0))
	fx.people(20, 1, 5, roleOf(1))
	fx.dealt(t)
	if _, err := fx.act(t, 10, "fair:cracker"); err == nil || !strings.Contains(err.Error(), "small games") {
		t.Fatal("a cracker before the fair", err)
	}
	fx.clock = opening.Add(time.Hour)
	fx.keep()

	said, err := fx.act(t, 10, "fair:cracker")
	if err != nil || !strings.Contains(said, "a riddle falls out") {
		t.Fatal(said, err)
	}
	end, cid := fx.lastEnd(t, channelOf(0))
	posts := len(fx.r.posts[channelOf(0)])
	if again, err := fx.act(t, 10, "fair:cracker"); err != nil || again != said || len(fx.r.posts[channelOf(0)]) != posts {
		t.Fatal("pulling again didn't show the same riddle", again, err)
	}
	for user, want := range map[snowflake.ID]string{10: "someone else", 20: "another team", 99: "on a team"} {
		if _, err := fx.act(t, user, end); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(user, err)
		}
	}
	if said, err := fx.act(t, 11, end); err != nil || !strings.Contains(said, "four answers fall out") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 12, end); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatal("a third end", err)
	}
	if said, err := fx.act(t, 11, end); err != nil || !strings.Contains(said, "four answers fall out") {
		t.Fatal("the answers again", said, err)
	}
	if _, err := fx.crackAs(t, 12, cid, true); err == nil || !strings.Contains(err.Error(), "not your") {
		t.Fatal("someone else answered", err)
	}
	if said, err := fx.crackAs(t, 11, cid, true); err != nil || !strings.Contains(said, "win 4") {
		t.Fatal(said, err)
	}
	if got := fx.lastEdit(t, channelOf(0)); !strings.Contains(got, "got it right") {
		t.Fatal(got)
	}
	if _, err := fx.crackAs(t, 11, cid, true); err == nil || !strings.Contains(err.Error(), "done") {
		t.Fatal("cracked twice", err)
	}

	// The same pair again earns no more for it.
	fx.do(t, 11, "fair:cracker")
	end, cid = fx.lastEnd(t, channelOf(0))
	fx.do(t, 10, end)
	if said, _ := fx.crackAs(t, 10, cid, true); !strings.Contains(said, "win 3") {
		t.Fatal(said)
	}
	// Both have been an end of two: that's all.
	if _, err := fx.act(t, 10, "fair:cracker"); err == nil || !strings.Contains(err.Error(), "most anyone") {
		t.Fatal("a third cracker", err)
	}
	// A miss wins nothing, and the stall's third is its last.
	fx.do(t, 12, "fair:cracker")
	end, cid = fx.lastEnd(t, channelOf(0))
	if _, err := fx.act(t, 10, end); err == nil || !strings.Contains(err.Error(), "most anyone") {
		t.Fatal("an end past the most", err)
	}
	fx.do(t, 13, end)
	if said, _ := fx.crackAs(t, 13, cid, false); !strings.Contains(said, "not quite") {
		t.Fatal(said)
	}
	if _, err := fx.act(t, 13, "fair:cracker"); err == nil || !strings.Contains(err.Error(), "pulled its 3") {
		t.Fatal("a fourth for the stall", err)
	}
	if got := fx.lights(t, kindCracker, 0); got != 7 {
		t.Fatal(got)
	}
	for _, bad := range []string{"fair:end", "fair:end:x", "fair:end:99999"} {
		if _, err := fx.act(t, 11, bad); err == nil {
			t.Fatal("took", bad)
		}
	}

	// A cracker its stall can't hear of isn't pulled.
	fx.r.failCh = channelOf(1)
	if _, err := fx.act(t, 20, "fair:cracker"); err == nil || !strings.Contains(err.Error(), "didn't work") {
		t.Fatal("a cracker nobody could reach", err)
	}
	fx.r.failCh = 0

	// A cracker left at night's end is let go, and can't be answered.
	fx.do(t, 20, "fair:cracker")
	_, left := fx.lastEnd(t, channelOf(1))
	fx.clock = opening.Add(nightLong + 10*time.Minute)
	if _, err := fx.act(t, 20, "fair:cracker"); err == nil {
		t.Fatal("a cracker between nights")
	}
	fx.clock = opening.Add(25 * time.Hour)
	if said, err := fx.act(t, 20, "fair:cracker"); err != nil || !strings.Contains(said, "riddle") {
		t.Fatal(said, err)
	}
	if c, _ := loadCracker(context.Background(), fx.db, guildID, left); c.state != stale {
		t.Fatal("last night's cracker is still waiting", c.state)
	}
}

func TestParcel(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 5, 5, roleOf(0))
	fx.people(20, 3, 5, roleOf(1))
	fx.dealt(t)
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	if got := text(fx.r.posts[channelOf(0)]); !strings.Contains(got, "0 of 3 tags read, so it needs 3 more people") || !strings.Contains(fmt.Sprint(fx.r.posts[channelOf(0)]), "fair:tag") {
		t.Fatal(got)
	}
	s := fx.m.server(guildID)
	in, ts := parcelFor(s.secret, 1, 0)
	open := func(user snowflake.ID, pick int) (string, error) {
		return fx.act(t, user, "fair:open:1", strconv.Itoa(pick))
	}
	if _, err := open(14, in); err == nil || !strings.Contains(err.Error(), "read a tag first") {
		t.Fatal("opened without a tag", err)
	}
	fx.do(t, 10, "fair:tag")
	if _, err := open(10, in); err == nil || !strings.Contains(err.Error(), "1 of the 3 tags") {
		t.Fatal("opened on one tag", err)
	}
	fx.do(t, 11, "fair:tag")
	if _, err := open(11, in); err == nil || !strings.Contains(err.Error(), "2 of the 3 tags") {
		t.Fatal("opened on two tags", err)
	}
	for k, user := range []snowflake.ID{10, 11, 12, 13} {
		said, err := fx.act(t, user, "fair:tag")
		if err != nil || !strings.Contains(said, fmt.Sprintf("tag %d of 3", k%3+1)) || !strings.Contains(said, ts[k%3].String()) {
			t.Fatal(said, err)
		}
	}
	if said, _ := fx.act(t, 10, "fair:tag"); !strings.Contains(said, ts[0].String()) {
		t.Fatal("a second tag", said)
	}
	wrong := (in + 1) % len(items)
	if said, err := open(10, wrong); err != nil || !strings.Contains(said, "one try left") {
		t.Fatal(said, err)
	}
	if _, err := open(11, wrong); err == nil || !strings.Contains(err.Error(), "already guessed the "+items[wrong].name) {
		t.Fatal("spent the last try on the same guess", err)
	}
	fx.later(tonightEvery)
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "it isn't the "+items[wrong].name+". 1 try left") {
		t.Fatal(got)
	}
	if said, err := open(11, in); err != nil || !strings.Contains(said, fmt.Sprintf("win %d", parcelLights[1])) {
		t.Fatal(said, err)
	}
	if _, err := open(12, in); err == nil || !strings.Contains(err.Error(), "already opened it") {
		t.Fatal("opened twice", err)
	}
	if said, _ := fx.act(t, 12, "fair:tag"); !strings.Contains(said, "already opened it") {
		t.Fatal(said)
	}
	if fx.lights(t, kindParcel, 0) != parcelLights[1] {
		t.Fatal(fx.lights(t, kindParcel, 0))
	}

	fx.later(tonightEvery)
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "you opened it and found the **"+items[in].name) {
		t.Fatal(got)
	}

	// The gingerbread miss twice.
	in1, _ := parcelFor(s.secret, 1, 1)
	for _, u := range []snowflake.ID{20, 21, 22} {
		fx.do(t, u, "fair:tag")
	}
	for i, want := range []string{"one try left", "the last try"} {
		if said, _ := open(20, (in1+1+i)%len(items)); !strings.Contains(said, want) {
			t.Fatal(said)
		}
	}
	if _, err := open(20, in1); err == nil || !strings.Contains(err.Error(), "both tries") {
		t.Fatal("a third try", err)
	}
	for _, bad := range []string{"fair:open:2", "fair:open"} {
		if _, err := fx.act(t, 20, bad, "0"); err == nil {
			t.Fatal("took", bad)
		}
	}
	if _, err := fx.act(t, 20, "fair:open:1", "11"); err == nil {
		t.Fatal("took an item past the lineup")
	}
	// A member moved to another stall can't read a second tag.
	fx.r.members[13].RoleIDs = []snowflake.ID{roleOf(1)}
	if _, err := fx.db.Exec(context.Background(), `update fair_member set stall = 1 where guild_id = $1 and user_id = 13`, int64(guildID)); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.act(t, 13, "fair:tag"); err == nil || !strings.Contains(err.Error(), "you only get one") {
		t.Fatal("a second tag at another stall", err)
	}

	// A first try is worth the most.
	fx.clock = opening.Add(25 * time.Hour)
	fx.keep()
	in2, _ := parcelFor(s.secret, 2, 0)
	for _, u := range []snowflake.ID{10, 11, 12} {
		fx.do(t, u, "fair:tag")
	}
	if said, _ := fx.act(t, 10, "fair:open:2", strconv.Itoa(in2)); !strings.Contains(said, fmt.Sprintf("win %d", parcelLights[0])) {
		t.Fatal(said)
	}
	if _, err := fx.act(t, 10, "fair:open:1", strconv.Itoa(in)); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatal("last night's parcel", err)
	}
}

// A member's stall card has the small games while a night is open.
func TestSmallRow(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 1, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(time.Hour)
	msg, err := fx.m.mine(context.Background(), guildID, 10)
	if got := fmt.Sprint(msg); err != nil || !strings.Contains(got, "fair:cracker") || !strings.Contains(got, "fair:tag") {
		t.Fatal(got, err)
	}
	fx.clock = opening.Add(nightLong + time.Minute)
	if msg, _ := fx.m.mine(context.Background(), guildID, 10); strings.Contains(fmt.Sprint(msg), "fair:cracker") {
		t.Fatal("the small games between nights")
	}
}
