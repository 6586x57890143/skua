package fair

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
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
	"github.com/6586x57890143/skua/internal/pixel"
)

// A stall that solved every case knows the whole lock, one that solved
// none knows nothing, and the places each knows are its own.
func TestLockTold(t *testing.T) {
	secret := []byte("lock")
	combo := combination(secret)
	all := told(secret, 0, caseNights())
	if len(all) != Stalls {
		t.Fatal("solving them all told", len(all))
	}
	for p, e := range all {
		if combo[p] != e {
			t.Fatal("told the wrong emblem")
		}
	}
	if len(told(secret, 0, nil)) != 0 || len(told(secret, 3, []int{1, 2})) != 2 {
		t.Fatal("told too much")
	}
	if a, b := told(secret, 0, []int{1}), told(secret, 1, []int{1}); len(a) == 1 && len(b) == 1 && slices.Equal(keys(a), keys(b)) && keys(a)[0] == keys(b)[0] {
		// Two stalls may be told the same place, but not all of them.
		same := 0
		for st := range Stalls {
			if slices.Equal(keys(told(secret, st, []int{1})), keys(a)) {
				same++
			}
		}
		if same == Stalls {
			t.Fatal("every stall was told the same place")
		}
	}
	p, ok := parseLock(lockPicks{0, 1, 2, 3, 4, 5, 6, 7, 8}.String())
	if !ok || !p.whole() || p[8] != 8 {
		t.Fatal(p, ok)
	}
	for _, bad := range []string{"1.2", "0.1.2.3.4.5.6.7.9", "a.1.2.3.4.5.6.7.8"} {
		if _, ok := parseLock(bad); ok {
			t.Fatal("parsed", bad)
		}
	}
	at, long, worth := rounds(finale)
	if len(at) != midnights || at[0] != 6*time.Hour || long != 10*time.Minute || worth[0] != 20 {
		t.Fatal(at, long, worth)
	}
}

