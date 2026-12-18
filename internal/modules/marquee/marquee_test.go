package marquee

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/store"
)

// The ids coretest's interactions carry, and the rest of the server.
const (
	guildID   = snowflake.ID(3)
	memberID  = snowflake.ID(5)
	channelID = snowflake.ID(40)
	voiceID   = snowflake.ID(41)
	movieRole = snowflake.ID(60)
	hostRole  = snowflake.ID(61)
	selfID    = snowflake.ID(2)
)

// pool is Postgres from SKUA_TEST_DATABASE_URL, migrated and emptied of
// marquee's rows, as CI runs it.
func pool(t *testing.T) DB {
	t.Helper()
	dsn := os.Getenv("SKUA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SKUA_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	p, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := store.Migrate(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"delete from marquee_vote", "delete from marquee_watch", "delete from marquee_lb", "delete from marquee_lb_feed", "delete from marquee_diary", "delete from marquee_log", "delete from marquee_rating", "delete from marquee_enjoyer", "delete from marquee_night", "delete from marquee_host", "delete from marquee_guild", "delete from marquee_film", "delete from remind_user where user_id = 5"} {
		if _, err := p.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// tmdbServer is TMDB with one film, Fight Club, and its art.
func tmdbServer(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	calls := new(int)
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls++
		mu.Unlock()
		switch r.URL.Path {
		case "/tmdb/550/":
			http.Redirect(w, r, "/film/fight-club/", http.StatusFound)
			return
		case "/film/fight-club/":
			_, _ = w.Write([]byte(`<html><script type="application/ld+json">{"aggregateRating":{"@type":"AggregateRating","ratingValue":4.27,"ratingCount":6385159}}</script></html>`))
			return
		case "/tester/rss/":
			// An unchanged feed is a 304.
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			b, _ := os.ReadFile("testdata/feed.xml")
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write(b)
			return
		case "/broken/rss/":
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/rss/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/img/") {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte{0xff, 0xd8, 0xff})
			return
		}
		if r.URL.Query().Get("api_key") != "k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/search/movie":
			if strings.Contains(r.URL.Query().Get("query"), "nothing") {
				_, _ = w.Write([]byte(`{"results":[]}`))
				return
			}
			if strings.Contains(r.URL.Query().Get("query"), "spirited") {
				_, _ = w.Write([]byte(`{"results":[{"id":129,"title":"Spirited Away","release_date":"2001-07-20"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"id":550,"title":"Fight Club","release_date":"1999-10-15"},{"id":9,"title":"Blue","adult":true},{"id":10,"title":""}]}`))
		case "/movie/550":
			_, _ = w.Write([]byte(fightClub))
		case "/movie/129":
			_, _ = w.Write([]byte(`{"id":129,"title":"Spirited Away","release_date":"2001-07-20","runtime":125,"poster_path":"/s.jpg","credits":{"crew":[{"name":"Hayao Miyazaki","job":"Director"}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	imageBase, lbBase = srv.URL+"/img/", srv.URL
	t.Cleanup(func() { imageBase, lbBase = "https://image.tmdb.org/t/p/", "https://letterboxd.com" })
	return srv, calls
}

const fightClub = `{"id":550,"title":"Fight Club","release_date":"1999-10-15","runtime":139,"tagline":"Mischief. Mayhem. Soap.",
"overview":"A ticking-time-bomb insomniac and a slippery soap salesman channel primal male aggression.",
"poster_path":"/p.jpg","backdrop_path":"/b.jpg","vote_average":8.4,
"genres":[{"name":"Drama"},{"name":"Thriller"},{"name":"Comedy"},{"name":"Crime"}],
"credits":{"cast":[{"name":"Edward Norton"},{"name":"Brad Pitt"},{"name":"Helena Bonham Carter"},{"name":"Meat Loaf"}],
"crew":[{"name":"Someone","job":"Producer"},{"name":"David Fincher","job":"Director"}]},
"videos":{"results":[{"site":"Vimeo","type":"Trailer","key":"v"},{"site":"YouTube","type":"Teaser","key":"tease"},
{"site":"YouTube","type":"Trailer","key":"plain"},{"site":"YouTube","type":"Trailer","key":"official","official":true}]}}`

// fake is Discord: it records what skua sends and answers as told.
type fake struct {
	rest.Rest
	mu            sync.Mutex
	next          snowflake.ID
	posts         []discord.MessageCreate
	postedTo      []snowflake.ID
	edits         []discord.MessageUpdate
	answers       []discord.MessageUpdate
	events        []discord.GuildScheduledEventCreate
	updates       []discord.GuildScheduledEventUpdate
	threads       []string
	roles         []string
	reasons       []string
	failPost      error
	failEvent     error
	failRole      error
	failEdit      error
	failThread    error
	features      []discord.GuildFeature
	failAdd       error
	interested    []discord.User
	interestedErr error
	closedDMs     map[snowflake.ID]bool
	made          []discord.RoleCreate
	deleted       int
	guildRoles    []discord.Role
	myRoles       []snowflake.ID
	channels      []discord.GuildChannel
}

func (f *fake) id() snowflake.ID { f.next++; return 1000 + f.next }

func (f *fake) CreateMessage(ch snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPost != nil {
		return nil, f.failPost
	}
	if f.closedDMs[ch] {
		return nil, forbiddenErr()
	}
	f.posts, f.postedTo = append(f.posts, m), append(f.postedTo, ch)
	return &discord.Message{ID: f.id(), ChannelID: ch}, nil
}

func (f *fake) UpdateMessage(_, _ snowflake.ID, u discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEdit != nil {
		return nil, f.failEdit
	}
	f.edits = append(f.edits, u)
	return &discord.Message{}, nil
}

func (f *fake) DeleteMessage(_, _ snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted++
	return nil
}

func (f *fake) UpdateInteractionResponse(_ snowflake.ID, _ string, u discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, u)
	return &discord.Message{}, nil
}

func (f *fake) CreateGuildScheduledEvent(_ snowflake.ID, c discord.GuildScheduledEventCreate, _ ...rest.RequestOpt) (*discord.GuildScheduledEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEvent != nil {
		return nil, f.failEvent
	}
	f.events = append(f.events, c)
	return &discord.GuildScheduledEvent{ID: f.id()}, nil
}

func (f *fake) UpdateGuildScheduledEvent(_, _ snowflake.ID, u discord.GuildScheduledEventUpdate, _ ...rest.RequestOpt) (*discord.GuildScheduledEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, u)
	return &discord.GuildScheduledEvent{}, nil
}

func (f *fake) CreateThreadFromMessage(_, _ snowflake.ID, c discord.ThreadCreateFromMessage, _ ...rest.RequestOpt) (*discord.GuildThread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failThread != nil {
		return nil, f.failThread
	}
	f.threads = append(f.threads, c.Name)
	return &discord.GuildThread{}, nil
}

func (f *fake) CreateRole(_ snowflake.ID, c discord.RoleCreate, opts ...rest.RequestOpt) (*discord.Role, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failRole != nil {
		return nil, f.failRole
	}
	f.roles = append(f.roles, "create "+c.Name+" mentionable="+strconv.FormatBool(c.Mentionable)+" perms="+c.Permissions.String())
	f.made = append(f.made, c)
	return &discord.Role{ID: 77}, nil
}

func (f *fake) AddMemberRole(_, user, role snowflake.ID, opts ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failRole != nil {
		return f.failRole
	}
	if f.failAdd != nil {
		return f.failAdd
	}
	f.roles = append(f.roles, "add "+role.String())
	f.reasons = append(f.reasons, coretest.Reason(opts...))
	return nil
}

func (f *fake) RemoveMemberRole(_, user, role snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roles = append(f.roles, "remove "+role.String())
	return nil
}

func (f *fake) GetRoles(snowflake.ID, ...rest.RequestOpt) ([]discord.Role, error) {
	return f.guildRoles, nil
}

func (f *fake) GetMember(_, user snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	return &discord.Member{User: discord.User{ID: user}, RoleIDs: f.myRoles}, nil
}

func (f *fake) GetGuild(guild snowflake.ID, _ bool, _ ...rest.RequestOpt) (*discord.RestGuild, error) {
	return &discord.RestGuild{Guild: discord.Guild{ID: guild, Features: f.features}}, nil
}

func (f *fake) GetGuildScheduledEventUsers(_, _ snowflake.ID, _ bool, _, after snowflake.ID, _ int, _ ...rest.RequestOpt) ([]discord.GuildScheduledEventUser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.interestedErr != nil {
		return nil, f.interestedErr
	}
	var out []discord.GuildScheduledEventUser
	for _, u := range f.interested {
		if u.ID > after {
			out = append(out, discord.GuildScheduledEventUser{User: u})
		}
	}
	return out, nil
}

func (f *fake) CreateDMChannel(user snowflake.ID, _ ...rest.RequestOpt) (*discord.DMChannel, error) {
	var ch discord.DMChannel
	err := json.Unmarshal([]byte(`{"id":"`+strconv.FormatUint(uint64(user)+500000, 10)+`","type":1}`), &ch)
	return &ch, err
}

func (f *fake) GetGuildChannels(snowflake.ID, ...rest.RequestOpt) ([]discord.GuildChannel, error) {
	return f.channels, nil
}

func forbiddenErr() error {
	return &rest.Error{Response: &http.Response{StatusCode: http.StatusForbidden}}
}

// table is marquee on a test database, a fake Discord and a fake TMDB, at
// a clock the test moves.
type table struct {
	m     *Module
	r     *fake
	db    DB
	clock time.Time
	tmdb  *int
}

func newTable(t *testing.T) *table {
	t.Helper()
	db := pool(t)
	srv, calls := tmdbServer(t)
	m, err := New(context.Background(), slog.New(slog.DiscardHandler), guard.New(), db, "k")
	if err != nil {
		t.Fatal(err)
	}
	m.tmdb.base = srv.URL
	tb := &table{m: m, db: db, tmdb: calls, clock: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)}
	m.now = func() time.Time { return tb.clock }
	tb.r = &fake{guildRoles: []discord.Role{
		{ID: guildID, Name: "@everyone"},
		{ID: 70, Name: "skua", Permissions: discord.PermissionManageRoles, Position: 10},
		{ID: movieRole, Name: "movies", Position: 2, Mentionable: true},
		{ID: hostRole, Name: "steve's nights", Position: 3, Mentionable: true},
	}, myRoles: []snowflake.ID{70}}
	m.rest, m.self = tb.r, selfID
	m.Admin = func(i discord.Interaction) bool {
		mem := i.Member()
		return mem != nil && mem.Permissions.Has(discord.PermissionAdministrator)
	}
	return tb
}

// setUp gives the server a movie channel, a movie role and member 5 as a host.
func (tb *table) setUp(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	s := settings{channel: channelID, movieRole: movieRole, need: 3, of: 5, remind: 60}
	if err := saveSettings(ctx, tb.db, guildID, s); err != nil {
		t.Fatal(err)
	}
	if err := saveHost(ctx, tb.db, guildID, memberID, hostRole); err != nil {
		t.Fatal(err)
	}
	tb.m.set[guildID] = s
	tb.m.hosts[guildID] = map[snowflake.ID]snowflake.ID{memberID: hostRole}
}

// admin makes the interaction's member an administrator.
func admin(p map[string]any) {
	p["member"].(map[string]any)["permissions"] = strconv.FormatInt(int64(discord.PermissionAdministrator), 10)
}

// sub is /movie <name> with options.
func sub(name string, opts []any, edit func(p map[string]any)) func(p map[string]any) {
	return func(p map[string]any) {
		o := map[string]any{"name": name, "type": 1}
		if opts != nil {
			o["options"] = opts
		}
		p["data"].(map[string]any)["options"] = []any{o}
		if edit != nil {
			edit(p)
		}
	}
}

func opt(name string, typ int, v any) map[string]any {
	return map[string]any{"name": name, "type": typ, "value": v}
}

// at is the value a picked time carries back.
func at(t time.Time) string { return "t:" + strconv.FormatInt(t.Unix(), 10) }

func (tb *table) run(t *testing.T, edit func(p map[string]any)) (string, error) {
	t.Helper()
	e, sent := coretest.Event(t, "movie", edit)
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: tb.r}, 0, 0)
	err := tb.m.command(context.Background(), e)
	return tb.said(*sent), err
}

// said is everything replied: the immediate replies and the edits to a
// deferred one.
func (tb *table) said(sent []discord.MessageCreate) string {
	var out []string
	for _, m := range sent {
		if s := strings.TrimSpace(m.Content + "\n" + textOf(m.Components)); s != "" {
			out = append(out, s)
		}
	}
	tb.r.mu.Lock()
	for _, u := range tb.r.answers {
		if u.Components != nil {
			out = append(out, textOf(*u.Components))
		}
	}
	tb.r.answers = nil
	tb.r.mu.Unlock()
	return strings.Join(out, "\n")
}

func (tb *table) press(t *testing.T, customID string, edit func(p map[string]any)) (string, error) {
	t.Helper()
	e, sent := coretest.Button(t, customID, edit)
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: tb.r}, 0, 0)
	err := tb.m.press(context.Background(), e)
	return tb.said(*sent), err
}

// schedule is member 5 scheduling Fight Club for start, in voice.
func (tb *table) schedule(t *testing.T, start time.Time) night {
	t.Helper()
	got, err := tb.run(t, sub("night", []any{opt("film", 3, "tmdb:550"), opt("when", 3, at(start)), opt("voice", 7, voiceID.String())}, func(p map[string]any) {
		p["data"].(map[string]any)["resolved"] = map[string]any{"channels": map[string]any{voiceID.String(): map[string]any{"id": voiceID.String(), "type": 2, "name": "cinema", "permissions": "0"}}}
	}))
	if err != nil || !strings.Contains(got, "Fight Club (1999)** is on for") {
		t.Fatalf("%v %q", err, got)
	}
	ns, err := upcoming(context.Background(), tb.db, guildID, 5)
	if err != nil || len(ns) == 0 {
		t.Fatal(err)
	}
	return ns[len(ns)-1]
}

// textOf is every text in a container, sections included.
func textOf(cs []discord.LayoutComponent) string {
	var out []string
	var walk func(c discord.Component)
	walk = func(c discord.Component) {
		switch c := c.(type) {
		case discord.TextDisplayComponent:
			out = append(out, c.Content)
		case discord.SectionComponent:
			for _, s := range c.Components {
				walk(s)
			}
		case discord.ContainerComponent:
			for _, s := range c.Components {
				walk(s)
			}
		case discord.ActionRowComponent:
			for _, s := range c.Components {
				switch b := s.(type) {
				case discord.ButtonComponent:
					out = append(out, "["+b.Label+"]"+b.CustomID+b.URL)
				}
			}
		case discord.MediaGalleryComponent:
			for _, it := range c.Items {
				out = append(out, "<img "+it.Media.URL+">")
			}
		}
	}
	for _, c := range cs {
		walk(c)
	}
	return strings.Join(out, "\n")
}

func TestTMDB(t *testing.T) {
	srv, calls := tmdbServer(t)
	c := newTMDB("k")
	c.base = srv.URL
	ctx := context.Background()
	films, err := c.search(ctx, "  Fight   club ")
	if err != nil || len(films) != 1 || films[0].Name() != "Fight Club (1999)" {
		t.Fatalf("%v %+v", err, films)
	}
	before := *calls
	if _, err := c.search(ctx, "fight club"); err != nil || *calls != before {
		t.Fatal("a search typed again went to tmdb again")
	}
	if f, err := c.search(ctx, " "); err != nil || f != nil {
		t.Fatal("an empty search asked tmdb")
	}
	f, err := c.film(ctx, 550)
	if err != nil {
		t.Fatal(err)
	}
	if f.Director != "David Fincher" || f.Runtime != 139 || f.Trailer != "official" || len(f.Cast) != 3 || f.Year != 1999 || f.Genres[0] != "drama" {
		t.Fatalf("%+v", f)
	}
	if about(f) != "dir. David Fincher · 2h 19m · drama, thriller, comedy" {
		t.Fatal(about(f))
	}
	if f.Letterboxd() != "https://letterboxd.com/tmdb/550/" || f.TrailerURL() != "https://www.youtube.com/watch?v=official" || !strings.HasSuffix(f.PosterURL(), "/img/w342/p.jpg") {
		t.Fatalf("%s %s %s", f.Letterboxd(), f.TrailerURL(), f.PosterURL())
	}
	if _, err := c.film(ctx, 1); !errors.Is(err, errNotFound) {
		t.Fatalf("a missing film: %v", err)
	}
	if art, err := c.art(ctx, tmdbImage("/b.jpg", "w780")); err != nil || len(art) != 3 {
		t.Fatalf("%v %d", err, len(art))
	}
	if _, err := c.art(ctx, srv.URL+"/nope"); err == nil {
		t.Fatal("a missing image read as art")
	}
	bad := newTMDB("wrong")
	bad.base = srv.URL
	if _, err := bad.film(ctx, 550); err == nil || errors.Is(err, errNotFound) {
		t.Fatalf("a refused key: %v", err)
	}
	// A read token goes as a bearer, never in the URL.
	var auth, key string
	tok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, key = r.Header.Get("Authorization"), r.URL.Query().Get("api_key")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer tok.Close()
	jwt := newTMDB("eyJ.a.b")
	jwt.base = tok.URL
	if _, err := jwt.search(ctx, "x"); err != nil || auth != "Bearer eyJ.a.b" || key != "" {
		t.Fatalf("%v %q %q", err, auth, key)
	}
	// A request that fails never logs the key it carried.
	dead := newTMDB("secretkey")
	dead.base = "http://127.0.0.1:1"
	if _, err := dead.film(ctx, 550); err == nil || strings.Contains(err.Error(), "secretkey") {
		t.Fatalf("%v", err)
	}
	if (Film{Title: "Untitled"}).Name() != "Untitled" || (Film{}).TrailerURL() != "" || length(0) != "" || length(45) != "45m" || runtime(Film{}) != guessRuntime {
		t.Fatal("a film with nothing known")
	}
}

func TestSearchIsKeptBounded(t *testing.T) {
	srv, _ := tmdbServer(t)
	c := newTMDB("k")
	c.base = srv.URL
	for i := range searchKeep + 1 {
		if _, err := c.search(context.Background(), "q"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.found) > searchKeep {
		t.Fatalf("%d searches kept", len(c.found))
	}
}

func TestModuleShape(t *testing.T) {
	m := &Module{}
	if m.Name() != "marquee" || m.Want().Required == 0 || m.Perms()&discord.PermissionManageEvents == 0 {
		t.Fatal("shape")
	}
	h := m.Help()
	if h.Line == "" || strings.ToLower(h.About) != h.About || !strings.Contains(h.About, "tmdb") {
		t.Fatal("help")
	}
	if len(m.Commands()) != 1 || len(m.Components()) != 1 || len(m.Modals()) != 2 {
		t.Fatal("commands")
	}
}

func TestWhenChoices(t *testing.T) {
	now := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	got := whenChoices("", "", now)
	if len(got) == 0 || !strings.Contains(got[0].(discord.AutocompleteChoiceString).Name, "set yours in /remind") {
		t.Fatalf("%+v", got)
	}
	for _, c := range whenChoices("every day at 9", "Europe/Berlin", now) {
		if !strings.HasPrefix(c.(discord.AutocompleteChoiceString).Name, "skua can't read") {
			t.Fatalf("a repeat offered for a night: %+v", c)
		}
	}
	got = whenChoices("fri 8pm", "Europe/Berlin", now)
	if len(got) == 0 || !strings.HasPrefix(got[0].(discord.AutocompleteChoiceString).Value, "t:") {
		t.Fatalf("%+v", got)
	}
}

func TestSettingsAndHosts(t *testing.T) {
	tb := newTable(t)
	// No channel: nights can't be scheduled, and /help says to pick one.
	if r := tb.m.Report(guildID); len(r.Controls) != 5 || !strings.Contains(strings.Join(r.Notes, ""), "no movie channel") {
		t.Fatalf("%+v", r)
	}
	if _, err := tb.run(t, sub("night", []any{opt("film", 3, "tmdb:550"), opt("when", 3, at(tb.clock.Add(time.Hour)))}, admin)); err == nil || !strings.Contains(err.Error(), "movie channel") {
		t.Fatal(err)
	}
	// Only admins change the controls.
	if _, err := tb.press(t, "marquee:channel", func(p map[string]any) {
		p["data"] = map[string]any{"custom_id": "marquee:channel", "component_type": 8, "values": []any{channelID.String()}}
	}); err == nil {
		t.Fatal("a member set the channel")
	}
	got, err := tb.press(t, "marquee:channel", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:channel", "component_type": 8, "values": []any{channelID.String()}}
	})
	if err != nil || !strings.Contains(got, "nights go in <#40>") {
		t.Fatalf("%v %q", err, got)
	}
	if _, err := tb.press(t, "marquee:movierole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:movierole", "component_type": 6, "values": []any{guildID.String()}}
	}); err == nil || !strings.Contains(err.Error(), "never pings everyone") {
		t.Fatalf("everyone as the movie role: %v", err)
	}
	got, err = tb.press(t, "marquee:movierole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:movierole", "component_type": 6, "values": []any{movieRole.String()}}
	})
	if err != nil || !strings.Contains(got, "every night pings <@&60>") || strings.Contains(got, "isn't mentionable") {
		t.Fatalf("%v %q", err, got)
	}
	// A role nobody can mention is said at once: its pings would reach nobody.
	got, _ = tb.press(t, "marquee:movierole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:movierole", "component_type": 6, "values": []any{movieRole.String()},
			"resolved": map[string]any{"roles": map[string]any{movieRole.String(): map[string]any{"id": movieRole.String(), "name": "movies", "mentionable": false}}}}
	})
	if !strings.Contains(got, "isn't mentionable") {
		t.Fatal(got)
	}
	// Kept: a fresh skua reads them back.
	m2, err := New(context.Background(), slog.New(slog.DiscardHandler), guard.New(), tb.db, "k")
	if err != nil || m2.set[guildID].channel != channelID || m2.set[guildID].movieRole != movieRole {
		t.Fatalf("%v %+v", err, m2.set[guildID])
	}
	// Clearing them.
	got, _ = tb.press(t, "marquee:movierole", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:movierole", "component_type": 6, "values": []any{}}
	})
	if !strings.Contains(got, "no movie role") {
		t.Fatal(got)
	}
	got, _ = tb.press(t, "marquee:channel", func(p map[string]any) {
		admin(p)
		p["data"] = map[string]any{"custom_id": "marquee:channel", "component_type": 8, "values": []any{}}
	})
	if !strings.Contains(got, "no movie channel") {
		t.Fatal(got)
	}

	// Hosts: admins only, never a bot, a role made when none is picked.
	member := func(p map[string]any) {
		p["data"].(map[string]any)["resolved"] = map[string]any{
			"users":   map[string]any{"8": map[string]any{"id": "8", "username": "steve", "global_name": "Steve"}, "9": map[string]any{"id": "9", "username": "botty", "bot": true}},
			"members": map[string]any{"8": map[string]any{"nick": "stevie", "joined_at": "2026-01-01T00:00:00Z"}},
		}
	}
	if _, err := tb.run(t, sub("host", []any{opt("member", 6, "8")}, member)); err == nil {
		t.Fatal("a member made a host")
	}
	if _, err := tb.run(t, sub("host", []any{opt("member", 6, "9")}, func(p map[string]any) { admin(p); member(p) })); err == nil || !strings.Contains(err.Error(), "bot") {
		t.Fatalf("a bot as a host: %v", err)
	}
	got, err = tb.run(t, sub("host", []any{opt("member", 6, "8")}, func(p map[string]any) { admin(p); member(p) }))
	if err != nil || !strings.Contains(got, "<@8> hosts now") || !strings.Contains(got, "<@&77>") {
		t.Fatalf("%v %q", err, got)
	}
	if len(tb.r.roles) != 1 || tb.r.roles[0] != "create stevie's nights mentionable=true perms=None" {
		t.Fatalf("%v", tb.r.roles)
	}
	// Made a host again, they keep the role people took.
	if _, err := tb.run(t, sub("host", []any{opt("member", 6, "8")}, func(p map[string]any) { admin(p); member(p) })); err != nil || len(tb.r.roles) != 1 {
		t.Fatalf("%v %v", err, tb.r.roles)
	}
	// A picked role is used as it is.
	got, err = tb.run(t, sub("host", []any{opt("member", 6, "8"), opt("role", 8, hostRole.String())}, func(p map[string]any) {
		admin(p)
		member(p)
		p["data"].(map[string]any)["resolved"].(map[string]any)["roles"] = map[string]any{hostRole.String(): map[string]any{"id": hostRole.String(), "name": "steve's nights"}}
	}))
	if err != nil || !strings.Contains(got, "<@&61>") || len(tb.r.roles) != 1 || tb.m.hostRole(guildID, 8) != hostRole {
		t.Fatalf("%v %q %v", err, got, tb.r.roles)
	}
	if _, err := tb.run(t, sub("host", []any{opt("member", 6, "8"), opt("role", 8, guildID.String())}, func(p map[string]any) {
		admin(p)
		member(p)
		p["data"].(map[string]any)["resolved"].(map[string]any)["roles"] = map[string]any{guildID.String(): map[string]any{"id": guildID.String(), "name": "@everyone"}}
	})); err == nil {
		t.Fatal("everyone as a host's role")
	}
	// Without manage roles skua says so, for a host who has no role yet.
	delete(tb.m.hosts[guildID], 8)
	tb.r.failRole = forbiddenErr()
	got, _ = tb.run(t, sub("host", []any{opt("member", 6, "8")}, func(p map[string]any) { admin(p); member(p) }))
	if !strings.Contains(got, "manage roles") {
		t.Fatal(got)
	}
	tb.r.failRole = nil
	got, err = tb.run(t, sub("host", []any{opt("member", 6, "8"), opt("remove", 5, true)}, func(p map[string]any) { admin(p); member(p) }))
	if err != nil || !strings.Contains(got, "isn't a host any more") || tb.m.isHost(guildID, 8) {
		t.Fatalf("%v %q", err, got)
	}
}

func TestNightFromStartToEnd(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	start := tb.clock.Add(2 * time.Hour)
	n := tb.schedule(t, start)
	if n.host != memberID || n.voice != voiceID || !n.end.Equal(start.Add(139*time.Minute+slack)) || n.card == 0 || n.event == 0 {
		t.Fatalf("%+v", n)
	}
	// The card pings the host's role and the movie role, and nobody else.
	if len(tb.r.posts) != 1 || tb.r.postedTo[0] != channelID {
		t.Fatalf("%d posts", len(tb.r.posts))
	}
	card := tb.r.posts[0]
	if am := card.AllowedMentions; am == nil || len(am.Parse) != 0 || !slices.Equal(am.Roles, []snowflake.ID{hostRole, movieRole}) {
		t.Fatalf("mentions %+v", card.AllowedMentions)
	}
	text := textOf(card.Components)
	for _, want := range []string{"<@&61> <@&60>", "## Fight Club (1999)", "-# Mischief. Mayhem. Soap.", "**starts** <t:", "dir. David Fincher", "**host** <@5> · **in** <#41>", "[log on letterboxd]http", "/film/fight-club/", "**letterboxd** ★★★★½ 4.3", "[trailer]", "[ping me]marquee:role:61", "/img/w1280/b.jpg", "[start now]marquee:night:"} {
		if !strings.Contains(text, want) {
			t.Fatalf("card lacks %q:\n%s", want, text)
		}
	}
	// The event: in the voice channel, the backdrop its cover.
	ev := tb.r.events[0]
	if ev.EntityType != discord.ScheduledEventEntityTypeVoice || ev.ChannelID != voiceID || ev.Image == nil || !ev.ScheduledStartTime.Equal(start) || !strings.Contains(ev.Description, "/film/fight-club/") || !strings.Contains(ev.Description, "★★★★½ 4.3 on letterboxd") {
		t.Fatalf("%+v", ev)
	}
	// Its edit links the event, and never pings.
	if len(tb.r.edits) != 1 || !strings.Contains(textOf(*tb.r.edits[0].Components), "[event]https://discord.com/events/3/") || tb.r.edits[0].AllowedMentions == nil || len(tb.r.edits[0].AllowedMentions.Roles) != 0 {
		t.Fatalf("%+v", tb.r.edits)
	}
	if r := tb.m.Report(guildID); !strings.Contains(r.Rows[len(r.Rows)-1][1], "<t:") {
		t.Fatalf("report %+v", r.Rows)
	}

	// Before its time, the clock leaves it be.
	ctx := context.Background()
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	if len(tb.r.posts) != 1 {
		t.Fatal("started early")
	}
	// At its time: the start ping, the thread, the event live.
	tb.clock = start
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	if len(tb.r.posts) != 2 {
		t.Fatalf("%d posts", len(tb.r.posts))
	}
	ping := tb.r.posts[1]
	if !strings.Contains(ping.Content, "<@&61> <@&60>") || !strings.Contains(ping.Content, "**Fight Club (1999)** is starting in <#41>") || ping.MessageReference == nil || *ping.MessageReference.MessageID != n.card {
		t.Fatalf("%+v", ping)
	}
	if !slices.Equal(ping.AllowedMentions.Roles, []snowflake.ID{hostRole, movieRole}) {
		t.Fatal("the start ping's mentions")
	}
	if len(tb.r.threads) != 1 || tb.r.threads[0] != "Fight Club (1999) (spoilers)" {
		t.Fatalf("%v", tb.r.threads)
	}
	if len(tb.r.updates) != 1 || *tb.r.updates[0].Status != discord.ScheduledEventStatusActive {
		t.Fatalf("%+v", tb.r.updates)
	}
	got, _ := getNight(ctx, tb.db, n.id)
	if got.state != live {
		t.Fatal(got.state)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "now showing") || !strings.Contains(last, "[end]") {
		t.Fatal(last)
	}
	// Ticking again doesn't start it twice.
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	if len(tb.r.posts) != 2 {
		t.Fatal("started twice")
	}
	// At its end: the event done, the card shown, off the clock.
	tb.clock = got.end
	tb.m.due(ctx)
	waitIdle(t, tb.m)
	got, _ = getNight(ctx, tb.db, n.id)
	if got.state != done || *tb.r.updates[1].Status != discord.ScheduledEventStatusCompleted {
		t.Fatalf("%s %+v", got.state, tb.r.updates)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "shown") || strings.Contains(last, "[end]") || strings.Contains(last, "[event]") {
		t.Fatal(last)
	}
	tb.m.mu.Lock()
	_, held := tb.m.nights[n.id]
	tb.m.mu.Unlock()
	if held {
		t.Fatal("a done night still on the clock")
	}
}

// waitIdle waits for the clock's steps to finish.
func waitIdle(t *testing.T, m *Module) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		n := len(m.busy) + len(m.reminding)
		m.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the clock never settled")
}

// A night skua slept through ends without a ping for a film that's over.
func TestSleptThroughNightEndsQuietly(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	tb.clock = n.end.Add(time.Minute)
	// Another skua's deploy: the clock reloads before it steps.
	if err := tb.m.refill(context.Background()); err != nil {
		t.Fatal(err)
	}
	tb.m.due(context.Background())
	waitIdle(t, tb.m)
	if len(tb.r.posts) != 1 || len(tb.r.threads) != 0 {
		t.Fatalf("pinged %d, threads %v", len(tb.r.posts), tb.r.threads)
	}
	got, _ := getNight(context.Background(), tb.db, n.id)
	if got.state != missed || *tb.r.updates[0].Status != discord.ScheduledEventStatusCancelled {
		t.Fatalf("%s %+v", got.state, tb.r.updates)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "skua was away") || strings.Contains(last, "[ping me]") {
		t.Fatal(last)
	}
	// Over is over: a stale end press doesn't end it again.
	if err := tb.m.finish(context.Background(), got); !errors.Is(err, errGone) {
		t.Fatalf("ended a missed night: %v", err)
	}
}

// Of two skuas, the one that claims a step takes it; the other does nothing.
func TestClaimIsOnce(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	ctx := context.Background()
	if _, err := claim(ctx, tb.db, n.id, scheduled, live, tb.clock); err != nil {
		t.Fatal(err)
	}
	if _, err := claim(ctx, tb.db, n.id, scheduled, live, tb.clock); !errors.Is(err, errGone) {
		t.Fatalf("claimed twice: %v", err)
	}
	if err := tb.m.begin(ctx, n); !errors.Is(err, errGone) {
		t.Fatalf("began a night another skua began: %v", err)
	}
	if len(tb.r.posts) != 1 {
		t.Fatal("pinged for a night another skua began")
	}
}

func TestNightControls(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(3*time.Hour))
	nid := strconv.FormatInt(n.id, 10)
	other := func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": "99", "username": "other"}
	}
	if _, err := tb.press(t, "marquee:night:"+nid+":cancel", other); err == nil || !strings.Contains(err.Error(), "only the night's host") {
		t.Fatalf("someone else called it off: %v", err)
	}
	if _, err := tb.press(t, "marquee:night:999999:cancel", nil); err == nil {
		t.Fatal("a night that doesn't exist")
	}
	if _, err := tb.press(t, "marquee:night:x:cancel", nil); err == nil {
		t.Fatal("a bad id")
	}
	// Move: a form, then a new time, the event moved with it.
	e, _ := coretest.Button(t, "marquee:night:"+nid+":move", nil)
	var modal discord.ModalCreate
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		modal, _ = d.(discord.ModalCreate)
		return nil
	}
	if err := tb.m.press(context.Background(), e); err != nil || modal.CustomID != moveID+":"+nid {
		t.Fatalf("%v %+v", err, modal)
	}
	submit := func(text string, edit func(p map[string]any)) (string, error) {
		e, sent := coretest.Modal(t, moveID+":"+nid, map[string]string{"when": text}, edit)
		err := tb.m.moved(context.Background(), e)
		return tb.said(*sent), err
	}
	if _, err := submit("whenever", nil); err == nil {
		t.Fatal("an unreadable time")
	}
	if _, err := submit("tomorrow 8pm", other); err == nil {
		t.Fatal("someone else moved it")
	}
	if _, err := submit("in 10s", nil); err == nil {
		t.Fatal("moved to now")
	}
	got, err := submit("tomorrow 9pm", nil)
	moved := time.Date(2026, 12, 2, 21, 0, 0, 0, time.UTC)
	if err != nil || !strings.Contains(got, "moved to <t:"+strconv.FormatInt(moved.Unix(), 10)) {
		t.Fatalf("%v %q", err, got)
	}
	if u := tb.r.updates[len(tb.r.updates)-1]; u.ScheduledStartTime == nil || !u.ScheduledStartTime.Equal(moved) {
		t.Fatalf("%+v", u)
	}
	// Start now, by the host, before its time.
	got, err = tb.press(t, "marquee:night:"+nid+":start", nil)
	if err != nil || !strings.Contains(got, "started") || len(tb.r.posts) != 2 {
		t.Fatalf("%v %q", err, got)
	}
	// Started early, it runs from now: the event's end comes with it.
	if early, _ := getNight(context.Background(), tb.db, n.id); !early.start.Equal(tb.clock) || !early.end.Equal(tb.clock.Add(139*time.Minute+slack)) {
		t.Fatalf("%+v", early)
	}
	if u := tb.r.updates[len(tb.r.updates)-1]; u.ScheduledEndTime == nil || !u.ScheduledEndTime.Equal(tb.clock.Add(139*time.Minute+slack)) {
		t.Fatalf("%+v", u)
	}
	if _, err := tb.press(t, "marquee:night:"+nid+":move", nil); err == nil {
		t.Fatal("moved a night already on")
	}
	got, _ = tb.press(t, "marquee:night:"+nid+":start", nil)
	if !strings.Contains(got, "already moved on") {
		t.Fatal(got)
	}
	// End, by an admin.
	got, err = tb.press(t, "marquee:night:"+nid+":end", func(p map[string]any) { other(p); admin(p) })
	if err != nil || !strings.Contains(got, "ended") {
		t.Fatalf("%v %q", err, got)
	}
	// Call off a second night.
	n2 := tb.schedule(t, tb.clock.Add(5*time.Hour))
	got, err = tb.press(t, "marquee:night:"+strconv.FormatInt(n2.id, 10)+":cancel", nil)
	if err != nil || !strings.Contains(got, "called off") {
		t.Fatalf("%v %q", err, got)
	}
	if last := textOf(*tb.r.edits[len(tb.r.edits)-1].Components); !strings.Contains(last, "called off") || strings.Contains(last, "ping me") {
		t.Fatal(last)
	}
	if got, err := tb.press(t, "marquee:night:"+nid+":rewind", nil); err != nil || !strings.Contains(got, "older skua") {
		t.Fatal(err, got)
	}
}

func TestScheduleRefusals(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	later := at(tb.clock.Add(time.Hour))
	other := func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": "99", "username": "other"}
	}
	cases := []struct {
		opts []any
		edit func(p map[string]any)
		want string
	}{
		{[]any{opt("film", 3, "tmdb:550"), opt("when", 3, later)}, other, "only hosts"},
		{[]any{opt("film", 3, "tmdb:550"), opt("when", 3, later), opt("host", 6, "8")}, func(p map[string]any) {
			p["data"].(map[string]any)["resolved"] = map[string]any{"users": map[string]any{"8": map[string]any{"id": "8", "username": "s"}}}
		}, "only admins"},
		{[]any{opt("film", 3, "tmdb:550"), opt("when", 3, "every day at 9")}, nil, "one time"},
		{[]any{opt("film", 3, "tmdb:550"), opt("when", 3, at(tb.clock.Add(10*time.Second)))}, nil, "between a minute"},
		{[]any{opt("film", 3, "tmdb:550"), opt("when", 3, later), opt("zone", 3, "Mars/Olympus")}, nil, "timezone"},
	}
	for _, c := range cases {
		if _, err := tb.run(t, sub("night", c.opts, c.edit)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.want, err)
		}
	}
	// Typed and sent without picking from the list: read as /remind reads it,
	// and a title that's a number is a title.
	got, err := tb.run(t, sub("night", []any{opt("film", 3, "1999"), opt("when", 3, "tomorrow 8pm")}, nil))
	if err != nil || !strings.Contains(got, "Fight Club (1999)** is on for <t:"+strconv.FormatInt(time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC).Unix(), 10)) {
		t.Fatalf("%v %q", err, got)
	}
	// A film TMDB doesn't have is said after the press is acknowledged.
	got, err = tb.run(t, sub("night", []any{opt("film", 3, "nothing at all"), opt("when", 3, later)}, nil))
	if err != nil || !strings.Contains(got, "tmdb has no film called") {
		t.Fatalf("%v %q", err, got)
	}
	// A channel skua can't post in: no night is left behind.
	tb.r.failPost = forbiddenErr()
	got, _ = tb.run(t, sub("night", []any{opt("film", 3, "fight club"), opt("when", 3, later)}, nil))
	if !strings.Contains(got, "can't post in <#40>") {
		t.Fatal(got)
	}
	if ns, _ := upcoming(context.Background(), tb.db, guildID, 5); len(ns) != 1 {
		t.Fatalf("a night nobody heard of: %+v", ns)
	}
	tb.r.failPost = nil
	// Without manage events the night goes on, and /help says why there's no event.
	tb.r.failEvent = forbiddenErr()
	got, _ = tb.run(t, sub("night", []any{opt("film", 3, "tmdb:550"), opt("when", 3, later), opt("zone", 3, "Europe/Berlin")}, nil))
	if !strings.Contains(got, "no event: skua needs manage events") {
		t.Fatal(got)
	}
	if r := tb.m.Report(guildID); !strings.Contains(strings.Join(r.Notes, ""), "manage events") {
		t.Fatalf("%+v", r.Notes)
	}
	// An admin schedules for any member, without the voice channel: an
	// event out of discord.
	tb.r.failEvent = nil
	_, err = tb.run(t, sub("night", []any{opt("film", 3, "tmdb:550"), opt("when", 3, later), opt("host", 6, "8")}, func(p map[string]any) {
		admin(p)
		p["data"].(map[string]any)["resolved"] = map[string]any{"users": map[string]any{"8": map[string]any{"id": "8", "username": "s"}}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	ev := tb.r.events[len(tb.r.events)-1]
	if ev.EntityType != discord.ScheduledEventEntityTypeExternal || ev.EntityMetaData == nil || ev.ScheduledEndTime == nil {
		t.Fatalf("%+v", ev)
	}
	// Member 8 hosts nothing: only the movie role is pinged.
	if am := tb.r.posts[len(tb.r.posts)-1].AllowedMentions; !slices.Equal(am.Roles, []snowflake.ID{movieRole}) {
		t.Fatalf("%+v", am)
	}
}

// A thread skua can't open is noted; the night goes on.
func TestStartWithoutThreads(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	tb.r.failThread = forbiddenErr()
	tb.r.failEdit = &rest.Error{Response: &http.Response{StatusCode: http.StatusNotFound}}
	if err := tb.m.begin(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	if r := tb.m.Report(guildID); !strings.Contains(strings.Join(r.Notes, ""), "create public threads") {
		t.Fatalf("%+v", r.Notes)
	}
}

func TestRoles(t *testing.T) {
	tb := newTable(t)
	if _, err := tb.press(t, "marquee:roles", nil); err == nil {
		t.Fatal("roles offered with none set")
	}
	tb.setUp(t)
	got, err := tb.press(t, "marquee:roles", func(p map[string]any) {
		p["member"].(map[string]any)["roles"] = []any{movieRole.String()}
	})
	if err != nil || !strings.Contains(got, "● <@&60> · every night") || !strings.Contains(got, "○ <@&61> · a host's nights") || !strings.Contains(got, "[movies]marquee:role:60") || !strings.Contains(got, "[steve's nights]marquee:role:61") {
		t.Fatalf("%v %q", err, got)
	}
	// A role marquee doesn't hand out can't be taken through it.
	if _, err := tb.press(t, "marquee:role:70", nil); err == nil {
		t.Fatal("took skua's own role")
	}
	got, err = tb.press(t, "marquee:role:61", nil)
	if err != nil || !strings.Contains(got, "you'll be pinged with <@&61>") || tb.r.roles[0] != "add 61" || tb.r.reasons[0] != "marquee: the member asked" {
		t.Fatalf("%v %q %v", err, got, tb.r.roles)
	}
	got, err = tb.press(t, "marquee:role:61", func(p map[string]any) {
		p["member"].(map[string]any)["roles"] = []any{hostRole.String()}
	})
	if err != nil || !strings.Contains(got, "no more pings") || tb.r.roles[1] != "remove 61" {
		t.Fatalf("%v %q", err, got)
	}
	// A role that gained permissions isn't handed out.
	tb.r.guildRoles[3].Permissions = discord.PermissionKickMembers
	got, _ = tb.press(t, "marquee:role:61", nil)
	if !strings.Contains(got, "can't hand out that role") {
		t.Fatal(got)
	}
	tb.r.guildRoles[3].Permissions = 0
	// Nor one with a channel denial dropped.
	var denied discord.GuildTextChannel
	if err := json.Unmarshal([]byte(`{"id":"40","type":0,"guild_id":"3","permission_overwrites":[{"id":"61","type":0,"allow":"0","deny":"1024"}]}`), &denied); err != nil {
		t.Fatal(err)
	}
	tb.r.channels = []discord.GuildChannel{denied}
	got, _ = tb.press(t, "marquee:role:61", func(p map[string]any) {
		p["member"].(map[string]any)["roles"] = []any{hostRole.String()}
	})
	if !strings.Contains(got, "can't be dropped") {
		t.Fatal(got)
	}
	tb.r.channels = nil
	tb.r.failRole = forbiddenErr()
	got, _ = tb.press(t, "marquee:role:61", nil)
	if !strings.Contains(got, "manage roles above it") {
		t.Fatal(got)
	}
	if _, err := tb.press(t, "marquee:wat", nil); err == nil || !strings.Contains(err.Error(), "older skua") {
		t.Fatal(err)
	}
}

func TestNextAndFilm(t *testing.T) {
	tb := newTable(t)
	got, err := tb.run(t, sub("next", nil, nil))
	if err != nil || !strings.Contains(got, "nothing's scheduled") {
		t.Fatalf("%v %q", err, got)
	}
	tb.setUp(t)
	tb.schedule(t, tb.clock.Add(time.Hour))
	tb.schedule(t, tb.clock.Add(26*time.Hour))
	text, err := tb.run(t, sub("next", nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "### Fight Club (1999)") || !strings.Contains(text, "**Fight Club (1999)** <t:") || !strings.Contains(text, "[ping me for]marquee:roles") {
		t.Fatal(text)
	}
	// /movie film: the card, public.
	got, err = tb.run(t, sub("film", []any{opt("film", 3, "tmdb:550")}, nil))
	if err != nil || !strings.Contains(got, "Mischief. Mayhem. Soap.") {
		t.Fatalf("%v %q", err, got)
	}
	got, _ = tb.run(t, sub("film", []any{opt("film", 3, "tmdb:1")}, nil))
	if !strings.Contains(got, "no film with that id") {
		t.Fatal(got)
	}
	if _, err := tb.run(t, sub("nope", nil, nil)); err == nil {
		t.Fatal("an unknown subcommand")
	}
	if _, err := tb.run(t, func(p map[string]any) { delete(p, "guild_id") }); err == nil {
		t.Fatal("ran outside a server")
	}
	// The film card on its own.
	f, _ := tb.m.film(context.Background(), 550)
	card := textOf([]discord.LayoutComponent{filmCard(f, "")})
	if !strings.Contains(card, "**letterboxd** ★★★★½ 4.3 · **tmdb** 8.4/10") || !strings.Contains(card, "/film/fight-club/") || !strings.Contains(card, "**with** Edward Norton, Brad Pitt, Helena Bonham Carter") {
		t.Fatal(card)
	}
}

// A film is asked of TMDB once: then it's in memory, then in the database.
func TestFilmIsKept(t *testing.T) {
	tb := newTable(t)
	ctx := context.Background()
	if _, err := tb.m.film(ctx, 550); err != nil {
		t.Fatal(err)
	}
	before := *tb.tmdb
	if _, err := tb.m.film(ctx, 550); err != nil || *tb.tmdb != before {
		t.Fatal("asked tmdb again for a film in memory")
	}
	clear(tb.m.films)
	if f, err := tb.m.film(ctx, 550); err != nil || f.Title != "Fight Club" || *tb.tmdb != before {
		t.Fatal("asked tmdb again for a film it kept")
	}
	// Stale and TMDB down: the kept one still does.
	clear(tb.m.films)
	tb.clock = tb.clock.Add(filmFresh + time.Hour)
	tb.m.tmdb.base = "http://127.0.0.1:1"
	if f, err := tb.m.film(ctx, 550); err != nil || f.Title != "Fight Club" {
		t.Fatal(err)
	}
	if _, err := tb.m.film(ctx, 551); err == nil {
		t.Fatal("a film nobody has")
	}
	for i := range 1100 {
		tb.m.remember(Film{ID: int64(i)})
	}
	if len(tb.m.films) > 1024 {
		t.Fatal("films kept without bound")
	}
}

func TestSuggest(t *testing.T) {
	tb := newTable(t)
	ask := func(focused string, opts []any) []discord.AutocompleteChoice {
		t.Helper()
		raw := map[string]any{
			"id": "1", "application_id": "2", "type": 4, "token": "t", "version": 1, "guild_id": "3",
			"channel": map[string]any{"id": "4", "type": 0},
			"member":  map[string]any{"user": map[string]any{"id": "5", "username": "m"}, "permissions": "0", "roles": []any{}, "joined_at": "2026-01-01T00:00:00Z"},
			"data":    map[string]any{"id": "6", "name": "movie", "type": 1, "options": []any{map[string]any{"name": "night", "type": 1, "options": opts}}},
		}
		for _, o := range opts {
			if o.(map[string]any)["name"] == focused {
				o.(map[string]any)["focused"] = true
			}
		}
		b, _ := json.Marshal(raw)
		var i discord.AutocompleteInteraction
		if err := json.Unmarshal(b, &i); err != nil {
			t.Fatal(err)
		}
		var got []discord.AutocompleteChoice
		e := &events.AutocompleteInteractionCreate{
			GenericEvent: events.NewGenericEvent(&bot.Client{}, 0, 0), AutocompleteInteraction: i,
			Respond: func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
				got = d.(discord.AutocompleteResult).Choices
				return nil
			},
		}
		tb.m.OnEvent(e)
		return got
	}
	got := ask("film", []any{opt("film", 3, "fight")})
	if len(got) != 1 || got[0].(discord.AutocompleteChoiceString).Value != "tmdb:550" {
		t.Fatalf("%+v", got)
	}
	// A vote's films are films too.
	if got := ask("a", []any{opt("a", 3, "fight")}); len(got) != 1 || got[0].(discord.AutocompleteChoiceString).Value != "tmdb:550" {
		t.Fatalf("%+v", got)
	}
	if got := ask("zone", []any{opt("zone", 3, "berlin")}); len(got) == 0 {
		t.Fatal("no zones")
	}
	if got := ask("when", []any{opt("when", 3, "fri 8pm"), opt("zone", 3, "Europe/Berlin")}); len(got) == 0 || !strings.HasPrefix(got[0].(discord.AutocompleteChoiceString).Value, "t:") {
		t.Fatalf("%+v", got)
	}
	if got := ask("voice", []any{opt("voice", 3, "")}); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

// Leaving a server forgets it, and calls its nights off.
func TestGuildLeave(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	n := tb.schedule(t, tb.clock.Add(time.Hour))
	tb.m.OnEvent(&events.GuildLeave{GenericGuild: &events.GenericGuild{GuildID: guildID}})
	if tb.m.isHost(guildID, memberID) || tb.m.settingsOf(guildID).channel != 0 {
		t.Fatal("kept a server it left")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := getNight(context.Background(), tb.db, n.id); got.state == cancelled {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a night in a server skua left is still on")
}

// The clock runs until its context ends, and starts nothing before Ready.
func TestRun(t *testing.T) {
	tb := newTable(t)
	tb.setUp(t)
	tb.schedule(t, tb.clock.Add(time.Hour))
	tb.clock = tb.clock.Add(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { tb.m.run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		tb.r.mu.Lock()
		n := len(tb.r.posts)
		tb.r.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the clock never started the night")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	// The night's step runs on past the clock: let it end before the test
	// changes what it reads and the cleanup puts back the URLs.
	for {
		tb.m.mu.Lock()
		n := len(tb.m.busy) + len(tb.m.reminding)
		tb.m.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the night's step never ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Not connected yet: a step waits.
	tb.m.rest = nil
	if err := tb.m.step(context.Background(), night{state: scheduled}); err != nil {
		t.Fatal(err)
	}
	if err := tb.m.answer(context.Background(), 2, "t", tellOr(errors.New("x"), "y")); err == nil {
		t.Fatal("answered while not connected")
	}
}

// Every ping is exactly the roles meant, with no role twice.
func TestPings(t *testing.T) {
	m := &Module{set: map[snowflake.ID]settings{guildID: {movieRole: movieRole}}, hosts: map[snowflake.ID]map[snowflake.ID]snowflake.ID{guildID: {memberID: movieRole}}}
	if got := m.pings(night{guild: guildID, host: memberID}); !slices.Equal(got, []snowflake.ID{movieRole}) {
		t.Fatalf("%v", got)
	}
	line, am := pingLine(nil, "hi")
	if line != "hi" || am.Roles != nil || len(am.Parse) != 0 {
		t.Fatalf("%q %+v", line, am)
	}
	if !errors.Is(core.Tell("x"), core.Tell("x")) {
		t.Fatal("tell")
	}
}

func TestStars(t *testing.T) {
	for r, want := range map[float64]string{4.27: "★★★★½", 4.24: "★★★★", 0.5: "½", 5: "★★★★★", 3.75: "★★★★"} {
		if got := stars(r); got != want {
			t.Errorf("%v: %q", r, got)
		}
	}
	if ratings(Film{}) != "" || ratings(Film{Score: 7}) != "**tmdb** 7.0/10" {
		t.Fatal(ratings(Film{Score: 7}))
	}
	// A film Letterboxd has no page or no rating for goes without.
	srv, _ := tmdbServer(t)
	c := newTMDB("k")
	if page, avg := c.letterboxd(context.Background(), 1); page != "" || avg != 0 {
		t.Fatalf("%q %v", page, avg)
	}
	if page, avg := c.letterboxd(context.Background(), 550); page != srv.URL+"/film/fight-club/" || avg != 4.27 {
		t.Fatalf("%q %v", page, avg)
	}
}
