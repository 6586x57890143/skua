package marquee

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

func TestDueReminder(t *testing.T) {
	start := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	n := night{state: scheduled, event: 9, start: start}
	hour := settings{remind: 60}
	for _, c := range []struct {
		n    night
		s    settings
		at   time.Time
		want bool
	}{
		{n, hour, start.Add(-61 * time.Minute), false},
		{n, hour, start.Add(-60 * time.Minute), true},
		{n, hour, start.Add(-10 * time.Minute), true},
		{n, hour, start.Add(-4 * time.Minute), false}, // the start ping says it
		{n, settings{}, start.Add(-30 * time.Minute), false},
		{night{state: scheduled, start: start}, hour, start.Add(-30 * time.Minute), false}, // no event
		{night{state: scheduled, event: 9, start: start, reminded: true}, hour, start.Add(-30 * time.Minute), false},
		{night{state: live, event: 9, start: start}, hour, start.Add(-30 * time.Minute), false},
	} {
		if got := dueReminder(c.n, c.s, c.at); got != c.want {
			t.Errorf("%+v %+v %v: %v", c.n, c.s, c.at, got)
		}
	}
	for _, r := range reminds {
		if remindLabel(r) == "" {
			t.Fatal(r)
		}
	}
	if !strings.Contains(remindLabel(1440), "a day") || !strings.Contains(remindLabel(120), "2h") || !strings.Contains(remindLabel(15), "15m") {
		t.Fatal("labels")
	}
}

// An hour before, whoever pressed interested gets a dm, once; a bot never,
// and closed dms are let be.
func TestRemindInterested(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(3*time.Hour))
	tb.r.interested = []discord.User{{ID: ann}, {ID: bo}, {ID: cy}, {ID: music, Bot: true}}
	tb.r.closedDMs = map[snowflake.ID]bool{cy + 500000: true}
	posted := len(tb.r.posts)
	ctx := context.Background()
	tb.clock = n.start.Add(-61 * time.Minute)
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	if len(tb.r.posts) != posted {
		t.Fatal("reminded early")
	}
	tb.clock = n.start.Add(-59 * time.Minute)
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	dms := tb.r.postedTo[posted:]
	if len(dms) != 2 || dms[0] != ann+500000 || dms[1] != bo+500000 {
		t.Fatalf("%v", dms)
	}
	text := textOf(tb.r.posts[posted].Components)
	for _, want := range []string{"starting soon", "### Fight Club (1999)", "**starts** <t:", "[event]https://discord.com/events/3/", "[the film's card]https://discord.com/channels/3/40/"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	// Once.
	tb.clock = tb.clock.Add(time.Minute)
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	if err := tb.m.refill(ctx); err != nil {
		t.Fatal(err)
	}
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	if len(tb.r.posts) != posted+2 {
		t.Fatalf("reminded twice: %d", len(tb.r.posts)-posted)
	}
	// Another skua took it: nothing sent here.
	n2 := tb.schedule(t, tb.clock.Add(5*time.Hour))
	if _, ok, err := claimReminder(ctx, tb.db, n2.id, tb.clock); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// Moved, it's reminded again at its new time; moved to the same time,
	// it isn't.
	moved, err := retime(ctx, tb.db, n2.id, n2.start.Add(24*time.Hour), n2.end.Add(24*time.Hour))
	if err != nil || moved.reminded {
		t.Fatalf("%v %+v", err, moved)
	}
	if _, ok, _ := claimReminder(ctx, tb.db, n2.id, tb.clock); !ok {
		t.Fatal("not claimable after a move")
	}
	same, _ := retime(ctx, tb.db, n2.id, moved.start, moved.end)
	if !same.reminded {
		t.Fatal("a move to the same time reminded again")
	}
	posted = len(tb.r.posts)
	if err := tb.m.remindInterested(ctx, n2); err != nil || len(tb.r.posts) != posted {
		t.Fatalf("%v %d", err, len(tb.r.posts)-posted)
	}
}

