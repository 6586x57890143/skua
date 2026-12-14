package astro

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/guard"
)

// fakeServer stands in for the console.
type fakeServer struct {
	status Status
	err    error
	set    []string // "name category"
	deny   []bool
}

func (f *fakeServer) Status(context.Context) (Status, error) { return f.status, f.err }
func (f *fakeServer) SetCategory(_ context.Context, name, cat string) error {
	if f.err != nil {
		return f.err
	}
	f.set = append(f.set, name+" "+cat)
	return nil
}
func (f *fakeServer) DenyUnlisted(_ context.Context, on bool) error {
	if f.err != nil {
		return f.err
	}
	f.deny = append(f.deny, on)
	return nil
}

func online() Status {
	return Status{
		Stats: Stats{Build: "1.45.1.0", MaxPlayers: 8, PlayersInGame: 1, Save: "SAVE_1", SecondsInGame: 3725, FPS: 29.6, Whitelist: true},
		Players: []Player{
			{Name: "steve", Category: Whitelisted, InGame: true},
			{Name: "tester", Category: Unlisted},
			{Name: "heavywinds", Category: Owner},
		},
	}
}

// coretest's events run in guild 3.
func newModule(srv Server) *Module {
	return New(Config{Console: "x", Password: "y", Guild: 3, Channel: 40, Join: "astro.example:7777"}, srv, guard.New(), slog.New(slog.DiscardHandler))
}

// sub is a /whitelist subcommand, with a name when one is given.
func sub(name, who string) func(p map[string]any) {
	return func(p map[string]any) {
		opt := map[string]any{"type": 1, "name": name}
		if who != "" {
			opt["options"] = []any{map[string]any{"type": 3, "name": "name", "value": who}}
		}
		p["data"].(map[string]any)["options"] = []any{opt}
	}
}

func reply(t *testing.T, sent *[]discord.MessageCreate) string {
	t.Helper()
	if len(*sent) != 1 {
		t.Fatalf("sent %d replies", len(*sent))
	}
	m := (*sent)[0]
	if !m.Flags.Has(discord.MessageFlagEphemeral) {
		t.Error("reply is not ephemeral")
	}
	return coretest.Text(m.Content, m.Components)
}

func tell(t *testing.T, err error, want string) {
	t.Helper()
	var tl core.Tell
	if !errors.As(err, &tl) || !strings.Contains(string(tl), want) {
		t.Fatalf("err = %v, want a tell with %q", err, want)
	}
}

func TestOtherGuildsAreRefused(t *testing.T) {
	srv := &fakeServer{status: online()}
	m := New(Config{Console: "x", Password: "y", Guild: 99}, srv, guard.New(), slog.New(slog.DiscardHandler))
	e, _ := coretest.Event(t, "astro", nil)
	tell(t, m.astro(context.Background(), e), "isn't this server's")
	e, _ = coretest.Event(t, "whitelist", sub("add", "steve"))
	tell(t, m.whitelist(context.Background(), e), "isn't this server's")
	if len(srv.set) != 0 {
		t.Fatalf("another guild set %q", srv.set)
	}
}

