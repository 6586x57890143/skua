package fair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	"github.com/6586x57890143/skua/internal/pixel"
	"github.com/6586x57890143/skua/internal/store"
)

// Most tests don't look at the ladder, so it's a stub; those that do
// switch it back on.
func TestMain(m *testing.M) {
	pixel.Draft.Store(true)
	os.Exit(m.Run())
}

// The ids coretest's interactions carry, and the rest of the server: stall
// i's role is 100+i and its channel 200+i.
const (
	guildID  = snowflake.ID(3)
	memberID = snowflake.ID(5)
	selfID   = snowflake.ID(2)
	myRole   = snowflake.ID(70)
	category = snowflake.ID(80)
	fairCh   = snowflake.ID(81)
	callsCh  = snowflake.ID(82)
	otherCh  = snowflake.ID(83)
)

func roleOf(i int) snowflake.ID    { return snowflake.ID(100 + i) }
func channelOf(i int) snowflake.ID { return snowflake.ID(200 + i) }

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
	if err := dropServer(ctx, p, guildID); err != nil {
		t.Fatal(err)
	}
	return p
}

// fake is Discord: a server whose members' roles really change.
type fake struct {
	rest.Rest
	mu       sync.Mutex
	next     snowflake.ID
	members  map[snowflake.ID]*discord.Member
	roles    []discord.Role
	channels []discord.GuildChannel
	posts    map[snowflake.ID][]discord.MessageCreate
	edits    int
	edited   map[snowflake.ID]discord.MessageUpdate // the last edit of each message
	editedIn map[snowflake.ID]snowflake.ID          // and the channel it's in
	answers  []discord.MessageUpdate
	adds     int
	gone     map[snowflake.ID]bool // who left since the list was read
	failAdd  error
	// failStrip refuses taking a role off, failCh posting in one channel,
	// and onAdd is told of each role given.
	failStrip error
	failCh    snowflake.ID
	onAdd     func(n int)
	failPost  error
	failEdit  error
	// history is each channel's last messages, newest first.
	history    map[snowflake.ID][]discord.Message
	deleted    map[snowflake.ID]bool
	failDelete error
	deleted    int // roles deleted, so no id is used twice
}

func (f *fake) GetMessages(ch, _, _, _ snowflake.ID, _ int, _ ...rest.RequestOpt) ([]discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.history[ch], nil
}

func (f *fake) DeleteMessage(_, msg snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failDelete != nil {
		return f.failDelete
	}
	if f.deleted == nil {
		f.deleted = map[snowflake.ID]bool{}
	}
	f.deleted[msg] = true
	return nil
}

func (f *fake) GetMembers(_ snowflake.ID, limit int, after snowflake.ID, _ ...rest.RequestOpt) ([]discord.Member, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []discord.Member
	for id, m := range f.members {
		if id > after {
			c := *m
			c.RoleIDs = slices.Clone(m.RoleIDs)
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b discord.Member) int { return int(a.User.ID) - int(b.User.ID) })
	return out[:min(limit, len(out))], nil
}

// GetMember is a member as they stand, or anyone else as skua herself.
func (f *fake) GetMember(_, user snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.members[user]; ok {
		c := *m
		c.RoleIDs = slices.Clone(m.RoleIDs)
		c.User.Discriminator = "0" // as Discord sends it; the picture's address needs it
		return &c, nil
	}
	return &discord.Member{User: discord.User{ID: user, Discriminator: "0"}, RoleIDs: []snowflake.ID{myRole}}, nil
}

func (f *fake) GetRoles(snowflake.ID, ...rest.RequestOpt) ([]discord.Role, error) {
	return f.roles, nil
}

func (f *fake) GetGuildChannels(snowflake.ID, ...rest.RequestOpt) ([]discord.GuildChannel, error) {
	return f.channels, nil
}

// CreateRole makes a role, given an id after every other.
func (f *fake) CreateRole(_ snowflake.ID, c discord.RoleCreate, _ ...rest.RequestOpt) (*discord.Role, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := discord.Role{ID: snowflake.ID(900 + len(f.roles) + f.deleted), Name: c.Name, Color: c.Color}
	f.roles = append(f.roles, r)
	return &r, nil
}

func (f *fake) AddMemberRole(_, user, role snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAdd != nil {
		return f.failAdd
	}
	if f.gone[user] {
		return unknownMember()
	}
	if !slices.ContainsFunc(f.roles, func(r discord.Role) bool { return r.ID == role }) {
		return answer(http.StatusNotFound)
	}
	f.adds++
	if f.onAdd != nil {
		f.onAdd(f.adds)
	}
	f.members[user].RoleIDs = append(f.members[user].RoleIDs, role)
	return nil
}

func (f *fake) RemoveMemberRole(_, user, role snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failStrip != nil {
		return f.failStrip
	}
	m := f.members[user]
	m.RoleIDs = slices.DeleteFunc(m.RoleIDs, func(r snowflake.ID) bool { return r == role })
	return nil
}

func (f *fake) CreateMessage(ch snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPost != nil {
		return nil, f.failPost
	}
	if f.failCh == ch {
		return nil, answer(http.StatusInternalServerError)
	}
	f.next++
	f.posts[ch] = append(f.posts[ch], m)
	return &discord.Message{ID: 1000 + f.next, ChannelID: ch}, nil
}

func (f *fake) UpdateMessage(ch, msg snowflake.ID, u discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEdit != nil {
		return nil, f.failEdit
	}
	f.edits++
	if f.edited == nil {
		f.edited, f.editedIn = map[snowflake.ID]discord.MessageUpdate{}, map[snowflake.ID]snowflake.ID{}
	}
	f.edited[msg], f.editedIn[msg] = u, ch
	return &discord.Message{}, nil
}

func (f *fake) UpdateInteractionResponse(_ snowflake.ID, _ string, u discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, u)
	return &discord.Message{}, nil
}

func unknownMember() error {
	return &rest.Error{Code: rest.JSONErrorCodeUnknownMember, Response: &http.Response{StatusCode: http.StatusNotFound}}
}

func answer(code int) error {
	return &rest.Error{Response: &http.Response{StatusCode: code}}
}

// fixture is the fair on a test database and a fake server, at a clock the
// test moves.
type fixture struct {
	m     *Module
	r     *fake
	db    DB
	clock time.Time
	regs  map[snowflake.ID]int
	// avatars is every profile picture asked for.
	avatars []string
}

