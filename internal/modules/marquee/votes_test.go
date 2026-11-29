package marquee

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core/coretest"
)

func TestBarAndWinner(t *testing.T) {
	if bar(0, 0) != "▱▱▱▱▱▱▱▱▱▱" || bar(3, 4) != "▰▰▰▰▰▰▰▰▱▱" || bar(5, 5) != "▰▰▰▰▰▰▰▰▰▰" {
		t.Fatal(bar(3, 4))
	}
	v := vote{id: 7, films: []int64{1, 2, 3}}
	if w := winner(v, nil, nil); w != 0 {
		t.Fatal("a winner nobody voted for")
	}
	if w := winner(v, map[int64]int{1: 2, 2: 3}, nil); w != 2 {
		t.Fatal(w)
	}
	// A tie: the most wanted on the watchlist.
	if w := winner(v, map[int64]int{1: 2, 3: 2}, map[int64]int{3: 4, 1: 1}); w != 3 {
		t.Fatal(w)
	}
	// Tied there too: the vote's hash, the same every time.
	a := winner(v, map[int64]int{1: 2, 3: 2}, nil)
	if a == 0 || a != winner(v, map[int64]int{1: 2, 3: 2}, nil) {
		t.Fatal(a)
	}
}

// voteTable is a table whose redraws happen at once.
func voteTable(t *testing.T) *table {
	t.Helper()
	tb := newTable(t)
	tb.setUp(t)
	tb.m.after = func(_ time.Duration, f func()) *time.Timer { f(); return nil }
	return tb
}

func TestWatchlist(t *testing.T) {
	tb := voteTable(t)
	got, err := tb.run(t, sub("watchlist", nil, nil))
	if err != nil || !strings.Contains(got, "nothing on it yet") {
		t.Fatalf("%v %q", err, got)
	}
	got, err = tb.run(t, sub("want", []any{opt("film", 3, "tmdb:550")}, nil))
	if err != nil || !strings.Contains(got, "**Fight Club (1999)** is on your watchlist") {
		t.Fatalf("%v %q", err, got)
	}
	// The film card's button, from someone else, for another film.
	other := func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": "99", "username": "other"}
	}
	if got, err := tb.press(t, "marquee:want:129", other); err != nil || !strings.Contains(got, "Spirited Away (2001)** is on your watchlist") {
		t.Fatalf("%v %q", err, got)
	}
	if got, err := tb.press(t, "marquee:want:550", other); err != nil || !strings.Contains(got, "on your watchlist") {
		t.Fatalf("%v %q", err, got)
	}
	got, err = tb.run(t, sub("watchlist", nil, nil))
	if err != nil || !strings.Contains(got, "1. **Fight Club (1999)**") || !strings.Contains(got, "2 want it · put there by <@5>") || !strings.Contains(got, "2. **Spirited Away (2001)**") || !strings.Contains(got, "[vote on the top 2]marquee:voteontop") {
		t.Fatalf("%v %q", err, got)
	}
	// Pressed again, off it.
	if got, _ := tb.press(t, "marquee:want:550", other); !strings.Contains(got, "off your watchlist") {
		t.Fatal(got)
	}
	if _, err := tb.press(t, "marquee:want:x", nil); err == nil {
		t.Fatal("a bad film id")
	}
	// The film card offers it.
	f, _ := tb.m.film(context.Background(), 550)
	if card := textOf([]discord.LayoutComponent{filmCard(f, "")}); !strings.Contains(card, "[want to see]marquee:want:550") {
		t.Fatal(card)
	}
}