// The lead is the admins' to pick, or turn off.
func TestRemindControl(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	pick := func(v string) (string, error) {
		return tb.press(t, "marquee:remind", func(p map[string]any) {
			admin(p)
			p["data"] = map[string]any{"custom_id": "marquee:remind", "component_type": 3, "values": []any{v}}
		})
	}
	if got, err := pick("120"); err != nil || !strings.Contains(got, "2h before a night") || tb.m.settingsOf(guildID).remind != 120 {
		t.Fatalf("%v %q", err, got)
	}
	if got, _ := pick("0"); !strings.Contains(got, "won't remind anyone") {
		t.Fatal(got)
	}
	if _, err := pick("7"); err == nil {
		t.Fatal("a lead not offered")
	}
	// Off: no dms.
	n := tb.schedule(t, tb.clock.Add(2*time.Hour))
	tb.r.interested = []discord.User{{ID: ann}}
	posted := len(tb.r.posts)
	tb.clock = n.start.Add(-30 * time.Minute)
	tb.m.due(context.Background())
	waitIdle(t, tb.m)
	if len(tb.r.posts) != posted {
		t.Fatal("reminded with reminders off")
	}
}

// A read of who's interested that fails isn't a reminder spent: the next
// tick tries again.
func TestReminderReadFailsAndRetries(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(2*time.Hour))
	tb.r.interestedErr = &rest.Error{Response: &http.Response{StatusCode: http.StatusBadGateway}}
	ctx := context.Background()
	if err := tb.m.remindInterested(ctx, n); err == nil {
		t.Fatal("a failed read said nothing")
	}
	if got, _ := getNight(ctx, tb.db, n.id); got.reminded {
		t.Fatal("a failed read spent the reminder")
	}
	tb.r.interestedErr = nil
	tb.r.interested = []discord.User{{ID: ann}}
	posted := len(tb.r.posts)
	if err := tb.m.remindInterested(ctx, n); err != nil || len(tb.r.posts) != posted+1 {
		t.Fatalf("%v %d", err, len(tb.r.posts)-posted)
	}
}

// logoPNG is a square logo drawn in one colour on clear.
func logoPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	for y := 5; y < 15; y++ {
		for x := 5; x < 15; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Square title art goes beside a card's text when it reads on a dark card;
// a wide logo or black lettering never does.
func TestSquareArt(t *testing.T) {
	light, dark := logoPNG(t, color.NRGBA{230, 190, 90, 255}), logoPNG(t, color.NRGBA{10, 10, 10, 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w92/light.png":
			_, _ = w.Write(light)
		case "/w92/dark.png":
			_, _ = w.Write(dark)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	imageBase = srv.URL + "/"
	defer func() { imageBase = "https://image.tmdb.org/t/p/" }()
	c := newTMDB("k")
	r := raw{ID: 1, Title: "x", PosterPath: "/p.jpg"}
	r.Images.Logos = []rawLogo{{"/wide.png", 3.2, 9}, {"/dark.png", 1.0, 8}, {"/light.png", 0.87, 6}, {"/missing.png", 1.1, 7}}
	if got := c.squareArt(context.Background(), r); got != "/light.png" {
		t.Fatalf("%q", got)
	}
	r.Images.Logos = r.Images.Logos[:2]
	if got := c.squareArt(context.Background(), r); got != "" {
		t.Fatalf("%q", got)
	}
	f := Film{Poster: "/p.jpg"}
	if !strings.HasSuffix(f.ArtURL(), "/w342/p.jpg") {
		t.Fatal(f.ArtURL())
	}
	f.Logo = "/light.png"
	if !strings.HasSuffix(f.ArtURL(), "/w300/light.png") {
		t.Fatal(f.ArtURL())
	}
	if readsOnDark([]byte("nope")) {
		t.Fatal("garbage read")
	}
}