// channel is a text channel as Discord sends it, with one role's overwrite.
func channel(t *testing.T, id, parent snowflake.ID, name string, over string) discord.GuildChannel {
	t.Helper()
	var ch discord.GuildTextChannel
	raw := fmt.Sprintf(`{"id":"%d","type":0,"guild_id":"3","parent_id":"%d","name":%q,"permission_overwrites":[%s]}`, id, parent, name, over)
	if err := json.Unmarshal([]byte(raw), &ch); err != nil {
		t.Fatal(err)
	}
	return ch
}

func over(id snowflake.ID, typ int, allow, deny discord.Permissions) string {
	return fmt.Sprintf(`{"id":"%d","type":%d,"allow":"%d","deny":"%d"}`, id, typ, allow, deny)
}

// names are the server's own, decorated as people do.
var names = [Stalls]string{"Candy Canes", "🍪 gingerbread", "Milk and Cookies", "Reindeers", "snow-globes", "Snowflakes", "Stockings", "Trees", "Wreaths"}

const everyoneCan = discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionAttachFiles | discord.PermissionReadMessageHistory

func newFixture(t *testing.T) *fixture {
	t.Helper()
	fx := &fixture{db: pool(t), clock: opening.Add(-48 * time.Hour), regs: map[snowflake.ID]int{}}
	m, err := New(context.Background(), slog.New(slog.DiscardHandler), guard.New(), fx.db,
		func(context.Context, snowflake.ID) (map[snowflake.ID]int, error) { return fx.regs, nil })
	if err != nil {
		t.Fatal(err)
	}
	fx.m = m
	fx.r = &fake{members: map[snowflake.ID]*discord.Member{}, posts: map[snowflake.ID][]discord.MessageCreate{}, gone: map[snowflake.ID]bool{}}
	fx.r.roles = []discord.Role{
		{ID: guildID, Name: "@everyone", Permissions: everyoneCan},
		{ID: myRole, Name: "skua", Permissions: discord.PermissionManageRoles, Position: 50},
	}
	hidden := over(guildID, 0, 0, discord.PermissionViewChannel)
	fx.r.channels = []discord.GuildChannel{
		channel(t, fairCh, 0, "fair", ""), channel(t, callsCh, 0, "general", ""),
		channel(t, otherCh, 0, "trees-talk", ""), // outside the category
	}
	for i, name := range names {
		fx.r.roles = append(fx.r.roles, discord.Role{ID: roleOf(i), Name: name, Position: 5 + i})
		fx.r.channels = append(fx.r.channels, channel(t, channelOf(i), category, strings.ReplaceAll(strings.ToLower(name), " ", "-"),
			hidden+","+over(roleOf(i), 0, discord.PermissionViewChannel|discord.PermissionSendMessages, 0)+","+over(selfID, 1, discord.PermissionViewChannel, 0)))
	}
	fx.wire(m)
	return fx
}

// wire stands m up on the fixture, as a restart does.
func (fx *fixture) wire(m *Module) {
	fx.m = m
	m.now = func() time.Time { return fx.clock }
	m.rest, m.self = fx.r, selfID
	m.avatar = func(_ context.Context, url string) (image.Image, error) {
		fx.avatars = append(fx.avatars, url)
		return nil, errors.New("no pictures in a test")
	}
	m.Admin = func(i discord.Interaction) bool {
		mem := i.Member()
		return mem != nil && mem.Permissions.Has(discord.PermissionAdministrator)
	}
}

// people adds n members with ids from first on, regulars of days days.
func (fx *fixture) people(first, n, days int, roles ...snowflake.ID) {
	for i := range n {
		u := snowflake.ID(first + i)
		joined := fx.clock.Add(-1000 * time.Hour)
		fx.r.members[u] = &discord.Member{User: discord.User{ID: u}, RoleIDs: slices.Clone(roles), JoinedAt: &joined}
		if days > 0 {
			fx.regs[u] = days
		}
	}
}

func admin(p map[string]any) {
	p["member"].(map[string]any)["permissions"] = strconv.FormatInt(int64(discord.PermissionAdministrator), 10)
}

func text(sent []discord.MessageCreate) string {
	var out []string
	for _, m := range sent {
		out = append(out, coretest.Text(m.Content, m.Components))
	}
	return strings.Join(out, "\n")
}

// said is a reply with the edits to a deferred one.
func (fx *fixture) said(sent []discord.MessageCreate) string {
	out := text(sent)
	for _, u := range fx.r.answers {
		out += coretest.Text("", *u.Components)
	}
	fx.r.answers = nil
	return strings.TrimSpace(out)
}

func (fx *fixture) press(t *testing.T, verb string, edit func(map[string]any)) (string, error) {
	t.Helper()
	e, sent := coretest.Button(t, id+":"+verb, edit)
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: fx.r}, 0, 0)
	err := fx.m.press(context.Background(), e)
	return fx.said(*sent), err
}

// pick is an admin choosing ids in a select: 6 is roles, 8 channels.
func (fx *fixture) pick(t *testing.T, verb string, typ int, ids ...snowflake.ID) (string, error) {
	t.Helper()
	return fx.press(t, verb, func(p map[string]any) {
		admin(p)
		vals := []any{}
		for _, v := range ids {
			vals = append(vals, v.String())
		}
		p["data"] = map[string]any{"custom_id": id + ":" + verb, "component_type": typ, "values": vals, "resolved": map[string]any{}}
	})
}

var interactions atomic.Int64

func (fx *fixture) run(t *testing.T, sub string, edit func(map[string]any), opts ...any) (string, error) {
	t.Helper()
	e, sent := coretest.Event(t, "fair", func(p map[string]any) {
		// Discord's are unique; coretest's are the millisecond.
		p["id"] = strconv.FormatInt(interactions.Add(1), 10)
		p["data"].(map[string]any)["options"] = []any{map[string]any{"name": sub, "type": 1, "options": opts}}
		if edit != nil {
			edit(p)
		}
	})
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: fx.r}, 0, 0)
	err := fx.m.command(context.Background(), e)
	return fx.said(*sent), err
}

func (fx *fixture) award(t *testing.T, stall, lights int, why string) (string, error) {
	t.Helper()
	return fx.run(t, "award", admin, map[string]any{"name": "stall", "type": 4, "value": stall},
		map[string]any{"name": "lights", "type": 4, "value": lights}, map[string]any{"name": "why", "type": 3, "value": why})
}