// A vote from the watchlist's top: ballots, a live tally, closing on time,
// and scheduling the winner.
func TestVoteFromTheWatchlist(t *testing.T) {
	tb := voteTable(t)
	ctx := context.Background()
	other := func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": "99", "username": "other"}
	}
	if _, err := tb.press(t, "marquee:voteontop", other); err == nil {
		t.Fatal("a member opened a vote")
	}
	got, _ := tb.press(t, "marquee:voteontop", nil)
	if !strings.Contains(got, "needs two films or more") {
		t.Fatal(got)
	}
	for _, w := range []struct {
		user snowflake.ID
		film int64
	}{{ann, 550}, {bo, 550}, {ann, 129}} {
		if _, err := want(ctx, tb.db, guildID, w.user, w.film, tb.clock); err != nil {
			t.Fatal(err)
		}
	}
	got, err := tb.press(t, "marquee:voteontop", nil)
	if err != nil || !strings.Contains(got, "the vote between 2 films is up in <#40>") {
		t.Fatalf("%v %q", err, got)
	}
	card := tb.r.posts[len(tb.r.posts)-1]
	text := textOf(card.Components)
	for _, want := range []string{"### what's next?", "1. **Fight Club (1999)**", "2. **Spirited Away (2001)**", "▱▱▱▱▱▱▱▱▱▱ 0", "closes <t:", "[close it now]marquee:vclose:", "<img"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	if len(card.AllowedMentions.Parse) != 0 || len(card.AllowedMentions.Roles) != 0 {
		t.Fatal("a vote pings")
	}
	var vid int64
	if err := tb.db.QueryRow(ctx, `select id from marquee_vote where state = 'open'`).Scan(&vid); err != nil {
		t.Fatal(err)
	}
	vote := func(user snowflake.ID, film string) (string, error) {
		return tb.press(t, "marquee:ballot:"+strconv.FormatInt(vid, 10), func(p map[string]any) {
			p["member"].(map[string]any)["user"] = map[string]any{"id": user.String(), "username": "u"}
			p["data"] = map[string]any{"custom_id": "marquee:ballot:" + strconv.FormatInt(vid, 10), "component_type": 3, "values": []any{film}}
		})
	}
	if got, err := vote(ann, "550"); err != nil || !strings.Contains(got, "your vote's in") {
		t.Fatalf("%v %q", err, got)
	}
	for _, b := range []struct {
		user snowflake.ID
		film string
	}{{bo, "129"}, {cy, "129"}, {ann, "129"}} { // ann changes her mind
		if _, err := vote(b.user, b.film); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := vote(ann, "999"); err == nil {
		t.Fatal("a vote for a film not in it")
	}
	last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components)
	if !strings.Contains(last, "▰▰▰▰▰▰▰▰▰▰ 3") || !strings.Contains(last, "3 votes so far") {
		t.Fatal(last)
	}
	// Its time comes: the winner, and the way to schedule it.
	if err := tb.m.refillVotes(ctx); err != nil {
		t.Fatal(err)
	}
	tb.clock = tb.clock.Add(voteFor + time.Minute)
	tb.m.dueVotes(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tb.m.mu.Lock()
		n := len(tb.m.votes) + len(tb.m.closing)
		tb.m.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	last = textOf(*tb.r.edits[len(tb.r.edits)-1].Components)
	if !strings.Contains(last, "### Spirited Away (2001) won") || !strings.Contains(last, "closed with 3 votes") || !strings.Contains(last, "[schedule it]marquee:vsched:") || strings.Contains(last, "close it now") {
		t.Fatal(last)
	}
	if _, err := vote(bo, "550"); err == nil {
		t.Fatal("a vote after it closed")
	}
	// Scheduling the winner: a form, then a night.
	e, _ := coretest.Button(t, "marquee:vsched:"+strconv.FormatInt(vid, 10), nil)
	var modal discord.ModalCreate
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		modal, _ = d.(discord.ModalCreate)
		return nil
	}
	if err := tb.m.press(ctx, e); err != nil || modal.CustomID != vscheduleID+":"+strconv.FormatInt(vid, 10) {
		t.Fatalf("%v %+v", err, modal)
	}
	if _, err := tb.press(t, "marquee:vsched:"+strconv.FormatInt(vid, 10), other); err == nil {
		t.Fatal("a member scheduled it")
	}
	me, sent := coretest.Modal(t, vscheduleID+":"+strconv.FormatInt(vid, 10), map[string]string{"when": "tomorrow 8pm"}, nil)
	if err := tb.m.vscheduled(ctx, me); err != nil {
		t.Fatal(err)
	}
	if got := tb.said(*sent); !strings.Contains(got, "**Spirited Away (2001)** is on for") {
		t.Fatal(got)
	}
	// Once: a second form finds it scheduled, and the card lost its button.
	again, sent2 := coretest.Modal(t, vscheduleID+":"+strconv.FormatInt(vid, 10), map[string]string{"when": "tomorrow 9pm"}, nil)
	if err := tb.m.vscheduled(ctx, again); err != nil {
		t.Fatal(err)
	}
	if got := tb.said(*sent2); !strings.Contains(got, "scheduled already") {
		t.Fatal(got)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "· scheduled") || strings.Contains(last, "schedule it") {
		t.Fatal(last)
	}
	// Scheduled, it's off the watchlist.
	if ws, _ := watchlist(ctx, tb.db, guildID, 5); len(ws) != 1 || ws[0].film != 550 {
		t.Fatalf("%+v", ws)
	}
	bad, _ := coretest.Modal(t, vscheduleID+":"+strconv.FormatInt(vid, 10), map[string]string{"when": "whenever"}, nil)
	if err := tb.m.vscheduled(ctx, bad); err == nil {
		t.Fatal("an unreadable time")
	}
}

