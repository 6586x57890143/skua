package marquee

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// The ids of members who come to nights.
const (
	ann   = snowflake.ID(201)
	bo    = snowflake.ID(202)
	cy    = snowflake.ID(203)
	music = snowflake.ID(209)
)

// watchNight runs a night from start to end with who sat in its voice
// channel, sampled each minute as the clock would.
func (tb *table) watchNight(t *testing.T, sitters ...snowflake.ID) night {
	t.Helper()
	n := tb.schedule(t, tb.clock.Add(2*time.Hour))
	tb.clock = n.start.Add(-early)
	tb.m.sample(tb.clock)
	for _, u := range sitters {
		tb.m.sit(guildID, u, &n.voice, false)
	}
	tb.m.sit(guildID, music, &n.voice, true)
	ctx := context.Background()
	for tb.clock.Before(n.end) {
		tb.clock = tb.clock.Add(time.Minute)
		tb.m.sample(tb.clock)
		tb.m.due(ctx)
		waitIdle(t, tb.m)
	}
	for _, u := range sitters {
		tb.m.sit(guildID, u, nil, false)
	}
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	got, err := getNight(ctx, tb.db, n.id)
	if err != nil || got.state != done {
		t.Fatalf("%v %+v", err, got)
	}
	return got
}

func TestNeed(t *testing.T) {
	base := time.Unix(0, 0)
	later := base.Add(24 * time.Hour)
	if got := need(night{start: base, end: base.Add(100*time.Minute + slack)}, later); got != 50*60 {
		t.Fatalf("half of 100 minutes: %d", got)
	}
	if got := need(night{start: base, end: base.Add(4*time.Hour + slack)}, later); got != 3600 {
		t.Fatalf("an hour at most: %d", got)
	}
	if got := need(night{start: base, end: base.Add(slack)}, later); got != 60 {
		t.Fatalf("a minute at least: %d", got)
	}
	// Ended 40 minutes into a two hour film: half of the 40.
	if got := need(night{start: base, end: base.Add(2*time.Hour + slack)}, base.Add(40*time.Minute)); got != 20*60 {
		t.Fatalf("ended early: %d", got)
	}
}

// Another skua's counts, written before it lost the night to this one,
// still count; a late write never takes back who came.
func TestCameFromEveryCount(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	ctx := context.Background()
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	// The other skua counted ann through the film and wrote it.
	if err := keepSeen(ctx, tb.db, n.id, map[snowflake.ID]int{ann: 5000}); err != nil {
		t.Fatal(err)
	}
	// This one saw only bo, briefly, and wraps the night.
	tb.m.watch[n.id] = map[snowflake.ID]int{bo: 60, ann: 30}
	tb.clock = n.start
	if err := tb.m.begin(ctx, n); err != nil {
		t.Fatal(err)
	}
	live, _ := getNight(ctx, tb.db, n.id)
	tb.clock = live.end
	if err := tb.m.finish(ctx, live); err != nil {
		t.Fatal(err)
	}
	cameBy, err := came(ctx, tb.db, n.id)
	if err != nil || len(cameBy) != 1 || cameBy[0] != ann {
		t.Fatalf("%v %v", err, cameBy)
	}
	// A write landing after the wrap neither shrinks a count nor clears it.
	if err := keepSeen(ctx, tb.db, n.id, map[snowflake.ID]int{ann: 10}); err != nil {
		t.Fatal(err)
	}
	if cameBy, _ := came(ctx, tb.db, n.id); len(cameBy) != 1 {
		t.Fatal("a late write took back who came")
	}
}