// setUp picks everything on /help the way an admin does.
func (fx *fixture) setUp(t *testing.T) {
	t.Helper()
	var all []snowflake.ID
	for i := range Stalls {
		all = append(all, roleOf(i))
	}
	for _, p := range []struct {
		verb string
		typ  int
		ids  []snowflake.ID
	}{{"roles", 6, all}, {"category", 8, []snowflake.ID{category}}, {"channel", 8, []snowflake.ID{fairCh}}, {"calls", 8, []snowflake.ID{callsCh}}} {
		if _, err := fx.pick(t, p.verb, p.typ, p.ids...); err != nil {
			t.Fatal(p.verb, err)
		}
	}
}

// dealt is a server set up and dealt, with the first sweep done.
func (fx *fixture) dealt(t *testing.T) {
	t.Helper()
	fx.setUp(t)
	if said, err := fx.press(t, "deal", admin); err != nil || !strings.Contains(said, "picking the teams") {
		t.Fatal(said, err)
	}
	fx.keep()
}

func (fx *fixture) keep() { fx.m.keep(context.Background(), fx.m.server(guildID)) }

// turn is run's turn, waited out.
func (fx *fixture) turn() {
	fx.m.turn(context.Background())
	for range 500 {
		fx.m.mu.Lock()
		busy := len(fx.m.keeping)
		fx.m.mu.Unlock()
		if busy == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// later moves the clock and takes a turn.
func (fx *fixture) later(d time.Duration) { fx.clock = fx.clock.Add(d); fx.keep() }

// team is which stalls' roles user has.
func (fx *fixture) team(user snowflake.ID) []int {
	var out []int
	for i := range Stalls {
		if slices.Contains(fx.r.members[user].RoleIDs, roleOf(i)) {
			out = append(out, i)
		}
	}
	return out
}

// Names match however a server dresses them, and only one stall each.
func TestStallOf(t *testing.T) {
	for i, n := range names {
		if got := stallOf(n); got != i {
			t.Errorf("%q is stall %d, want %d", n, got, i)
		}
	}
	for _, n := range []string{"general", "", "✨"} {
		if got := stallOf(n); got != -1 {
			t.Errorf("%q is stall %d", n, got)
		}
	}
}

// A deal is even in number, near enough in how keen the teams are, and
// not the same twice.
func TestDealIsEven(t *testing.T) {
	var fresh []newcomer
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 243 {
		fresh = append(fresh, newcomer{snowflake.ID(i + 1), 3 + r.IntN(12)})
	}
	loads := [Stalls]load{{size: 4, days: 40}, {size: 1, days: 14}}
	var first map[snowflake.ID]int
	for round := range 200 {
		got := deal(loads, fresh, r)
		if round == 0 {
			first = got
		} else if round == 1 && fmt.Sprint(first) == fmt.Sprint(got) {
			t.Fatal("two deals came out the same")
		}
		sum := loads
		for _, n := range fresh {
			s := got[n.user]
			sum[s].size++
			sum[s].days += n.days
		}
		lo, hi := sum[0], sum[0]
		for _, l := range sum {
			lo.size, hi.size = min(lo.size, l.size), max(hi.size, l.size)
			lo.days, hi.days = min(lo.days, l.days), max(hi.days, l.days)
		}
		if hi.size-lo.size > 1 || hi.days-lo.days > 30 {
			t.Fatalf("round %d: sizes %d to %d, days %d to %d", round, lo.size, hi.size, lo.days, hi.days)
		}
	}
}

func TestCalendar(t *testing.T) {
	s := server{opens: opening}
	for _, c := range []struct {
		after time.Duration
		night int
		when  string
	}{
		{-time.Second, 0, "starts dec 21"}, {0, 1, "night 1 of 10"}, {24*time.Hour - 1, 1, "night 1 of 10"}, {24 * time.Hour, 2, "night 2 of 10"},
		{240*time.Hour - 1, 10, "night 10 of 10"}, {240 * time.Hour, 11, "new year's eve"}, {runs, 0, "over"},
	} {
		now := opening.Add(c.after)
		if s.night(now) != c.night || s.when(now) != c.when {
			t.Errorf("%v: night %d, %q", c.after, s.night(now), s.when(now))
		}
	}
	if got := opening.Add(runs); !got.Equal(time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)) {
		t.Errorf("it ends %v, not at new york's midnight", got)
	}
}

func TestStandingsShareAPlace(t *testing.T) {
	st := standings([Stalls]int{5, 9, 9, 0, 1})
	if st[0].place != 1 || st[1].place != 1 || st[2].place != 3 || st[2].stall != 0 || st[8].place != 5 {
		t.Fatalf("%+v", st)
	}
	if ordinal(1)+ordinal(2)+ordinal(3)+ordinal(4) != "1st2nd3rd4th" {
		t.Fatal("ordinals")
	}
	if bright(0, 10) != 0 || bright(1, 1000) != 1 || bright(10, 10) != bulbs || bright(-3, 0) != 0 {
		t.Fatal("bulbs")
	}
}

// The whole of it: set up on /help, checked, dealt evenly with the people
// already on a team left there, everyone told once and the ladder up.
func TestSetUpAndDeal(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 90, 5)
	fx.people(2000, 3, 14, roleOf(7)) // placed by hand
	fx.people(3000, 20, 0)            // not about
	fx.r.members[4000] = &discord.Member{User: discord.User{ID: 4000, Bot: true}}
	fx.regs[4000] = 14

	if _, err := fx.run(t, "stall", nil); !errors.Is(err, errShut) {
		t.Fatal("before it's dealt:", err)
	}
	if said, err := fx.press(t, "check", admin); err != nil || !strings.Contains(said, "pick the fair channel") {
		t.Fatal(said, err)
	}
	fx.setUp(t)
	if s := fx.m.server(guildID); s.teams[7] != (team{roleOf(7), channelOf(7)}) || s.teams[4].channel != channelOf(4) {
		t.Fatalf("%+v", s.teams)
	}
	said, err := fx.press(t, "check", admin)
	if err != nil || !strings.Contains(said, "**to place** 90") || !strings.Contains(said, "<@&107> in <#207>, 3 there already") {
		t.Fatal(said, err)
	}
	if fx.turn(); fx.r.adds != 0 {
		t.Fatal("dealt before anyone asked")
	}
	fx = fx.reset(t)
	fx.dealt(t)
	count := [Stalls]int{}
	for u := range fx.r.members {
		at := fx.team(u)
		if fx.regs[u] == 0 || u == 4000 {
			if len(at) != 0 {
				t.Errorf("%d was dealt %v", u, at)
			}
			continue
		}
		if len(at) != 1 {
			t.Fatalf("%d is at %v", u, at)
		}
		count[at[0]]++
	}
	if slices.Max(count[:])-slices.Min(count[:]) > 1 {
		t.Errorf("uneven: %v", count)
	}
	for u := snowflake.ID(2000); u < 2003; u++ {
		if got := fx.team(u); !slices.Equal(got, []int{7}) {
			t.Errorf("%d was moved to %v", u, got)
		}
	}
	for i := range Stalls {
		if got := text(fx.r.posts[channelOf(i)]); !strings.Contains(got, stalls[i].name) {
			t.Errorf("stall %d heard %q", i, got)
		}
	}
	if len(noPranks(fx.r.posts[callsCh])) != 1 || len(fx.r.posts[fairCh]) != 1 || len(fx.r.posts[fairCh][0].Files) != 1 {
		t.Fatalf("%d calls, %d ladders", len(noPranks(fx.r.posts[callsCh])), len(fx.r.posts[fairCh]))
	}
	if said, err := fx.press(t, "deal", admin); err != nil || !strings.Contains(said, "already picked") {
		t.Fatal(said, err)
	}
	teams := fx.m.server(guildID).teams
	if _, err := fx.pick(t, "roles", 6); err != nil || fx.m.server(guildID).teams != teams {
		t.Fatal("the teams changed under a dealt fair", err)
	}
	if said, err := fx.press(t, "check", admin); err != nil || !strings.Contains(said, "the teams are picked") {
		t.Fatal(said, err)
	}
	// A restart greets nobody twice and edits the ladder it has.
	m, err := New(context.Background(), slog.New(slog.DiscardHandler), guard.New(), fx.db, fx.m.regulars)
	if err != nil {
		t.Fatal(err)
	}
	adds := fx.r.adds
	fx.wire(m)
	fx.keep()
	// The ladder is drawn again, and the nine greetings and the server's are
	// brought up to date.
	if len(noPranks(fx.r.posts[callsCh])) != 1 || len(fx.r.posts[fairCh]) != 1 || fx.r.edits != 1+Stalls+1 || fx.r.adds != adds {
		t.Fatalf("after a restart: %d calls, %d ladders, %d edits, %d roles", len(noPranks(fx.r.posts[callsCh])), len(fx.r.posts[fairCh]), fx.r.edits, fx.r.adds-adds)
	}
}

