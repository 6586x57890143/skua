package shoutout

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/modules/fix"
	"github.com/6586x57890143/skua/internal/store"
)

// pool is Postgres from SKUA_TEST_DATABASE_URL, migrated, as CI runs it.
func pool(t *testing.T) DB {
	t.Helper()
	dsn := os.Getenv("SKUA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SKUA_TEST_DATABASE_URL is not set")
	}
	p, err := store.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := store.Migrate(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

// discordFake is a channel's worth of Discord: what's up in it and what
// was said last.
type discordFake struct {
	rest.Rest
	up      map[snowflake.ID]snowflake.ID // message -> channel
	last    snowflake.ID
	next    snowflake.ID
	err     error
	posts   []discord.MessageCreate
	replies []string
}

func (f *discordFake) GetChannel(id snowflake.ID, _ ...rest.RequestOpt) (discord.Channel, error) {
	raw, _ := json.Marshal(map[string]any{"id": id.String(), "type": 0, "last_message_id": f.last.String()})
	var c discord.UnmarshalChannel
	err := json.Unmarshal(raw, &c)
	return c.Channel, err
}

func (f *discordFake) CreateMessage(ch snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.next++
	f.up[f.next], f.last = ch, f.next
	f.posts = append(f.posts, m)
	return &discord.Message{ID: f.next, ChannelID: ch}, nil
}

func (f *discordFake) DeleteMessage(_, msg snowflake.ID, _ ...rest.RequestOpt) error {
	delete(f.up, msg)
	return nil
}

func (f *discordFake) UpdateInteractionResponse(_ snowflake.ID, _ string, u discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.replies = append(f.replies, coretest.Text("", *u.Components))
	return &discord.Message{}, nil
}

type accounts map[string]fix.Profile

func (a accounts) Profile(_ context.Context, h string) (fix.Profile, error) {
	if h == "down" {
		return fix.Profile{}, errors.New("timed out")
	}
	if p, ok := a[h]; ok {
		return p, nil
	}
	return fix.Profile{}, fix.ErrNoAccount
}

var bird = fix.Profile{Name: "a bird", Handle: "a\\_bird", URL: "https://x.com/a_bird", Bio: "eats fish", Followers: "12.4k", Avatar: "https://cdn.example/a.png", Banner: "https://cdn.example/b.png"}

type fixture struct {
	*Module
	f     *discordFake
	guild snowflake.ID
	at    time.Time
}

func fresh(t *testing.T, db DB) *fixture {
	fx := &fixture{guild: snowflake.New(time.Now()), at: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
		f: &discordFake{up: map[snowflake.ID]snowflake.ID{}, next: 100}}
	fx.Module = New(slog.New(slog.NewTextHandler(io.Discard, nil)), guard.New(), db, accounts{"a_bird": bird, "other": bird})
	fx.now = func() time.Time { return fx.at }
	fx.spawn = func(f func()) { f() }
	if db != nil {
		t.Cleanup(func() { _ = dropGuild(context.Background(), db, fx.guild) })
	}
	return fx
}

// run is /shoutout sub, through the router; what the admin is told.
func (fx *fixture) run(t *testing.T, sub string, opts ...map[string]any) string {
	t.Helper()
	e, sent := coretest.Event(t, "shoutout", func(p map[string]any) {
		p["guild_id"] = fx.guild.String()
		p["member"].(map[string]any)["permissions"] = "8"
		d := p["data"].(map[string]any)
		d["options"] = []any{map[string]any{"name": sub, "type": 1, "options": opts}}
		d["resolved"] = map[string]any{"channels": map[string]any{"40": map[string]any{"id": "40", "type": 0, "name": "x", "permissions": "0"}, "41": map[string]any{"id": "41", "type": 0, "name": "y", "permissions": "0"}}}
	})
	e.Client().Rest = fx.f
	n := len(fx.f.replies)
	if err := fx.command(t.Context(), e); err != nil {
		var tell core.Tell
		if !errors.As(err, &tell) {
			t.Fatal(err)
		}
		return string(tell)
	}
	if len(fx.f.replies) > n {
		return fx.f.replies[n]
	}
	return coretest.Text((*sent)[len(*sent)-1].Content, (*sent)[len(*sent)-1].Components)
}

func acc(v string) map[string]any { return map[string]any{"name": "account", "type": 3, "value": v} }
func in(ch string) map[string]any { return map[string]any{"name": "channel", "type": 7, "value": ch} }
func every(h int) map[string]any  { return map[string]any{"name": "every", "type": 4, "value": h} }

func has(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%q doesn't say %q", got, want)
	}
}

func refused(code int) error {
	return &rest.Error{Response: &http.Response{StatusCode: code}}
}

