// Package lovebird is /lovebird: dating inside one server, for adults who
// opt in. A profile is answers, three eggs of which one is planted, and
// photos that stay pixel art until the viewer calls the planted egg or the
// two match. Nobody learns who liked them unless they liked them back.
//
// It holds what people would least like to see leaked, so everything they
// tell it is sealed before it reaches the database (store.go), nothing they
// tell it is ever logged, and custom IDs carry only random profile ids.
package lovebird

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/filter"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/intents"
	"github.com/6586x57890143/skua/internal/vault"
)

// Name is the module's, which main makes opt-in.
const Name = "lovebird"

// id leads every component's custom ID, form every modal's.
const (
	id   = "lovebird"
	form = "lovebird-form"
)

// Config is what lovebird can't run without.
type Config struct {
	// Keys are the vault's master keys, newest first.
	Keys string
	// Keeper and Contact are who answers for the data and where to write,
	// as the privacy notice gives them.
	Keeper, Contact string
}

func FromEnv() Config {
	return Config{
		Keys:    os.Getenv("SKUA_LOVEBIRD_KEYS"),
		Keeper:  strings.TrimSpace(os.Getenv("SKUA_LOVEBIRD_KEEPER")),
		Contact: strings.TrimSpace(os.Getenv("SKUA_LOVEBIRD_CONTACT")),
	}
}

// Configured is whether anyone meant to run it.
func (c Config) Configured() bool { return c.Keys != "" || c.Keeper != "" || c.Contact != "" }

// settings is a server's lovebird: the age-restricted channel it lives in
// and the staff channel its reports go to. It's shut until both are set.
// card is the message explaining it, and cardAt the channel that's in.
type settings struct{ channel, mods, card, cardAt snowflake.ID }

func (s settings) ready() bool { return s.channel != 0 && s.mods != 0 }

type Module struct {
	log    *slog.Logger
	guard  *guard.Guard
	book   *book
	filter *filter.Filter
	cfg    Config
	now    func() time.Time
	pick   func(n int) int
	// Admin is the router's rule, checked again on every admin control.
	Admin func(discord.Interaction) bool
	// Keeper is whether someone runs skua herself. Only they set the
	// automatic photo check, which is the same in every server.
	Keeper func(snowflake.ID) bool

	boot sync.Once
	// work is what runs off the gateway's goroutine; a test waits on it.
	work sync.WaitGroup
	// darkroom lets one photo be decoded at a time: a big one takes 100 MB.
	darkroom chan struct{}
	// easels is how many pictures are drawn at a time.
	easels chan struct{}
	// eye is nil when photos go straight to staff.
	eye    atomic.Pointer[eye]
	eyeURL string

	// posting holds a server's card to one at a time.
	posting sync.Mutex
	// up ends when down is called, as skua shuts down.
	up   context.Context
	down context.CancelFunc

	mu   sync.Mutex
	set  map[snowflake.ID]settings
	sent sends
	// prints are the scenes drawn so far, which have nobody in them.
	prints map[string]drawing
}

// New is lovebird on db. It refuses to run half configured, or at a log
// level where disgo writes whole messages, profiles among them, to the log.
func New(ctx context.Context, log *slog.Logger, g *guard.Guard, db DB, cfg Config) (*Module, error) {
	if cfg.Keeper == "" || cfg.Contact == "" {
		return nil, errors.New("lovebird: SKUA_LOVEBIRD_KEEPER and SKUA_LOVEBIRD_CONTACT have to say who answers for the data")
	}
	if log.Enabled(ctx, slog.LevelDebug) {
		return nil, errors.New("lovebird: won't run with SKUA_LOG_LEVEL=debug, which logs every message's content")
	}
	v, err := vault.New(cfg.Keys)
	if err != nil {
		return nil, err
	}
	m := &Module{
		log: log, guard: g, book: &book{db: db, vault: v}, filter: filter.Default(), cfg: cfg, now: time.Now, pick: rand.IntN,
		darkroom: make(chan struct{}, 1), easels: make(chan struct{}, 2), prints: map[string]drawing{}, set: map[snowflake.ID]settings{}, eyeURL: openRouter,
	}
	m.up, m.down = context.WithCancel(context.Background())
	s, err := m.book.eye(ctx)
	if err != nil {
		return nil, err
	}
	m.watch(s)
	if m.set, err = m.book.settings(ctx); err != nil {
		return nil, err
	}
	// Opening every profile also proves the keys are the right ones before
	// anyone is told their profile doesn't exist.
	n, err := m.book.rotate(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		log.Info("lovebird: profiles moved to the new master key", "count", n)
	}
	return m, nil
}

