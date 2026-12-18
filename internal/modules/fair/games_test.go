package fair

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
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
	"github.com/6586x57890143/skua/internal/pixel"
)

func throw(from, to int) order { return order{user: snowflake.ID(10 + from), stall: from, kind: orderThrow, target: to} }
func gift(from, to int) order  { return order{user: snowflake.ID(10 + from), stall: from, kind: orderGift, target: to} }
func wall(at int) order        { return order{user: snowflake.ID(10 + at), stall: at, kind: orderWall, target: -1} }

// The snow's rules: a throw hits unless walled, harder at a stall that
// gave; gifts both ways are worth twice; the truce names a thrower and
// doubles gifts; a stall's night stays between the least and the most.
func TestSnowLands(t *testing.T) {
	l := land(3, []order{throw(0, 1), wall(2), throw(0, 2), gift(3, 4), gift(4, 3), gift(5, 6), throw(7, 5)})
	want := [Stalls]int{0: hitGain, 1: -hitLoss, 3: giftBoth, 4: giftBoth, 5: -hitGifter, 6: giftOne, 7: hitGain}
	if l.lights != want {
		t.Fatalf("%v, want %v", l.lights, want)
	}
	if len(l.throws) != 3 || len(l.named) != 0 || !strings.Contains(strings.Join(l.lines[2], ""), "walled off") {
		t.Fatalf("%+v", l)
	}
	l = land(truce, []order{throw(0, 1), gift(2, 3)})
	if l.lights[0] != truceGain || l.lights[3] != 2*giftOne || len(l.named) != 1 || !strings.Contains(l.lines[0][0], "<@10> threw") {
		t.Fatalf("%+v", l)
	}
	var many []order
	for range 12 {
		many = append(many, throw(0, 1), gift(2, 3), gift(3, 2))
	}
	l = land(6, many)
	if l.lights[1] != snowLeast || l.lights[2] != snowMost || l.lights[0] != snowMost {
		t.Fatalf("%v", l.lights)
	}
	for n, want := range map[int]bool{2: false, 3: true, 4: true, 5: false, 10: true, 11: false} {
		if hasSnow(n) != want {
			t.Fatal(n)
		}
	}
}

func TestSnowOrders(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 1, 5, roleOf(1))
	fx.dealt(t)
	fx.clock = opening.Add(time.Minute)
	fx.keep()
	if _, err := fx.act(t, 10, "fair:orders"); err == nil || !strings.Contains(err.Error(), "third night") {
		t.Fatal(err)
	}
	fx.clock = opening.Add(2*24*time.Hour + time.Minute) // night 3
	fx.keep()
	if !strings.Contains(fmt.Sprint(fx.r.posts[channelOf(0)]), "fair:orders") {
		t.Fatal("no snow button on night 3's case")
	}
	said, err := fx.act(t, 10, "fair:orders")
	if err != nil || !strings.Contains(said, "6 orders left") {
		t.Fatal(said, err)
	}
	order := func(user snowflake.ID, v string) (string, error) { return fx.act(t, user, "fair:order:3", v) }
	if said, err := order(10, "throw.1"); err != nil || !strings.Contains(said, "threw a snowball at the gingerbread") {
		t.Fatal(said, err)
	}
	if _, err := order(10, "wall"); err != nil {
		t.Fatal(err)
	}
	if _, err := order(10, "gift.1"); err == nil || !strings.Contains(err.Error(), "given your two") {
		t.Fatal("a third order from one member", err)
	}
	if said, _ := fx.act(t, 10, "fair:orders"); !strings.Contains(said, "you've given your two") || strings.Contains(said, "fair:order:") {
		t.Fatal(said)
	}
	for _, bad := range []string{"throw.0", "throw.9", "gift", "wall.2", "dance.1"} {
		if _, err := order(11, bad); err == nil {
			t.Fatal("took", bad)
		}
	}
	for _, v := range []string{"throw.1", "throw.1", "throw.1", "throw.1"} {
		if _, err := order(11, v); err != nil && !strings.Contains(err.Error(), "out of orders") {
			t.Fatal(err)
		}
	}
	// 11 had two; the limit lifts in the last hours, and the stall's six
	// still hold.
	fx.clock = fx.m.server(guildID).closesAt(3).Add(-time.Hour)
	for range 2 {
		if _, err := order(11, "throw.1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := order(12, "throw.1"); err == nil || !strings.Contains(err.Error(), "out of orders") {
		t.Fatal("a seventh order", err)
	}
	if _, err := order(20, "wall"); err != nil {
		t.Fatal(err)
	}
	fx.clock = fx.m.server(guildID).closesAt(3).Add(time.Minute)
	fx.keep()
	got := text(fx.r.posts[fairCh])
	if !strings.Contains(got, "night 3: the snow") || !strings.Contains(got, "walled off a snowball from the candy canes") {
		t.Fatal(got)
	}
	sum, _ := totals(context.Background(), fx.db, guildID)
	// 5 throws at the gingerbread, one walled: 4 hit.
	if sum[1] != -12 || sum[0] < 4*hitGain {
		t.Fatal(sum)
	}
}