// What was counted before a restart adds to what's counted after it.
func TestResumeAdds(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	ctx := context.Background()
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	if err := keepSeen(ctx, tb.db, n.id, map[snowflake.ID]int{ann: 3000}); err != nil {
		t.Fatal(err)
	}
	tb.m.watch[n.id] = map[snowflake.ID]int{ann: 15}
	if err := tb.m.resume(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tb.m.resume(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tb.m.watch[n.id][ann]; got != 3015 {
		t.Fatalf("%d", got)
	}
}

// Who sat through half the film came; who left early didn't; bots never.
func TestAttendanceAndTheWrapCard(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	ctx := context.Background()
	tb.clock = n.start.Add(-early)
	tb.m.sample(tb.clock)
	tb.m.sit(guildID, ann, &n.voice, false)
	tb.m.sit(guildID, bo, &n.voice, false)
	tb.m.sit(guildID, music, &n.voice, true)
	other := snowflake.ID(999)
	tb.m.sit(guildID, cy, &other, false) // in another channel
	for tb.clock.Before(n.end) {
		tb.clock = tb.clock.Add(time.Minute)
		tb.m.sample(tb.clock)
		if tb.clock.Sub(n.start) == 20*time.Minute {
			tb.m.sit(guildID, bo, nil, false) // bo leaves early
		}
		tb.m.due(ctx)
		waitIdle(t, tb.m)
	}
	waitIdle(t, tb.m)
	cameBy, err := came(ctx, tb.db, n.id)
	if err != nil || len(cameBy) != 1 || cameBy[0] != ann {
		t.Fatalf("%v %v", err, cameBy)
	}
	// The wrap card: who came, without pinging them, and the rating select.
	wrap := tb.r.posts[len(tb.r.posts)-1]
	text := textOf(wrap.Components)
	if !strings.Contains(text, "after the credits") || !strings.Contains(text, "**came** <@201> · 1") || strings.Contains(text, "<@202>") || strings.Contains(text, "<@209>") {
		t.Fatal(text)
	}
	if len(wrap.AllowedMentions.Parse) != 0 || len(wrap.AllowedMentions.Roles) != 0 || len(wrap.AllowedMentions.Users) != 0 {
		t.Fatalf("the wrap card pings: %+v", wrap.AllowedMentions)
	}
	got, _ := getNight(ctx, tb.db, n.id)
	if got.wrap == 0 {
		t.Fatal("wrap card not kept")
	}
	// Rating it: kept, logged as watched, and the card redrawn with the average.
	rateIt := func(user snowflake.ID, half string) string {
		s, err := tb.press(t, "marquee:rate:"+strconv.FormatInt(n.id, 10), func(p map[string]any) {
			p["member"].(map[string]any)["user"] = map[string]any{"id": user.String(), "username": "u"}
			p["data"] = map[string]any{"custom_id": "marquee:rate:" + strconv.FormatInt(n.id, 10), "component_type": 3, "values": []any{half}}
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := rateIt(ann, "9"); !strings.Contains(s, "you gave **Fight Club (1999)** ★★★★½") {
		t.Fatal(s)
	}
	rateIt(bo, "6")
	rateIt(ann, "10") // changes their mind
	last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components)
	if !strings.Contains(last, "**here** ★★★★ 4.0 · 2 rated") {
		t.Fatal(last)
	}
	var logged int
	if err := tb.db.QueryRow(ctx, `select count(*) from marquee_log where night_id = $1`, n.id).Scan(&logged); err != nil || logged != 2 {
		t.Fatalf("%v %d", err, logged)
	}
	for _, bad := range []string{"marquee:rate:x", "marquee:rate"} {
		if _, err := tb.press(t, bad, func(p map[string]any) {
			p["data"] = map[string]any{"custom_id": bad, "component_type": 3, "values": []any{"5"}}
		}); err == nil {
			t.Fatalf("%s rated", bad)
		}
	}
	if _, err := tb.press(t, "marquee:rate:"+strconv.FormatInt(n.id, 10), func(p map[string]any) {
		p["data"] = map[string]any{"custom_id": "marquee:rate:" + strconv.FormatInt(n.id, 10), "component_type": 3, "values": []any{"11"}}
	}); err == nil {
		t.Fatal("eleven half stars")
	}
	// The film card knows what the server made of it.
	got2, err := tb.run(t, sub("film", []any{opt("film", 3, "tmdb:550")}, nil))
	if err != nil || !strings.Contains(got2, "**here** ★★★★ 4.0 · 2 rated · shown 1×") {
		t.Fatalf("%v %q", err, got2)
	}
}

// Three of the last five nights earns the enjoyer role, which skua makes in
// red carpet and gold; falling below loses it. Someone an admin gave the
// role is never touched.
func TestEnjoyerStreak(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	tb.r.features = []discord.GuildFeature{discord.GuildFeatureEnhancedRoleColors, discord.GuildFeatureRoleIcons}
	tb.watchNight(t, ann, bo)
	tb.watchNight(t, ann, bo)
	if len(tb.r.made) != 0 {
		t.Fatal("a role made before anyone earned it")
	}
	tb.watchNight(t, ann)
	// ann has three: the role is made, styled, and given.
	if len(tb.r.made) != 1 {
		t.Fatalf("%d roles made", len(tb.r.made))
	}
	made := tb.r.made[0]
	if made.Name != enjoyerName || !made.Hoist || made.Colors.PrimaryColor != enjoyerGold || made.Colors.SecondaryColor == nil || *made.Colors.SecondaryColor != enjoyerCarpet || made.Icon == nil || *made.Permissions != 0 {
		t.Fatalf("%+v", made)
	}
	if !strings.Contains(strings.Join(tb.r.roles, ","), "add 77") {
		t.Fatalf("%v", tb.r.roles)
	}
	text := textOf(tb.r.posts[len(tb.r.posts)-1].Components)
	if !strings.Contains(text, "<@201> is a real ass movie enjoyer now") {
		t.Fatal(text)
	}
	// A night without ann: still three of the last five, and bo has three
	// of them too.
	tb.watchNight(t, bo)
	if text := textOf(tb.r.posts[len(tb.r.posts)-1].Components); !strings.Contains(text, "<@202> is a real ass movie enjoyer now") {
		t.Fatal(text)
	}
	tb.watchNight(t, bo)
	if strings.Contains(strings.Join(tb.r.roles, ","), "remove 77") {
		t.Fatal("taken too soon")
	}
	// A third without ann: two of the last five, and it lapses.
	tb.watchNight(t, bo)
	if !strings.Contains(strings.Join(tb.r.roles, ","), "remove 77") {
		t.Fatalf("%v", tb.r.roles)
	}
	if text := textOf(tb.r.posts[len(tb.r.posts)-1].Components); !strings.Contains(text, "<@201> let it lapse") {
		t.Fatal(text)
	}
	if len(tb.r.made) != 1 {
		t.Fatal("the role made twice")
	}
}

// A server without boosts gets a plain gold role, no icon.
func TestEnjoyerRoleWithoutBoosts(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	s := tb.m.settingsOf(guildID)
	s.need, s.of = 1, 3
	tb.m.set[guildID] = s
	tb.watchNight(t, ann)
	made := tb.r.made[0]
	if made.Colors.SecondaryColor != nil || made.Icon != nil || made.Colors.PrimaryColor != enjoyerGold {
		t.Fatalf("%+v", made)
	}
}

// An enjoyer role an admin picked is used as it is, never made.
func TestEnjoyerRolePicked(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	got, err := tb.press(t, "marquee:enjoyerrole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:enjoyerrole", "component_type": 6, "values": []any{"88"}}
	})
	if err != nil || !strings.Contains(got, "whoever comes most gets <@&88>") {
		t.Fatalf("%v %q", err, got)
	}
	got, err = tb.press(t, "marquee:streak", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:streak", "component_type": 3, "values": []any{"2/3"}}
	})
	if err != nil || !strings.Contains(got, "2 of the last 3") {
		t.Fatalf("%v %q", err, got)
	}
	if _, err := tb.press(t, "marquee:streak", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:streak", "component_type": 3, "values": []any{"1/99"}}
	}); err == nil {
		t.Fatal("a bar not offered")
	}
	if _, err := tb.press(t, "marquee:enjoyerrole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:enjoyerrole", "component_type": 6, "values": []any{guildID.String()}}
	}); err == nil {
		t.Fatal("everyone as the enjoyer role")
	}
	tb.watchNight(t, ann)
	tb.watchNight(t, ann)
	if len(tb.r.made) != 0 || !strings.Contains(strings.Join(tb.r.roles, ","), "add 88") {
		t.Fatalf("%v %v", tb.r.made, tb.r.roles)
	}
	got, _ = tb.press(t, "marquee:enjoyerrole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:enjoyerrole", "component_type": 6, "values": []any{}}
	})
	if !strings.Contains(got, "skua makes the real ass movie enjoyer role") {
		t.Fatal(got)
	}
}

