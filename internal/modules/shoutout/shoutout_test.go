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

func fresh(t *testing.T) *fixture {
	db := pool(t)
	fx := &fixture{guild: snowflake.New(time.Now()), at: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
		f: &discordFake{up: map[snowflake.ID]snowflake.ID{}, next: 100}}
	fx.Module = fx.boot(t, db)
	t.Cleanup(func() { _ = dropGuild(context.Background(), db, fx.guild) })
	return fx
}

func (fx *fixture) boot(t *testing.T, db DB) *Module {
	t.Helper()
	m, err := New(t.Context(), slog.New(slog.NewTextHandler(io.Discard, nil)), guard.New(), db, accounts{"a_bird": bird, "other": bird})
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return fx.at }
	m.spawn = func(f func()) { f() }
	m.Admin = func(i discord.Interaction) bool { return i.Member().Permissions.Has(discord.PermissionAdministrator) }
	return m
}

// said is what an interaction came back with: a Tell, a deferred answer or
// a reply.
func (fx *fixture) said(t *testing.T, n int, sent []discord.MessageCreate, err error) string {
	t.Helper()
	if err != nil {
		tell, ok := errors.AsType[core.Tell](err)
		if !ok {
			t.Fatal(err)
		}
		return string(tell)
	}
	if len(fx.f.replies) > n {
		return fx.f.replies[n]
	}
	if len(sent) == 0 {
		return ""
	}
	return coretest.Text(sent[len(sent)-1].Content, sent[len(sent)-1].Components)
}

func (fx *fixture) admin(p map[string]any) {
	p["guild_id"] = fx.guild.String()
	p["member"].(map[string]any)["permissions"] = "8"
}

// add is an admin sending the form.
func (fx *fixture) add(t *testing.T, account, channel, hours string) string {
	t.Helper()
	e, sent := coretest.Modal(t, "shoutout", nil, func(p map[string]any) {
		fx.admin(p)
		d := p["data"].(map[string]any)
		text := func(id, v string) map[string]any {
			return map[string]any{"type": 18, "component": map[string]any{"type": 4, "custom_id": id, "value": v}}
		}
		picked := []any{}
		if channel != "" {
			picked = append(picked, channel)
			d["resolved"] = map[string]any{"channels": map[string]any{channel: map[string]any{"id": channel, "type": 0, "name": "x", "permissions": "0"}}}
		}
		d["components"] = []any{text("account", account), text("hours", hours),
			map[string]any{"type": 18, "component": map[string]any{"type": 8, "custom_id": "channel", "values": picked}}}
	})
	e.Client().Rest = fx.f
	n := len(fx.f.replies)
	return fx.said(t, n, *sent, fx.Module.add(t.Context(), e))
}

// take is an admin taking account off with the menu.
func (fx *fixture) take(t *testing.T, account string) string {
	t.Helper()
	e, sent := coretest.Button(t, "shoutout:remove", func(p map[string]any) {
		fx.admin(p)
		p["data"] = map[string]any{"custom_id": "shoutout:remove", "component_type": 3, "values": []any{account}}
	})
	e.Client().Rest = fx.f
	return fx.said(t, len(fx.f.replies), *sent, fx.press(t.Context(), e))
}