func TestBells(t *testing.T) {
	if middle([]int{5, 1, 9}) != 5 || middle([]int{4, 1, 9, 7}) != 4 || middle([]int{3}) != 3 {
		t.Fatal("middle")
	}
	places, said := bellPlaces(10, map[int][]int{0: {10}, 1: {8, 12, 30}, 2: {9}, 3: {11}, 4: {40}})
	if places != [Stalls]int{1, 4, 2, 2, 5} || said[1] != 12 {
		t.Fatal(places, said)
	}
	f := newFlight(rand.New(rand.NewPCG(1, 1)))
	if f.n < 9 || f.n > 24 || len(f.geese) != f.n {
		t.Fatal(f.n)
	}

	fx := newFixture(t)
	fx.people(10, 2, 5, roleOf(0))
	fx.people(20, 1, 5, roleOf(1))
	fx.dealt(t)
	s := fx.m.server(guildID)
	start := s.opensAt(2).Add(bellAt[1])
	fx.clock = start.Add(time.Minute)
	fx.keep()
	if !strings.Contains(fmt.Sprint(fx.r.posts[fairCh]), "fair:bell:2:1") {
		t.Fatal("the bells didn't ring")
	}
	n := fx.m.flightOf(s, 2, 1).n
	for user, said := range map[snowflake.ID]int{10: n, 11: n + 9, 20: n + 2} {
		if got, err := fx.answer(t, user, "fair:bell:2:1", strconv.Itoa(said)); err != nil || !strings.Contains(got, "✓") {
			t.Fatal(got, err)
		}
	}
	if _, err := fx.answer(t, 10, "fair:bell:2:1", "lots"); err == nil {
		t.Fatal("took a word")
	}
	if _, err := fx.answer(t, 99, "fair:bell:2:1", "3"); err == nil {
		t.Fatal("a member without a stall answered")
	}
	if _, err := fx.act(t, 10, "fair:bell:2:1"); err != nil {
		t.Fatal(err)
	}
	fx.clock = start.Add(bellLong + time.Second)
	if _, err := fx.answer(t, 10, "fair:bell:2:1", "3"); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatal("answered late", err)
	}
	fx.keep()
	got := text(fx.r.posts[fairCh])
	if !strings.Contains(got, fmt.Sprintf("**%d geese**", n)) || !strings.Contains(got, "1st **candy canes** said") {
		t.Fatal(got)
	}
	sum, _ := totals(context.Background(), fx.db, guildID)
	if sum[0] < bellLights[0] || sum[1] < bellLights[1] {
		t.Fatal(sum)
	}
}

// answer is user sending the bells' form with count.
func (fx *fixture) answer(t *testing.T, user snowflake.ID, custom, count string) (string, error) {
	t.Helper()
	e, sent := coretest.Modal(t, custom, map[string]string{"count": count}, func(p map[string]any) {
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
	return text(*sent), err
}

// The snow and the bells are moving pictures in the size a screen may be;
// SKUA_SHOW=dir writes them out.
func TestGameScreens(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	l := land(6, []order{throw(0, 1), throw(2, 8), wall(8), throw(6, 3), gift(4, 5)})
	snowPic, err := SnowScreen(l, "night 6")
	if err != nil {
		t.Fatal(err)
	}
	bellPic, err := newFlight(rand.New(rand.NewPCG(4, 4))).BellScreen("night 6")
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"snow": snowPic, "bells": bellPic} {
		if string(b[:4]) != "RIFF" || len(b) > 4<<20 {
			t.Errorf("%s: %d bytes", name, len(b))
		}
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			if err := os.WriteFile(dir+"/"+name+".webp", b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if dir := os.Getenv("SKUA_SHOW"); dir != "" {
		for name, c := range map[string]*pixel.Canvas{"snow": snowFrames(l, "night 6")[5], "bells": newFlight(rand.New(rand.NewPCG(4, 4))).frames("night 6")[5]} {
			p, err := c.PNG(screenScale)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir+"/"+name+".png", p, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
