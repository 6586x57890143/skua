package fair

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/disgoorg/snowflake/v2"
)

// Someone who won once is drawn about one time in 170 among twenty.
func TestPickWinners(t *testing.T) {
	var who []snowflake.ID
	for u := range 20 {
		who = append(who, snowflake.ID(u+1))
	}
	won := map[snowflake.ID]int{1: 1}
	r := rand.New(rand.NewPCG(1, 2))
	again := 0
	const draws = 20000
	for range draws {
		got := pickWinners(r, who, won, 2)
		if len(got) != 2 || got[0] == got[1] {
			t.Fatal("two codes went to", got)
		}
		if got[0] == 1 {
			again++
		}
	}
	if share := float64(again) / draws; share > 0.012 || share < 0.002 {
		t.Fatal("a past winner was drawn first", share, "of the time")
	}
	if got := pickWinners(r, who[:1], won, 3); len(got) != 1 {
		t.Fatal("more winners than people", got)
	}
}

// A night's codes go to its top team's players when it's paid.
func TestNightPrizes(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 2, 5, roleOf(1))
	fx.dealt(t)
	if _, err := fx.formAdmin(t, 99, "fair:codes", map[string]string{"codes": "N1-A\nN1-B", "night": "11"}); err == nil {
		t.Fatal("took codes for night 11")
	}
	if said, err := fx.formAdmin(t, 99, "fair:codes", map[string]string{"codes": "N1-A\nN1-B\nN1-C", "night": "1"}); err != nil || !strings.Contains(said, "3 in total for night 1, drawn among its top team") {
		t.Fatal(said, err)
	}
	if said, err := fx.formAdmin(t, 99, "fair:codes", map[string]string{"codes": "NY-A"}); err != nil || !strings.Contains(said, "new year's morning") {
		t.Fatal(said, err)
	}
	for _, u := range []snowflake.ID{10, 11, 12, 20} {
		at := 0
		if u == 20 {
			at = 1
		}
		_ = addDeed(ctx, fx.db, guildID, 1, at, u, deedClue, 0)
		_ = addDeed(ctx, fx.db, guildID, 1, at, u, deedFile, 0)
	}
	if _, err := award(ctx, fx.db, guildID, light{night: 1, stall: 0, user: 10, kind: kindAward, lights: 9, key: "test"}, 100); err != nil {
		t.Fatal(err)
	}
	// 12 played and left: no code for them.
	delete(fx.r.members, 12)
	fx.later(sweepEvery)
	if pl, _ := loadPlaced(ctx, fx.db, guildID); !pl[12].gone {
		t.Fatal("12 isn't gone", pl[12])
	}
	s := fx.m.server(guildID)
	fx.clock = s.paysAt(1)
	// The card fails the first time: the codes are drawn, and it goes up
	// on the next try.
	fx.r.failPost = answer(http.StatusForbidden)
	fx.keep()
	fx.r.failPost = nil
	fx.clock = fx.clock.Add(retryEvery)
	fx.keep()
	fx.keep()
	if !strings.Contains(text(fx.r.posts[fairCh]), "2 prize codes were drawn") {
		t.Fatal("no card for the two codes drawn", text(fx.r.posts[fairCh]))
	}
	if _, err := fx.formAdmin(t, 99, "fair:codes", map[string]string{"codes": "LATE", "night": "1"}); err == nil || !strings.Contains(err.Error(), "already drawn") {
		t.Fatal("took codes for a night that was drawn", err)
	}
	if !strings.Contains(text(fx.r.posts[fairCh]), "night 1's prizes") {
		t.Fatal("no prizes card", text(fx.r.posts[fairCh]))
	}
	for u, want := range map[snowflake.ID]int{10: 1, 11: 1, 12: 0, 20: 0} {
		if got, _ := codesOf(ctx, fx.db, guildID, u); len(got) != want || want == 1 && !strings.HasPrefix(got[0], "N1-") {
			t.Fatal(u, "has", got)
		}
	}
	if free, _ := freeCodes(ctx, fx.db, guildID); len(free) != 2 {
		t.Fatal("the left over code and the new year's should wait", len(free))
	}
	if n, _ := countCodes(ctx, fx.db, guildID, 0); n != 1 {
		t.Fatal("the new year's code went", n)
	}
}