// Greetings sent before they were kept are found in their channels after
// a restart, kept and brought up to date; nobody else's message is taken.
func TestOldGreetingsAreFound(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.dealt(t)
	if _, err := fx.db.Exec(context.Background(), `delete from fair_post where key like 'greet:%'`); err != nil {
		t.Fatal(err)
	}
	old := func(id, author snowflake.ID, said string) discord.Message {
		return discord.Message{ID: id, Author: discord.User{ID: author}, Components: []discord.LayoutComponent{discord.NewContainer(discord.NewTextDisplay(said))}}
	}
	fx.r.history = map[snowflake.ID][]discord.Message{
		channelOf(0): {old(1, 77, "chat"), old(2, selfID, "this is the **candy canes** stall, and the 9 of you run it")},
		channelOf(1): {old(3, 77, "this is the **gingerbread** stall")},
	}
	m, err := New(context.Background(), slog.New(slog.DiscardHandler), guard.New(), fx.db, fx.m.regulars)
	if err != nil {
		t.Fatal(err)
	}
	fx.wire(m)
	edits, again, told := fx.r.edits, len(noPranks(fx.r.posts[channelOf(1)])), len(fx.r.posts[callsCh])
	fx.keep()
	u := fx.r.edited[2]
	if fx.r.edits != edits+2 || u.Components == nil || !strings.Contains(coretest.Text("", *u.Components), "welcome to team **candy canes**") {
		t.Fatalf("%d edits: %+v", fx.r.edits-edits, u)
	}
	if _, ok := fx.r.edited[3]; ok {
		t.Fatal("took someone else's message")
	}
	// A team whose greeting can't be found gets it again; the server's
	// channel doesn't.
	if len(noPranks(fx.r.posts[channelOf(1)])) != again+1 || len(fx.r.posts[callsCh]) != told {
		t.Fatal("greeted again:", len(noPranks(fx.r.posts[channelOf(1)]))-again, len(fx.r.posts[callsCh])-told)
	}
	if _, msg, err := loadPost(context.Background(), fx.db, guildID, greetKey(1)); err != nil || msg == 0 {
		t.Fatal("a greeting sent again isn't kept", msg, err)
	}
	// Once the fair is over a restart leaves the greetings as they are.
	fx.clock = opening.Add(runs)
	m, err = New(context.Background(), slog.New(slog.DiscardHandler), guard.New(), fx.db, fx.m.regulars)
	if err != nil {
		t.Fatal(err)
	}
	fx.wire(m)
	edits = fx.r.edits
	m.regreet(context.Background(), m.server(guildID))
	if fx.r.edits != edits {
		t.Fatal("greetings edited after the fair:", fx.r.edits-edits)
	}
	if ch, msg, err := loadPost(context.Background(), fx.db, guildID, greetKey(0)); err != nil || ch != channelOf(0) || msg != 2 {
		t.Fatal("not kept:", ch, msg, err)
	}
}

// reset is a second fixture with the same people, on a clean database.
func (fx *fixture) reset(t *testing.T) *fixture {
	t.Helper()
	next := newFixture(t)
	next.r.members, next.regs = fx.r.members, fx.regs
	return next
}

// A deal cut short carries on with the same places, whoever left in
// between is dropped, and someone who turns up later goes where a hand is
// short.
func TestDealCarriesOn(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 27, 5)
	fx.r.failAdd = answer(http.StatusInternalServerError)
	fx.dealt(t)
	if fx.r.adds != 0 || len(fx.r.posts[callsCh]) != 0 {
		t.Fatal("greeted a deal that failed")
	}
	was, err := loadPlaced(context.Background(), fx.db, guildID)
	if err != nil || len(was) != 27 {
		t.Fatal(len(was), err)
	}
	fx.r.failAdd = nil
	fx.r.gone[1003] = true
	fx.later(retryEvery)
	for u, p := range was {
		if got := fx.team(u); u != 1003 && !slices.Equal(got, []int{p.stall}) {
			t.Errorf("%d was dealt %d and is at %v", u, p.stall, got)
		}
	}
	if n, err := heads(context.Background(), fx.db, guildID); err != nil || n[was[1003].stall] != 2 {
		t.Error("someone who left is still counted", n, err)
	}
	short := was[1003].stall
	delete(fx.r.members, 1003)
	fx.people(1100, 1, 3)
	fx.later(sweepEvery)
	if got := fx.team(1100); !slices.Equal(got, []int{short}) {
		t.Errorf("the newcomer is at %v; stall %d was one short", got, short)
	}
}

