package marquee

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

func TestParseFeed(t *testing.T) {
	f, err := os.Open("testdata/feed.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	es, err := parseFeed(f)
	if err != nil {
		t.Fatal(err)
	}
	// The list and the TV entry are skipped.
	if len(es) != 2 {
		t.Fatalf("%+v", es)
	}
	fc := es[0]
	if fc.film != 550 || fc.rating != 4.5 || !fc.liked || !fc.rewatch || fc.watched.Format("2006-01-02") != "2026-12-01" || fc.guid != "letterboxd-watch-1001" {
		t.Fatalf("%+v", fc)
	}
	if es[1].rating != 0 || es[1].liked {
		t.Fatalf("an unrated entry %+v", es[1])
	}
	if _, err := parseFeed(strings.NewReader("<rss><channel>")); err == nil {
		t.Fatal("a broken feed read")
	}
}

func TestLinkAndRead(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	ctx := context.Background()
	for _, bad := range []string{"no spaces", "x", "a-b"} {
		if _, err := tb.run(t, sub("letterboxd", []any{opt("name", 3, bad)}, nil)); err == nil {
			t.Fatalf("%q linked", bad)
		}
	}
	got, err := tb.run(t, sub("letterboxd", []any{opt("name", 3, "nobody_here")}, nil))
	if err != nil || !strings.Contains(got, "no member called nobody_here") {
		t.Fatalf("%v %q", err, got)
	}
	got, err = tb.run(t, sub("letterboxd", []any{opt("name", 3, "broken")}, nil))
	if err != nil || !strings.Contains(got, "isn't answering") {
		t.Fatalf("%v %q", err, got)
	}
	// Linked by its address too, and its diary read at once.
	got, err = tb.run(t, sub("letterboxd", []any{opt("name", 3, "https://letterboxd.com/Tester/")}, nil))
	if err != nil || !strings.Contains(got, "linked **tester**: 2 films") || !strings.Contains(got, "[your diary]https://letterboxd.com/tester/films/diary/") {
		t.Fatalf("%v %q", err, got)
	}
	// One name, one member.
	other := func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": "99", "username": "other"}
	}
	got, _ = tb.run(t, sub("letterboxd", []any{opt("name", 3, "tester")}, other))
	if !strings.Contains(got, "<@5> linked tester here already") {
		t.Fatal(got)
	}
	// The poller: due after feedEvery, and a 304 when unchanged.
	if _, ok, _ := dueFeed(ctx, tb.db, tb.clock.Add(-feedEvery)); ok {
		t.Fatal("read again too soon")
	}
	tb.clock = tb.clock.Add(feedEvery + time.Minute)
	if f, ok, err := dueFeed(ctx, tb.db, tb.clock.Add(-feedEvery)); !ok || err != nil || f.etag != `"v1"` {
		t.Fatalf("%+v %v %v", f, ok, err)
	}
	tb.m.readFeeds(ctx)
	if _, ok, _ := dueFeed(ctx, tb.db, tb.clock.Add(-feedEvery)); ok {
		t.Fatal("a 304 left the feed due")
	}
	// The film card: what the server's linked members gave it.
	got, _ = tb.run(t, sub("film", []any{opt("film", 3, "tmdb:550")}, nil))
	if !strings.Contains(got, "**letterboxd here** ★★★★½ 4.5 · 1 member") {
		t.Fatal(got)
	}
	resolved := func(id string) func(p map[string]any) {
		return func(p map[string]any) {
			p["data"].(map[string]any)["resolved"] = map[string]any{"users": map[string]any{id: map[string]any{"id": id, "username": "o"}}}
		}
	}
	if _, err := tb.run(t, sub("letterboxd", []any{opt("name", 3, "tester"), opt("member", 6, "99")}, resolved("99"))); err == nil {
		t.Fatal("linked someone else's")
	}
	if _, err := tb.run(t, sub("letterboxd", []any{opt("name", 3, "off"), opt("member", 6, "99")}, resolved("99"))); err == nil {
		t.Fatal("a member unlinked someone else")
	}
	got, err = tb.run(t, sub("letterboxd", []any{opt("name", 3, "off"), opt("member", 6, "5")}, func(p map[string]any) {
		admin(p)
		other(p)
		resolved("5")(p)
	}))
	if err != nil || !strings.Contains(got, "<@5>'s letterboxd isn't linked") {
		t.Fatalf("%v %q", err, got)
	}
	got, _ = tb.run(t, sub("letterboxd", []any{opt("name", 3, "off")}, nil))
	if !strings.Contains(got, "isn't linked here any more") {
		t.Fatal(got)
	}
	if _, ok, _ := dueFeed(ctx, tb.db, tb.clock.Add(time.Hour)); ok {
		t.Fatal("an unlinked feed is still read")
	}
}

