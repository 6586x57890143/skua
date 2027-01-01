package lovebird

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/store"
)

// The server: coretest's guild, lovebird's channel and the staff's.
const (
	guildID = snowflake.ID(3)
	loveCh  = snowflake.ID(4)
	staffCh = snowflake.ID(70)
	openCh  = snowflake.ID(71)

	// Ids long enough that finding one in a dump is no accident.
	robin = snowflake.ID(175928847299117063)
	wren  = snowflake.ID(175928847299117064)
	finch = snowflake.ID(175928847299117065)
	admin = snowflake.ID(175928847299117066)
)

func key(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

var testConfig = Config{Keys: key(7), Keeper: "heavywinds", Contact: "love@example.com"}

func database(t *testing.T) *pgxpool.Pool {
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
	for _, tb := range []string{"profile", "block", "bar", "guild", "eye"} {
		if _, err := p.Exec(t.Context(), "delete from lovebird_"+tb); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// fake is Discord as far as lovebird calls it.
type fake struct {
	next     snowflake.ID // the last message's id
	deleted  []snowflake.ID
	everyone discord.Permissions // what the everyone role may do
	rest.Rest
	mu    sync.Mutex
	sent  map[snowflake.ID][]discord.MessageCreate
	edits []discord.MessageUpdate
	told  []string // followups
	left  map[snowflake.ID]bool
	down  snowflake.ID // a server Discord won't answer for
	// lost is the card having been dismissed.
	lost error
	gone map[snowflake.ID]bool
	fail error
	said chan struct{}
}

func (f *fake) CreateMessage(ch snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	f.sent[ch] = append(f.sent[ch], m)
	f.next++
	select {
	case f.said <- struct{}{}:
	default:
	}
	return &discord.Message{ID: f.next}, nil
}

func (f *fake) DeleteMessage(_, msg snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, msg)
	return f.fail
}

func (f *fake) CreateDMChannel(user snowflake.ID, _ ...rest.RequestOpt) (*discord.DMChannel, error) {
	var ch discord.DMChannel
	return &ch, json.Unmarshal([]byte(`{"id":"`+user.String()+`","type":1}`), &ch)
}

func (f *fake) UpdateInteractionResponse(_ snowflake.ID, _ string, u discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.edits = append(f.edits, u)
	return &discord.Message{}, f.lost
}

func (f *fake) CreateFollowupMessage(_ snowflake.ID, _ string, m discord.MessageCreate, opts ...rest.RequestOpt) (*discord.Message, error) {
	// disgo keeps the type an option sets to itself.
	for _, o := range opts {
		cfg := reflect.New(reflect.TypeOf(o).In(0).Elem())
		reflect.ValueOf(o).Call([]reflect.Value{cfg})
		if ctx, ok := cfg.Elem().FieldByName("Ctx").Interface().(context.Context); ok && ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	f.told = append(f.told, m.Content)
	return &discord.Message{}, nil
}

func (f *fake) GetMember(_, user snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	if f.gone[user] {
		return nil, &rest.Error{Code: rest.JSONErrorCodeUnknownMember, Response: &http.Response{StatusCode: http.StatusNotFound}}
	}
	return &discord.Member{}, f.fail
}

func (f *fake) GetGuild(g snowflake.ID, _ bool, _ ...rest.RequestOpt) (*discord.RestGuild, error) {
	if f.left[g] {
		return nil, &rest.Error{Code: rest.JSONErrorCodeMissingAccess, Response: &http.Response{StatusCode: http.StatusForbidden}}
	}
	if g == f.down {
		return nil, &rest.Error{Response: &http.Response{StatusCode: http.StatusBadGateway}}
	}
	return &discord.RestGuild{}, f.fail
}

func (f *fake) GetRole(_, _ snowflake.ID, _ ...rest.RequestOpt) (*discord.Role, error) {
	return &discord.Role{Permissions: f.everyone}, f.fail
}

func (f *fake) GetChannel(id snowflake.ID, _ ...rest.RequestOpt) (discord.Channel, error) {
	raw := map[snowflake.ID]string{
		loveCh:  `{"id":"4","type":0,"guild_id":"3","nsfw":true,"permission_overwrites":[]}`,
		staffCh: `{"id":"70","type":0,"guild_id":"3","permission_overwrites":[{"id":"3","type":0,"allow":"0","deny":"1024"}]}`,
		openCh:  `{"id":"71","type":0,"guild_id":"3","permission_overwrites":[]}`,
		90:      `{"id":"90","type":0,"guild_id":"9","nsfw":true,"permission_overwrites":[]}`,
	}[id]
	if raw == "" {
		return nil, &rest.Error{Code: rest.JSONErrorCodeUnknownChannel, Response: &http.Response{StatusCode: http.StatusNotFound}}
	}
	var c discord.UnmarshalChannel
	err := json.Unmarshal([]byte(raw), &c)
	return c.Channel, err
}

// house is lovebird set up in one server, driven through the router the
// way Discord would.
type house struct {
	t       *testing.T
	db      *pgxpool.Pool
	m       *Module
	r       *core.Router
	rest    *fake
	logs    *bytes.Buffer
	toggles *core.Toggles
	clock   time.Time
	// nsfw and channel are what the next interaction says of where it is.
	nsfw    bool
	async   bool // don't wait for photos
	channel snowflake.ID
}

// rooms are the scenes drawn so far, shared so each test doesn't draw them
// again.
var rooms = map[string]drawing{}

func newHouse(t *testing.T) *house {
	t.Helper()
	h := &house{t: t, db: database(t), logs: &bytes.Buffer{}, clock: time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC), nsfw: true, channel: loveCh,
		rest: &fake{sent: map[snowflake.ID][]discord.MessageCreate{}, gone: map[snowflake.ID]bool{}, left: map[snowflake.ID]bool{}, said: make(chan struct{}, 9)}}
	log := slog.New(slog.NewTextHandler(h.logs, nil))
	var err error
	if h.m, err = New(t.Context(), log, guard.New(), h.db, testConfig); err != nil {
		t.Fatal(err)
	}
	h.m.now = func() time.Time { return h.clock }
	h.m.pick = func(int) int { return 0 }
	h.m.prints = rooms
	h.r = core.NewRouter(core.Admins{admin}, func(snowflake.ID) (snowflake.ID, bool) { return 0, false }, log)
	h.m.Admin = h.r.Admin
	if err := h.r.Add(h.m); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Add(h.m.Privacy()); err != nil {
		t.Fatal(err)
	}
	h.toggles = core.NewToggles(nil, nil)
	h.r.Gate(h.toggles)
	h.m.set[guildID] = settings{channel: loveCh, mods: staffCh}
	t.Cleanup(h.m.work.Wait)
	return h
}

// reply is what the member sees after an interaction.
type reply struct {
	updated bool // it replaced the message it was pressed on
	text    string
	ids     []string
	files   []string
	modal   *discord.ModalCreate
	zip     []byte
	raw     string
}

func (r reply) id(t *testing.T, verb string) string {
	t.Helper()
	for _, id := range r.ids {
		if id == custom(verb) || strings.HasPrefix(id, custom(verb)+":") {
			return id
		}
	}
	t.Fatalf("no %s on the screen: %v\n%s", verb, r.ids, r.text)
	return ""
}

func (r reply) has(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(r.text, w) {
			t.Errorf("the screen doesn't say %q:\n%s", w, r.text)
		}
	}
}

func (r reply) hasnt(t *testing.T, nope ...string) {
	t.Helper()
	for _, w := range nope {
		if strings.Contains(r.raw, w) {
			t.Errorf("the screen has %q in it:\n%s", w, r.raw)
		}
	}
}

func (r *reply) read(content string, layout []discord.LayoutComponent, files []*discord.File) {
	r.text = content
	raw, _ := json.Marshal(layout)
	r.raw += content + string(raw)
	n := 0
	for _, top := range layout {
		n++
		box, ok := top.(discord.ContainerComponent)
		if !ok {
			continue
		}
		for c := range box.SubComponents() {
			n++
			if td, ok := c.(discord.TextDisplayComponent); ok {
				r.text += td.Content + "\n"
			}
			if i, ok := c.(discord.InteractiveComponent); ok {
				r.ids = append(r.ids, i.GetCustomID())
			}
			if m, ok := c.(discord.StringSelectMenuComponent); ok {
				for _, o := range m.Options {
					r.ids = append(r.ids, m.CustomID+":"+o.Value)
				}
			}
			if s, ok := c.(discord.SectionComponent); ok {
				for _, sc := range s.Components {
					if td, ok := sc.(discord.TextDisplayComponent); ok && !strings.Contains(r.text, td.Content) {
						r.text += td.Content + "\n"
					}
				}
				if b, ok := s.Accessory.(discord.ButtonComponent); ok && !slices.Contains(r.ids, b.CustomID) {
					r.ids = append(r.ids, b.CustomID)
				}
			}
			if a, ok := c.(discord.ActionRowComponent); ok {
				for _, i := range a.Components {
					if b, ok := i.(discord.InteractiveComponent); ok && !slices.Contains(r.ids, b.GetCustomID()) {
						r.ids = append(r.ids, b.GetCustomID())
					}
					if m, ok := i.(discord.StringSelectMenuComponent); ok {
						for _, o := range m.Options {
							if id := m.CustomID + ":" + o.Value; !slices.Contains(r.ids, id) {
								r.ids = append(r.ids, id)
							}
						}
					}
				}
			}
		}
	}
	for _, f := range files {
		r.files = append(r.files, f.Name)
		if strings.HasSuffix(f.Name, ".zip") {
			r.zip, _ = io.ReadAll(f.Reader)
		}
	}
}

// capture is a responder that keeps the answer, holding it to Discord's
// limits and to being seen by nobody else.
func (h *house) capture(out *reply) events.InteractionResponderFunc {
	return func(typ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		switch d := d.(type) {
		case discord.MessageCreate:
			if !d.Flags.Has(discord.MessageFlagEphemeral) {
				h.t.Errorf("a reply everyone can see: %+v", d)
			}
			out.read(d.Content, d.Components, d.Files)
		case discord.MessageUpdate:
			out.updated = true
			out.read("", *d.Components, d.Files)
		case discord.ModalCreate:
			out.modal = &d
			for _, c := range d.Components {
				if l, ok := c.(discord.LabelComponent); ok && (len([]rune(l.Label)) > 45 || len([]rune(l.Description)) > 100) {
					h.t.Errorf("a label over discord's limit: %q / %q", l.Label, l.Description)
				}
			}
			if len(d.Components) > 5 || len([]rune(d.Title)) > 45 {
				h.t.Errorf("a form over discord's limits: %s", d.Title)
			}
		}
		if len([]rune(out.text)) > 4000 {
			h.t.Errorf("a screen of %d characters; discord takes 4000", len([]rune(out.text)))
		}
		return nil
	}
}

func (h *house) as(user snowflake.ID) func(map[string]any) {
	return func(p map[string]any) {
		p["member"].(map[string]any)["user"] = map[string]any{"id": user.String(), "username": "tester"}
		p["channel"] = map[string]any{"id": h.channel.String(), "type": 0, "guild_id": "3", "nsfw": h.nsfw, "permission_overwrites": []any{}}
	}
}

func (h *house) run(user snowflake.ID) reply { return h.command(user, "lovebird") }

func (h *house) command(user snowflake.ID, name string) (out reply) {
	h.t.Helper()
	e, _ := coretest.Event(h.t, name, h.as(user))
	e.Client().Rest, e.Respond = h.rest, h.capture(&out)
	h.r.OnCommand(e)
	h.m.work.Wait()
	return out
}

func (h *house) press(user snowflake.ID, id string) (out reply) {
	h.t.Helper()
	e, _ := coretest.Button(h.t, id, func(p map[string]any) {
		h.as(user)(p)
		// A select's option is written menu:value by reply.
		for _, menu := range []string{"edit", "match"} {
			if v, ok := strings.CutPrefix(id, custom(menu)+":"); ok {
				p["data"] = map[string]any{"custom_id": custom(menu), "component_type": 3, "values": []string{v}}
			}
		}
	})
	e.Client().Rest, e.Respond = h.rest, h.capture(&out)
	h.r.OnComponent(e)
	h.m.work.Wait()
	return out
}

func (h *house) pressSelect(user snowflake.ID, menu, value string) (out reply) {
	h.t.Helper()
	e, _ := coretest.Button(h.t, menu, func(p map[string]any) {
		h.as(user)(p)
		p["data"] = map[string]any{"custom_id": menu, "component_type": 3, "values": []string{value}}
	})
	e.Client().Rest, e.Respond = h.rest, h.capture(&out)
	h.r.OnComponent(e)
	h.m.work.Wait()
	return out
}

func (h *house) pickChannel(user snowflake.ID, what string, ch ...string) (out reply) {
	h.t.Helper()
	e, _ := coretest.Button(h.t, custom("set", what), func(p map[string]any) {
		h.as(user)(p)
		p["data"] = map[string]any{"custom_id": custom("set", what), "component_type": 8, "values": append([]string{}, ch...), "resolved": map[string]any{}}
	})
	e.Client().Rest, e.Respond = h.rest, h.capture(&out)
	h.r.OnComponent(e)
	h.m.work.Wait()
	return out
}

// submit sends a form: a string for text, a bool for a box, radio for a
// radio, []string for a group and pick for a select.
type (
	radio  string
	pick   string
	upload []string
)

func (h *house) submit(user snowflake.ID, what string, fields map[string]any) (out reply) {
	h.t.Helper()
	if what == "join" { // from a button that was just shown
		what += ":" + strconv.Itoa(noticeVersion())
	}
	e, _ := coretest.Modal(h.t, form+":"+what, nil, func(p map[string]any) {
		h.as(user)(p)
		var parts []any
		data := p["data"].(map[string]any)
		for k, v := range fields {
			c := map[string]any{"custom_id": k}
			switch v := v.(type) {
			case string:
				c["type"], c["value"] = 4, v
			case bool:
				c["type"], c["value"] = 23, v
			case radio:
				c["type"], c["value"] = 21, string(v)
			case []string:
				c["type"], c["values"] = 22, v
			case snowflake.ID:
				c["type"], c["values"] = 5, []string{v.String()}
			case pick:
				c["type"], c["values"] = 3, []string{string(v)}
			case upload:
				ids, files := []string{}, map[string]any{}
				for i, u := range v {
					id := strconv.Itoa(800 + i)
					ids = append(ids, id)
					files[id] = map[string]any{"id": id, "filename": "me.jpg", "size": 1000, "url": u, "proxy_url": u}
				}
				c["type"], c["values"] = 19, ids
				data["resolved"] = map[string]any{"attachments": files}
			}
			parts = append(parts, map[string]any{"type": 18, "component": c})
		}
		data["components"] = parts
	})
	e.Client().Rest, e.Respond = h.rest, h.capture(&out)
	h.r.OnModal(e)
	if !h.async {
		h.m.work.Wait()
	}
	return out
}

var yes = map[string]any{"adult": true, "profile": true, "sensitive": true}

// settle builds and opens a whole profile through the forms.
func (h *house) settle(user snowflake.ID, name string, gender string, into ...string) {
	h.t.Helper()
	h.submit(user, "join", yes)
	h.submit(user, "basics", map[string]any{"name": name, "age": "27", "gender": radio(gender), "into": into, "for": radio("love")})
	h.submit(user, "answer:0", map[string]any{"prompt": pick("steal"), "text": name + " wants your chips"})
	h.submit(user, "answer:1", map[string]any{"prompt": pick("call"), "text": name + " hums badly"})
	// pick gives 0, so the cuckoo's is the first egg shown.
	h.submit(user, "eggs", map[string]any{"a": name + " can juggle", "b": name + " fears geese", "lie": name + " has a twin"})
	h.press(user, custom("open")).has(h.t, "✓ your nest is open")
}

func (h *house) profile(user snowflake.ID) *profile {
	h.t.Helper()
	p, err := h.m.book.mine(h.t.Context(), guildID, user)
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

// snap is a photo as a phone takes one: EXIF saying it lies on its side,
// and where it was taken. Its left half is red, its right half blue.
func snap(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{200, 30, 30, 255}
			if x >= w/2 {
				c = color.RGBA{30, 30, 200, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	exif := append([]byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"), "GPS 51.5007N 0.1246W"...)
	out := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, byte(len(exif) + 2)}, exif...)
	return append(out, b.Bytes()[2:]...)
}

// camera serves snap where Discord would.
func (h *house) camera() string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/me.jpg":
			_, _ = w.Write(snap(400, 300))
		case "/text.jpg":
			_, _ = w.Write([]byte("not a picture"))
		case "/away.jpg":
			http.Redirect(w, r, "/me.jpg", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	was := cdn
	cdn = func(u *url.URL) bool { return "http://"+u.Host == srv.URL }
	h.t.Cleanup(func() { srv.Close(); cdn = was })
	return srv.URL
}

func (h *house) photograph(user snowflake.ID) {
	h.t.Helper()
	h.submit(user, "photos", map[string]any{"photos": upload{h.camera() + "/me.jpg"}, "mine": true})
	if n, _, _ := h.m.book.photoCount(h.t.Context(), h.profile(user).id); n != 1 {
		h.t.Fatalf("%d photos kept", n)
	}
	h.press(admin, h.press(admin, custom("check", h.profile(user).id.String())).id(h.t, "fine")).has(h.t, "✓ they're up")
	delete(h.rest.sent, staffCh) // the card that asked for it
}

func TestConfig(t *testing.T) {
	t.Setenv("SKUA_LOVEBIRD_KEYS", "k")
	t.Setenv("SKUA_LOVEBIRD_KEEPER", " heavywinds ")
	if c := FromEnv(); !c.Configured() || c.Keeper != "heavywinds" {
		t.Errorf("%+v", c)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	loud := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for name, try := range map[string]func() (*Module, error){
		"nobody to answer for it": func() (*Module, error) { return New(t.Context(), quiet, nil, nil, Config{Keys: key(1)}) },
		"debug logging":           func() (*Module, error) { return New(t.Context(), loud, nil, nil, testConfig) },
		"a bad key": func() (*Module, error) {
			return New(t.Context(), quiet, nil, nil, Config{Keys: "x", Keeper: "a", Contact: "b"})
		},
	} {
		if _, err := try(); err == nil {
			t.Errorf("it started with %s", name)
		}
	}
}

// TestTheDoor is every way in being shut to whoever shouldn't be there,
// buttons and forms as much as the command.
func TestTheDoor(t *testing.T) {
	h := newHouse(t)
	for _, c := range h.m.Commands() {
		if s := c.Create.(discord.SlashCommandCreate); s.Name == "lovebird" && (s.NSFW == nil || !*s.NSFW) {
			t.Error("/lovebird isn't age-restricted")
		}
	}
	all := func(want string) {
		t.Helper()
		h.run(robin).has(t, want)
		h.press(robin, custom("deck")).has(t, want)
		h.submit(robin, "join", yes).has(t, want)
	}
	h.nsfw = false
	all("isn't age-restricted")
	h.nsfw, h.channel = true, openCh
	all("lovebird lives in <#4>")
	h.channel = loveCh
	h.m.set[guildID] = settings{channel: loveCh}
	all("isn't set up")
	h.m.set[guildID] = settings{channel: loveCh, mods: staffCh}
	if err := h.m.book.bar(t.Context(), guildID, robin, h.clock.AddDate(0, 1, 0)); err != nil {
		t.Fatal(err)
	}
	all("closed to you")
	if _, err := h.m.book.mine(t.Context(), guildID, robin); !errors.Is(err, errNone) {
		t.Error("something was kept about someone who never got in")
	}
}

func TestConsent(t *testing.T) {
	h := newHouse(t)
	h.run(robin).has(t, "find your bird", "18 and over")
	h.press(robin, private("notice")).has(t, testConfig.Keeper, testConfig.Contact, "explicit consent", "complain")
	// Nothing before consent, and each box is its own.
	h.press(robin, custom("nest")).has(t, "find your bird")
	h.submit(robin, "basics", map[string]any{"name": "robin", "age": "27"}).has(t, "find your bird")
	f := h.press(robin, custom("join", strconv.Itoa(noticeVersion())))
	for _, c := range f.modal.Components {
		if b := c.(discord.LabelComponent).Component.(discord.CheckboxComponent); b.Default {
			t.Errorf("%s is ticked for them", b.CustomID)
		}
	}
	for _, box := range []string{"adult", "profile", "sensitive"} {
		some := map[string]any{"adult": true, "profile": true, "sensitive": true}
		some[box] = false
		h.submit(robin, "join", some)
		if _, err := h.m.book.mine(t.Context(), guildID, robin); !errors.Is(err, errNone) {
			t.Fatalf("they joined without %s", box)
		}
	}
	h.submit(robin, "join", yes).has(t, "✓ you're in")

	// A changed notice stops everything but reading it and leaving.
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	p := h.profile(robin)
	p.Agreed = noticeVersion() - 1
	if err := h.m.book.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	h.press(wren, custom("deck")).has(t, "that's everyone")
	h.press(robin, custom("deck")).has(t, "the privacy notice changed")
	h.press(robin, private("show")).has(t, "agreed")
	h.submit(robin, "join", yes).has(t, "your nest is open")
	if h.profile(robin).Agreed != noticeVersion() {
		t.Error("agreeing again wasn't kept")
	}
}

// TestSayingYoureAMinor: the age someone gives is believed over the box
// they ticked, everything goes and they stay out.
func TestSayingYoureAMinor(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	const other snowflake.ID = 55
	for _, u := range []snowflake.ID{robin, wren} {
		if _, err := h.m.book.create(t.Context(), other, u, h.clock); err != nil {
			t.Fatal(err)
		}
	}
	h.submit(robin, "basics", map[string]any{"name": "robin", "age": "16", "for": radio("love")}).has(t, "erased in every server")
	for _, g := range []snowflake.ID{guildID, other} {
		if _, err := h.m.book.mine(t.Context(), g, robin); !errors.Is(err, errNone) {
			t.Fatal("the profile is still there")
		}
		if _, err := h.m.book.mine(t.Context(), g, wren); err != nil {
			t.Fatal("somebody else's went too")
		}
		if out, err := h.m.book.barred(t.Context(), g, robin, h.clock); err != nil || !out {
			t.Errorf("not barred in %s, %v", g, err)
		}
	}
	// The bar is no server's, so leaving one or the sweep doesn't lift it.
	if err := h.m.sweep(t.Context(), h.rest); err != nil {
		t.Fatal(err)
	}
	if all, err := h.m.book.guilds(t.Context()); err != nil || slices.Contains(all, everywhere) {
		t.Errorf("%v, %v", all, err)
	}
	h.run(robin).has(t, "closed to you")
	h.clock = h.clock.AddDate(1, 11, 0)
	h.run(robin).has(t, "closed to you")
	h.clock = h.clock.AddDate(0, 2, 0)
	h.run(robin).has(t, "find your bird")
}

func TestUnbar(t *testing.T) {
	h := newHouse(t)
	if err := h.m.book.bar(t.Context(), guildID, robin, h.clock.AddDate(2, 0, 0)); err != nil {
		t.Fatal(err)
	}
	unbar := func(who snowflake.ID) (out reply) {
		e, _ := coretest.Event(t, "lovebird-unbar", func(p map[string]any) {
			h.as(who)(p)
			p["data"].(map[string]any)["options"] = []any{map[string]any{"name": "member", "type": 6, "value": robin.String()}}
			p["data"].(map[string]any)["resolved"] = map[string]any{"users": map[string]any{robin.String(): map[string]any{"id": robin.String(), "username": "tester"}}}
		})
		e.Respond = h.capture(&out)
		h.r.OnCommand(e)
		return out
	}
	unbar(robin).has(t, "only this server's admins")
	unbar(admin).has(t, "can join lovebird again")
	unbar(admin).has(t, "weren't barred")
	h.run(robin).has(t, "find your bird")
	// One from every server is the keeper's to lift.
	if err := h.m.book.bar(t.Context(), everywhere, robin, h.clock.AddDate(2, 0, 0)); err != nil {
		t.Fatal(err)
	}
	unbar(admin).has(t, "only skua's keeper")
	h.run(robin).has(t, "closed to you")
	h.m.Keeper = func(u snowflake.ID) bool { return u == admin }
	unbar(admin).has(t, "in any server")
	h.run(robin).has(t, "find your bird")
}

func TestBuilding(t *testing.T) {
	h := newHouse(t)
	h.submit(robin, "join", yes)
	h.press(robin, custom("open")).has(t, "a bit more to build")
	basics := func(name, age string) map[string]any {
		return map[string]any{"name": name, "age": age, "for": radio("love")}
	}
	h.submit(robin, "basics", basics("robin", "old")).has(t, "has to be a number")
	h.submit(robin, "basics", basics("\u200b \u202e", "27")).has(t, "can't be empty")
	h.submit(robin, "basics", basics(strings.Repeat("a", maxName+1), "27")).has(t, "too long")
	h.submit(robin, "basics", map[string]any{"name": "robin", "age": "27", "for": radio("crime")}).has(t, "say what you're here for")
	h.submit(robin, "basics", map[string]any{"name": "ro*b*in", "age": "27", "for": radio("chaos"), "gender": radio("unsaid"), "into": []string{"woman", "lizard"}}).has(t, "✓ basics kept", `ro\*b\*in, 27`)
	if p := h.profile(robin); p.Gender != "" || !slices.Equal(p.Into, []string{"woman"}) {
		t.Errorf("gender %q, into %v", p.Gender, p.Into)
	}
	h.submit(robin, "answer:9", map[string]any{"text": "x"}).has(t, "older skua")
	h.submit(robin, "answer:0", map[string]any{"prompt": pick("made-up"), "text": "x"}).has(t, "pick a line")
	h.submit(robin, "answer:0", map[string]any{"prompt": pick("steal"), "text": "chips"}).has(t, "1 of 3")
	h.submit(robin, "answer:1", map[string]any{"prompt": pick("steal"), "text": "more chips"}).has(t, "already finished that line")
	h.submit(robin, "answer:1", map[string]any{"prompt": pick("call"), "text": "caw"}).has(t, "2 of 3")
	h.submit(robin, "eggs", map[string]any{"a": "same", "b": "same", "lie": "other"}).has(t, "the same egg")
	h.submit(robin, "eggs", map[string]any{"a": "one", "b": "two", "lie": "three"}).has(t, "everything it takes")
	h.press(robin, custom("preview")).has(t, "how you look", "chips", "three")
	h.press(robin, custom("open")).has(t, "✓ your nest is open")
	// Every form opens on what's there.
	for part, want := range map[string]string{"basics": "ro*b*in", "answer0": "chips", "eggs": "three", "photos": "photos"} {
		f := h.press(robin, custom("edit")+":"+part)
		if f.modal == nil {
			t.Fatalf("%s opened no form", part)
		}
		if raw, _ := json.Marshal(f.modal); !strings.Contains(string(raw), want) {
			t.Errorf("the %s form doesn't have %q: %s", part, want, raw)
		}
	}
	// Taking away what it needs closes it rather than dealing a husk, and
	// leaves the way to matches and reporting.
	h.submit(robin, "answer:1", map[string]any{"text": " "}).has(t, "it closed")
	h.run(robin).id(t, "matches")
	h.submit(robin, "answer:1", map[string]any{"prompt": pick("call"), "text": "caw"})
	h.press(robin, custom("open"))
	h.press(robin, custom("pause")).has(t, "✓ closed")
	h.run(robin).has(t, "your nest is closed")
	h.press(robin, custom("nudge")).has(t, "she dms you")
	h.press(robin, custom("nudge")).has(t, "she won't dm you")
	h.press(robin, custom("whatever")).has(t, "older skua")
}

func TestPhotos(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	at := h.camera()
	h.submit(robin, "photos", map[string]any{"photos": upload{at + "/me.jpg"}}).has(t, "tick the box")
	for _, bad := range []string{"/text.jpg", "/away.jpg", "/none.jpg"} {
		h.submit(robin, "photos", map[string]any{"photos": upload{at + bad}, "mine": true})
		if n, _, _ := h.m.book.photoCount(t.Context(), h.profile(robin).id); n != 0 {
			t.Fatalf("%s was kept", bad)
		}
	}
	h.submit(robin, "photos", map[string]any{"photos": upload{"https://evil.example/me.jpg"}, "mine": true})
	if len(h.rest.told) != 4 || !strings.Contains(h.rest.told[0], "couldn't read that picture") {
		t.Errorf("what they were told: %q", h.rest.told)
	}
	if strings.Contains(h.logs.String(), "/none.jpg") || strings.Contains(h.logs.String(), "evil") {
		t.Errorf("a photo's link was logged: %s", h.logs)
	}
	h.submit(robin, "photos", map[string]any{"photos": upload{at + "/me.jpg", at + "/me.jpg", at + "/me.jpg"}, "mine": true})
	if len(h.rest.edits) != 1 {
		t.Fatalf("%d edits", len(h.rest.edits))
	}
	clear, err := h.m.book.album(t.Context(), h.profile(robin), true)
	if err != nil || len(clear) != 3 {
		t.Fatalf("%d photos, %v", len(clear), err)
	}
	if bytes.Contains(clear[0], []byte("GPS")) || bytes.Contains(clear[0], []byte("Exif")) {
		t.Error("where it was taken survived")
	}
	// Fewer replaces them all, and none takes them down.
	h.submit(robin, "photos", map[string]any{"photos": upload{at + "/me.jpg"}, "mine": true})
	if n, _, _ := h.m.book.photoCount(t.Context(), h.profile(robin).id); n != 1 {
		t.Errorf("%d photos after sending one", n)
	}
	h.submit(robin, "photos", map[string]any{"photos": upload{}})
	if n, _, _ := h.m.book.photoCount(t.Context(), h.profile(robin).id); n != 0 {
		t.Errorf("%d photos after sending none", n)
	}
}

func TestDevelop(t *testing.T) {
	ph, err := develop(snap(2400, 1200))
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(ph.image))
	if err != nil {
		t.Fatal(err)
	}
	// Orientation 6 turns it a quarter clockwise: red left becomes red top.
	if b := img.Bounds(); b.Dx() != 540 || b.Dy() != 1080 {
		t.Fatalf("it's %v", b)
	}
	if r, _, b, _ := img.At(270, 100).RGBA(); r < b {
		t.Error("the top should be red: it wasn't turned")
	}
	pix, _, err := image.Decode(bytes.NewReader(ph.pixels))
	if err != nil {
		t.Fatal(err)
	}
	if b := pix.Bounds(); b.Dx() != cells*24 || b.Dy() != cells*2*24 {
		t.Errorf("the pixel art is %v", b)
	}
	for _, size := range [][2]int{{10, 400}, {30, 900}, {900, 30}} {
		_, err := develop(snap(size[0], size[1]))
		if small := min(size[0], size[1]) < cells; small != (err != nil) {
			t.Errorf("%v: %v", size, err)
		}
	}
	// A header claiming a huge picture is refused before it's decoded.
	huge := snap(64, 64)
	at := bytes.Index(huge, []byte{0xFF, 0xC0})
	copy(huge[at+5:], []byte{0xFF, 0xFF, 0xFF, 0xFF})
	if _, err := develop(huge); !errors.Is(err, errPhoto) {
		t.Errorf("a decompression bomb: %v", err)
	}
	// A progressive picture, or a 16 bit one, weighs several times a plain
	// one of its size, so it's refused sooner.
	plainOne := snap(64, 64)
	if w := weight(plainOne, "jpeg", color.YCbCrModel); w != 4 {
		t.Errorf("a baseline jpeg weighs %d", w)
	}
	plainOne[bytes.Index(plainOne, []byte{0xFF, 0xC0})+1] = 0xC2
	if w := weight(plainOne, "jpeg", color.YCbCrModel); w != 20 {
		t.Errorf("a progressive jpeg weighs %d", w)
	}
	if w := weight(nil, "png", color.NRGBA64Model); w != 8 {
		t.Errorf("a 16 bit png weighs %d", w)
	}
	for o := 1; o <= 9; o++ {
		got := upright(image.NewRGBA(image.Rect(0, 0, 3, 2)), o).Bounds()
		if turned := o >= 5 && o <= 8; turned != (got.Dx() == 2) {
			t.Errorf("orientation %d gives %v", o, got)
		}
	}
}

// disguised is a progressive jpeg behind a marker with no length, which the
// decoder steps over and a careless reader takes for a segment ending in a
// comment that says baseline.
func disguised() []byte {
	raw := append([]byte{0xFF, 0xD8, 0xFF, 0xD0, 0xFF, 0xC2, 0, 17, 8, 0x13, 0x88, 0x13, 0x88, 3, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0, 0xFF, 0xFE, 0xFF, 0xFF}, make([]byte, 0xFFFF-2)...)
	copy(raw[4+0xFFC2:], []byte{0xFF, 0xC0, 0, 2, 0xFF, 0xDA})
	return append(raw, 0xFF, 0xDA, 0, 2)
}

func TestDisguised(t *testing.T) {
	if _, err := develop(disguised()); !errors.Is(err, errHeavy) {
		t.Errorf("a progressive jpeg in disguise: %v", err)
	}
	if w := weight(snap(64, 64), "jpeg", color.CMYKModel); w != 8 {
		t.Errorf("a cmyk jpeg weighs %d", w)
	}
}

func FuzzScan(f *testing.F) {
	f.Add(snap(30, 30))
	f.Add(disguised())
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II*\x00\xff\xff\xff\xff"))
	f.Fuzz(func(_ *testing.T, raw []byte) { scan(raw) })
}

func TestWhoMeetsWhom(t *testing.T) {
	full := func(user snowflake.ID, gender string, into ...string) *body {
		return &body{User: user, Agreed: noticeVersion(), Name: "a", Age: 20, For: "love", Gender: gender, Into: into,
			Answers: [prompts]answer{{"steal", "x"}, {"call", "y"}}, Eggs: [eggs]string{"a", "b", "c"}}
	}
	for _, c := range []struct {
		a, b *body
		want bool
	}{
		{full(1, "man", "woman"), full(2, "woman", "man"), true},
		{full(1, "man", "woman"), full(2, "woman", "woman"), false},
		{full(1, "man", "man"), full(2, "man", "man", "nonbinary"), true},
		{full(1, "nonbinary"), full(2, "woman"), true},
		{full(1, ""), full(2, "woman"), true},
		{full(1, ""), full(2, "woman", "man"), false},
		{full(1, "man"), full(1, "man"), false},
		{full(1, "man"), &body{User: 2}, false},
	} {
		if suits(c.a, c.b) != c.want || suits(c.b, c.a) != c.want {
			t.Errorf("%s into %v and %s into %v: want %v both ways", c.a.Gender, c.a.Into, c.b.Gender, c.b.Into, c.want)
		}
	}
}

// TestTheWholeThing is two people meeting.
func TestTheWholeThing(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man", "woman")
	h.settle(wren, "wren", "woman", "man")
	h.photograph(wren)
	h.photograph(robin)
	h.press(robin, custom("nudge"))

	card := h.press(robin, custom("deck"))
	card.has(t, "wren, 27", "wren wants your chips", "one of these is a cuckoo's")
	// Who she is on discord, and what she told skua in confidence, aren't
	// anywhere in what discord is sent.
	card.hasnt(t, wren.String(), `"woman"`, `"man"`)
	if !slices.Equal(card.files, []string{"lovebird.webp"}) {
		t.Fatalf("an unearned card shows %v", card.files)
	}
	// Coming back shows the same card, not a new one.
	h.press(robin, custom("deck")).has(t, "wren, 27")

	// A wrong guess is the only guess.
	wrong := h.press(robin, card.id(t, "guess")[:len(card.id(t, "guess"))-1]+"1")
	wrong.has(t, "that one's true")
	if !slices.Equal(wrong.files, []string{"lovebird.webp"}) {
		t.Fatalf("a wrong guess shows %v", wrong.files)
	}
	again := h.press(robin, card.id(t, "guess"))
	if !slices.Equal(again.files, []string{"lovebird.png"}) { // nothing happened, so nothing moves
		t.Fatal("a second guess was taken")
	}
	again.hasnt(t, "the cuckoo's: ")

	if f := h.press(robin, card.id(t, "like")); f.modal == nil {
		t.Fatal("like opened no form")
	}
	like := func(user snowflake.ID, c reply, note string) reply {
		return h.submit(user, "like:"+strings.TrimPrefix(c.id(t, "like"), custom("like")+":"), map[string]any{"part": radio("answer0"), "note": note})
	}
	like(robin, card, "have my *chips*").has(t, "keep that to herself", "that's everyone for today")
	h.press(robin, custom("matches")).has(t, "nobody yet")

	// Nothing wren can see says robin liked her.
	h.run(wren).hasnt(t, "new", "hatched")
	hers := h.press(wren, custom("deck"))
	hers.has(t, "robin, 27")
	hers.hasnt(t, robin.String(), "have my")
	right := h.press(wren, hers.id(t, "guess"))
	right.has(t, "✓ that's the cuckoo's", "✗ the cuckoo's: robin has a twin")
	if !slices.Equal(right.files, []string{"lovebird.webp", "photo0.jpg"}) {
		t.Fatalf("an earned card shows %v", right.files)
	}
	match := like(wren, hers, "")
	match.has(t, "it's a match", "<@"+robin.String()+">", `have my \*chips\*`)

	// Robin asked for a dm, and it says nothing.
	select {
	case <-h.rest.said:
	case <-time.After(5 * time.Second):
		t.Fatal("no dm")
	}
	h.rest.mu.Lock()
	dm := h.rest.sent[robin]
	h.rest.mu.Unlock()
	if len(dm) != 1 || strings.Contains(dm[0].Content, "wren") || strings.Contains(dm[0].Content, "lovebird") {
		t.Fatalf("the dm: %+v", dm)
	}
	h.run(robin).has(t, "something hatched")
	list := h.press(robin, custom("matches"))
	list.has(t, "wren", "new")
	shown := h.press(robin, list.id(t, "match"+":"+h.profile(wren).id.String()))
	shown.has(t, "it's a match", "<@"+wren.String()+">", "✗ the cuckoo's: wren has a twin")
	if !slices.Equal(shown.files, []string{"lovebird.webp", "photo0.jpg"}) {
		t.Fatalf("a match shows %v", shown.files)
	}
	h.press(robin, list.id(t, "match"+":"+h.profile(wren).id.String())).hasnt(t, "it's a match")

	h.press(robin, shown.id(t, "unmatch")).has(t, "gone from both your lists", "nobody yet")
	robins := h.profile(robin).id.String()
	// Unmatching first is no way out of being reported, and nothing on her
	// screen says he's there to be, or that he did it.
	gone := h.press(wren, custom("matches"))
	gone.has(t, "nobody yet")
	gone.hasnt(t, "robin", h.profile(robin).id.String())
	h.press(wren, custom("match")+":"+h.profile(robin).id.String()).has(t, "not in the deck any more")
	if f := h.press(wren, gone.id(t, "safety")); f.modal == nil {
		t.Fatal("no form")
	}
	about := func(who snowflake.ID) reply {
		return h.submit(wren, "safety:"+someone, map[string]any{"who": who, "reason": radio("minor")})
	}
	real := about(robin)
	real.has(t, "✓ sent")
	if list, _, err := h.m.book.reports(t.Context(), h.profile(robin)); err != nil || len(list) != 1 {
		t.Errorf("%d reports on him, %v", len(list), err)
	}
	if h.profile(robin).state != open {
		t.Error("a report after parting hid him on one word, so it could be revenge")
	}
	// Somebody who was never here, and herself, read exactly the same.
	if nobody, self := about(finch), about(wren); nobody.raw != real.raw || self.raw != real.raw {
		t.Errorf("the answer says who is here:\n%s\n%s", real.raw, nobody.raw)
	}
	// So does his old card, before and after he erases himself.
	old := func() reply {
		return h.submit(wren, "safety:"+robins, map[string]any{"reason": radio("other")})
	}
	before := old()
	h.press(robin, private("erased"))
	if after := old(); before.raw != after.raw {
		t.Errorf("an old card tells a block from an erasure:\n%s\n%s", before.raw, after.raw)
	}
	h.clock = h.clock.AddDate(0, 0, 1)
	h.press(wren, custom("deck")).has(t, "that's everyone")
}

// TestTheDatabaseGivesNothingAway reads every column the way a thief would.
func TestTheDatabaseGivesNothingAway(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man", "woman")
	h.settle(wren, "wren", "woman", "man")
	h.settle(finch, "finch", "woman", "man")
	h.photograph(wren)
	first := h.press(robin, custom("deck"))
	who := strings.TrimPrefix(first.id(t, "like"), custom("like")+":")
	h.submit(robin, "like:"+who, map[string]any{"part": radio("answer0"), "note": "a secret note"})
	h.press(robin, h.press(robin, custom("deck")).id(t, "pass"))
	if err := h.m.book.block(t.Context(), guildID, wren, finch, h.clock); err != nil {
		t.Fatal(err)
	}
	if err := h.m.book.bar(t.Context(), guildID, admin, h.clock.AddDate(1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	h.submit(wren, "safety:nope", nil)
	var dump strings.Builder
	for _, tb := range []string{"profile", "photo", "card", "block", "bar", "report"} {
		// escape shows a bytea's printable bytes as they are.
		rows, err := h.db.Query(t.Context(), fmt.Sprintf(`select t::text, (select string_agg(encode(decode(substr(v, 3), 'hex'), 'escape'), ' ') from json_each_text(row_to_json(t)) as j(k, v) where v like '\x%%') from lovebird_%s t`, tb))
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row string
			var raw *string
			if err := rows.Scan(&row, &raw); err != nil {
				t.Fatal(err)
			}
			dump.WriteString(row)
			if raw != nil {
				dump.WriteString(*raw)
			}
		}
		if rows.Err() != nil {
			t.Fatal(rows.Err())
		}
	}
	if dump.Len() < 5000 {
		t.Fatalf("the dump is only %d bytes; this test is reading nothing", dump.Len())
	}
	for _, s := range []string{robin.String(), wren.String(), finch.String(), admin.String(), "robin", "wren", "chips", "twin", "woman", "secret", "like", "pass", "JFIF"} {
		if strings.Contains(dump.String(), s) {
			t.Errorf("the database shows %q", s)
		}
	}
	// A like with a note and a pass are the same size.
	var sizes int
	if err := h.db.QueryRow(t.Context(), `select count(distinct length(body)) from lovebird_card`).Scan(&sizes); err != nil || sizes != 1 {
		t.Errorf("%d sizes of card, %v", sizes, err)
	}
	for _, s := range []string{"robin", "wren", "chips", "secret", wren.String()} {
		if strings.Contains(h.logs.String(), s) {
			t.Errorf("the log has %q: %s", s, h.logs)
		}
	}
	// One member's sealed body put in another's row is refused.
	if _, err := h.db.Exec(t.Context(), `update lovebird_profile set body = (select body from lovebird_profile where id = $1) where id = $2`, []byte(h.profile(robin).id), []byte(h.profile(wren).id)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.book.mine(t.Context(), guildID, wren); err == nil {
		t.Error("a swapped body opened")
	}
}

// TestNobodyYouWerentDealt: a custom ID made up or kept from before opens
// nothing.
func TestNobodyYouWerentDealt(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man", "woman")
	h.settle(wren, "wren", "woman", "man")
	h.photograph(wren)
	them := h.profile(wren).id.String()
	for _, verb := range []string{"guess", "like", "pass", "match", "unmatch"} {
		id := custom(verb, them)
		if verb == "guess" {
			id += ":0"
		}
		r := h.press(robin, id)
		r.has(t, "not in the deck any more")
		if len(r.files) > 0 || r.modal != nil {
			t.Errorf("%s got somewhere", verb)
		}
	}
	h.press(robin, custom("like", "garbage")).has(t, "older skua")
	h.submit(robin, "safety:garbage", map[string]any{"reason": radio("minor")}).has(t, "older skua")
	// Nor does naming her get someone she never matched with a report in.
	for _, at := range []string{them, someone} {
		h.submit(robin, "safety:"+at, map[string]any{"who": wren, "reason": radio("minor")}).has(t, "✓ sent")
	}
	h.submit(robin, "safety:"+someone, map[string]any{"reason": radio("minor")}).has(t, "say who")
	if h.profile(wren).state != open || len(h.rest.sent) > 0 {
		t.Error("a report on someone he never met counted")
	}

	// Dealt, but not a match: match isn't a way to her name.
	c := h.press(robin, custom("deck"))
	h.press(robin, custom("match")+":"+them).has(t, "not in the deck any more")
	h.press(robin, custom("guess", them, "7")).has(t, "older skua")
	// She closes up with robin's card still on his screen.
	h.press(wren, custom("pause"))
	if r := h.press(robin, c.id(t, "guess")); len(r.files) > 0 {
		t.Error("a closed nest's photos opened")
	}
	h.submit(robin, "like:"+them, map[string]any{"part": radio("all")}).has(t, "not in the deck any more")
	h.press(wren, custom("open"))
	h.submit(robin, "like:"+them, map[string]any{"part": radio("lies")}).has(t, "pick the thing")
	// And robin has to be open himself to look.
	h.press(robin, custom("pause"))
	h.press(robin, custom("deck")).has(t, "your nest is closed")
}

func TestTheDeckRunsDryAndSheSteals(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	for i := range perDay + 2 {
		h.settle(wren+snowflake.ID(100+i), "bird"+string(rune('a'+i)), "woman")
	}
	h.press(robin, custom("steal")).has(t, "nobody to steal back")
	r := h.press(robin, custom("deck"))
	for range perDay {
		r = h.press(robin, r.id(t, "pass"))
	}
	r.has(t, "that's everyone for today", "steal for a living")
	back := h.press(robin, custom("steal"))
	back.has(t, "back in your lap")
	dry := h.press(robin, back.id(t, "pass"))
	dry.hasnt(t, "steal one back")
	h.press(robin, custom("steal")).has(t, "that's everyone for today")
	h.clock = h.clock.AddDate(0, 0, 1)
	h.press(robin, custom("deck")).has(t, "27")
}

func TestReports(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	h.settle(finch, "finch", "woman")
	h.photograph(wren)
	them := h.profile(wren).id.String()
	review := custom("review", them)
	h.press(admin, review).has(t, "dealt with")

	deal := func(to snowflake.ID) {
		if err := h.m.book.deal(t.Context(), h.profile(to), h.profile(wren).id, h.clock); err != nil {
			t.Fatal(err)
		}
	}
	say := func(who snowflake.ID, reason string) reply {
		return h.submit(who, "safety:"+them, map[string]any{"reason": radio(reason), "note": "she's *awful*"})
	}
	deal(robin)
	if f := h.press(robin, custom("safety", them)); f.modal == nil {
		t.Fatal("no form")
	}
	say(robin, "made-up").has(t, "say what's going on")
	say(robin, "harassment").has(t, "✓ reported and blocked")
	if h.profile(wren).state != open {
		t.Error("one complaint of that kind hid her")
	}
	say(robin, "harassment").has(t, "✓ sent") // again, and it still counts once
	if h.profile(wren).state != open {
		t.Error("one member reporting twice hid her")
	}
	h.press(robin, custom("like", them)).has(t, "not in the deck any more")
	deal(finch)
	say(finch, "other")
	if h.profile(wren).state != held {
		t.Error("two members' complaints didn't hide her")
	}
	posted := h.rest.sent[staffCh]
	if len(posted) != 2 { // not one for saying it again
		t.Fatalf("%d cards for staff", len(posted))
	}
	if raw, _ := json.Marshal(posted); bytes.Contains(raw, []byte("wren")) || bytes.Contains(raw, []byte(wren.String())) || bytes.Contains(raw, []byte("awful")) || bytes.Contains(raw, []byte(robin.String())) {
		t.Errorf("the staff channel keeps too much: %s", raw)
	}

	// Held, she can't open up, and nobody but an admin can look.
	h.run(wren).has(t, "a moderator is looking")
	h.press(wren, custom("open")).has(t, "a moderator is looking")
	// Nor swap what she was reported for.
	h.submit(wren, "answer:0", map[string]any{"prompt": pick("steal"), "text": "nothing"}).has(t, "can't change until")
	h.submit(wren, "photos", map[string]any{"photos": upload{}}).has(t, "can't change until")
	if err := h.m.book.setPhotos(t.Context(), h.profile(wren), nil, h.clock); !errors.Is(err, errMoved) {
		t.Errorf("photos that were developing when she was held: %v", err)
	}
	h.press(robin, review).has(t, "only this server's admins")
	h.channel, h.nsfw = staffCh, false
	seen := h.press(admin, review)
	seen.has(t, "<@"+wren.String()+">", "harassing", `\*awful\*`)
	seen.hasnt(t, robin.String(), finch.String(), `"woman"`)
	if !strings.Contains(seen.raw, `"spoiler":true`) {
		t.Error("a reported photo isn't behind a spoiler")
	}
	if !strings.Contains(h.logs.String(), "did=review") || !strings.Contains(h.logs.String(), admin.String()) {
		t.Error("looking wasn't logged")
	}
	// One that comes in while they read can't be cleared unread.
	if _, _, _, err := h.m.book.file(t.Context(), h.profile(wren), admin, "minor", "", true, h.clock); err != nil {
		t.Fatal(err)
	}
	h.press(admin, seen.id(t, "clear")).has(t, "another report came in")
	if h.profile(wren).state != held {
		t.Error("an unread report was cleared")
	}
	seen = h.press(admin, review)
	seen.has(t, "they're under 18 · 1")
	h.press(admin, seen.id(t, "clear")).has(t, "✓ cleared")
	h.channel, h.nsfw = loveCh, true
	h.press(wren, custom("open")).has(t, "✓ your nest is open")

	// A grave one hides her at once, even when staff can't be told.
	h.settle(admin, "owl", "man")
	deal(admin)
	h.rest.fail = errors.New("no")
	say(admin, "minor").has(t, "tell an admin")
	h.rest.fail = nil
	if h.profile(wren).state != held {
		t.Fatal("a minor's report didn't hide her")
	}
	// The card is lost, and the report isn't.
	h.press(robin, custom("queue")).has(t, "only this server's admins")
	q := h.press(admin, custom("queue"))
	q.has(t, "waiting for someone")
	q.hasnt(t, "wren", wren.String())
	h.pressSelect(admin, custom("review"), them).has(t, "<@"+wren.String()+">")
	// Erasing herself while held isn't a way round it.
	h.press(wren, private("erase")).has(t, "erase everything?")
	h.press(wren, private("erased")).has(t, "all gone")
	h.run(wren).has(t, "closed to you")
	h.press(admin, review).has(t, "that profile is gone")
	h.press(admin, custom("queue")).has(t, "nothing is waiting")
}

func TestRemove(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(admin, "owl", "man")
	for _, pair := range [][2]snowflake.ID{{robin, admin}, {admin, robin}} {
		if err := h.m.book.deal(t.Context(), h.profile(pair[0]), h.profile(pair[1]).id, h.clock); err != nil {
			t.Fatal(err)
		}
	}
	h.submit(robin, "safety:"+h.profile(admin).id.String(), map[string]any{"reason": radio("other")})
	h.press(admin, custom("review", h.profile(admin).id.String())).has(t, "that one's about you")
	if _, _, _, err := h.m.book.file(t.Context(), h.profile(robin), admin, "photos", "", true, h.clock); err != nil {
		t.Fatal(err)
	}
	h.press(admin, custom("remove", h.profile(robin).id.String())).has(t, "✓ erased")
	h.run(robin).has(t, "closed to you")
	h.press(admin, custom("remove", "x")).has(t, "older skua")
}

func TestJustBlocking(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	c := h.press(robin, custom("deck"))
	h.submit(robin, "safety:"+strings.TrimPrefix(c.id(t, "safety"), custom("safety")+":"), map[string]any{"reason": radio("block")}).has(t, "✓ blocked")
	if len(h.rest.sent) > 0 {
		t.Error("a block told staff")
	}
	// It holds for her too, and through her starting over.
	h.press(wren, custom("deck")).has(t, "that's everyone")
	h.press(wren, private("erased"))
	h.clock = h.clock.Add(restAfter)
	h.settle(wren, "jenny", "woman")
	h.press(wren, custom("deck")).has(t, "that's everyone")
	h.press(robin, custom("deck")).has(t, "that's everyone")
}

func TestExportAndErase(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	h.photograph(robin)
	c := h.press(robin, custom("deck"))
	h.submit(robin, "like:"+strings.TrimPrefix(c.id(t, "like"), custom("like")+":"), map[string]any{"part": radio("eggs"), "note": "hello you"})
	out := h.press(robin, private("export"))
	z, err := zip.NewReader(bytes.NewReader(out.zip), int64(len(out.zip)))
	if err != nil || len(z.File) != 2 {
		t.Fatalf("the copy: %v", err)
	}
	f, _ := z.File[0].Open()
	raw, _ := io.ReadAll(f)
	for _, want := range []string{robin.String(), `"gender": "man"`, "robin has a twin", "hello you", "agreed_on", `"last_came_by": "2026-12-`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("the copy is missing %q: %s", want, raw)
		}
	}
	if bytes.Contains(raw, []byte("wren")) || bytes.Contains(raw, []byte(wren.String())) {
		t.Error("the copy has somebody else in it")
	}
	h.press(robin, private("erased")).has(t, "all gone")
	var left int
	if err := h.db.QueryRow(t.Context(), `select (select count(*) from lovebird_profile) + (select count(*) from lovebird_photo) + (select count(*) from lovebird_card)`).Scan(&left); err != nil || left != 1 {
		t.Errorf("%d rows left, want wren's profile alone, %v", left, err)
	}
	// Starting over isn't a way to a fresh deck.
	h.run(robin).has(t, "find your bird")
	h.submit(robin, "join", yes).has(t, "you can join again")
	h.clock = h.clock.Add(restAfter)
	h.submit(robin, "join", yes).has(t, "✓ you're in")
}

// TestPrivacyAlwaysWorks: lovebird off, shut or somewhere else, a member
// can still see, copy and erase what it keeps.
func TestPrivacyAlwaysWorks(t *testing.T) {
	h := newHouse(t)
	h.command(robin, "privacy").has(t, "no profile of yours")
	h.settle(robin, "robin", "man")
	h.nsfw, h.channel = false, openCh
	delete(h.m.set, guildID)
	h.toggles.OptIn("lovebird")
	h.run(robin).has(t, "lovebird is off")
	r := h.command(robin, "privacy")
	r.has(t, "agreed", testConfig.Contact)
	whole := h.press(robin, private("notice"))
	whole.has(t, testConfig.Keeper)
	// No button on the way leads into lovebird, which is off.
	for _, at := range []reply{r, whole, h.press(robin, private("erase"))} {
		for _, id := range at.ids {
			if !strings.HasPrefix(id, privateID+":") || strings.HasSuffix(id, ":in") {
				t.Errorf("%s leads somewhere shut", id)
			}
		}
	}
	h.press(robin, within("show")).id(t, "home")
	if len(h.press(robin, private("export")).zip) == 0 {
		t.Error("no copy")
	}
	h.press(robin, private("erase")).has(t, "erase everything?")
	h.press(robin, private("what")).has(t, "older skua")
	h.press(robin, private("erased")).has(t, "all gone")
	if _, err := h.m.book.mine(t.Context(), guildID, robin); !errors.Is(err, errNone) {
		t.Error("it's still there")
	}
	if _, ok := any(h.m.Privacy()).(core.Helper); ok {
		t.Error("privacy has a /help page, so a server could switch it off")
	}
}

// TestPhotosDontHoldUpTheGateway: the form's handler returns while the
// picture is still on its way.
func TestPhotosDontHoldUpTheGateway(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	let := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-let
		_, _ = w.Write(snap(64, 64))
	}))
	was := cdn
	cdn = func(*url.URL) bool { return true }
	t.Cleanup(func() { srv.Close(); cdn = was })
	h.async = true
	h.submit(robin, "photos", map[string]any{"photos": upload{srv.URL}, "mine": true})
	h.submit(robin, "photos", map[string]any{"photos": upload{srv.URL}, "mine": true}).has(t, "still developing")
	if n, _, _ := h.m.book.photoCount(t.Context(), h.profile(robin).id); n != 0 {
		t.Error("it was kept before it arrived")
	}
	close(let)
	h.m.work.Wait()
	if n, _, _ := h.m.book.photoCount(t.Context(), h.profile(robin).id); n != 1 {
		t.Error("it was never kept")
	}
}

// TestShuttingDown: an upload that can't finish says so.
func TestShuttingDown(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	if !h.m.Shut(time.Second) {
		t.Error("nothing was under way")
	}
	let := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-let }))
	was := cdn
	cdn = func(*url.URL) bool { return true }
	t.Cleanup(func() { close(let); srv.Close(); cdn = was })
	h.async = true
	h.submit(robin, "photos", map[string]any{"photos": upload{srv.URL}, "mine": true})
	if !h.m.Shut(2 * time.Second) {
		t.Error("it's still going")
	}
	if len(h.rest.told) != 1 || !strings.Contains(h.rest.told[0], "try again") {
		t.Errorf("told %q", h.rest.told)
	}
}