func (*Module) Name() string { return "lovebird" }

// Want is guilds; with members granted too, a profile goes the moment its
// member leaves rather than at the next sweep.
func (*Module) Want() intents.Want {
	return intents.Want{Required: gateway.IntentGuilds, Optional: gateway.IntentGuildMembers}
}

// Perms is a report's card in the staff channel, with its icon attached
// until brand has synced. The rest is replies.
func (*Module) Perms() discord.Permissions {
	return discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionEmbedLinks | discord.PermissionAttachFiles
}

func (*Module) Help() core.Help {
	return core.Help{
		Color: brand.ColorLove,
		Line:  "dating in this server, for adults who opt in",
		About: "run /lovebird in its channel to build a nest: a couple of answers, up to four photos and three eggs, which are things about you where one is a cuckoo's, planted and false. then she deals you a few people a day. a moderator checks every photo before anyone else sees it, and then they're pixel art until you call the cuckoo's egg or the two of you match. like someone and they never know unless they like you back, and then you both get each other's name. pass on someone and once a day she can steal one back for you, since stealing is what skuas do.\n\nit's for people 18 and over, only you can see your cards, and only people with an open nest in this server can be dealt yours. what you tell it is encrypted before it's stored, with a key of its own for every profile. /privacy has the whole notice, a copy of everything kept about you and the button that erases it, and works even while lovebird is off.\n\nan admin picks an age-restricted channel for it and a staff channel on this page, where reports and photos to check go; it stays shut until both are set",
	}
}

func (m *Module) Commands() []core.Command {
	return []core.Command{
		{
			Create: discord.SlashCommandCreate{
				Name: "lovebird", Description: "dating in this server, 18 and over", NSFW: new(true),
				Contexts: []discord.InteractionContextType{discord.InteractionContextTypeGuild},
			},
			Tier: core.Public,
			Run: func(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
				v := visitor{e, m.shown(ctx, func(ctx context.Context, s screen) error { return e.CreateMessage(s.create(), rest.WithCtx(ctx)) }), nil}
				return m.enter(ctx, v, m.home)
			},
		},
		{
			Create: discord.SlashCommandCreate{
				Name: "lovebird-unbar", Description: "let someone back into lovebird",
				Contexts: []discord.InteractionContextType{discord.InteractionContextTypeGuild},
				Options:  []discord.ApplicationCommandOption{discord.ApplicationCommandOptionUser{Name: "member", Description: "who", Required: true}},
			},
			Tier: core.Admin,
			Run:  m.unbar,
		},
	}
}

func (m *Module) Components() []core.Component { return []core.Component{{ID: id, Run: m.press}} }
func (m *Module) Modals() []core.Modal         { return []core.Modal{{ID: form, Run: m.submit}} }

func (m *Module) settingsOf(guild snowflake.ID) settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set[guild]
}

// visitor is one interaction: show puts a screen where the member is
// looking, ask opens a form (nil where Discord won't take one).
type visitor struct {
	discord.Interaction
	show func(screen) error
	ask  func(discord.ModalCreate) error
}