// What an admin does by hand wins, and two roles come down to one.
func TestHandsWin(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 18, 5)
	fx.people(2000, 1, 5, roleOf(1), roleOf(2))
	fx.dealt(t)
	if got := fx.team(2000); len(got) != 1 || got[0] != 1 && got[0] != 2 {
		t.Fatalf("two roles became %v", got)
	}
	swap, off, both, back := snowflake.ID(1000), snowflake.ID(1001), snowflake.ID(1002), snowflake.ID(1003)
	to := (fx.team(swap)[0] + 1) % Stalls
	fx.r.members[swap].RoleIDs = []snowflake.ID{roleOf(to)}
	fx.r.members[off].RoleIDs = nil
	also := (fx.team(both)[0] + 1) % Stalls
	fx.r.members[both].RoleIDs = append(fx.r.members[both].RoleIDs, roleOf(also))
	home := fx.team(back)
	rejoined := fx.clock.Add(time.Minute)
	fx.r.members[back].RoleIDs, fx.r.members[back].JoinedAt = nil, &rejoined
	fx.later(sweepEvery)
	for range 2 {
		for u, want := range map[snowflake.ID][]int{swap: {to}, off: nil, both: {also}, back: home} {
			if got := fx.team(u); !slices.Equal(got, want) {
				t.Errorf("%d is at %v, want %v", u, got, want)
			}
		}
		fx.later(sweepEvery)
	}
	if _, ok, err := place(context.Background(), fx.db, guildID, off); ok || err != nil {
		t.Error("someone taken off still has a stall", err)
	}
	// Put back on a team, they're in again.
	fx.r.members[off].RoleIDs = []snowflake.ID{roleOf(3)}
	fx.later(sweepEvery)
	if at, ok, _ := place(context.Background(), fx.db, guildID, off); !ok || at != 3 {
		t.Error("put back on a team but not in the fair")
	}
}

// Every way a role isn't safe to hand out stops the deal and says why.
func TestFaults(t *testing.T) {
	fx := newFixture(t)
	fx.setUp(t)
	s := fx.m.server(guildID)
	mine := []snowflake.ID{myRole}
	if bad := faults(s, fx.r.roles, fx.r.channels, selfID, mine); len(bad) != 0 {
		t.Fatal(bad)
	}
	roles := func(edit func([]discord.Role)) []discord.Role {
		out := slices.Clone(fx.r.roles)
		edit(out)
		return out
	}
	swapped := func(at snowflake.ID, ch discord.GuildChannel) []discord.GuildChannel {
		out := slices.Clone(fx.r.channels)
		for i := range out {
			if out[i].ID() == at {
				out[i] = ch
			}
		}
		return out
	}
	sees := over(selfID, 1, discord.PermissionViewChannel, 0)
	opens := over(roleOf(0), 0, discord.PermissionViewChannel, 0)
	for want, c := range map[string]struct {
		roles    []discord.Role
		channels []discord.GuildChannel
	}{
		"needs manage roles":              {roles(func(r []discord.Role) { r[1].Permissions = 0 }), fx.r.channels},
		"has to be above":                 {roles(func(r []discord.Role) { r[2].Position = 60 }), fx.r.channels},
		"has permissions that @everyone":  {roles(func(r []discord.Role) { r[2].Permissions = discord.PermissionKickMembers }), fx.r.channels},
		"can't be given":                  {roles(func(r []discord.Role) { r[2].Managed = true }), fx.r.channels},
		"no role for the candy canes":     {roles(func(r []discord.Role) { r[2].ID = 999 }), fx.r.channels},
		"also changes what its team can":  {fx.r.roles, swapped(otherCh, channel(t, otherCh, 0, "staff", opens))},
		"can do more than talk":           {fx.r.roles, swapped(channelOf(0), channel(t, channelOf(0), category, "candy-canes", sees+","+over(roleOf(0), 0, discord.PermissionViewChannel|discord.PermissionManageMessages, 0)))},
		"doesn't open":                    {fx.r.roles, swapped(channelOf(0), channel(t, channelOf(0), category, "candy-canes", sees))},
		"no channel for the candy canes":  {fx.r.roles, swapped(channelOf(0), nil)},
		"can't post in <#200>":            {fx.r.roles, swapped(channelOf(0), channel(t, channelOf(0), category, "candy-canes", over(guildID, 0, 0, discord.PermissionViewChannel)+","+opens))},
		"can't post pictures in <#81>":    {fx.r.roles, swapped(fairCh, channel(t, fairCh, 0, "fair", over(guildID, 0, 0, discord.PermissionSendMessages)))},
		"can't post in <#82>":             {fx.r.roles, swapped(callsCh, channel(t, callsCh, 0, "general", over(myRole, 0, 0, discord.PermissionSendMessages)))},
		"pick the fair channel, where th": {fx.r.roles, swapped(fairCh, nil)},
	} {
		// A nil check in swapped reads ids, so nil only goes in last.
		if bad := faults(s, c.roles, c.channels, selfID, mine); !strings.Contains(strings.Join(bad, "\n"), want) {
			t.Errorf("want %q, got %v", want, bad)
		}
	}
	// A role that went bad after the deal stops the sweep, and nobody is
	// taken for having had theirs taken off.
	fx.people(1000, 9, 5)
	fx.dealt(t)
	fx.r.roles = roles(func(r []discord.Role) { r[4].Permissions = discord.PermissionBanMembers })
	fx.people(1100, 9, 5)
	adds := fx.r.adds
	fx.later(sweepEvery)
	if rep := fx.m.Report(guildID); fx.r.adds != adds || len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "<@&102>") {
		t.Fatalf("%d roles given, notes %v", fx.r.adds-adds, rep.Notes)
	}
	// Two roles with one stall's name match neither.
	double := append(slices.Clone(fx.r.roles), discord.Role{ID: 900, Name: "tree people"})
	if got := found(category, double, []snowflake.ID{roleOf(7), 900}, fx.r.channels); got[7].role != 0 {
		t.Fatal("picked one of two roles")
	}
}