// TestEnoughPhotos: refused or not, a member gets so many a day.
func TestEnoughPhotos(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	at := h.camera()
	send := func() reply {
		return h.submit(robin, "photos", map[string]any{"photos": upload{at + "/me.jpg"}, "mine": true})
	}
	for range maxSends {
		send().hasnt(t, "enough photos")
		h.submit(robin, "photos", map[string]any{"photos": upload{}}).hasnt(t, "enough photos")
	}
	send().has(t, "enough photos for one day")
	h.clock = h.clock.AddDate(0, 0, 1)
	send().hasnt(t, "enough photos")
}

// TestHowPhotosWent: once they're kept nobody is told they weren't, and
// running out of time is still said.
func TestHowPhotosWent(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.rest.lost = errors.New("unknown message")
	h.photograph(robin)
	if len(h.rest.told) != 1 || !strings.HasPrefix(h.rest.told[0], "✓ photos kept") {
		t.Errorf("told %q", h.rest.told)
	}
	e, _ := coretest.Modal(t, form+":photos", nil, h.as(robin))
	e.Client().Rest = h.rest
	out, cancel := context.WithCancel(t.Context())
	cancel()
	h.m.followUp(out, e, "too slow")
	if len(h.rest.told) != 2 {
		t.Error("nothing was said once the time ran out")
	}
}

