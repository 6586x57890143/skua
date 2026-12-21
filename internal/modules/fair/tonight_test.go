package fair

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/pixel"
)

// tonight is a team's card for night as it stands.
func (fx *fixture) tonight(t *testing.T, night, stall int) string {
	t.Helper()
	_, msg, err := loadPost(context.Background(), fx.db, guildID, tonightKey(night, stall))
	if err != nil || msg == 0 {
		t.Fatal("no card for the night", err)
	}
	if u, ok := fx.r.edited[msg]; ok {
		return coretest.Text("", *u.Components)
	}
	var cards []discord.MessageCreate
	for _, p := range fx.r.posts[channelOf(stall)] {
		if strings.Contains(text([]discord.MessageCreate{p}), fmt.Sprintf("night %d for the", night)) {
			cards = append(cards, p)
		}
	}
	return text(cards[len(cards)-1:])
}

// A press shows on the team's card within a minute and not at once, its
// picture goes again only when it changed, and it moves down when it's
// talked over.
func TestTonight(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "0 of 3 tags read") {
		t.Fatal(got)
	}
	_, msg, _ := loadPost(ctx, fx.db, guildID, tonightKey(1, 0))
	fx.do(t, 10, "fair:tag")
	fx.later(tick)
	if _, ok := fx.r.edited[msg]; ok {
		t.Fatal("edited twice in a minute")
	}
	fx.later(tonightEvery)
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "1 of 3 tags read, so it needs 2 more people") {
		t.Fatal(got)
	}
	if u := fx.r.edited[msg]; len(u.Files) != 1 {
		t.Fatal("somebody turned up and the picture didn't change")
	}
	// The same player again: only the words change, and the picture stays.
	fx.do(t, 10, "fair:cracker")
	fx.later(tonightEvery)
	if u := fx.r.edited[msg]; len(u.Files) != 0 || u.Attachments != nil || !strings.Contains(fx.tonight(t, 1, 0), "1 of 3 pulled") {
		t.Fatal("sent the picture again, or dropped it", len(u.Files), u.Attachments, fx.tonight(t, 1, 0))
	}
	// Lights won in the fair channel show too, on every card they move.
	if _, err := award(ctx, fx.db, guildID, light{night: 1, stall: 1, kind: kindCarol, lights: 3, key: "test"}, 100); err != nil {
		t.Fatal(err)
	}
	fx.m.redraw(guildID)
	fx.later(tonightEvery)
	if got := fx.tonight(t, 1, 1); !strings.Contains(got, "**3 lights** tonight, 1st tonight") {
		t.Fatal("lights from elsewhere aren't on the card", got)
	}
	edits := fx.r.edits
	fx.m.touch(guildID, 1, 0) // nothing it says changed
	fx.later(tonightEvery)
	if fx.r.edits != edits {
		t.Fatal("edited with nothing new")
	}
	// After a restart the card is found again, not sent again.
	posts := len(fx.r.posts[channelOf(0)])
	m, err := New(ctx, fx.m.log, fx.m.guard, fx.db, fx.m.regulars)
	if err != nil {
		t.Fatal(err)
	}
	fx.wire(m)
	fx.later(tonightEvery)
	if len(fx.r.posts[channelOf(0)]) != posts {
		t.Fatal("a second card after a restart")
	}
	// Talked over.
	fx.r.history = map[snowflake.ID][]discord.Message{channelOf(0): {{ID: msg + 500}}}
	fx.later(bumpEvery)
	fx.later(tick) // the old one goes at the next turn
	if _, now, _ := loadPost(ctx, fx.db, guildID, tonightKey(1, 0)); now == msg || !fx.r.deleted[msg] || !strings.Contains(fx.tonight(t, 1, 0), "1 of 3 tags") {
		t.Fatal("didn't move down", now, msg)
	}
}

// A team whose channel skua couldn't post in all night still gets the answers.
func TestTonightLate(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 1, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(nightLong + time.Minute)
	fx.keep()
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "night 1 is over") || !strings.Contains(got, "the answer was **") {
		t.Fatal(got)
	}
}