// Awards: admins only, while the fair is on, up to 20 a night a stall,
// never their own, and each posted with who and why.
func TestAward(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.people(int(memberID), 1, 5, roleOf(0))
	fx.dealt(t)
	if _, err := fx.award(t, 1, 5, "x"); err == nil || !strings.Contains(err.Error(), "while the fair is running") {
		t.Fatal("before it opens:", err)
	}
	fx.clock = opening.Add(time.Hour)
	if _, err := fx.run(t, "award", nil); err == nil || !strings.Contains(err.Error(), "admins") {
		t.Fatal("not an admin:", err)
	}
	for want, c := range map[string]struct {
		stall, n int
		why      string
	}{"your own team": {0, 5, "x"}, "one of the nine": {9, 5, "x"}, "1 to 20": {1, 21, "x"}, "what it's for": {1, 5, "  "}} {
		if _, err := fx.award(t, c.stall, c.n, c.why); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if said, err := fx.award(t, 1, 15, "best  gingerbread\nhouse"); err != nil || !strings.Contains(said, "✓ 15 lights") {
		t.Fatal(said, err)
	}
	last := fx.r.posts[fairCh][len(fx.r.posts[fairCh])-1]
	if got := text([]discord.MessageCreate{last}); !strings.Contains(got, "for best gingerbread house") || last.AllowedMentions == nil || len(last.AllowedMentions.Parse) != 0 {
		t.Fatalf("%q", got)
	}
	if _, err := fx.award(t, 1, 6, "more"); err == nil || !strings.Contains(err.Error(), "more than 20") {
		t.Fatal("past the night's most:", err)
	}
	fx.r.failPost = answer(http.StatusForbidden)
	if said, err := fx.award(t, 1, 5, "last"); err != nil || !strings.Contains(said, "! 5 lights") {
		t.Fatal(said, err)
	}
	fx.r.failPost = nil
	fx.clock = fx.clock.Add(24 * time.Hour)
	if _, err := fx.award(t, 1, 1, "a new night"); err != nil {
		t.Fatal(err)
	}
	if sum, err := totals(context.Background(), fx.db, guildID); err != nil || sum[1] != 21 {
		t.Fatal(sum, err)
	}
	if said, err := fx.run(t, "stall", nil); err != nil || !strings.Contains(said, "candy canes") || !strings.Contains(said, "2nd") || !strings.Contains(said, "night 2 of 10") {
		t.Fatal(said, err)
	}
	if said, err := fx.press(t, "mine", nil); err != nil || !strings.Contains(said, "<#200>") {
		t.Fatal(said, err)
	}
	if said, err := fx.run(t, "ladder", nil); err != nil || !strings.Contains(said, "· the midwinter fair") {
		t.Fatal(said, err)
	}
}

// The ladder is edited in place when it has something new to say, at most
// every five minutes, goes up again when it was deleted or the channel
// changed, and a failure waits its turn rather than trying every tick.
func TestLadderIsKept(t *testing.T) {
	fx := newFixture(t)
	fx.dealt(t)
	fx.later(time.Hour)
	if fx.r.edits != 0 {
		t.Fatal("drawn again with nothing new")
	}
	fx.m.redraw(guildID)
	fx.later(tick)
	fx.m.redraw(guildID)
	fx.later(tick)
	if fx.r.edits != 1 {
		t.Fatalf("%d edits; want one, then a wait", fx.r.edits)
	}
	fx.r.failEdit = answer(http.StatusForbidden)
	fx.later(ladderEvery)
	fx.r.failEdit = nil
	fx.later(tick)
	if fx.r.edits != 1 {
		t.Fatal("tried again at once after a refusal")
	}
	fx.later(ladderEvery)
	if fx.r.edits != 2 {
		t.Fatal("gave up after a refusal")
	}
	fx.r.failEdit = answer(http.StatusNotFound)
	fx.clock = opening // the night turned
	fx.keep()
	if n := strings.Count(text(fx.r.posts[fairCh]), "· the midwinter fair"); n != 2 {
		t.Fatalf("%d ladders after the first was deleted", n)
	}
	if _, err := fx.pick(t, "channel", 8, callsCh); err != nil {
		t.Fatal(err)
	}
	fx.later(tick)
	if n := len(noPranks(fx.r.posts[callsCh])); n != 2 { // the greeting, then the ladder
		t.Fatalf("%d posts in the new channel", n)
	}
	if _, err := fx.pick(t, "channel", 8); err == nil {
		t.Fatal("a dealt fair lost its channel")
	}
}

// The controls are admins' and the module is whole: a page, commands, a
// report, and a server left is forgotten.
func TestModule(t *testing.T) {
	fx := newFixture(t)
	for _, verb := range []string{"category", "check", "deal", "roles"} {
		if _, err := fx.press(t, verb, nil); err == nil || !strings.Contains(err.Error(), "admins") {
			t.Errorf("%s: %v", verb, err)
		}
	}
	if _, err := fx.press(t, "old", admin); !errors.Is(err, errOld) {
		t.Error(err)
	}
	if _, err := fx.press(t, "category", admin); !errors.Is(err, errOld) {
		t.Error("a button where a select was:", err)
	}
	if said, err := fx.press(t, "deal", admin); err != nil || !strings.Contains(said, "! ") {
		t.Error("dealt with nothing set up:", said, err)
	}
	fx.setUp(t)
	rep := fx.m.Report(guildID)
	if len(rep.Controls) != 6 || rep.Rows[1][1] != "9 of 9" || rep.Rows[2][1] != "9 of 9" {
		t.Errorf("%+v", rep)
	}
	fx.dealt(t)
	if said, err := fx.run(t, "stall", nil); err != nil || !strings.Contains(said, "not on a team yet") {
		t.Error(said, err)
	}
	fx.clock = opening.Add(runs)
	if said, err := fx.run(t, "stall", nil); err != nil || !strings.Contains(said, "over") {
		t.Error(said, err)
	}
	if fx.m.Name() != Name || len(fx.m.Commands()) != 1 || len(fx.m.Components()) != 1 || fx.m.Help().Line == "" || len(fx.m.Help().About) > 2500 || fx.m.Want().Required == 0 || !fx.m.Perms().Has(discord.PermissionManageRoles) {
		t.Error("the module is missing a piece")
	}
	fx.m.Gate(func(snowflake.ID) bool { return false })
	fx.m.turn(context.Background())
	if fx.m.keeping[guildID] {
		t.Error("turned off and still kept")
	}
	fx.m.Gate(func(snowflake.ID) bool { return true })
	fx.m.turn(context.Background())
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		fx.m.mu.Lock()
		busy := fx.m.keeping[guildID]
		fx.m.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a turn never ended")
		}
	}
	fx.m.mu.Lock()
	fx.m.cases[caseKey{guildID, 1, 0}], fx.m.cases[caseKey{guildID + 1, 1, 0}] = theCase{}, theCase{}
	fx.m.done[guildID.String()+":seal"] = true
	fx.m.mu.Unlock()
	fx.m.OnEvent(&events.GuildLeave{GenericGuild: &events.GenericGuild{GuildID: guildID}})
	fx.m.mu.Lock()
	if len(fx.m.cases) != 1 || len(fx.m.done) != 0 {
		t.Error("a server left keeps its cases or steps")
	}
	fx.m.mu.Unlock()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		all, err := loadServers(context.Background(), fx.db)
		if _, still := all[guildID]; err == nil && !still {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a server left is still kept")
		}
	}
	fx.m.rest = nil
	if _, _, err := fx.m.look(context.Background(), guildID); !errors.Is(err, errBooting) {
		t.Error(err)
	}
	var tell core.Tell
	if !errors.As(errShut, &tell) {
		t.Error("errShut isn't said to the member")
	}
}