func TestAgreeingAgainWhileOpen(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	r := h.submit(robin, "join", yes)
	r.has(t, "your nest is open, so people can be dealt it")
	r.hasnt(t, "nobody is dealt this")
}

// TestTheLongestCards: everything at its limit and made of what escaping
// doubles still fits in a message, which capture checks.
func TestTheLongestCards(t *testing.T) {
	h := newHouse(t)
	full := func(user snowflake.ID) *profile {
		h.settle(user, "bird", "man")
		p := h.profile(user)
		p.Name = strings.Repeat("*", maxName)
		for i := range p.Answers {
			p.Answers[i] = answer{asks[i].key, strings.Repeat("*\n", maxAnswer/2)}
		}
		for i := range p.Eggs {
			p.Eggs[i] = strings.Repeat("_", maxEgg)
		}
		if err := h.m.book.save(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := full(robin), full(wren)
	note := strings.Repeat("*", maxNote)
	for i, why := range []string{"minor", "photos", "explicit", "harassment", "other"} {
		if _, _, _, err := h.m.book.file(t.Context(), b, finch+snowflake.ID(10+i), why, note, false, h.clock); err != nil {
			t.Fatal(err)
		}
	}
	h.press(admin, custom("review", b.id.String())).has(t, "they're under 18 · 1")
	if err := h.m.book.setState(t.Context(), b.id, open); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]*profile{{a, b}, {b, a}} {
		if err := h.m.book.deal(t.Context(), pair[0], pair[1].id, h.clock); err != nil {
			t.Fatal(err)
		}
		h.submit(pair[0].User, "like:"+pair[1].id.String(), map[string]any{"part": radio("all"), "note": note})
	}
	h.press(robin, custom("match")+":"+b.id.String()).has(t, "it's a match")
}

// TestAMatchLastsFromTheDayItsMade, however long the first like waited.
func TestAMatchLastsFromTheDayItsMade(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	like := func(a, b snowflake.ID) {
		t.Helper()
		if err := h.m.book.deal(t.Context(), h.profile(a), h.profile(b).id, h.clock); err != nil {
			t.Fatal(err)
		}
		h.submit(a, "like:"+h.profile(b).id.String(), map[string]any{"part": radio("all")})
	}
	later := func(days int) {
		t.Helper()
		h.clock = h.clock.AddDate(0, 0, days)
		for _, u := range []snowflake.ID{robin, wren} {
			h.run(u)
		}
		if err := h.m.sweep(t.Context(), h.rest); err != nil {
			t.Fatal(err)
		}
	}
	like(robin, wren)
	// Dealt long before she answers, and kept from when she does.
	if err := h.m.book.deal(t.Context(), h.profile(wren), h.profile(robin).id, h.clock); err != nil {
		t.Fatal(err)
	}
	later(cardLife - 1)
	like(wren, robin)
	later(cardLife - 1)
	h.press(robin, custom("matches")).has(t, "wren")
	h.press(wren, custom("matches")).has(t, "robin")
	later(1)
	h.press(robin, custom("matches")).has(t, "nobody yet")
}

func TestManyMatches(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	p := h.profile(robin)
	for i := range 27 {
		o := wren + snowflake.ID(100+i)
		h.settle(o, fmt.Sprintf("bird%02d", i), "woman")
		for _, pair := range [][2]*profile{{p, h.profile(o)}, {h.profile(o), p}} {
			if err := h.m.book.deal(t.Context(), pair[0], pair[1].id, h.clock); err != nil {
				t.Fatal(err)
			}
			c, err := h.m.book.card(t.Context(), pair[0], pair[1].id)
			if err != nil {
				t.Fatal(err)
			}
			c.Verdict = liked
			if err := h.m.book.judge(t.Context(), pair[0], c, h.clock); err != nil {
				t.Fatal(err)
			}
		}
	}
	first := h.press(robin, custom("matches"))
	first.has(t, "bird00", "bird24")
	first.hasnt(t, "bird25")
	second := h.press(robin, custom("matches", "1"))
	second.has(t, "bird25", "bird26")
	second.hasnt(t, "bird24")
	h.press(robin, custom("matches", "99")).has(t, "bird26")
}

// TestReportsAtTheSameMoment: however two land together, the second one
// counts the first.
func TestReportsAtTheSameMoment(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	for range 20 {
		o := h.profile(wren)
		var both sync.WaitGroup
		for _, who := range []snowflake.ID{robin, finch} {
			both.Go(func() {
				if _, _, _, err := h.m.book.file(t.Context(), o, who, "harassment", "", false, h.clock); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		if o = h.profile(wren); o.state != held {
			t.Fatal("two members' reports didn't hide her")
		}
		_, mark, err := h.m.book.reports(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.m.book.settle(t.Context(), o, mark); err != nil {
			t.Fatal(err)
		}
		if err := h.m.book.settle(t.Context(), o, mark); !errors.Is(err, errSettled) {
			t.Errorf("settling twice: %v", err)
		}
	}
}

// TestHeldWhileEditing: a form read before the hold can't write after it,
// and a save read during one can't put it back once it's lifted.
func TestHeldWhileEditing(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	was := h.profile(wren)
	if _, _, _, err := h.m.book.file(t.Context(), was, robin, "explicit", "", true, h.clock); err != nil {
		t.Fatal(err)
	}
	was.Name = "innocent"
	if err := h.m.book.save(t.Context(), was); !errors.Is(err, errMoved) {
		t.Errorf("an edit after the hold: %v", err)
	}
	now := h.profile(wren)
	_, mark, err := h.m.book.reports(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.m.book.settle(t.Context(), now, mark); err != nil {
		t.Fatal(err)
	}
	now.Nudge = true
	if err := h.m.book.save(t.Context(), now); err != nil || h.profile(wren).state != paused {
		t.Errorf("a lifted hold came back: %s, %v", h.profile(wren).state, err)
	}
}

func TestStealingTakesAPlace(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	h.press(robin, h.press(robin, custom("deck")).id(t, "pass"))
	h.clock = h.clock.AddDate(0, 0, 1)
	h.press(robin, custom("steal")).has(t, "up to 7 more")
	h.press(robin, custom("deck")).has(t, "up to 7 more")
}

// TestNewEggsWhileLooking: a guess at eggs that have changed isn't spent.
func TestNewEggsWhileLooking(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	c := h.press(robin, custom("deck"))
	h.submit(wren, "eggs", map[string]any{"a": "new one", "b": "new two", "lie": "new lie"})
	r := h.press(robin, c.id(t, "guess"))
	r.has(t, "didn't count", "new lie")
	h.press(robin, r.id(t, "guess")).has(t, "✓ that's the cuckoo's")
}

// TestNewEggsAfterAGuess: a guess is about the eggs it was made at.
func TestNewEggsAfterAGuess(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	c := h.press(robin, custom("deck"))
	h.press(robin, strings.TrimSuffix(c.id(t, "guess"), "0")+"1").has(t, "true after all: wren fears geese")
	h.m.pick = func(n int) int { return min(1, n-1) }
	h.submit(wren, "eggs", map[string]any{"a": "new one", "b": "new two", "lie": "new lie"})
	r := h.press(robin, custom("deck"))
	r.has(t, "laid new eggs", "new lie")
	r.hasnt(t, "true after all", "the cuckoo's: ")
}

// TestNewEggsAfterARightGuess doesn't give the new lie away.
func TestNewEggsAfterARightGuess(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	h.press(robin, h.press(robin, custom("deck")).id(t, "guess")).has(t, "✓ that's the cuckoo's")
	h.submit(wren, "eggs", map[string]any{"a": "new one", "b": "new two", "lie": "new lie"})
	r := h.press(robin, custom("deck"))
	r.has(t, "laid new eggs", "new lie")
	r.hasnt(t, "the cuckoo's: ")
}

func TestKeepingNothingTooLong(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	h.settle(finch, "finch", "woman")
	h.press(robin, custom("deck"))
	count := func(tb string) (n int) {
		if err := h.db.QueryRow(t.Context(), "select count(*) from lovebird_"+tb).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sweep := func() {
		t.Helper()
		if err := h.m.sweep(t.Context(), h.rest); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if count("profile") != 3 || count("card") != 1 {
		t.Fatal("the sweep took something early")
	}
	// Whoever left the server goes, whether or not skua saw it happen.
	h.rest.gone[finch] = true
	sweep()
	if count("profile") != 2 {
		t.Error("someone who left is still kept")
	}
	// Discord not answering isn't somebody leaving.
	h.rest.fail = &rest.Error{Response: &http.Response{StatusCode: http.StatusBadGateway}}
	if h.m.sweep(t.Context(), h.rest) == nil || count("profile") != 2 {
		t.Error("an outage was taken for an answer")
	}
	h.rest.fail = nil
	// A server skua was removed from while she was down is forgotten too.
	const other = snowflake.ID(9)
	if _, err := h.m.book.create(t.Context(), other, robin, h.clock); err != nil {
		t.Fatal(err)
	}
	sweep()
	if count("profile") != 3 {
		t.Fatal("a server she's still in was forgotten")
	}
	// One server not answering doesn't keep someone who left another.
	h.settle(finch+50, "owl", "woman")
	h.rest.gone[finch+50], h.rest.down = true, other
	if h.m.sweep(t.Context(), h.rest) == nil || count("profile") != 3 {
		t.Errorf("%d profiles with one server down", count("profile"))
	}
	h.rest.down = 0
	h.rest.left[other] = true
	sweep()
	if count("profile") != 2 {
		t.Error("a server she isn't in is still kept")
	}
	h.clock = h.clock.AddDate(0, 0, hideAfter)
	h.run(robin)
	h.press(robin, custom("deck")).hasnt(t, "wren, 27")
	h.clock = h.clock.AddDate(0, 0, cardLife-hideAfter)
	sweep()
	if count("card") != 0 {
		t.Error("an old card is still kept")
	}
	h.clock = h.clock.AddDate(0, 0, eraseAfter-cardLife)
	sweep()
	if count("profile") != 1 {
		t.Errorf("%d profiles, want robin's alone", count("profile"))
	}
	if err := h.m.book.block(t.Context(), guildID, robin, wren, h.clock); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		h.m.OnEvent(&events.GuildMemberLeave{GuildID: guildID, User: discord.User{ID: robin}})
		h.m.work.Wait()
	}
	if count("profile") != 0 {
		t.Error("a member who left is still kept")
	}
	h.clock = h.clock.AddDate(0, 0, blockLife)
	sweep()
	if count("block") != 0 {
		t.Error("an old block is still kept")
	}
	h.settle(robin, "robin", "man")
	h.m.OnEvent(&events.GuildLeave{GenericGuild: &events.GenericGuild{GuildID: guildID}})
	h.m.work.Wait()
	if count("profile") != 0 || h.m.settingsOf(guildID).ready() {
		t.Error("a server skua left is still kept")
	}
}

func TestNewMasterKey(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.photograph(robin)
	was := h.profile(robin)
	start := func(keys string) (*Module, error) {
		c := testConfig
		c.Keys = keys
		return New(context.Background(), h.m.log, guard.New(), h.db, c)
	}
	if _, err := start(key(8)); err == nil {
		t.Fatal("it started with keys that open nothing")
	}
	if _, err := start(key(8) + "," + key(7)); err != nil {
		t.Fatal(err)
	}
	// Somebody who reported under the old key is still one person.
	both := testConfig
	both.Keys = key(8) + "," + key(7)
	next, err := New(context.Background(), h.m.log, guard.New(), h.db, both)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range []*book{h.m.book, next.book} {
		if n, state, _, err := b.file(t.Context(), was, wren, "other", "", false, h.clock); err != nil || n != 1 || state != open {
			t.Errorf("report %d: %d reporters, %s, %v", i, n, state, err)
		}
	}
	// The old key can go now.
	m, err := start(key(8))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.book.mine(t.Context(), guildID, robin)
	if err != nil || p.Name != "robin" {
		t.Fatalf("%+v, %v", p, err)
	}
	if ph, err := m.book.photos(t.Context(), p, true); err != nil || len(ph) != 1 {
		t.Errorf("%d photos, %v", len(ph), err)
	}
}

func TestSettings(t *testing.T) {
	h := newHouse(t)
	delete(h.m.set, guildID)
	if r := h.m.Report(guildID); len(r.Notes) != 1 || len(r.Controls) != 3 {
		t.Errorf("%+v", r)
	}
	h.pickChannel(robin, "channel", "4").has(t, "only this server's admins")
	h.pickChannel(admin, "channel", "71").has(t, "isn't age-restricted")
	h.pickChannel(admin, "channel", "90").has(t, "in this server")
	h.pickChannel(admin, "channel", "99").has(t, "can't see that channel")
	h.rest.everyone = discord.PermissionViewChannel
	h.pickChannel(admin, "mods", "71").has(t, "everyone can see")
	h.rest.everyone = discord.PermissionAdministrator
	h.pickChannel(admin, "mods", "70").has(t, "everyone can see")
	h.rest.everyone = 0 // a server that shows nobody anything without a role
	h.pickChannel(admin, "mods", "71").has(t, "✓ reports go to")
	h.pickChannel(admin, "mods")
	h.rest.everyone = discord.PermissionViewChannel
	h.pickChannel(admin, "other", "71").has(t, "older skua")
	h.pickChannel(admin, "channel", "4").has(t, "✓ lovebird lives in <#4>", "shut until both")
	h.pickChannel(admin, "mods", "70").has(t, "✓ reports go to <#70>")
	if r := h.m.Report(guildID); len(r.Rows) != 3 {
		t.Errorf("%+v", r)
	}
	if set, err := h.m.book.settings(t.Context()); err != nil || set[guildID] != (settings{loveCh, staffCh, set[guildID].card, loveCh}) {
		t.Errorf("%v, %v", set, err)
	}
	h.pickChannel(admin, "mods").has(t, "shut until both")
}

// TestTwoThingsAtOnce: a save from a screen that's out of date is refused,
// not written over what came after it.
func TestTwoThingsAtOnce(t *testing.T) {
	h := newHouse(t)
	h.settle(robin, "robin", "man")
	h.settle(wren, "wren", "woman")
	a, b := h.profile(robin), h.profile(robin)
	a.Name, b.Name = "first", "second"
	if err := h.m.book.save(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := h.m.book.save(t.Context(), b); !errors.Is(err, errMoved) {
		t.Errorf("a stale save: %v", err)
	}
	h.press(robin, custom("deck"))
	p, o := h.profile(robin), h.profile(wren)
	one, _ := h.m.book.card(t.Context(), p, o.id)
	two, _ := h.m.book.card(t.Context(), p, o.id)
	one.Guess, two.Guess = 1, 0
	if err := h.m.book.judge(t.Context(), p, one, h.clock); err != nil {
		t.Fatal(err)
	}
	if err := h.m.book.judge(t.Context(), p, two, h.clock); !errors.Is(err, errMoved) {
		t.Errorf("two guesses at once: %v", err)
	}
	again, err := h.m.book.create(t.Context(), guildID, robin, h.clock)
	if err != nil || again.Name != "first" {
		t.Errorf("joining twice: %+v, %v", again, err)
	}
}

func TestPlain(t *testing.T) {
	got := plain("**hi** <@5> @everyone [x](https://evil.example) # big")
	for _, live := range []string{"**hi", "<@5", "@everyone", "](", "https://"} {
		if strings.Contains(strings.ReplaceAll(got, `\`+live[:1], ""), live) {
			t.Errorf("%q is still live in %q", live, got)
		}
	}
}
