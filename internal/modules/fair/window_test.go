package fair

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/pixel"
)

// A stall's vote is the window most of its members chose, the one shown
// first among equals, and never one that isn't up.
func TestBallots(t *testing.T) {
	up := []window{{stall: 4}, {stall: 1}, {stall: 7}}
	got := ballots(up, map[snowflake.ID][2]int{
		1: {0, 7}, 2: {0, 7}, 3: {0, 1}, // most
		4: {2, 7}, 5: {2, 1}, // a tie: window 2 before window 3
		6: {3, 5}, // not up
	})
	if got[0] != 7 || got[2] != 1 || got[3] != -1 || got[5] != -1 {
		t.Fatal(got)
	}
	if th := theme([]byte("x")); !slices.Contains(themes, th) || present([]byte("x"), 1) == "" {
		t.Fatal(th)
	}
}

// Christmas night: presents, the windows a moderator passes, the vote
// and its results, and the night's pay.
func TestChristmas(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 3, 5, roleOf(1))
	fx.people(30, 2, 5, roleOf(2))
	fx.dealt(t)
	fx.m.Screen = blocks("rude")
	ctx := context.Background()
	s := fx.m.server(guildID)
	var paid []Share
	fx.m.Pay = func(_ context.Context, _ snowflake.ID, _ int64, night, left int, sh []Share) ([]Paid, bool, error) {
		if night == christmas {
			paid = sh
			if left != Nights-christmas+1 {
				t.Error("christmas isn't counted among the nights paid", left)
			}
		}
		return nil, false, nil
	}
	if _, err := fx.act(t, 10, "fair:present"); err == nil || !strings.Contains(err.Error(), "christmas night") {
		t.Fatal("a present early", err)
	}

	fx.clock = s.opensAt(christmas).Add(time.Minute)
	fx.keep()
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "christmas night") || !strings.Contains(got, theme(s.secret)) {
		t.Fatal(got)
	}
	if said, err := fx.act(t, 10, "fair:present"); err != nil || !strings.Contains(said, "you open it and find "+present(s.secret, 10)) {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 10, "fair:dress"); err != nil {
		t.Fatal(err)
	}
	// In order, a moment apart: the moderators read the oldest first.
	for _, d := range []struct {
		u snowflake.ID
		w string
	}{{10, "a lantern in the snow"}, {20, "the gate, and who waits there"}, {30, "a goose, darn it"}} {
		if said, err := fx.form(t, d.u, "fair:dress", map[string]string{"window": d.w}); err != nil || !strings.Contains(said, "✓ it's saved") {
			t.Fatal(d.u, said, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := fx.form(t, 21, "fair:dress", map[string]string{"window": "something rude"}); err == nil {
		t.Fatal("put a blocked window up")
	}
	if got := text(fx.r.posts[channelOf(2)]); !strings.Contains(got, "a goose, dang it") {
		t.Fatal("the stall wasn't shown its window", got)
	}

	// The moderators read them, oldest first.
	if _, err := fx.act(t, 10, "fair:winq"); err == nil {
		t.Fatal("a member read the windows")
	}
	if said, err := fx.asAdmin(t, 99, "fair:winq"); err != nil || !strings.Contains(said, "the **candy canes** window, 3 waiting") {
		t.Fatal(said, err)
	}
	judgeAs := func(stall int, verb string) string {
		w, _, err := windowOf(ctx, fx.db, guildID, stall)
		if err != nil {
			t.Fatal(err)
		}
		said, err := fx.asAdmin(t, 99, fmt.Sprintf("fair:%s:%d:%d", verb, stall, w.at.UnixMilli()))
		if err != nil {
			t.Fatal(err)
		}
		return said
	}
	if said := judgeAs(0, "winok"); strings.Contains(said, "candy canes") {
		t.Fatal("showed a passed window again", said)
	}
	judgeAs(1, "winok")
	if said := judgeAs(2, "winno"); !strings.Contains(said, "there are none waiting") {
		t.Fatal(said)
	}
	if got := text(fx.r.posts[channelOf(2)]); !strings.Contains(got, "rejected your team's window") {
		t.Fatal(got)
	}
	if _, err := fx.form(t, 11, "fair:dress", map[string]string{"window": "again"}); err == nil || !strings.Contains(err.Error(), "already approved") {
		t.Fatal("changed a passed window", err)
	}
	if _, err := fx.act(t, 10, "fair:winok:0:1"); err == nil {
		t.Fatal("a member passed a window")
	}

	// The vote.
	if _, err := fx.act(t, 10, "fair:vote", "1"); err == nil || !strings.Contains(err.Error(), "aren't up") {
		t.Fatal("voted early", err)
	}
	fx.clock = s.showing().Add(time.Minute)
	fx.keep()
	got := text(fx.r.posts[fairCh])
	if !strings.Contains(got, "**window 1**") || !strings.Contains(got, "**window 2**") || strings.Contains(got, "**window 3**") || strings.Contains(got, "a goose") {
		t.Fatal(got)
	}
	if _, err := fx.act(t, 10, "fair:dress"); err == nil {
		t.Fatal("dressed after the windows closed")
	}
	if _, err := fx.asAdmin(t, 99, "fair:winq"); err == nil || !strings.Contains(err.Error(), "already up") {
		t.Fatal("read windows after they went up", err)
	}
	ws, _ := loadWindows(ctx, fx.db, guildID)
	up := gallery(s.secret, ws)
	of := func(stall int) string {
		return strconv.Itoa(slices.IndexFunc(up, func(w window) bool { return w.stall == stall }) + 1)
	}
	if _, err := fx.act(t, 10, "fair:vote", of(0)); err == nil || !strings.Contains(err.Error(), "your own") {
		t.Fatal("voted for its own", err)
	}
	if _, err := fx.act(t, 10, "fair:vote", "9"); err == nil {
		t.Fatal("voted for a window not up")
	}
	for u, stall := range map[snowflake.ID]int{10: 1, 11: 1, 20: 0, 21: 0, 30: 1, 31: 0} {
		if said, err := fx.act(t, u, "fair:vote", of(stall)); err != nil || !strings.Contains(said, "✓ you voted") {
			t.Fatal(u, said, err)
		}
	}
	// 31 changes their mind, so the snowflakes' vote is a tie the first
	// window shown wins.
	if _, err := fx.act(t, 31, "fair:vote", of(1)); err != nil {
		t.Fatal(err)
	}
	before, _ := totals(ctx, fx.db, guildID)
	fx.clock = s.closesAt(christmas).Add(time.Minute)
	fx.keep()
	got = text(fx.r.posts[fairCh])
	if !strings.Contains(got, "was by the **gingerbread**: 2 team votes, 30 lights") || !strings.Contains(got, "was by the **candy canes**: 1 team vote, 20 lights") {
		t.Fatal(got)
	}
	after, _ := totals(ctx, fx.db, guildID)
	if after[1]-before[1] != 30 || after[0]-before[0] != 20 {
		t.Fatal(before, after)
	}
	fx.clock = s.paysAt(christmas).Add(time.Minute)
	fx.keep()
	if len(paid) == 0 {
		t.Fatal("christmas paid nobody")
	}
	for _, sh := range paid {
		if sh.User == 31 && sh.Weight == 0 || sh.User == 12 {
			t.Fatal("paid", sh)
		}
	}
}

// The window, the presents, the parcel and the carols are what a message
// carries a message carries; SKUA_SHOW=dir
// writes them out to look at.
func TestPaintedScreens(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	shots := map[string]func() ([]byte, error){
		"window_short": func() ([]byte, error) { return WindowScreen("a lantern in the snow") },
		"window_long": func() ([]byte, error) {
			return WindowScreen(strings.Repeat("the gate, and who waits there in the cold ", 8)[:windowLong])
		},
		"window_wide": func() ([]byte, error) { return WindowScreen(strings.Repeat("WWMM ", windowLong/5)) },
		"lock":        func() ([]byte, error) { return LockScreen(map[int]int{1: 3071, 5: 1848}) },
		"lineup":      LineupScreen,
		"carol":       func() ([]byte, error) { return CarolScreen(carolBank[37].q, "night 10") },
		"carol_short": func() ([]byte, error) { return CarolScreen(carolBank[0].q, "night 1") },
	}
	for n := range presents {
		shots[fmt.Sprint("present_", n)] = func() ([]byte, error) { return PresentScreen(n) }
	}
	for name, shot := range shots {
		pic, err := shot()
		if err != nil || len(pic) == 0 || len(pic) > 4<<20 {
			t.Fatal(name, len(pic), err)
		}
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, name+".jpg"), pic, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
