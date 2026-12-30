package fair

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	xdraw "golang.org/x/image/draw"

	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/pixel"
)

// caseNights are the nights with a case, in order.
func caseNights() []int {
	var out []int
	for n := 1; n <= Nights; n++ {
		if hasCase(n) {
			out = append(out, n)
		}
	}
	return out
}

// The lock is a number for each of the ten nights, and one that's missing
// or wrong keeps it shut.
func TestLockTold(t *testing.T) {
	secret := []byte("lock")
	combo := combination(secret)
	if len(combo) != Nights || slices.Min(combo) < 1000 || slices.Max(combo) > 9999 {
		t.Fatal(combo)
	}
	if got := told(secret, []int{1, 5, 10}); len(got) != 3 || got[1] != combo[0] || got[5] != combo[4] || got[10] != combo[9] {
		t.Fatal(got)
	}
	text := strings.Trim(fmt.Sprint(combo), "[]")
	for _, ok := range []string{text, strings.ReplaceAll(text, " ", ",\n")} {
		if got, right := parseLock(ok); !right || !slices.Equal(got, combo) {
			t.Fatal(ok, got)
		}
	}
	for _, bad := range []string{"", text[5:], text + " 1234", "1" + text, "night 1 " + text} {
		if _, ok := parseLock(bad); ok {
			t.Fatal("parsed", bad)
		}
	}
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

// New year's: the tenth stall, no bells, the codes and the end.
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
	_ = addDeed(ctx, fx.db, guildID, christmas, 1, 20, deedPresent, 0)
	_ = addDeed(ctx, fx.db, guildID, 1, 1, 20, deedClue, 0)
	_ = addDeed(ctx, fx.db, guildID, 1, 1, 20, deedSign, 0)
	for st, n := range map[int]int{0: 100, 1: 40} {
		if _, err := award(ctx, fx.db, guildID, light{night: 2, stall: st, kind: kindAward, lights: n, key: "test:" + strconv.Itoa(st)}, 1<<30); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := fx.act(t, 10, "fair:lock"); err == nil || !strings.Contains(err.Error(), "last night ends") {
		t.Fatal("the lock before it opened", err)
	}
	fx.clock = s.lockOpens().Add(time.Minute)
	fx.keep()
	// The candy canes solved nine nights, and the gingerbread have the
	// tenth: christmas, for a present. Neither can open it alone.
	combo := combination(s.secret)
	line := func(n int) string { return fmt.Sprintf("**night %d** %d", n, combo[n-1]) }
	canes, ginger := text(fx.r.posts[channelOf(0)]), text(fx.r.posts[channelOf(1)])
	if !strings.Contains(canes, "you earned 9 of 10") || !strings.Contains(ginger, "you earned 1 of 10") {
		t.Fatal(canes, ginger)
	}
	for n := 1; n <= Nights; n++ {
		if strings.Contains(canes, line(n)) == (n == christmas) || strings.Contains(ginger, line(n)) != (n == christmas) {
			t.Fatal("night", n, canes, ginger)
		}
	}
	if earned, free, err := lockNights(ctx, fx.db, guildID, 2); err != nil || len(earned)+len(free) != 0 {
		t.Fatal(earned, free, err)
	}
	if earned, free, err := lockNights(ctx, fx.db, guildID+1, 0); err != nil || len(earned) != 0 || len(free) != Nights {
		t.Fatal("nights nobody earned aren't everyone's", earned, free, err)
	}
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "the tenth stall") {
		t.Fatal(got)
	}
	if _, err := fx.act(t, 10, "fair:lock"); err != nil {
		t.Fatal(err)
	}
	try := func(user snowflake.ID, nums []int) (string, error) {
		return fx.form(t, user, "fair:lock", map[string]string{"numbers": strings.Trim(fmt.Sprint(nums), "[]")})
	}
	before, _ := totals(ctx, fx.db, guildID)
	if _, err := try(20, combo[1:]); err == nil || !strings.Contains(err.Error(), "didn't cost a try") {
		t.Fatal("nine numbers", err)
	}
	wrong := slices.Clone(combo)
	wrong[christmas-1] = 1000 + (wrong[christmas-1]-1000+1)%9000
	if said, err := try(20, wrong); err != nil || !strings.Contains(said, fmt.Sprintf("you have %d tries left", lockTries-1)) {
		t.Fatal(said, err)
	}
	if said, err := try(10, combo); err != nil || !strings.Contains(said, "✓ it opens") {
		t.Fatal(said, err)
	}
	if _, err := try(11, combo); err == nil || !strings.Contains(err.Error(), "already opened it") {
		t.Fatal("opened twice", err)
	}
	after, _ := totals(ctx, fx.db, guildID)
	if after[1] != before[1]-lockCost || after[0] != before[0]+lockLights[0] {
		t.Fatal(before, after)
	}
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "the **candy canes** opened the tenth stall, 1st to do it: 50 lights") {
		t.Fatal(got)
	}
	if said, err := fx.act(t, 20, "fair:notes"); err != nil || !strings.Contains(said, "notes left") {
		t.Fatal("no envoy after the last night", said, err)
	}

	// No bells ring on new year's eve.
	quiet := len(fx.r.posts[fairCh])
	for h := range 12 {
		fx.clock = s.opensAt(finale).Add(time.Duration(h)*time.Hour + time.Minute)
		fx.keep()
	}
	if got := fx.r.posts[fairCh]; len(got) != quiet {
		t.Fatal(text(got[quiet:]))
	}

	// The codes.
	if _, err := fx.form(t, 10, "fair:codes", map[string]string{"codes": "x"}); err == nil {
		t.Fatal("a member loaded codes")
	}
	if said, err := fx.formAdmin(t, 99, "fair:codes", map[string]string{"codes": "AAAA-1\nBBBB-2\n\nAAAA-1\n"}); err != nil || !strings.Contains(said, "2 codes added, 2 in total") {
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
	if err := giveCode(ctx, fx.db, free[0], 10, morning); err != nil {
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
	if !strings.Contains(got, "new year's morning") || !strings.Contains(got, hex.EncodeToString(s.secret)) || !strings.Contains(got, "the **candy canes** won") {
		t.Fatal(got)
	}
	if !strings.Contains(text(fx.r.posts[callsCh]), "won the midwinter fair") {
		t.Fatal("the server wasn't told")
	}
	if got := text(fx.r.posts[channelOf(0)]); !strings.Contains(got, "the **candy canes** won the midwinter fair with") || strings.Contains(text(fx.r.posts[channelOf(1)]), "won the midwinter fair") {
		t.Fatal("the winners' fireworks", got)
	}
	if len(fx.avatars) == 0 || !strings.Contains(fx.avatars[0], ".png") {
		t.Fatal("the winners' pictures", fx.avatars)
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
	for u, want := range map[snowflake.ID]string{10: "you won a prize code", 11: "you won a prize code", 12: "didn't win one", 20: "didn't win one"} {
		if said, err := fx.act(t, u, "fair:prize"); err != nil || !strings.Contains(said, want) {
			t.Fatal(u, said, err)
		}
	}
	if _, err := fx.act(t, 10, "fair:lock"); err == nil || !strings.Contains(err.Error(), "closed again") {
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

// stand is a picture to stand in for a member's: pp's portraits by turns,
// their top square.
func stand(t *testing.T, k int) image.Image {
	t.Helper()
	files, err := filepath.Glob("../pp/portraits/*.png")
	if err != nil || len(files) == 0 {
		t.Fatal("no portraits", err)
	}
	b, err := os.ReadFile(files[k%len(files)])
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dx()))
	xdraw.Draw(out, out.Rect, img, r.Min, xdraw.Src)
	return out
}

// A profile picture is loaded as what it is, and anything else is refused.
func TestFetchAvatar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			_ = png.Encode(w, image.NewNRGBA(image.Rect(0, 0, 8, 8)))
		case "/text":
			_, _ = w.Write([]byte("not a picture"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if img, err := fetchAvatar(context.Background(), srv.URL+"/a.png"); err != nil || img.Bounds().Dx() != 8 {
		t.Fatal(img, err)
	}
	for _, bad := range []string{"/text", "/gone"} {
		if _, err := fetchAvatar(context.Background(), srv.URL+bad); err == nil {
			t.Fatal("took", bad)
		}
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
	lock, err := LockScreen(map[int]int{1: 3071, 5: 1848, 10: 9999})
	if err != nil {
		t.Fatal(err)
	}
	pics := map[string][]byte{"film.webp": film, "lock.jpg": lock}
	// Pictures of every sort, a full crowd of them, and one that won't load.
	var faces []image.Image
	for k := range len(crowdAt) + 1 {
		faces = append(faces, stand(t, k))
	}
	faces[5] = nil
	for i := range Stalls {
		if pics[fmt.Sprintf("winners%d.webp", i)], err = WinnerScreen(i, faces[:len(faces)-i]); err != nil {
			t.Fatal(err)
		}
	}
	if pics["winners.webp"], err = WinnerScreen(0, nil); err != nil {
		t.Fatal(err)
	}
	for name, b := range pics {
		if len(b) == 0 || len(b) > 6<<20 {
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