// Who's in voice when skua joins a server is read from the shared payload
// without moving it for the next reader.
func TestSeatedFromTheGuildPayload(t *testing.T) {
	m := &Module{seats: map[snowflake.ID]map[snowflake.ID]snowflake.ID{}, bots: map[snowflake.ID]bool{}}
	r := bytes.NewReader([]byte(`{"id":"3","voice_states":[{"user_id":"201","channel_id":"41"},{"user_id":"209","channel_id":"41"},{"user_id":"202","channel_id":null}],
		"members":[{"user":{"id":"209","username":"music","bot":true}}]}`))
	if err := m.seated(r); err != nil {
		t.Fatal(err)
	}
	if m.seats[guildID][ann] != voiceID || m.seats[guildID][music] != 0 || !m.bots[music] {
		t.Fatalf("%+v %+v", m.seats, m.bots)
	}
	if r.Len() != int(r.Size()) {
		t.Fatal("moved the shared payload")
	}
	if err := m.seated(strings.NewReader("{}")); err != nil {
		t.Fatal("not a bytes.Reader is skipped")
	}
	if err := m.seated(bytes.NewReader([]byte("nope"))); err == nil {
		t.Fatal("garbage read")
	}
}

// A restart goes on counting from what was written.
func TestWatchSurvivesARestart(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	tb.clock = n.start
	tb.m.sample(tb.clock)
	tb.m.sit(guildID, ann, &n.voice, false)
	tb.clock = tb.clock.Add(time.Minute)
	tb.m.sample(tb.clock)
	ctx := context.Background()
	if err := tb.m.keepWatch(ctx); err != nil {
		t.Fatal(err)
	}
	tb.m.watch = map[int64]map[snowflake.ID]int{}
	if err := tb.m.resume(ctx); err != nil {
		t.Fatal(err)
	}
	if tb.m.watch[n.id][ann] != 60 {
		t.Fatalf("%+v", tb.m.watch)
	}
	// A long stall counts a minute, not the stall.
	tb.clock = tb.clock.Add(time.Hour)
	tb.m.sample(tb.clock)
	if tb.m.watch[n.id][ann] != 120 {
		t.Fatalf("%+v", tb.m.watch)
	}
}

