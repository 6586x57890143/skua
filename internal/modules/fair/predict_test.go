package fair

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/6586x57890143/skua/internal/core/coretest"

	"github.com/disgoorg/snowflake/v2"
)

func TestCalls(t *testing.T) {
	got := calls(map[int]map[int][]int{
		0: {qTop: {3, 3, 5}, qSolved: {2, 7, 4}},
		1: {qTop: {3, 5}},
		2: {qSolved: {1, 2}},
	})
	if got[0] != [2]int{3, 4} || got[1] != [2]int{-1, -1} || got[2] != [2]int{-1, 1} || got[3] != [2]int{-1, -1} {
		t.Fatal(got)
	}
}

func TestPredictWorth(t *testing.T) {
	for _, c := range []struct {
		call       [2]int
		tops       []int
		solved     int
		mystery    bool
		want       int
		top, near_ bool
	}{
		{[2]int{3, 4}, []int{3}, 4, true, 10, true, false},
		{[2]int{3, 5}, []int{2, 3}, 4, true, 7, true, true},
		{[2]int{1, 6}, []int{3}, 4, true, 0, false, false},
		{[2]int{-1, 4}, []int{3}, 4, false, 0, false, false},
	} {
		n, top, near := predictWorth(c.call, c.tops, c.solved, c.mystery)
		if n != c.want || top != c.top || near != c.near_ {
			t.Error(c, n, top, near)
		}
	}
}

// A team's calls are made in the first hours, settled before the pay and
// shown on its card.
func TestPredictions(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 1, 5, roleOf(1))
	fx.dealt(t)
	fx.clock = opening.Add(time.Hour)
	fx.keep()
	if !strings.Contains(text(fx.r.posts[channelOf(0)]), "night 1's predictions") {
		t.Fatal("no predictions card")
	}
	if _, err := fx.act(t, 10, "fair:predict:1:0", "0"); err == nil || !strings.Contains(err.Error(), "other than your own") {
		t.Fatal("picked its own team", err)
	}
	for _, u := range []int{10, 11} {
		if said, err := fx.act(t, snowflake.ID(u), "fair:predict:1:0", "1"); err != nil || !strings.Contains(said, "gingerbread") {
			t.Fatal(said, err)
		}
	}
	if _, err := fx.act(t, 12, "fair:predict:1:0", "2"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.act(t, 10, "fair:predict:1:1", "0"); err != nil {
		t.Fatal(err)
	}
	// Gingerbread lights the most; nobody solves a mystery.
	if _, err := award(context.Background(), fx.db, guildID, light{night: 1, stall: 1, user: 20, kind: kindWord, lights: 6, key: "test"}, 100); err != nil {
		t.Fatal(err)
	}
	fx.clock = opening.Add(predictOpen + time.Minute)
	if _, err := fx.act(t, 11, "fair:predict:1:1", "3"); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatal("picked after the close", err)
	}
	fx.clock = opening.Add(nightLong + predictSettle)
	fx.keep()
	if got := fx.lights(t, kindPredict, 0); got != 2*predictRight {
		t.Fatal("lights", got)
	}
	_, msg, err := loadPost(context.Background(), fx.db, guildID, predictKey(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got := coretest.Text("", *fx.r.edited[msg].Components); !strings.Contains(got, "your team called** gingerbread, and 0 solved") || !strings.Contains(got, "10 lights") {
		t.Fatal("the card wasn't settled:", got)
	}
}