func keys(m map[int]int) []int {
	var out []int
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// formAdmin is an admin sending a form.
func (fx *fixture) formAdmin(t *testing.T, user snowflake.ID, custom string, fields map[string]string) (string, error) {
	t.Helper()
	e, sent := coretest.Modal(t, custom, fields, func(p map[string]any) {
		admin(p)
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

// New year's: the tenth stall, the midnights, the codes and the end.
func TestNewYear(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 3, 5, roleOf(1))
	fx.dealt(t)
	ctx := context.Background()
	s := fx.m.server(guildID)
	var shares []Share
	fx.m.Match = func(_ context.Context, _ snowflake.ID, edition int64, sh []Share) ([]Paid, bool, error) {
		if edition != s.edition() {
			t.Error("matched another fair")
		}
		if shares != nil {
			return nil, true, nil
		}
		shares = sh
		return []Paid{{sh[0].User, 9}}, false, nil
	}
	// The candy canes solved every case and played five nights; the
	// gingerbread solved none.
	for _, n := range caseNights() {
		fid, err := fileAnswer(ctx, fx.db, guildID, n, 0, 10, picks{0, 0, 0, 0})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := signFiling(ctx, fx.db, fid, 11, 1, 4); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	for n := 1; n <= 5; n++ {
		for _, u := range []snowflake.ID{10, 11} {
			_ = addDeed(ctx, fx.db, guildID, n, 0, u, deedClue, 0)
			_ = addDeed(ctx, fx.db, guildID, n, 0, u, deedFile, 0)
		}
	}
	_ = addDeed(ctx, fx.db, guildID, 1, 1, 20, deedClue, 0)
	_ = addDeed(ctx, fx.db, guildID, 1, 1, 20, deedSign, 0)
	for st, n := range map[int]int{0: 100, 1: 40} {
		if _, err := award(ctx, fx.db, guildID, light{night: 2, stall: st, kind: kindAward, lights: n, key: "test:" + strconv.Itoa(st)}, 1<<30); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := fx.act(t, 10, "fair:lock"); err == nil || !strings.Contains(err.Error(), "last night closes") {
		t.Fatal("the lock before it opened", err)
	}
	fx.clock = s.lockOpens().Add(time.Minute)
	fx.keep()
	if got := text(fx.r.posts[channelOf(0)]); !strings.Contains(got, "you solved 9 of 9") || !strings.Contains(got, "**9th** the") {
		t.Fatal(got)
	}
	if got := text(fx.r.posts[channelOf(1)]); !strings.Contains(got, "you solved 0 of 9") {
		t.Fatal(got)
	}
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "the tenth stall") {
		t.Fatal(got)
	}
	if said, err := fx.act(t, 10, "fair:lock"); err != nil || !strings.Contains(said, "pick the emblem") {
		t.Fatal(said, err)
	}
	blank := lockPicks{-1, -1, -1, -1, -1, -1, -1, -1, -1}
	if said, err := fx.act(t, 10, "fair:lockpick:0:"+blank.String(), "3"); err != nil || !strings.Contains(said, "pick the emblem") {
		t.Fatal(said, err)
	}
	for _, bad := range [][]string{{"fair:lockpick:9:" + blank.String(), "3"}, {"fair:lockpick:0:" + blank.String(), "9"}, {"fair:lockgo:" + blank.String()}} {
		if _, err := fx.act(t, 10, bad[0], bad[1:]...); err == nil {
			t.Fatal("took", bad)
		}
	}
	var right, wrong lockPicks
	copy(right[:], combination(s.secret))
	wrong = right
	wrong[0], wrong[1] = wrong[1], wrong[0]
	before, _ := totals(ctx, fx.db, guildID)
	if said, err := fx.act(t, 20, "fair:lockgo:"+wrong.String()); err != nil || !strings.Contains(said, fmt.Sprintf("it has %d wrong tries left", lockTries-1)) {
		t.Fatal(said, err)
	}
	if said, err := fx.act(t, 10, "fair:lockgo:"+right.String()); err != nil || !strings.Contains(said, "✓ it opens") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 11, "fair:lockgo:"+right.String()); err == nil || !strings.Contains(err.Error(), "opened it already") {
		t.Fatal("opened twice", err)
	}
	after, _ := totals(ctx, fx.db, guildID)
	if after[1] != before[1]-lockCost || after[0] != before[0]+lockLights[0] {
		t.Fatal(before, after)
	}
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "the **candy canes** opened the tenth stall, 1st in: 50 lights") {
		t.Fatal(got)
	}
	if said, err := fx.act(t, 20, "fair:notes"); err != nil || !strings.Contains(said, "notes left") {
		t.Fatal("no envoy after the last night", said, err)
	}

	// A midnight.
	start := s.opensAt(finale).Add(6 * time.Hour)
	fx.clock = start.Add(time.Minute)
	fx.keep()
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "midnight, 1 of 7") || !strings.Contains(got, "fireworks") {
		t.Fatal(got)
	}
	n := fx.m.flightOf(s, finale, 0).n
	if said, err := fx.answer(t, 20, "fair:bell:11:0", strconv.Itoa(n)); err != nil || !strings.Contains(said, "✓") {
		t.Fatal(said, err)
	}
	fx.clock = start.Add(11 * time.Minute)
	fx.keep()
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "fireworks** burst over the spire") || !strings.Contains(got, "20 lights") {
		t.Fatal(got)
	}

	// The codes.
	if _, err := fx.form(t, 10, "fair:codes", map[string]string{"codes": "x"}); err == nil {
		t.Fatal("a member loaded codes")
	}
	if said, err := fx.formAdmin(t, 99, "fair:codes", map[string]string{"codes": "AAAA-1\nBBBB-2\n\nAAAA-1\n"}); err != nil || !strings.Contains(said, "2 codes added, 2 in all") {
		t.Fatal(said, err)
	}
	if _, err := fx.asAdmin(t, 99, "fair:codes"); err != nil {
		t.Fatal(err)
	}

	// The end. A draw that failed partway gave 10 a code already.
	if _, err := fx.act(t, 10, "fair:lock"); err != nil {
		t.Fatal(err)
	}
	free, _ := freeCodes(ctx, fx.db, guildID)
	if err := giveCode(ctx, fx.db, free[0], 10); err != nil {
		t.Fatal(err)
	}
	// The morning's post fails: nothing after it goes ahead.
	fx.r.failPost = answer(http.StatusBadRequest)
	fx.clock = s.ends().Add(time.Minute)
	fx.keep()
	if shares != nil || len(fx.m.server(guildID).won) != 0 {
		t.Fatal("went on past a morning that wasn't said")
	}
	fx.r.failPost = nil
	fx.later(retryEvery)
	fx.later(tick)
	got := text(fx.r.posts[fairCh])
	if !strings.Contains(got, "new year's morning") || !strings.Contains(got, hex.EncodeToString(s.secret)) || !strings.Contains(got, "the **candy canes** won it") {
		t.Fatal(got)
	}
	if !strings.Contains(text(fx.r.posts[callsCh]), "won the midwinter fair") {
		t.Fatal("the server wasn't told")
	}
	if len(shares) == 0 || shares[0].User != 10 && shares[0].User != 11 || shares[0].Weight != int64(Stalls*5) {
		t.Fatal("the match", shares)
	}
	if !strings.Contains(got, "**9 pp** to 1 member") {
		t.Fatal(got)
	}
	var livery snowflake.ID
	for _, r := range fx.r.roles {
		if r.Name == liveryName {
			livery = r.ID
		}
	}
	for u, want := range map[snowflake.ID]bool{10: true, 11: true, 12: true, 20: false} {
		if slices.Contains(fx.r.members[u].RoleIDs, livery) != want || livery == 0 {
			t.Fatal("the livery on", u)
		}
	}
	if !strings.Contains(got, "2 prize codes were drawn among the **candy canes**") {
		t.Fatal(got)
	}
	for _, u := range []snowflake.ID{10, 11} {
		if codes, _ := codesOf(ctx, fx.db, guildID, u); len(codes) != 1 {
			t.Fatal(u, "holds", codes)
		}
	}
	for u, want := range map[snowflake.ID]string{10: "one of the prize codes is yours", 11: "one of the prize codes is yours", 12: "none of them", 20: "none of them"} {
		if said, err := fx.act(t, u, "fair:prize"); err != nil || !strings.Contains(said, want) {
			t.Fatal(u, said, err)
		}
	}
	if _, err := fx.act(t, 10, "fair:lock"); err == nil || !strings.Contains(err.Error(), "shut") {
		t.Fatal("the lock after the fair", err)
	}
	// Nothing goes up twice, and a restart remembers who won.
	posts := len(fx.r.posts[fairCh])
	fx.later(time.Minute)
	m2, err := New(ctx, fx.m.log, fx.m.guard, fx.db, fx.m.regulars)
	if err != nil {
		t.Fatal(err)
	}
	fx.wire(m2)
	fx.m.Match = func(context.Context, snowflake.ID, int64, []Share) ([]Paid, bool, error) {
		t.Error("matched again")
		return nil, true, nil
	}
	fx.keep()
	if len(fx.r.posts[fairCh]) != posts {
		t.Fatal("the end went up twice")
	}
	if said, err := fx.act(t, 10, "fair:rules"); err != nil || !strings.Contains(said, "how it works") {
		t.Fatal(said, err)
	}
	if said, err := fx.act(t, 10, "fair:mine"); err != nil || !strings.Contains(said, "the **candy canes** won the fair") {
		t.Fatal(said, err)
	}
}

// The end's pictures are in the size a message may carry; SKUA_SHOW=dir
// writes them out.
func TestFinaleScreens(t *testing.T) {
	pixel.Draft.Store(false)
	defer pixel.Draft.Store(true)
	var byNight [][Stalls]int
	var sum [Stalls]int
	for n := range Nights {
		for i := range sum {
			sum[i] += (i*7 + n*3) % 11
		}
		byNight = append(byNight, sum)
	}
	film, err := FilmScreen(byNight, sum, winners(sum))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := LockScreen(map[int]int{0: 3, 4: 1, 8: 7})
	if err != nil {
		t.Fatal(err)
	}
	f := newFlight(draw([]byte("x"), "bell", finale, 0))
	f.fireworks = true
	fire, err := f.BellScreen("new year's eve")
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"film.webp": film, "lock.jpg": lock, "fireworks.webp": fire} {
		if len(b) == 0 || len(b) > 4<<20 {
			t.Errorf("%s: %d bytes", name, len(b))
		}
		if dir := os.Getenv("SKUA_SHOW"); dir != "" {
			if err := os.WriteFile(dir+"/"+name, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if string(film[:4]) != "RIFF" {
		t.Fatal("the film isn't moving")
	}
}