func TestLogAndHistory(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	got, err := tb.run(t, sub("history", nil, nil))
	if err != nil || !strings.Contains(got, "nothing shown yet") {
		t.Fatalf("%v %q", err, got)
	}
	got, err = tb.run(t, sub("log", []any{opt("film", 3, "tmdb:550"), opt("rating", 3, "7")}, nil))
	if err != nil || !strings.Contains(got, "logged **Fight Club (1999)** · ★★★½") || !strings.Contains(got, "[log on letterboxd]") {
		t.Fatalf("%v %q", err, got)
	}
	if _, err := tb.run(t, sub("log", []any{opt("film", 3, "tmdb:550"), opt("rating", 3, "12")}, nil)); err == nil {
		t.Fatal("twelve half stars")
	}
	got, _ = tb.run(t, sub("log", []any{opt("film", 3, "tmdb:550")}, nil))
	if !strings.Contains(got, "logged **Fight Club (1999)**") || strings.Contains(got, "★") {
		t.Fatal(got)
	}
	tb.watchNight(t, ann, bo)
	got, err = tb.run(t, sub("history", nil, nil))
	if err != nil || !strings.Contains(got, "1 night") || !strings.Contains(got, "**Fight Club (1999)** <t:") || !strings.Contains(got, "· <@5> · 2 came · ★★★½ 3.5") {
		t.Fatalf("%v %q", err, got)
	}
	got, _ = tb.run(t, sub("history", []any{opt("host", 6, "175928847299117063")}, func(p map[string]any) {
		p["data"].(map[string]any)["resolved"] = map[string]any{"users": map[string]any{"175928847299117063": map[string]any{"id": "175928847299117063", "username": "s"}}}
	}))
	if !strings.Contains(got, "nothing shown yet") {
		t.Fatal(got)
	}
}