// A vote between films picked, closed early by its opener; one nobody
// voted in has no winner to schedule.
func TestVotePickedAndClosedEarly(t *testing.T) {
	tb := voteTable(t)
	ctx := context.Background()
	other := func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": "99", "username": "other"}
	}
	if _, err := tb.run(t, sub("vote", []any{opt("a", 3, "tmdb:550"), opt("b", 3, "spirited")}, other)); err == nil {
		t.Fatal("a member opened a vote")
	}
	if _, err := tb.run(t, sub("vote", []any{opt("a", 3, "tmdb:550"), opt("closes", 3, "whenever")}, nil)); err == nil {
		t.Fatal("an unreadable close")
	}
	got, err := tb.run(t, sub("vote", []any{opt("a", 3, "tmdb:550"), opt("b", 3, "spirited"), opt("c", 3, "tmdb:550"), opt("closes", 3, "in 2h")}, nil))
	if err != nil || !strings.Contains(got, "the vote between 2 films") {
		t.Fatalf("%v %q", err, got)
	}
	var vid int64
	if err := tb.db.QueryRow(ctx, `select id from marquee_vote where state = 'open'`).Scan(&vid); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(vid, 10)
	if _, err := tb.press(t, "marquee:vclose:"+id, other); err == nil {
		t.Fatal("someone else closed it")
	}
	got, err = tb.press(t, "marquee:vclose:"+id, nil)
	if err != nil || !strings.Contains(got, "closed") {
		t.Fatalf("%v %q", err, got)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "### nobody voted") || strings.Contains(last, "schedule it") {
		t.Fatal(last)
	}
	if got, _ := tb.press(t, "marquee:vclose:"+id, nil); !strings.Contains(got, "closed already") {
		t.Fatal(got)
	}
	if _, err := tb.press(t, "marquee:vsched:"+id, nil); err == nil {
		t.Fatal("scheduled a vote with no winner")
	}
	if _, err := tb.press(t, "marquee:vclose:x", nil); err == nil {
		t.Fatal("a bad vote id")
	}
	// No movie channel: no vote.
	s := tb.m.settingsOf(guildID)
	s.channel = 0
	tb.m.set[guildID] = s
	if got, _ := tb.run(t, sub("vote", []any{opt("a", 3, "tmdb:550"), opt("b", 3, "spirited")}, nil)); !strings.Contains(got, "movie channel") {
		t.Fatal(got)
	}
}