// shown is send for screens with a picture in them: drawing one and
// sending it up takes a while, and the router runs on the gateway's
// goroutine, so both happen off it.
func (m *Module) shown(ctx context.Context, send func(context.Context, screen) error) func(screen) error {
	return func(s screen) error {
		if s.pic == nil {
			return send(ctx, s)
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		m.work.Go(func() {
			defer cancel()
			m.paint(ctx, &s)
			if err := send(ctx, s); err != nil {
				m.log.Warn("lovebird: showing a screen", "err", err)
			}
		})
		return nil
	}
}

// enter is the door every member's interaction comes through: a server
// that's set up, its own channel, still age-restricted, and a member who
// isn't barred. p is nil for someone with no profile.
func (m *Module) enter(ctx context.Context, v visitor, then func(context.Context, visitor, *profile) error) error {
	if v.GuildID() == nil {
		return core.Tell("lovebird only works in a server")
	}
	guild, user := *v.GuildID(), v.User().ID
	s := m.settingsOf(guild)
	if !s.ready() {
		return core.Tell("lovebird isn't set up here yet; an admin can do it on its /help page")
	}
	ch := v.Channel()
	if ch.MessageChannel == nil || ch.ID() != s.channel {
		return core.Tell("lovebird lives in <#" + s.channel.String() + ">; run it there")
	}
	if c, ok := ch.MessageChannel.(discord.GuildMessageChannel); !ok || !c.NSFW() {
		return core.Tell("this channel isn't age-restricted any more, so lovebird is shut until an admin fixes that")
	}
	barred, err := m.book.barred(ctx, guild, user, m.now())
	if err != nil {
		return err
	}
	if barred {
		return core.Tell("lovebird is closed to you in this server; an admin can look at it if that's a mistake")
	}
	p, err := m.book.mine(ctx, guild, user)
	if err != nil && !errors.Is(err, errNone) {
		return err
	}
	if p != nil {
		if err := m.book.touch(ctx, p.id, m.now()); err != nil {
			return err
		}
	}
	return then(ctx, v, p)
}

// press is every button and select: "lovebird:<verb>[:<profile>[:<arg>]]".
func (m *Module) press(ctx context.Context, e *events.ComponentInteractionCreate) error {
	parts := append(strings.Split(e.Data.CustomID(), ":"), "", "", "")
	verb, arg, extra := parts[1], parts[2], parts[3]
	switch verb {
	case "set":
		return m.setting(ctx, e, arg)
	case "eye":
		return m.eyeForm(ctx, e)
	case "card":
		return m.repost(ctx, e)
	case "start":
		// From the card everyone sees, so it opens beside it, for them alone.
		return m.enter(ctx, visitor{e, m.shown(ctx, func(ctx context.Context, s screen) error { return e.CreateMessage(s.create(), rest.WithCtx(ctx)) }), nil}, m.home)
	case "queue":
		return m.queue(ctx, e)
	case "review", "clear", "remove":
		if d, ok := e.Data.(discord.StringSelectMenuInteractionData); ok && len(d.Values) == 1 {
			arg = d.Values[0]
		}
		return m.moderate(ctx, e, verb, arg, extra)
	case "check", "fine", "refuse", "illegal":
		why := ""
		if d, ok := e.Data.(discord.StringSelectMenuInteractionData); ok && len(d.Values) == 1 {
			if verb == "check" {
				arg = d.Values[0]
			} else {
				why = d.Values[0]
			}
		}
		return m.check(ctx, e, verb, arg, extra, why)
	}
	if d, ok := e.Data.(discord.StringSelectMenuInteractionData); ok {
		if len(d.Values) != 1 {
			return errOld
		}
		arg = d.Values[0]
	}
	v := visitor{e, m.shown(ctx, func(ctx context.Context, s screen) error { return e.UpdateMessage(s.update(), rest.WithCtx(ctx)) }),
		func(f discord.ModalCreate) error { return e.Modal(f, rest.WithCtx(ctx)) }}
	return m.enter(ctx, v, func(ctx context.Context, v visitor, p *profile) error {
		// What works without a profile, or with one whose owner hasn't
		// agreed to the notice as it now reads.
		switch verb {
		case "home":
			return m.home(ctx, v, p)
		case "join":
			if arg != strconv.Itoa(noticeVersion()) { // not the notice they were shown
				return m.home(ctx, v, p)
			}
			return v.ask(joinForm())
		}
		if p == nil {
			return m.home(ctx, v, nil)
		}
		if p.Agreed != noticeVersion() {
			return m.home(ctx, v, p)
		}
		switch verb {
		case "nest":
			return m.nest(ctx, v, p, "")
		case "edit":
			return v.ask(editForm(p, arg))
		case "preview":
			return m.preview(ctx, v, p)
		case "open", "pause":
			return m.flip(ctx, v, p, verb == "open")
		case "nudge":
			p.Nudge = !p.Nudge
			if err := m.book.save(ctx, p); err != nil {
				return err
			}
			return m.nest(ctx, v, p, "")
		case "still":
			p.Still = !p.Still
			if err := m.book.save(ctx, p); err != nil {
				return err
			}
			return m.nest(ctx, v, p, "")
		case "deck":
			return m.deck(ctx, v, p, "", nil)
		case "steal":
			return m.steal(ctx, v, p)
		case "matches":
			return m.matches(ctx, v, p, "", arg)
		case "safety":
			// Opened without looking them up: whether it opens mustn't say
			// if they're still here.
			return v.ask(safetyForm(arg))
		}
		// The rest is about somebody else, whom p must have been dealt.
		other, c, err := m.met(ctx, p, arg)
		if err != nil {
			return err
		}
		switch verb {
		case "guess":
			return m.guess(ctx, v, p, other, c, extra)
		case "like":
			return v.ask(likeForm(other))
		case "pass":
			return m.pass(ctx, v, p, other, c)
		case "match":
			return m.showMatch(ctx, v, p, other, c)
		case "unmatch":
			return m.unmatch(ctx, v, p, other)
		}
		return errOld
	})
}

// submit is every form: "lovebird-form:<what>[:<arg>]".
func (m *Module) submit(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	parts := append(strings.Split(e.Data.CustomID, ":"), "", "")
	what, arg := parts[1], parts[2]
	if what == "eye" {
		return m.setEye(ctx, e)
	}
	v := visitor{e, m.shown(ctx, func(ctx context.Context, s screen) error { return e.UpdateMessage(s.update(), rest.WithCtx(ctx)) }), nil}
	return m.enter(ctx, v, func(ctx context.Context, v visitor, p *profile) error {
		if what == "join" {
			if arg != strconv.Itoa(noticeVersion()) {
				return core.Tell("the privacy notice just changed, so nothing was kept; run /lovebird again to read it")
			}
			return m.join(ctx, v, p, e.Data)
		}
		if p == nil || p.Agreed != noticeVersion() {
			return m.home(ctx, v, p)
		}
		if p.state == held && slices.Contains([]string{"basics", "answer", "eggs", "photos"}, what) {
			return core.Tell("a moderator is looking at your profile, so it can't change until they're done")
		}
		switch what {
		case "basics":
			return m.basics(ctx, v, p, e.Data)
		case "answer":
			return m.answer(ctx, v, p, e.Data, arg)
		case "eggs":
			return m.lay(ctx, v, p, e.Data)
		case "photos":
			return m.photos(ctx, e, p)
		case "safety":
			return m.report(ctx, e, v, p, arg)
		case "like":
			other, c, err := m.met(ctx, p, arg)
			if err != nil {
				return err
			}
			return m.like(ctx, e, v, p, other, c)
		}
		return errOld
	})
}

var (
	errOld  = core.Tell("that's from an older skua; run /lovebird again")
	errGone = core.Tell("they're not in the deck any more; run /lovebird again")
)

// met is somebody p was dealt, and the card. A profile p was never dealt,
// one that's erased and one that's blocked all read the same.
func (m *Module) met(ctx context.Context, p *profile, arg string) (*profile, *card, error) {
	other, ok := parseID(arg)
	if !ok {
		return nil, nil, errOld
	}
	c, err := m.book.card(ctx, p, other)
	if errors.Is(err, errNone) {
		return nil, nil, errGone
	}
	if err != nil {
		return nil, nil, err
	}
	o, err := m.book.byID(ctx, p.guild, other)
	if errors.Is(err, errNone) {
		return nil, nil, errGone
	}
	if err != nil {
		return nil, nil, err
	}
	set, err := m.book.blocks(ctx, p.guild)
	if err != nil {
		return nil, nil, err
	}
	if m.book.blocked(set, p.guild, p.User, o.User) {
		return nil, nil, errGone
	}
	return o, c, nil
}

// OnEvent starts the daily sweep once skua is up, and forgets whoever
// leaves and any server skua does.
func (m *Module) OnEvent(ev bot.Event) {
	switch e := ev.(type) {
	case *events.Ready:
		m.boot.Do(func() { go m.run(e.Client().Rest) })
	case *events.GuildMemberLeave:
		m.work.Go(func() { m.left(e.GuildID, e.User.ID) })
	case *events.GuildLeave:
		m.work.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := m.leave(ctx, e.GuildID); err != nil {
				m.log.Error("lovebird: forgetting a server; the sweep tries again", "guild", e.GuildID, "err", err)
			}
		})
	}
}