func TestCalendar(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	e, _ := coretest.Button(t, "marquee:calendar", nil)
	if err := tb.m.press(context.Background(), e); err == nil {
		t.Fatal("a calendar of nothing")
	}
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	e, sent := coretest.Button(t, "marquee:calendar", nil)
	if err := tb.m.press(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	files := (*sent)[0].Files
	if len(files) != 1 || files[0].Name != "movie-nights.ics" {
		t.Fatalf("%+v", files)
	}
	f, _ := tb.m.film(context.Background(), 550)
	cal := ics(guildID, []night{n}, []Film{f}, tb.clock)
	for _, want := range []string{"BEGIN:VCALENDAR\r\n", "UID:night-" + strconv.FormatInt(n.id, 10) + "@skua.lol", "DTSTART:" + n.start.UTC().Format("20060102T150405Z"), "SUMMARY:Fight Club (1999)", "URL:https://discord.com/events/3/", "END:VCALENDAR\r\n"} {
		if !strings.Contains(cal, want) {
			t.Fatalf("lacks %q:\n%s", want, cal)
		}
	}
	for _, l := range strings.Split(cal, "\r\n") {
		if len(l) > 75 {
			t.Fatalf("a line past 75 octets: %q", l)
		}
	}
	if !strings.Contains(cal, `dir. David Fincher · 2h 19m · drama\, thriller\, comedy`) {
		t.Fatal("not escaped")
	}
}

// A night's event changed in Discord's own UI moves the night with it.
func TestEventChangedInDiscord(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	ctx := context.Background()
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	wait := func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tb.m.mu.Lock()
			busy := len(tb.m.busy)
			tb.m.mu.Unlock()
			if busy == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("never settled")
	}
	ev := func(status discord.ScheduledEventStatus, start time.Time) *events.GuildScheduledEventUpdate {
		return &events.GuildScheduledEventUpdate{GenericGuildScheduledEvent: &events.GenericGuildScheduledEvent{
			GuildScheduled: discord.GuildScheduledEvent{ID: n.event, GuildID: guildID, Status: status, ScheduledStartTime: start},
		}}
	}
	// Moved.
	later := n.start.Add(24 * time.Hour)
	tb.m.OnEvent(ev(discord.ScheduledEventStatusScheduled, later))
	wait()
	if got, _ := getNight(ctx, tb.db, n.id); !got.start.Equal(later) {
		t.Fatalf("%+v", got)
	}
	// An event that isn't a night's is left alone.
	tb.m.OnEvent(&events.GuildScheduledEventUpdate{GenericGuildScheduledEvent: &events.GenericGuildScheduledEvent{
		GuildScheduled: discord.GuildScheduledEvent{ID: 12345, GuildID: guildID, Status: discord.ScheduledEventStatusActive},
	}})
	// Started from Discord.
	tb.m.OnEvent(ev(discord.ScheduledEventStatusActive, later))
	wait()
	if got, _ := getNight(ctx, tb.db, n.id); got.state != live {
		t.Fatal(got.state)
	}
	// Ended from Discord.
	tb.m.OnEvent(ev(discord.ScheduledEventStatusCompleted, later))
	wait()
	if got, _ := getNight(ctx, tb.db, n.id); got.state != done {
		t.Fatal(got.state)
	}
	// Deleted before it started: called off.
	n2 := tb.schedule(t, tb.clock.Add(3*time.Hour))
	tb.m.OnEvent(&events.GuildScheduledEventDelete{GenericGuildScheduledEvent: &events.GenericGuildScheduledEvent{
		GuildScheduled: discord.GuildScheduledEvent{ID: n2.event, GuildID: guildID, Status: discord.ScheduledEventStatusScheduled},
	}})
	wait()
	if got, _ := getNight(ctx, tb.db, n2.id); got.state != cancelled {
		t.Fatal(got.state)
	}
}