func TestShoutout(t *testing.T) {
	fx := fresh(t, pool(t))
	f, ctx := fx.f, t.Context()

	has(t, fx.run(t, "list"), "no accounts yet")
	has(t, fx.run(t, "add", acc("not an account"), in("40"), every(6)), "isn't an x account")
	has(t, fx.run(t, "add", acc("@nobody"), in("40"), every(6)), "x has no such account")
	has(t, fx.run(t, "add", acc("down"), in("40"), every(6)), "isn't answering")
	f.err = refused(http.StatusForbidden)
	has(t, fx.run(t, "add", acc("@a_bird"), in("40"), every(6)), "can't post in that channel")
	f.err = nil
	has(t, fx.run(t, "list"), "no accounts yet")
	if r := fx.Report(fx.guild); len(r.Notes) != 0 {
		t.Fatal("an account that was never kept is reported", r)
	}

	has(t, fx.run(t, "add", acc("https://x.com/A_Bird"), in("40"), every(6)), "<#40> every 6h")
	has(t, coretest.Text("", f.posts[0].Components), "[a bird](https://x.com/a_bird)")
	first := f.last
	has(t, fx.run(t, "list"), "<#40> every 6h")

	// Not due, then due with nobody having talked, then due after someone did.
	fx.round(ctx, f)
	fx.at = fx.at.Add(6 * time.Hour)
	fx.round(ctx, f)
	if len(f.posts) != 1 {
		t.Fatal("posted into a quiet channel", len(f.posts))
	}
	f.last = 999
	fx.round(ctx, f)
	if len(f.posts) != 1 {
		t.Fatal("a skipped turn was taken early")
	}
	fx.at = fx.at.Add(6 * time.Hour)
	fx.round(ctx, f)
	if len(f.posts) != 2 || len(f.up) != 1 || f.up[first] != 0 {
		t.Fatal("the new card didn't replace the last", len(f.posts), f.up)
	}

	// Two accounts don't take turns in an empty channel.
	has(t, fx.run(t, "add", acc("other"), in("40"), every(6)), "✓")
	fx.at = fx.at.Add(6 * time.Hour)
	fx.round(ctx, f)
	if len(f.posts) != 3 || len(f.up) != 2 {
		t.Fatal("two accounts talked over each other", len(f.posts), f.up)
	}

	// A failure is reported until a card goes up again.
	f.last, f.err = 999, refused(http.StatusNotFound)
	fx.at = fx.at.Add(6 * time.Hour)
	fx.round(ctx, f)
	if r := fx.Report(fx.guild); len(r.Notes) != 2 || !strings.Contains(r.Notes[0], "channel is gone") {
		t.Fatal("failures aren't reported", r)
	}
	f.err = nil

	// Changing one moves its card.
	has(t, fx.run(t, "add", acc("a_bird"), in("41"), every(24)), "<#41> every 1d")
	n := 0
	for _, ch := range f.up {
		if ch == 41 {
			n++
		}
	}
	if len(f.up) != 2 || n != 1 {
		t.Fatal("the card didn't move", f.up)
	}

	// Off here: its turn passes with nothing said.
	posts := len(f.posts)
	fx.Gate(func(snowflake.ID) bool { return false })
	fx.at = fx.at.Add(48 * time.Hour)
	fx.round(ctx, f)
	if len(f.posts) != posts {
		t.Fatal("posted while off")
	}

	has(t, fx.run(t, "remove", acc("a_bird")), "won't shout out")
	has(t, fx.run(t, "remove", acc("a_bird")), "doesn't shout out")
	if len(f.up) != 1 {
		t.Fatal("a removed account's card is still up", f.up)
	}
	// Removed while its card was on the way: the card comes down again.
	gone := shout{guild: fx.guild, account: "a_bird", channel: 41, hours: 1}
	if err := fx.post(ctx, f, gone, gone, putUp); err != nil || len(f.up) != 1 {
		t.Fatal("a removed account came back", err, f.up)
	}

	fx.OnEvent(&events.GuildLeave{GenericGuild: &events.GenericGuild{GuildID: fx.guild}})
	has(t, fx.run(t, "list"), "no accounts yet")
}

func TestCap(t *testing.T) {
	fx := fresh(t, pool(t))
	for i := range perGuild {
		if err := save(t.Context(), fx.db, shout{guild: fx.guild, account: "a" + string(rune('a'+i)), channel: 40, hours: 1, next: fx.at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	has(t, fx.run(t, "add", acc("other"), in("40"), every(6)), "remove one first")
}

func TestCard(t *testing.T) {
	full := coretest.Text("", card(bird).Components)
	has(t, full, "12.4k followers")
	has(t, full, "eats fish")
	if m := card(bird); m.AllowedMentions == nil || len(m.AllowedMentions.Parse) != 0 {
		t.Fatal("a bio could ping")
	}
	has(t, coretest.Text("", card(fix.Profile{Name: "bare", Handle: "bare", URL: "https://x.com/bare", Followers: "0"}).Components), "[bare]")
	if at("a_b") != "[@a\\_b](<https://x.com/a_b>)" {
		t.Fatal(at("a_b"))
	}
}

func TestModule(t *testing.T) {
	fx := fresh(t, nil)
	if fx.Name() != "shoutout" || fx.Want().Required == 0 || fx.Perms() == 0 || fx.Help().About == "" {
		t.Fatal("module")
	}
	if c := fx.Commands(); len(c) != 1 || c[0].Tier != core.Admin {
		t.Fatal("shoutout is for admins")
	}
	for err, want := range map[error]string{errX: "x isn't", fix.ErrNoAccount: "no such account", refused(400): "couldn't post", errors.New("db"): "couldn't post"} {
		has(t, why(err), want)
	}
}