// leave forgets a server skua isn't in any more.
func (m *Module) leave(ctx context.Context, guild snowflake.ID) error {
	m.mu.Lock()
	delete(m.set, guild)
	m.mu.Unlock()
	return m.book.dropGuild(ctx, guild)
}

// left forgets a member who left a server.
func (m *Module) left(guild, user snowflake.ID) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := m.book.mine(ctx, guild, user)
	if err == nil {
		err = m.forget(ctx, p)
	}
	if err != nil && !errors.Is(err, errNone) {
		m.log.Warn("lovebird: forgetting a member who left; the sweep tries again", "guild", guild, "err", err)
	}
}

// run sweeps at boot and once a day after, whatever server has lovebird
// switched off: what's kept is still kept, and still has an end.
func (m *Module) run(r rest.Rest) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		if err := m.sweep(ctx, r); err != nil {
			m.log.Error("lovebird: the daily sweep", "err", err)
		}
		cancel()
		time.Sleep(24 * time.Hour)
	}
}

func (m *Module) sweep(ctx context.Context, r rest.Rest) error {
	if err := m.book.sweep(ctx, m.now()); err != nil {
		return err
	}
	// A server skua was removed from while she was down sends no event, so
	// each is asked after. Only Discord saying it isn't hers counts as gone.
	guilds, err := m.book.guilds(ctx)
	if err != nil {
		return err
	}
	// One server that won't answer is left for tomorrow, not the rest too.
	var errs []error
	skip := map[snowflake.ID]bool{}
	for _, g := range guilds {
		_, err := r.GetGuild(g, false, rest.WithCtx(ctx))
		if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownGuild, rest.JSONErrorCodeMissingAccess) {
			err = m.leave(ctx, g)
		}
		if err != nil {
			skip[g] = true
			errs = append(errs, fmt.Errorf("lovebird: checking skua is still in %s: %w", g, err))
		}
	}
	all, err := m.book.everyone(ctx)
	if err != nil {
		return err
	}
	for _, p := range all {
		if skip[p.guild] {
			continue
		}
		_, err := r.GetMember(p.guild, p.User, rest.WithCtx(ctx))
		// Only Discord saying this member isn't there counts as gone.
		if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMember, rest.JSONErrorCodeUnknownUser) {
			if err := m.forget(ctx, p); err != nil {
				return err
			}
		} else if guard.Struggling(err) {
			skip[p.guild] = true
			errs = append(errs, fmt.Errorf("lovebird: discord stopped answering partway through checking who left %s", p.guild))
		}
		if ctx.Err() != nil {
			return errors.Join(append(errs, ctx.Err())...)
		}
	}
	return errors.Join(errs...)
}

// barAfterHeld is how long someone who erases or leaves while a moderator
// holds their profile, or after too many refused photos, stays out, so
// neither is a way round a moderator.
const barAfterHeld = 90 * 24 * time.Hour

// restAfter is how long somebody who erased themselves or left waits to
// join again. Without it, starting over would be a way to a fresh deck,
// fresh guesses and more photos for staff to look at as often as anyone
// liked.
const restAfter = 7 * 24 * time.Hour

// forget erases p.
func (m *Module) forget(ctx context.Context, p *profile) error {
	if err := m.book.rest(ctx, p.guild, p.User, m.now().Add(restAfter)); err != nil {
		return err
	}
	if p.state == held || p.Refused >= maxRefused {
		if err := m.book.bar(ctx, p.guild, p.User, m.now().Add(barAfterHeld)); err != nil {
			return err
		}
	}
	return m.book.erase(ctx, p.id)
}