// A night's film logged on letterboxd shows on its wrap card, the card
// redrawn when the entry arrives after.
func TestDiaryOnTheWrapCard(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	ctx := context.Background()
	tb.clock = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	tb.watchNight(t, ann)
	if text := textOf(tb.r.posts[len(tb.r.posts)-1].Components); strings.Contains(text, "**on letterboxd**") {
		t.Fatal(text)
	}
	if _, err := link(ctx, tb.db, guildID, ann, "tester", tb.clock); err != nil {
		t.Fatal(err)
	}
	before := len(tb.r.edits)
	tb.m.readFeeds(ctx)
	if len(tb.r.edits) == before {
		t.Fatal("the wrap card wasn't redrawn")
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "**on letterboxd** <@201> ★★★★½ ♥") {
		t.Fatal(last)
	}
	// Read again as it was: nothing to redraw. Its rating edited: redrawn.
	same := entry{guid: "letterboxd-watch-1001", film: 550, watched: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), rating: 4.5, liked: true, rewatch: true}
	if fresh, err := keepDiary(ctx, tb.db, "tester", []entry{same}); err != nil || len(fresh) != 0 {
		t.Fatalf("%v %+v", err, fresh)
	}
	same.rating = 3
	if fresh, err := keepDiary(ctx, tb.db, "tester", []entry{same}); err != nil || len(fresh) != 1 {
		t.Fatalf("%v %+v", err, fresh)
	}
}

// Linked after the night, what the member logged before shows on its card.
func TestLinkedAfterTheNight(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	tb.clock = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	tb.watchNight(t, ann)
	// The diary was read for another server already: nothing in it is new.
	if _, err := keepDiary(context.Background(), tb.db, "tester", []entry{{guid: "letterboxd-watch-1001", film: 550, watched: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), rating: 4.5, liked: true, rewatch: true}}); err != nil {
		t.Fatal(err)
	}
	before := len(tb.r.edits)
	if _, err := tb.run(t, sub("letterboxd", []any{opt("name", 3, "tester")}, nil)); err != nil {
		t.Fatal(err)
	}
	if len(tb.r.edits) == before {
		t.Fatal("the card wasn't redrawn")
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "**on letterboxd** <@5> ★★★★½ ♥") {
		t.Fatal(last)
	}
	// Linked here, letterboxd failing is said here; elsewhere not.
	tb.m.lbTrouble = "letterboxd: down"
	if r := tb.m.Report(guildID); !strings.Contains(strings.Join(r.Notes, ""), "letterboxd isn't answering") {
		t.Fatalf("%+v", r.Notes)
	}
	if r := tb.m.Report(snowflake.ID(77777)); strings.Contains(strings.Join(r.Notes, ""), "letterboxd") {
		t.Fatalf("%+v", r.Notes)
	}
	if _, err := tb.run(t, sub("letterboxd", []any{opt("name", 3, "off")}, nil)); err != nil {
		t.Fatal(err)
	}
	if r := tb.m.Report(guildID); strings.Contains(strings.Join(r.Notes, ""), "letterboxd") {
		t.Fatalf("unlinked, still told: %+v", r.Notes)
	}
}

// A member letterboxd no longer has isn't read again until linked anew,
// and letterboxd failing is said on /help.
func TestGoneFeed(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	ctx := context.Background()
	if _, err := link(ctx, tb.db, guildID, ann, "nobody_here", tb.clock); err != nil {
		t.Fatal(err)
	}
	tb.m.readFeeds(ctx)
	if _, ok, _ := dueFeed(ctx, tb.db, tb.clock.Add(time.Hour)); ok {
		t.Fatal("a gone feed is still read")
	}
	if _, err := link(ctx, tb.db, guildID, ann, "nobody_here", tb.clock); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := dueFeed(ctx, tb.db, tb.clock.Add(time.Hour)); !ok {
		t.Fatal("linked anew, it isn't read")
	}
	if err := unlinkAll(ctx, tb); err != nil {
		t.Fatal(err)
	}
	if _, err := link(ctx, tb.db, guildID, bo, "broken", tb.clock); err != nil {
		t.Fatal(err)
	}
	tb.m.mu.Lock()
	tb.m.linked[guildID]++
	tb.m.mu.Unlock()
	tb.m.readFeeds(ctx)
	if r := tb.m.Report(guildID); !strings.Contains(strings.Join(r.Notes, ""), "letterboxd isn't answering") {
		t.Fatalf("%+v", r.Notes)
	}
	// Tried, the broken feed waits its turn.
	if _, ok, _ := dueFeed(ctx, tb.db, tb.clock.Add(-time.Minute)); ok {
		t.Fatal("a failed read is due again at once")
	}
}

func unlinkAll(ctx context.Context, tb *table) error {
	_, err := tb.db.Exec(ctx, `delete from marquee_lb`)
	return err
}