// A move by hand survives the old role not coming off at once: skua owes
// taking it off and never reads it as a move back.
func TestMoveSurvivesAFailedStrip(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.dealt(t)
	u := snowflake.ID(1004)
	to := (fx.team(u)[0] + 1) % Stalls
	fx.r.members[u].RoleIDs = append(fx.r.members[u].RoleIDs, roleOf(to))
	fx.r.failStrip = answer(http.StatusInternalServerError)
	fx.later(sweepEvery)
	fx.later(retryEvery)
	if rep := fx.m.Report(guildID); len(rep.Notes) != 1 {
		t.Error("an admin sees nothing wrong")
	}
	fx.r.failStrip = nil
	fx.later(retryEvery)
	if got := fx.team(u); !slices.Equal(got, []int{to}) {
		t.Fatalf("moved to %d and is at %v", to, got)
	}
	if rep := fx.m.Report(guildID); len(rep.Notes) != 0 {
		t.Error("still in trouble:", rep.Notes)
	}
}

// Once dealt, a deleted channel is found again by name and a deleted role
// once its replacement is picked, and then the team wears the new one.
func TestDeletedAndMadeAgain(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 18, 5)
	fx.dealt(t)
	before := map[snowflake.ID]int{}
	for u := range fx.r.members {
		before[u] = fx.team(u)[0]
	}
	for i, ch := range fx.r.channels {
		if ch.ID() == channelOf(8) {
			fx.r.channels[i] = channel(t, 300, category, "wreaths", over(roleOf(8), 0, discord.PermissionViewChannel, 0))
		}
	}
	fx.later(sweepEvery)
	if got := fx.m.server(guildID).teams[8].channel; got != 300 {
		t.Fatalf("the wreaths' channel is %d", got)
	}
	// The trees' role goes, and everyone loses it with it.
	for i := range fx.r.roles {
		if fx.r.roles[i].ID == roleOf(7) {
			fx.r.roles[i].ID = 400
		}
	}
	for _, m := range fx.r.members {
		m.RoleIDs = slices.DeleteFunc(m.RoleIDs, func(r snowflake.ID) bool { return r == roleOf(7) })
	}
	fx.later(sweepEvery)
	if rep := fx.m.Report(guildID); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "no role for the trees") {
		t.Fatal(rep.Notes)
	}
	for i, ch := range fx.r.channels {
		if ch.ID() == channelOf(7) {
			fx.r.channels[i] = channel(t, channelOf(7), category, "trees", over(400, 0, discord.PermissionViewChannel, 0))
		}
	}
	picked := []snowflake.ID{400}
	for i := range Stalls {
		if i != 7 {
			picked = append(picked, roleOf(i))
		}
	}
	if _, err := fx.pick(t, "roles", 6, picked...); err != nil {
		t.Fatal(err)
	}
	fx.later(tick)
	for u, at := range before {
		want := roleOf(at)
		if at == 7 {
			want = 400
		}
		if got := fx.r.members[u].RoleIDs; !slices.Equal(got, []snowflake.ID{want}) {
			t.Errorf("%d has %v, want %d", u, got, want)
		}
	}
}

// A role deleted halfway through a deal costs nobody their place.
func TestRoleDeletedMidDeal(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 45, 5)
	fx.setUp(t)
	if _, err := fx.press(t, "deal", admin); err != nil {
		t.Fatal(err)
	}
	all := slices.Clone(fx.r.roles)
	fx.r.onAdd = func(int) { fx.r.roles = all[:2] }
	fx.keep()
	if got, err := loadPlaced(context.Background(), fx.db, guildID); err != nil || len(got) != 45 {
		t.Fatal(len(got), err)
	}
	if n, err := heads(context.Background(), fx.db, guildID); err != nil || slices.Min(n[:]) != 5 {
		t.Fatal("places were lost:", n, err)
	}
}

// A fair set up but not dealt hangs its countdown and deals nobody.
func TestCountdownBeforeTheDeal(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.setUp(t)
	fx.turn()
	if len(fx.r.posts[fairCh]) != 1 || fx.r.adds != 0 {
		t.Fatalf("%d ladders, %d roles given", len(fx.r.posts[fairCh]), fx.r.adds)
	}
}

// Turning the fair off stops a deal where it is, and nobody is told of it.
func TestTurnedOffMidDeal(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 45, 5)
	var mu sync.Mutex
	on := true
	fx.m.Gate(func(snowflake.ID) bool { mu.Lock(); defer mu.Unlock(); return on })
	fx.r.onAdd = func(n int) {
		if n == 10 {
			mu.Lock()
			on = false
			mu.Unlock()
		}
	}
	fx.dealt(t)
	if fx.r.adds != 10 || len(fx.r.posts) != 0 {
		t.Fatalf("%d roles given, %d channels told", fx.r.adds, len(fx.r.posts))
	}
}

// A greeting that failed is sent at the next sweep and the rest aren't
// sent twice, and the server hears once there's a channel for it.
func TestGreetingsAreOwed(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.setUp(t)
	if _, err := fx.pick(t, "calls", 8); err != nil {
		t.Fatal(err)
	}
	if said, err := fx.press(t, "check", admin); err != nil || !strings.Contains(said, "! no announcement channel picked") {
		t.Fatal(said, err)
	}
	fx.r.failCh = channelOf(3)
	if _, err := fx.press(t, "deal", admin); err != nil {
		t.Fatal(err)
	}
	fx.keep()
	if rep := fx.m.Report(guildID); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "<#203>") {
		t.Fatal(rep.Notes)
	}
	fx.r.failCh = 0
	if _, err := fx.pick(t, "calls", 8, callsCh); err != nil {
		t.Fatal(err)
	}
	fx.later(tick)
	fx.later(sweepEvery)
	greetings := func(ch snowflake.ID) int { return len(noPranks(fx.r.posts[ch])) }
	for i := range Stalls {
		if n := greetings(channelOf(i)); n != 1 {
			t.Errorf("stall %d was told %d times", i, n)
		}
	}
	if n := greetings(callsCh); n != 1 {
		t.Errorf("the server was told %d times", n)
	}
}