// Every night of the fair, how much skua posts where, and that every
// message fits what Discord takes.
func TestTheWholeFair(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 4, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(-time.Minute)
	fx.keep()
	s := fx.m.server(guildID)
	long, fullest := 0, ""
	check := func(cs []discord.LayoutComponent) {
		raw, _ := json.Marshal(cs)
		if n := len([]rune(coretest.Text("", cs))); n > 4000 {
			t.Errorf("%d characters:\n%s", n, coretest.Text("", cs))
		}
		// Each option and emoji counts here too, so this is on the safe side.
		if n := strings.Count(string(raw), `"type":`); n > 40 {
			t.Errorf("%d components", n)
		}
	}
	for n := 1; n <= Nights; n++ {
		fx.m.guard = guard.New() // its hours aren't the test's
		team, fair := len(fx.r.posts[channelOf(0)]), len(fx.r.posts[fairCh])
		for at := s.opensAt(n).Add(time.Minute); at.Before(s.opensAt(n + 1)); at = at.Add(5 * time.Minute) {
			fx.clock = at
			fx.keep()
			if _, _, ringing := s.bells(n, at); ringing {
				now, err := fx.m.loadTonight(ctx, s, n, 0)
				if err != nil {
					t.Fatal(err)
				}
				check([]discord.LayoutComponent{fx.m.tonightCard(s, now)})
			}
			if at.Equal(s.opensAt(n).Add(time.Minute)) {
				// The fullest a card gets: five wrong guesses, nothing done.
				for i := range wordGuesses - 1 {
					if _, err := fx.db.Exec(ctx, `insert into fair_word (guild_id, night, stall, n, user_id, guess) values ($1, $2, 0, $3, $4, 'zzzzz')`,
						int64(guildID), n, i+1, int64(175928847299117063)); err != nil {
						t.Fatal(err)
					}
				}
				now, err := fx.m.loadTonight(ctx, s, n, 0)
				if err != nil {
					t.Fatal(err)
				}
				card := []discord.LayoutComponent{fx.m.tonightCard(s, now)}
				check(card)
				if got := coretest.Text("", card); len([]rune(got)) > long {
					long, fullest = len([]rune(got)), got
					if dir := os.Getenv("SKUA_SHOW"); dir != "" {
						raw, _ := json.Marshal(card)
						if err := os.WriteFile(filepath.Join(dir, "tonight.json"), raw, 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		}
		if got := len(fx.r.posts[channelOf(0)]) - team; got > 2 {
			t.Errorf("night %d: %d messages to a team that did nothing:\n%s", n, got, text(fx.r.posts[channelOf(0)][team:]))
		}
		t.Logf("night %d: %d in the fair channel", n, len(fx.r.posts[fairCh])-fair)
		if got := len(fx.r.posts[fairCh]) - fair; got > 16 {
			t.Errorf("night %d: %d messages in the fair channel", n, got)
		}
		// Of its games only the last to finish is still up.
		up := 0
		for k := range carolsANight {
			up += fx.kept(t, carolKey(n, k))
		}
		for k := range popupsANight {
			up += fx.kept(t, popupKey(n, k))
		}
		for k := range bellAt {
			up += fx.kept(t, bellKey(n, k))
		}
		if up != 1 {
			t.Errorf("night %d: %d finished games still up", n, up)
		}
	}
	for _, ps := range fx.r.posts {
		for _, p := range ps {
			check(p.Components)
		}
	}
	for _, u := range fx.r.edited {
		if u.Components != nil {
			check(*u.Components)
		}
	}
	t.Log("the longest card is", long)
	if os.Getenv("SKUA_SHOW") != "" {
		t.Log(fullest)
	}
}

// kept is 1 when the card saved as key is still in its channel.
func (fx *fixture) kept(t *testing.T, key string) int {
	t.Helper()
	_, msg, err := loadPost(context.Background(), fx.db, guildID, key)
	if err != nil {
		t.Fatal(err)
	}
	if msg == 0 || fx.r.deleted[msg] {
		return 0
	}
	return 1
}

// A finished game's card stays an hour at least, and until another has
// finished. One that's still on is never taken down.
func TestClearGames(t *testing.T) {
	fx := newFixture(t)
	fx.dealt(t)
	s := fx.m.server(guildID)
	bell := opening.Add(bellAt[0])
	for at := opening.Add(time.Minute); !at.After(bell.Add(bellLong)); at = at.Add(5 * time.Minute) {
		fx.clock = at
		fx.keep()
	}
	fx.clock = bell.Add(bellLong)
	fx.keep()
	if fx.kept(t, bellKey(1, 0)) != 1 || fx.kept(t, carolKey(1, 0)) != 1 {
		t.Fatal("a card went as its game finished, or one that's on did")
	}
	// By the second question the first is the last game to have finished.
	for on := s.carolAt(1, 1); fx.clock.Before(on.Add(5 * time.Minute)); {
		fx.later(5 * time.Minute)
	}
	if fx.kept(t, bellKey(1, 0)) != 0 || fx.kept(t, popupKey(1, 0)) != 0 {
		t.Fatal("an old game's card is still up")
	}
	if fx.kept(t, carolKey(1, 0)) != 1 {
		t.Fatal("the last game to finish was taken down")
	}
	if fx.kept(t, carolKey(1, 1)) != 1 {
		t.Fatal("the question that's on was taken down")
	}
	if fx.m.server(guildID).ladder == 0 || fx.r.deleted[fx.m.server(guildID).ladder] {
		t.Fatal("the fair card went too")
	}
}

// The stall's pictures are drawn for real and small enough to send.
func TestStallScreens(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	for i := range Stalls {
		pic, err := StallScreen(i, 1+i, i)
		if err != nil || len(pic) > 3<<20 {
			t.Fatal(i, len(pic), err)
		}
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("stall%d.webp", i)), pic, 0o600); err != nil {
				t.Fatal(err)
			}
			png, err := stallFrames(i, 1+i, i)[3].PNG(prankScale)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("stall%d.png", i)), png, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A team's card counts down to the bells and takes answers as they ring,
// all where it is: they never put up another.
func TestTonightBells(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 2, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, fmt.Sprintf("**the bells** ring <t:%d:R>", opening.Add(bellAt[0]).Unix())) {
		t.Fatal("the card doesn't say when they ring:", got)
	}
	key := func() snowflake.ID {
		_, msg, err := loadPost(context.Background(), fx.db, guildID, tonightKey(1, 0))
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	was, before := key(), len(fx.r.posts[channelOf(0)])
	fx.clock = opening.Add(bellAt[0] + time.Second)
	fx.keep()
	fx.keep()
	if key() != was || len(fx.r.posts[channelOf(0)]) != before {
		t.Fatal("the bells put up another card")
	}
	_, flock, _ := loadPost(context.Background(), fx.db, guildID, bellKey(1, 0))
	got := fx.tonight(t, 1, 0)
	if !strings.Contains(got, "the bells are ringing") || !strings.Contains(got, fmt.Sprintf("/%d ", flock)) || !strings.Contains(got, "nobody has answered") {
		t.Fatal(got)
	}
	raw, _ := json.Marshal(fx.r.edited[was].Components)
	if !strings.Contains(string(raw), `"fair:bell:1:0"`) {
		t.Fatal("no button to answer with:", string(raw))
	}
	s := fx.m.server(guildID)
	if _, err := fx.db.Exec(context.Background(), `insert into fair_bell (guild_id, night, round, user_id, stall, answer) values ($1, 1, 0, 10, 0, $2)`, int64(guildID), fx.m.flightOf(s, 1, 0).n); err != nil {
		t.Fatal(err)
	}
	fx.m.touch(guildID, 1, 0)
	fx.later(tonightEvery)
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "1 of you has answered") {
		t.Fatal(got)
	}
	fx.clock = opening.Add(bellAt[0] + bellLong + time.Second)
	fx.keep()
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, fmt.Sprintf("ring <t:%d:R>", opening.Add(bellAt[1]).Unix())) || strings.Contains(got, "ringing") {
		t.Fatal(got)
	}
	fx.clock = opening.Add(bellAt[1] + bellLong + time.Second)
	fx.keep()
	if got := fx.tonight(t, 1, 0); strings.Contains(got, "the bells") {
		t.Fatal(got)
	}
}