// page is what the /help page says of the server.
func (fx *fixture) page() string { return strings.Join(fx.Report(fx.guild).Notes, "\n") }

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
	fx := fresh(t)
	f, ctx := fx.f, t.Context()

	if r := fx.Report(fx.guild); len(r.Notes) != 0 || len(r.Controls) != 1 {
		t.Fatal("a new server's page", r)
	}
	has(t, fx.add(t, "a_bird", "", "6"), "pick the channel")
	for _, h := range []string{"0", "169", "six"} {
		has(t, fx.add(t, "a_bird", "40", h), "a number from 1 to 168")
	}
	has(t, fx.add(t, "not an account", "40", "6"), "isn't an x account")
	has(t, fx.add(t, "@nobody", "40", "6"), "x has no such account")
	has(t, fx.add(t, "down", "40", "6"), "isn't answering")
	f.err = refused(http.StatusForbidden)
	has(t, fx.add(t, "@a_bird", "40", "6"), "can't post in that channel")
	f.err = nil
	if got := fx.page(); got != "" {
		t.Fatal("an account that was never kept is on the page", got)
	}

	has(t, fx.add(t, "https://x.com/A_Bird", "40", "6"), "<#40> every 6h")
	has(t, coretest.Text("", f.posts[0].Components), "[a bird](https://x.com/a_bird)")
	first := f.last
	has(t, fx.page(), "<#40> every 6h")
	if len(fx.Report(fx.guild).Controls) != 2 {
		t.Fatal("no way to take one off")
	}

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
	has(t, fx.add(t, "other", "40", "6"), "✓")
	fx.at = fx.at.Add(6 * time.Hour)
	fx.round(ctx, f)
	if len(f.posts) != 3 || len(f.up) != 2 {
		t.Fatal("two accounts talked over each other", len(f.posts), f.up)
	}

	// A failure is reported until a card goes up again.
	f.last, f.err = 999, refused(http.StatusNotFound)
	fx.at = fx.at.Add(6 * time.Hour)
	fx.round(ctx, f)
	if got := fx.page(); strings.Count(got, "channel is gone") != 2 {
		t.Fatal("failures aren't reported", got)
	}
	f.err = nil

	// Changing one moves its card.
	has(t, fx.add(t, "a_bird", "41", "24"), "<#41> every 1d")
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

	// A restart comes back with what was kept.
	fx.have = fx.boot(t, fx.db).have
	has(t, fx.page(), "<#41> every 1d")

	has(t, fx.take(t, "a_bird"), "won't shout out")
	has(t, fx.take(t, "a_bird"), "off already")
	if len(f.up) != 1 {
		t.Fatal("a removed account's card is still up", f.up)
	}
	// Removed while its card was on the way: the card comes down again.
	gone := shout{guild: fx.guild, account: "a_bird", channel: 41, hours: 1}
	if err := fx.post(ctx, f, gone, gone, putUp); err != nil || len(f.up) != 1 {
		t.Fatal("a removed account came back", err, f.up)
	}

	fx.OnEvent(&events.GuildLeave{GenericGuild: &events.GenericGuild{GuildID: fx.guild}})
	if got := fx.page(); got != "" {
		t.Fatal("a server she left is kept", got)
	}
}

func TestCap(t *testing.T) {
	fx := fresh(t)
	for i := range perGuild {
		if err := save(t.Context(), fx.db, shout{guild: fx.guild, account: "a" + string(rune('a'+i)), channel: 40, hours: 1, next: fx.at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	fx.refresh(t.Context(), fx.guild)
	has(t, fx.add(t, "other", "40", "6"), "take one off first")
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
	m := &Module{failed: map[key]string{}, have: map[snowflake.ID][]shout{}}
	if m.Name() != "shoutout" || m.Want().Required == 0 || m.Perms() == 0 || m.Help().About == "" || len(m.Commands()) != 0 || len(m.Components()) != 1 || len(m.Modals()) != 1 {
		t.Fatal("module")
	}
	// Registered as main does it: a bad ID stops skua from starting.
	if err := core.NewRouter(nil, nil, slog.New(slog.DiscardHandler)).Add(m); err != nil {
		t.Fatal(err)
	}
	if got := form().CustomID; got != m.Modals()[0].ID {
		t.Fatal("the form opens as", got)
	}
	for err, want := range map[error]string{errX: "x isn't", fix.ErrNoAccount: "no such account", refused(400): "couldn't post", errors.New("db"): "couldn't post"} {
		has(t, why(err), want)
	}
}

// The controls are the admins': a button's ID comes from a member's client.
func TestControls(t *testing.T) {
	m := &Module{Admin: func(i discord.Interaction) bool { return i.Member().Permissions.Has(discord.PermissionAdministrator) }}
	admin := func(p map[string]any) { p["member"].(map[string]any)["permissions"] = "8" }
	for _, id := range []string{"shoutout:add", "shoutout:remove"} {
		e, _ := coretest.Button(t, id, nil)
		if err := m.press(t.Context(), e); !errors.Is(err, errAdmin) {
			t.Fatal(id, err)
		}
	}
	form, _ := coretest.Modal(t, "shoutout", nil, nil)
	if err := m.add(t.Context(), form); !errors.Is(err, errAdmin) {
		t.Fatal(err)
	}
	e, _ := coretest.Button(t, "shoutout:other", admin)
	if err := m.press(t.Context(), e); !errors.Is(err, errOld) {
		t.Fatal(err)
	}
	e, _ = coretest.Button(t, "shoutout:add", admin)
	var opened discord.ModalCreate
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		opened, _ = d.(discord.ModalCreate)
		return nil
	}
	if err := m.press(t.Context(), e); err != nil || len(opened.Components) != 3 {
		t.Fatal(err, opened)
	}
	if long := coretest.TooLong(opened); len(long) != 0 {
		t.Fatal(long)
	}
}