// The first rating keeps the card's enjoyer lines.
func TestRatingKeepsTheEnjoyerLines(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	s := tb.m.settingsOf(guildID)
	s.need, s.of = 1, 3
	tb.m.set[guildID] = s
	n := tb.watchNight(t, ann)
	if _, err := tb.press(t, "marquee:rate:"+strconv.FormatInt(n.id, 10), func(p map[string]any) {
		p["data"] = map[string]any{"custom_id": "marquee:rate:" + strconv.FormatInt(n.id, 10), "component_type": 3, "values": []any{"8"}}
	}); err != nil {
		t.Fatal(err)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "<@201> is a real ass movie enjoyer now") || !strings.Contains(last, "**here** ★★★★ 4.0") {
		t.Fatal(last)
	}
}

// A deleted enjoyer role isn't given, isn't announced, and is made anew
// next time.
func TestDeletedEnjoyerRole(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	s := tb.m.settingsOf(guildID)
	s.need, s.of, s.enjoyerRole = 1, 3, 88
	tb.m.set[guildID] = s
	tb.r.failAdd = &rest.Error{Response: &http.Response{StatusCode: http.StatusNotFound}, Code: 10011}
	tb.watchNight(t, ann)
	if text := textOf(tb.r.posts[len(tb.r.posts)-1].Components); strings.Contains(text, "enjoyer now") {
		t.Fatal(text)
	}
	if tb.m.settingsOf(guildID).enjoyerRole != 0 {
		t.Fatal("kept a deleted role")
	}
	tb.r.failAdd = nil
	tb.watchNight(t, ann)
	if len(tb.r.made) != 1 || !strings.Contains(strings.Join(tb.r.roles, ","), "add 77") {
		t.Fatalf("%v %v", tb.r.made, tb.r.roles)
	}
}

// A lapse takes back the role it gave, after an admin picked another.
func TestLapseTakesTheRoleItGave(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	s := tb.m.settingsOf(guildID)
	s.need, s.of, s.enjoyerRole = 1, 1, 88
	tb.m.set[guildID] = s
	tb.watchNight(t, ann)
	s = tb.m.settingsOf(guildID)
	s.enjoyerRole = 99
	tb.m.set[guildID] = s
	tb.watchNight(t, bo)
	got := strings.Join(tb.r.roles, ",")
	if !strings.Contains(got, "remove 88") || strings.Contains(got, "remove 99") || !strings.Contains(got, "add 99") {
		t.Fatal(got)
	}
}

// A night cancelled in Discord leaves the cancelled event be.
func TestCancelledInDiscordLeavesTheEvent(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	before := len(tb.r.updates)
	tb.m.OnEvent(&events.GuildScheduledEventUpdate{GenericGuildScheduledEvent: &events.GenericGuildScheduledEvent{
		GuildScheduled: discord.GuildScheduledEvent{ID: n.event, GuildID: guildID, Status: discord.ScheduledEventStatusCancelled},
	}})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := getNight(context.Background(), tb.db, n.id); got.state == cancelled {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitIdle(t, tb.m)
	if len(tb.r.updates) != before {
		t.Fatalf("patched a cancelled event: %+v", tb.r.updates[before:])
	}
}

// A log keeps when it was made, not midnight.
func TestLogKeepsItsTime(t *testing.T) {
	tb := newTable(t)
	tb.clock = time.Date(2026, 12, 1, 21, 37, 0, 0, time.UTC)
	if err := logWatch(context.Background(), tb.db, guildID, memberID, 550, tb.clock); err != nil {
		t.Fatal(err)
	}
	var at time.Time
	var on time.Time
	if err := tb.db.QueryRow(context.Background(), `select at, watched_on from marquee_log where user_id = 5`).Scan(&at, &on); err != nil {
		t.Fatal(err)
	}
	if !at.Equal(tb.clock) || on.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("%v %v", at, on)
	}
}