func TestAstroShowsTheServer(t *testing.T) {
	m := newModule(&fakeServer{status: online()})
	e, sent := coretest.Event(t, "astro", nil)
	if err := m.astro(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	got := reply(t, sent)
	for _, want := range []string{"1 of 8", "SAVE_1", "1h", "30 fps, smooth", "steve", "astro.example:7777"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "tester") {
		t.Error("someone offline is shown aboard")
	}
	if len((*sent)[0].Files) != 1 {
		t.Error("the banner isn't attached")
	}
}

func TestWhitelistCommands(t *testing.T) {
	srv := &fakeServer{status: online()}
	m := newModule(srv)
	for _, c := range []struct {
		sub, who, want string
	}{
		{"add", "steve", "**steve** is on the list"},
		{"remove", " tester ", "**tester** is off the list"},
		{"on", "", "the whitelist is **on**"},
		{"off", "", "the whitelist is **off**"},
		{"list", "", "**listed** steve"},
	} {
		e, sent := coretest.Event(t, "whitelist", sub(c.sub, c.who))
		if err := m.whitelist(context.Background(), e); err != nil {
			t.Fatalf("%s: %v", c.sub, err)
		}
		if got := reply(t, sent); !strings.Contains(got, c.want) {
			t.Errorf("%s: got\n%s", c.sub, got)
		}
	}
	if strings.Join(srv.set, ",") != "steve Whitelisted,tester Unlisted" {
		t.Errorf("set %q", srv.set)
	}
	if len(srv.deny) != 2 || !srv.deny[0] || srv.deny[1] {
		t.Errorf("deny %v", srv.deny)
	}
}

func TestWhitelistRefusals(t *testing.T) {
	m := newModule(&fakeServer{})
	e, _ := coretest.Event(t, "whitelist", sub("add", "two words"))
	tell(t, m.whitelist(context.Background(), e), "one word")
	e, _ = coretest.Event(t, "whitelist", sub("dance", ""))
	tell(t, m.whitelist(context.Background(), e), "isn't a whitelist command")
	e, _ = coretest.Event(t, "whitelist", nil)
	tell(t, m.whitelist(context.Background(), e), "isn't a whitelist command")

	down := newModule(&fakeServer{err: errors.New("dial: refused")})
	for _, s := range []struct{ sub, who string }{{"add", "steve"}, {"on", ""}, {"list", ""}} {
		e, _ := coretest.Event(t, "whitelist", sub(s.sub, s.who))
		tell(t, down.whitelist(context.Background(), e), "didn't answer")
	}
}

func TestListed(t *testing.T) {
	s := online()
	s.Stats.Whitelist = false
	got := listed(s)
	for _, want := range []string{"off: anyone", "**admins** heavywinds", "**listed** steve"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if got := listed(Status{}); !strings.Contains(got, "nobody is on it yet") {
		t.Errorf("empty list: %q", got)
	}
}

func TestBodyMoods(t *testing.T) {
	m := newModule(&fakeServer{})
	if c, b := m.body(); c != brand.ColorIdle || !strings.Contains(b, "hasn't reached") {
		t.Errorf("before a read: %x %q", c, b)
	}
	m.last, m.seen = online(), time.Unix(1700000000, 0)
	if c, _ := m.body(); c != brand.ColorOK {
		t.Errorf("with a player: %x", c)
	}
	m.last.Players, m.last.Stats.Creative = nil, true
	if c, b := m.body(); c != brand.ColorIdle || !strings.Contains(b, "creative") || !strings.Contains(b, "idle") {
		t.Errorf("empty creative: %x %q", c, b)
	}
	m.err = errors.New("down")
	if c, b := m.body(); c != brand.ColorError || !strings.Contains(b, "<t:1700000000:R>") {
		t.Errorf("down: %x %q", c, b)
	}
}

func TestSmooth(t *testing.T) {
	for _, c := range []struct {
		fps  float64
		busy bool
		want string
	}{
		{3, false, "idle"},
		{29.6, true, "30 fps, smooth"},
		{18, true, "18 fps, a little rough"},
		{9, true, "9 fps, struggling"},
	} {
		if got := smooth(c.fps, c.busy); got != c.want {
			t.Errorf("smooth(%v, %v) = %q, want %q", c.fps, c.busy, got, c.want)
		}
	}
}

// fakeRest is the board channel.
type fakeRest struct {
	rest.Rest
	msgs              []discord.Message
	creates, updates  int
	pins              int
	updateErr, getErr error
}

func (f *fakeRest) GetMessages(snowflake.ID, snowflake.ID, snowflake.ID, snowflake.ID, int, ...rest.RequestOpt) ([]discord.Message, error) {
	return f.msgs, f.getErr
}

func (f *fakeRest) CreateMessage(_ snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.creates++
	if len(m.Files) != 1 {
		return nil, errors.New("the board went up without its banner")
	}
	return &discord.Message{ID: snowflake.ID(500 + f.creates)}, nil
}

func (f *fakeRest) UpdateMessage(snowflake.ID, snowflake.ID, discord.MessageUpdate, ...rest.RequestOpt) (*discord.Message, error) {
	f.updates++
	err := f.updateErr
	f.updateErr = nil
	return &discord.Message{}, err
}

func (f *fakeRest) PinMessage(snowflake.ID, snowflake.ID, ...rest.RequestOpt) error {
	f.pins++
	return nil
}

func TestBoardPostsOnceThenEditsOnlyOnChange(t *testing.T) {
	srv := &fakeServer{status: online()}
	m := newModule(srv)
	r := &fakeRest{}
	m.poll(context.Background())
	m.publish(r)
	if r.creates != 1 || r.pins != 1 || m.board != 501 {
		t.Fatalf("creates %d pins %d board %d", r.creates, r.pins, m.board)
	}
	m.now = func() time.Time { return time.Now().Add(time.Minute) }
	m.poll(context.Background())
	m.publish(r)
	if r.updates != 0 {
		t.Fatalf("an unchanged board was edited %d times", r.updates)
	}
	srv.status.Players[0].InGame = false
	m.poll(context.Background())
	m.publish(r)
	if r.updates != 1 || r.creates != 1 {
		t.Fatalf("updates %d creates %d", r.updates, r.creates)
	}
}

func TestBoardDeletedIsPostedAgain(t *testing.T) {
	m := newModule(&fakeServer{status: online()})
	r := &fakeRest{updateErr: &rest.Error{Response: &http.Response{StatusCode: http.StatusNotFound}, Code: rest.JSONErrorCodeUnknownMessage}}
	m.board = 77
	m.poll(context.Background())
	m.publish(r)
	if r.updates != 1 || r.creates != 1 || m.board != 501 {
		t.Fatalf("updates %d creates %d board %d", r.updates, r.creates, m.board)
	}
}

func TestBoardFailureIsRetried(t *testing.T) {
	m := newModule(&fakeServer{status: online()})
	r := &fakeRest{updateErr: &rest.Error{Response: &http.Response{StatusCode: http.StatusForbidden}}}
	m.board = 77
	m.poll(context.Background())
	m.publish(r)
	if m.rendered != "" {
		t.Fatal("a failed edit was remembered as published")
	}
	m.publish(r)
	if r.updates != 2 {
		t.Fatalf("updates %d", r.updates)
	}
}

func TestFindsItsOwnBoard(t *testing.T) {
	m := newModule(&fakeServer{})
	r := &fakeRest{msgs: []discord.Message{
		{ID: 1, Author: discord.User{ID: 9}, Flags: discord.MessageFlagIsComponentsV2},
		{ID: 2, Author: discord.User{ID: 2}},
		{ID: 3, Author: discord.User{ID: 2}, Flags: discord.MessageFlagIsComponentsV2},
	}}
	if got := m.find(r, 2); got != 3 {
		t.Fatalf("found %d", got)
	}
	r.getErr = errors.New("no access")
	if got := m.find(r, 2); got != 0 {
		t.Fatalf("found %d without access", got)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	m := newModule(&fakeServer{status: online()})
	r := &fakeRest{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.Run(ctx, r, 2)
	if r.creates != 1 {
		t.Fatalf("creates %d", r.creates)
	}
}

func TestOnEventIgnoresOtherGuilds(t *testing.T) {
	m := newModule(&fakeServer{})
	m.OnEvent(&events.GuildReady{GenericGuild: &events.GenericGuild{GuildID: 99}})
	m.start.Do(func() {}) // would have been taken if the board had started
}

func TestReport(t *testing.T) {
	m := newModule(&fakeServer{})
	if r := m.Report(99); len(r.Rows) != 0 {
		t.Errorf("another guild sees %v", r.Rows)
	}
	if r := m.Report(3); r.Rows[0][1] != "not read yet" || r.Rows[1][1] != "<#40>" {
		t.Errorf("rows %v", r.Rows)
	}
	m.seen, m.now = time.Unix(100, 0), func() time.Time { return time.Unix(160, 0) }
	if r := m.Report(3); !strings.HasPrefix(r.Rows[0][1], "answering, read 1m") {
		t.Errorf("rows %v", r.Rows)
	}
	m.err = errors.New("down")
	if r := m.Report(3); r.Rows[0][1] != "not answering" {
		t.Errorf("rows %v", r.Rows)
	}
	m.cfg.Channel = 0
	if r := m.Report(3); r.Rows[1][1] != "off: no channel set" || m.Perms() != 0 {
		t.Errorf("rows %v perms %v", r.Rows, m.Perms())
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("SKUA_ASTRO_CONSOLE", "box:1234")
	t.Setenv("SKUA_ASTRO_PASSWORD", "pw")
	t.Setenv("SKUA_ASTRO_GUILD", "3")
	t.Setenv("SKUA_ASTRO_CHANNEL", "")
	c := FromEnv()
	if !c.Configured() || c.Guild != 3 || c.Channel != 0 {
		t.Fatalf("config %+v", c)
	}
	t.Setenv("SKUA_ASTRO_GUILD", "not a number")
	if FromEnv().Configured() {
		t.Fatal("configured without a guild")
	}
}

func TestModuleShape(t *testing.T) {
	m := newModule(&fakeServer{})
	if m.Name() != Name || m.Want().Required == 0 || m.Help().Line == "" || m.Perms() == 0 {
		t.Fatal("module shape")
	}
	cmds := m.Commands()
	if len(cmds) != 2 || cmds[0].Tier != core.Public || cmds[1].Tier != core.Admin {
		t.Fatalf("commands %+v", cmds)
	}
}

func TestJoinLines(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "",
		" , ":                            "",
		"astro.example:7777":             "`astro.example:7777`",
		"astro.example:7777, 1.2.3.4:77": "`astro.example:7777`\nor `1.2.3.4:77`",
	} {
		if got := joinLines(in); got != want {
			t.Errorf("joinLines(%q) = %q, want %q", in, got, want)
		}
	}
}
