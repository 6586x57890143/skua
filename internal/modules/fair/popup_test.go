package fair

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core/coretest"
)

func TestPopupTimes(t *testing.T) {
	if popupNeed(0) != 8 || popupNeed(10) != popupFewest || popupNeed(100) != 15 || popupNeed(1000) != popupMost {
		t.Fatal(popupNeed(0), popupNeed(10), popupNeed(100), popupNeed(1000))
	}
	for k := range 50 {
		s := server{secret: fmt.Appendf(nil, "pop %d", k), opens: opening}
		for night := 1; night <= Nights; night++ {
			for i, w := range popupWindows {
				at := s.popupAt(night, i).Sub(s.opensAt(night))
				if at < w[0] || at+popupLong > w[1] {
					t.Fatal("a pop-up outside its window", night, i, at)
				}
			}
		}
	}
}

// A pop-up fills from enough people on enough teams and pays each team
// that came once; one that doesn't fill pays nobody.
func TestPopups(t *testing.T) {
	fx := newFixture(t)
	for i := range 5 {
		fx.people(100+10*i, 2, 5, roleOf(i))
	}
	fx.dealt(t)
	s := fx.m.server(guildID)
	fx.clock = s.popupAt(1, 0)
	fx.keep()
	if !strings.Contains(text(fx.r.posts[fairCh]), s.popupOf(1, 0).title) {
		t.Fatal("no pop-up in the fair channel")
	}
	custom := "fair:popup:1:0"
	join := func(u int) (string, error) { return fx.act(t, snowflake.ID(u), custom) }
	// Eight people from three teams: not yet.
	for _, u := range []int{100, 101, 110, 111, 120, 121} {
		if _, err := join(u); err != nil {
			t.Fatal(u, err)
		}
	}
	if _, err := join(100); err != nil {
		t.Fatal("joining twice failed", err)
	}
	if got := fx.lights(t, kindPopup, 0); got != 0 {
		t.Fatal("paid before it filled", got)
	}
	if _, err := join(130); err != nil {
		t.Fatal(err)
	}
	if _, err := join(131); err != nil {
		t.Fatal(err)
	}
	for st := range 4 {
		if got := fx.lights(t, kindPopup, st); got != popupLights {
			t.Fatal("team", st, "got", got)
		}
	}
	if got := fx.lights(t, kindPopup, 4); got != 0 {
		t.Fatal("a team that didn't come got", got)
	}
	if _, err := join(140); err == nil || !strings.Contains(err.Error(), "already came") {
		t.Fatal("joined a full one", err)
	}
	// The second one: two people, and it runs out.
	fx.clock = s.popupAt(1, 1)
	fx.keep()
	if _, err := fx.act(t, 100, "fair:popup:1:1"); err != nil {
		t.Fatal(err)
	}
	fx.later(popupLong)
	if _, err := fx.act(t, 101, "fair:popup:1:1"); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatal("joined after the end", err)
	}
	_, msg, err := loadPost(context.Background(), fx.db, guildID, popupKey(1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if got := coretest.Text("", *fx.r.edited[msg].Components); !strings.Contains(got, "nobody wins this one") {
		t.Fatal(got)
	}
	if got := fx.lights(t, kindPopup, 0); got != popupLights {
		t.Fatal("the failed one paid", got)
	}
}