// Someone who left isn't counted, comes back to their stall, and a role
// taken off after that stays off even if it was back on before a sweep.
func TestLeaveAndComeBack(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.dealt(t)
	u := snowflake.ID(1002)
	at := fx.team(u)[0]
	count := func() int {
		n, err := heads(context.Background(), fx.db, guildID)
		if err != nil {
			t.Fatal(err)
		}
		return n[at]
	}
	was := fx.r.members[u]
	delete(fx.r.members, u)
	fx.later(sweepEvery)
	if count() != 0 {
		t.Error("still counted after leaving")
	}
	back := fx.clock.Add(time.Minute)
	was.RoleIDs, was.JoinedAt = []snowflake.ID{roleOf(at)}, &back // a bot restored it
	fx.r.members[u] = was
	fx.later(sweepEvery)
	if count() != 1 {
		t.Error("not counted once back")
	}
	was.RoleIDs = nil
	fx.later(sweepEvery)
	if got := fx.team(u); len(got) != 0 {
		t.Error("a role taken off by hand was given back")
	}
}

// What the check finds wrong goes away once the server is put right, with
// nothing picked again.
func TestCheckLooksAgain(t *testing.T) {
	fx := newFixture(t)
	good := fx.r.channels
	fx.r.channels = slices.DeleteFunc(slices.Clone(good), func(ch discord.GuildChannel) bool { return ch.ID() == channelOf(7) })
	fx.r.roles[2].Name = "peppermint"
	fx.setUp(t)
	if said, err := fx.press(t, "check", admin); err != nil || !strings.Contains(said, "no channel for the trees") || !strings.Contains(said, "no role for the candy canes") {
		t.Fatal(said, err)
	}
	fx.r.channels, fx.r.roles[2].Name = good, names[0]
	if said, err := fx.press(t, "check", admin); err != nil || !strings.Contains(said, "**to place**") {
		t.Fatal(said, err)
	}
	// Once it's over there's nothing to deal.
	fx.clock = opening.Add(runs)
	for _, verb := range []string{"check", "deal"} {
		if said, err := fx.press(t, verb, admin); err != nil || !strings.Contains(said, "the fair is over") {
			t.Error(verb, said, err)
		}
	}
	if fx.m.server(guildID).dealt {
		t.Error("dealt a fair that ended")
	}
}

// Discord refusing the roles outright shows on /help.
func TestRefusalIsShown(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.r.failAdd = answer(http.StatusForbidden)
	fx.dealt(t)
	if rep := fx.m.Report(guildID); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "won't let skua") {
		t.Fatal(rep.Notes)
	}
}

// Someone with no team joins the shortest one from a button, keeps it
// through the sweep, and can't join twice or after an admin took them off.
func TestJoin(t *testing.T) {
	fx := newFixture(t)
	fx.people(1000, 9, 5)
	fx.people(2000, 4, 0)
	if _, err := fx.act(t, 2000, "fair:join"); err == nil {
		t.Fatal("joined before the deal", err)
	}
	fx.dealt(t)
	seen := map[int]bool{}
	for u := snowflake.ID(2000); u < 2003; u++ {
		said, err := fx.act(t, u, "fair:join")
		if err != nil || !strings.Contains(said, "you're on team") {
			t.Fatal(u, said, err)
		}
		at := fx.team(u)
		if len(at) != 1 || seen[at[0]] {
			t.Fatalf("%d went to %v, after %v", u, at, seen)
		}
		seen[at[0]] = true
		if !strings.Contains(text(fx.r.posts[channelOf(at[0])]), "<@"+u.String()+"> joined the team") {
			t.Fatal("the team wasn't told of", u)
		}
	}
	if said, err := fx.act(t, 2000, "fair:join"); err != nil || !strings.Contains(said, "already on team") {
		t.Fatal("joined twice", said, err)
	}
	before := fx.team(2000)
	fx.later(sweepEvery)
	fx.oneTeamEach(t)
	if got := fx.team(2000); !slices.Equal(got, before) {
		t.Fatal("the sweep moved a joiner:", before, got)
	}
	// Two team roles, from an admin moving someone or giving a second by
	// hand: the sweep leaves each member with one.
	moved := fx.team(2001)[0]
	fx.r.members[2001].RoleIDs = append(fx.r.members[2001].RoleIDs, roleOf((moved+1)%Stalls))
	fx.people(4000, 1, 0, roleOf(1), roleOf(2))
	fx.later(sweepEvery)
	fx.oneTeamEach(t)
	if got := fx.team(2001); !slices.Equal(got, []int{(moved + 1) % Stalls}) {
		t.Fatal("an admin's move wasn't kept:", got)
	}
	if err := savePlaced(context.Background(), fx.db, guildID, []placed{{user: 2003, stall: 0, out: true, at: fx.clock}}); err != nil {
		t.Fatal(err)
	}
	if said, err := fx.act(t, 2003, "fair:join"); err != nil || !strings.Contains(said, "admin took you off") {
		t.Fatal("joined after being taken off", said, err)
	}
	// A team role given by hand counts before the sweep has seen it.
	fx.people(3000, 1, 0, roleOf(4))
	if _, err := fx.press(t, "join", func(p map[string]any) {
		p["member"].(map[string]any)["user"].(map[string]any)["id"] = "3000"
		p["member"].(map[string]any)["roles"] = []any{roleOf(4).String()}
	}); err == nil || !strings.Contains(err.Error(), "already on team **snowglobes**") {
		t.Fatal("joined with a team role", err)
	}
	if said, err := fx.act(t, 2003, "fair:mine"); err != nil || !strings.Contains(said, "not on a team") {
		t.Fatal(said, err)
	}
	fx.m.Gate(func(snowflake.ID) bool { return false })
	if _, err := fx.act(t, 2003, "fair:join"); !errors.Is(err, errShut) {
		t.Fatal("joined while the fair was off", err)
	}
	fx.m.Gate(func(snowflake.ID) bool { return true })
	fx.clock = opening.Add(runs)
	if _, err := fx.act(t, 2003, "fair:join"); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatal("joined after the fair", err)
	}
}

// oneTeamEach fails when any member holds more than one team's role.
func (fx *fixture) oneTeamEach(t *testing.T) {
	t.Helper()
	for u := range fx.r.members {
		if got := fx.team(u); len(got) > 1 {
			t.Fatal(u, "is on teams", got)
		}
	}
}
