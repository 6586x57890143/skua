// Package core is the module contract and the one place slash commands are
// registered and dispatched.
package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/intents"
	"github.com/6586x57890143/skua/internal/obs"
)

// Module is a feature compiled into the binary. Modules never import each
// other; whatever one needs it takes as a constructor argument.
type Module interface {
	Name() string
	Want() intents.Want
	// Perms is what the module needs skua's role to hold in a channel.
	// Interaction replies need none; only calls skua makes as itself do.
	Perms() discord.Permissions
	Commands() []Command
}

// Tier is who may run a command. The zero value is deliberately invalid,
// so a forgotten tier fails boot instead of defaulting to public.
type Tier uint8

const (
	tierUnset Tier = iota
	Public
	Admin
	// BreakGlass is the bootstrap admins alone, in any server, for what
	// spans every server skua is in. With no bootstrap set, nobody.
	BreakGlass
)

// Admins is the bootstrap admins, SKUA_BOOTSTRAP_ADMIN_USER_ID comma
// separated: each holds the break glass.
type Admins []snowflake.ID

// Has is whether id is one of them.
func (a Admins) Has(id snowflake.ID) bool { return id != 0 && slices.Contains(a, id) }

// Command is one top-level application command: a slash command, or a
// message command (right-click, Apps). Run's ctx ends when Discord would
// stop waiting for the first response, so REST calls made with
// rest.WithCtx(ctx) fail in time to say why instead of leaving the member
// on "the application did not respond". A handler that defers and keeps
// working past that derives its own with context.WithoutCancel.
type Command struct {
	Create discord.ApplicationCommandCreate
	Tier   Tier
	Run    func(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error
}

// Modals is a Module that opens modals. It is optional, so modules without
// any implement nothing.
type Modals interface {
	Modals() []Modal
}

// Modal handles the submissions of every modal whose custom ID is ID, or
// starts with ID and a colon ("whisper-edit:<channel>:<message>"). The custom
// ID arrives from the member's client, so Run re-checks everything it
// relies on; Discord only promises the modal was one skua opened. Run's ctx
// is a command's: it ends with the response window.
type Modal struct {
	ID  string
	Run func(ctx context.Context, e *events.ModalSubmitInteractionCreate) error
}

// Components is a Module with buttons or other message components. Optional,
// like Modals.
type Components interface {
	Components() []Component
}

// Component handles every interaction with a component whose custom ID is
// ID, or starts with ID and a colon. Same caveats as Modal: the custom ID
// comes back from the member's client, and Run's ctx is a command's.
type Component struct {
	ID  string
	Run func(ctx context.Context, e *events.ComponentInteractionCreate) error
}

// Helper is a Module with a page in /help. Optional: a module without one
// is left out of the guide.
type Helper interface {
	Help() Help
}

// Help is a module's entry in /help, in skua's voice (UX.md). Line is its
// one line on the index, About its page, and Color the brand colour whose
// mood it wears. The commands are read from the module, not repeated here.
type Help struct {
	Color       int
	Line, About string
}

// cmdKey is how commands are found: Discord lets a slash command and a
// message command share a name.
type cmdKey struct {
	typ  discord.ApplicationCommandType
	name string
}

// respondBy is Discord's 3s initial-response window, less room for the
// error reply itself.
const respondBy = 2500 * time.Millisecond

// Router owns registration and dispatch. Not safe for Add after Freeze.
type Router struct {
	cmds    map[cmdKey]Command
	modals  map[string]Modal
	comps   map[string]Component
	creates []discord.ApplicationCommandCreate
	// owners is the module behind each command (by cmdKey), modal
	// ("modal:"+ID) and component ("component:"+ID), and createdBy the module behind each create.
	owners    map[any]string
	createdBy []string
	toggles   *Toggles
	bootstrap Admins
	owner     func(guild snowflake.ID) (snowflake.ID, bool)
	log       *slog.Logger
}

// NewRouter takes the bootstrap admins (nil for none) and a guild-owner lookup,
// which in production is the guild cache.
func NewRouter(bootstrap Admins, owner func(snowflake.ID) (snowflake.ID, bool), log *slog.Logger) *Router {
	return &Router{cmds: map[cmdKey]Command{}, modals: map[string]Modal{}, comps: map[string]Component{}, owners: map[any]string{}, bootstrap: bootstrap, owner: owner, log: log}
}

// Add registers a module's commands, modals and components, refusing
// anything malformed.
func (r *Router) Add(m Module) error {
	for _, c := range m.Commands() {
		if c.Create == nil {
			return fmt.Errorf("core: a command from %s has no Create", m.Name())
		}
		k := cmdKey{c.Create.Type(), c.Create.CommandName()}
		switch {
		case c.Tier == tierUnset || c.Tier > BreakGlass:
			return fmt.Errorf("core: /%s from %s has no valid tier", k.name, m.Name())
		case c.Run == nil:
			return fmt.Errorf("core: /%s from %s has no handler", k.name, m.Name())
		case r.cmds[k].Run != nil:
			return fmt.Errorf("core: /%s registered twice (second by %s)", k.name, m.Name())
		}
		r.cmds[k] = c
		r.creates = append(r.creates, c.Create)
		r.createdBy = append(r.createdBy, m.Name())
		r.owners[k] = m.Name()
	}
	if mm, ok := m.(Modals); ok {
		for _, md := range mm.Modals() {
			if err := claim("modal", md.ID, m.Name(), md.Run != nil, r.modals[md.ID].Run != nil); err != nil {
				return err
			}
			r.modals[md.ID] = md
			r.owners["modal:"+md.ID] = m.Name()
		}
	}
	if cm, ok := m.(Components); ok {
		for _, c := range cm.Components() {
			if err := claim("component", c.ID, m.Name(), c.Run != nil, r.comps[c.ID].Run != nil); err != nil {
				return err
			}
			r.comps[c.ID] = c
			r.owners["component:"+c.ID] = m.Name()
		}
	}
	return nil
}

// claim checks one modal or component ID before it is registered.
func claim(kind, id, module string, hasRun, taken bool) error {
	switch {
	case id == "" || strings.Contains(id, ":"):
		return fmt.Errorf("core: %s %q from %s needs an ID with no colon", kind, id, module)
	case !hasRun:
		return fmt.Errorf("core: %s %s from %s has no handler", kind, id, module)
	case taken:
		return fmt.Errorf("core: %s %s registered twice (second by %s)", kind, id, module)
	}
	return nil
}

// Creates is every command, whatever any guild has turned off.
func (r *Router) Creates() []discord.ApplicationCommandCreate { return r.creates }

// CreatesFor is the command set to bulk-overwrite into guild: the commands
// of the modules it has on.
func (r *Router) CreatesFor(guild snowflake.ID) []discord.ApplicationCommandCreate {
	out := make([]discord.ApplicationCommandCreate, 0, len(r.creates))
	for i, c := range r.creates {
		if r.toggles.On(guild, r.createdBy[i]) {
			out = append(out, c)
		}
	}
	return out
}

// Gate makes dispatch refuse the commands, modals and components of a
// module its guild has turned off. Call it before the gateway opens.
func (r *Router) Gate(t *Toggles) { r.toggles = t }

// off is the Tell for a handler whose module is off in the guild, or nil.
// The client may still show a command that was turned off a moment ago.
func (r *Router) off(key any, guild *snowflake.ID) error {
	if m := r.owners[key]; guild != nil && !r.toggles.On(*guild, m) {
		return Tell(m + " is off in this server")
	}
	return nil
}

var (
	errDenied = errors.New("not allowed")
	errKeeper = errors.New("not the keeper")
)

// Tell is an error written for the member. The router shows a Tell's text
// as it is, anywhere in the error's chain, and logs whatever else the chain
// carries; any other error is logged, and the member sees only that
// something failed on skua's side, so REST bodies and internal wording
// never reach Discord. A Tell is in skua's voice (UX.md): lowercase, no
// closing full stop.
type Tell string

func (t Tell) Error() string { return string(t) }

// failed is what the member sees for an error that is not a Tell.
const failed = "something went wrong on skua's side; try again in a moment"

// OnCommand dispatches one command. It never panics out: the gateway
// library's dispatch has no recover of its own.
func (r *Router) OnCommand(e *events.ApplicationCommandInteractionCreate) {
	name := e.Data.CommandName()
	defer r.recover(name)
	c, ok := r.cmds[cmdKey{e.Data.Type(), name}]
	if !ok {
		return
	}
	responded := track(&e.Respond)
	err := r.off(cmdKey{e.Data.Type(), name}, e.GuildID())
	switch {
	case err != nil:
	case c.Tier == BreakGlass && !r.allowed(e, c.Tier):
		err = errKeeper
	case !r.allowed(e, c.Tier):
		err = errDenied
	default:
		err = r.run(cmdKey{e.Data.Type(), name}, e.ID(), func(ctx context.Context) error { return c.Run(ctx, e) })
	}
	r.report(name, err, responded.Load(), e.CreateMessage, func(m discord.MessageCreate) error {
		_, err := e.Client().Rest.CreateFollowupMessage(e.ApplicationID(), e.Token(), m)
		return err
	})
}

// OnModal dispatches one modal submission by the part of its custom ID
// before the first colon. Same guarantees as OnCommand.
func (r *Router) OnModal(e *events.ModalSubmitInteractionCreate) {
	id, _, _ := strings.Cut(e.Data.CustomID, ":")
	defer r.recover(id)
	md, ok := r.modals[id]
	if !ok {
		return
	}
	responded := track(&e.Respond)
	err := r.off("modal:"+id, e.GuildID())
	if err == nil {
		err = r.run("modal:"+id, e.ID(), func(ctx context.Context) error { return md.Run(ctx, e) })
	}
	r.report(id, err, responded.Load(), e.CreateMessage, func(m discord.MessageCreate) error {
		_, err := e.Client().Rest.CreateFollowupMessage(e.ApplicationID(), e.Token(), m)
		return err
	})
}

// OnComponent dispatches one component interaction, a button press, by the
// part of its custom ID before the first colon. Same guarantees as
// OnCommand.
func (r *Router) OnComponent(e *events.ComponentInteractionCreate) {
	id, _, _ := strings.Cut(e.Data.CustomID(), ":")
	defer r.recover(id)
	c, ok := r.comps[id]
	if !ok {
		return
	}
	responded := track(&e.Respond)
	err := r.off("component:"+id, e.GuildID())
	if err == nil {
		err = r.run("component:"+id, e.ID(), func(ctx context.Context) error { return c.Run(ctx, e) })
	}
	// Which component, and how long since Discord made the interaction:
	// a press that timed out is told apart from one that arrived late.
	r.report(id, err, responded.Load(), e.CreateMessage, func(m discord.MessageCreate) error {
		_, err := e.Client().Rest.CreateFollowupMessage(e.ApplicationID(), e.Token(), m)
		return err
	}, "custom_id", e.Data.CustomID(), "age", time.Since(e.ID().Time()).Round(time.Millisecond))
}

func (r *Router) recover(what string) {
	if p := recover(); p != nil {
		r.log.Error("interaction panicked", "handler", what, "panic", p, "stack", string(debug.Stack()))
	}
}

// run calls a handler inside its response window, timed for /perf against
// the module behind key: in is how long the interaction took to reach
// dispatch after Discord created it, run is the handler. The handler's ctx
// carries its module, so the REST calls it makes are counted against it,
// and it runs in a trace region named for it.
func (r *Router) run(key any, id snowflake.ID, handler func(context.Context) error) (err error) {
	module := r.owners[key]
	obs.Default.Add(module, obs.In, time.Since(id.Time()))
	ctx, cancel := deadline(id)
	defer cancel()
	ctx = obs.With(ctx, module)
	start := time.Now()
	obs.Region(ctx, module, func() { err = handler(ctx) })
	obs.Default.Add(module, obs.Run, time.Since(start))
	return err
}

// deadline is the response window, anchored to when Discord created the
// interaction, so time spent queued before dispatch is not spent twice.
func deadline(id snowflake.ID) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.Background(), id.Time().Add(respondBy))
}

// track wraps a responder to record whether anything answered. Once a
// handler has answered or deferred, an error has to go out as a followup: a
// second initial response is refused and nobody sees it.
//
// It's atomic because a handler may answer from a goroutine it leaves behind.
func track(respond *events.InteractionResponderFunc) *atomic.Bool {
	responded, inner := new(atomic.Bool), *respond
	*respond = func(t discord.InteractionResponseType, d discord.InteractionResponseData, opts ...rest.RequestOpt) error {
		err := inner(t, d, opts...)
		if err == nil {
			responded.Store(true)
		}
		return err
	}
	return responded
}

// report tells the member what went wrong, where they will see it.
func (r *Router) report(what string, err error, responded bool, create func(discord.MessageCreate, ...rest.RequestOpt) error, followup func(discord.MessageCreate) error, attrs ...any) {
	if err == nil {
		return
	}
	text := failed
	tell, isTell := errors.AsType[Tell](err)
	switch {
	case isTell:
		text = string(tell)
		// A Tell wrapping a cause (fmt.Errorf("%w: %w", tell, err)) still
		// shows the member only the Tell; the cause is for the log.
		if err.Error() != text {
			r.log.Warn("interaction failed", append([]any{"handler", what, "err", err}, attrs...)...)
		}
	case errors.Is(err, errDenied):
		text = "only this server's admins can use /" + what
	case errors.Is(err, errKeeper):
		text = "only skua's keeper can use /" + what
	default:
		r.log.Warn("interaction failed", append([]any{"handler", what, "err", err}, attrs...)...)
	}
	msg := discord.MessageCreate{Content: "✗ " + text, Flags: discord.MessageFlagEphemeral, AllowedMentions: NoPings()}
	if responded {
		err = followup(msg)
	} else {
		err = create(msg)
	}
	if err != nil {
		r.log.Warn("reporting an interaction error", "handler", what, "err", err)
	}
}

// Admin is whether whoever sent i counts as an admin here: the same rule an
// Admin tier is held to, for a handler that gates only part of a command or
// a component, which has no tier of its own.
func (r *Router) Admin(i discord.Interaction) bool {
	return r.allowed(i, Admin)
}

// allowed fails closed: no guild, no member or an unknown owner is a no
// for anything above Public.
func (r *Router) allowed(e discord.Interaction, t Tier) bool {
	user := e.User().ID
	switch t {
	case Public:
		return true
	case BreakGlass:
		return r.bootstrap.Has(user)
	}
	if r.bootstrap.Has(user) {
		return true
	}
	if m := e.Member(); m != nil && m.Permissions.Has(discord.PermissionAdministrator) {
		return true
	}
	if g := e.GuildID(); g != nil {
		if owner, ok := r.owner(*g); ok && owner == user {
			return true
		}
	}
	return false
}

// revision is the commit skua was built from, set by the image build
// (-X github.com/6586x57890143/skua/internal/core.revision=<sha>), which
// has no .git to stamp from.
var revision string

// Revision is the commit skua was built from, short: the image's stamp, or
// the VCS stamp go build leaves in a local checkout ("+" when it had
// uncommitted changes), or "dev".
func Revision() string {
	if revision != "" {
		return revision[:min(7, len(revision))]
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	rev, dirty := "", ""
	for _, s := range bi.Settings {
		switch {
		case s.Key == "vcs.revision":
			rev = s.Value[:min(7, len(s.Value))]
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "+"
		}
	}
	if rev == "" {
		return "dev"
	}
	return rev + dirty
}

// Edit is u carrying files as a reply's edit. A new file has to be listed
// in the edit's attachments or Discord won't find attachment://name.
// disgo v0.19.6 lists each file with a description itself, onto the list
// u.Attachments points at: with no list it makes one on a copy and drops
// it, so Edit always gives it one. Files without a description disgo
// skips, so Edit lists those. Listing a file twice makes Discord refuse
// the whole edit (ATTACHMENT_NOT_FOUND) after the handler has already
// acted. Whatever u already lists stays.
func Edit(u discord.MessageUpdate, files ...*discord.File) discord.MessageUpdate {
	list := []discord.AttachmentUpdate{}
	if u.Attachments != nil {
		list = append(list, *u.Attachments...)
	}
	for i, f := range files {
		if f.Description == "" {
			list = append(list, discord.AttachmentCreate{ID: i})
		}
	}
	u.Attachments, u.Files = &list, files
	return u
}

// NoPings is what every message skua sends carries. It has to be an empty
// slice, not the zero value: disgo marshals a nil Parse as null, and only
// "parse":[] is an explicit "parse nothing" to Discord.
func NoPings() *discord.AllowedMentions {
	return &discord.AllowedMentions{Parse: []discord.AllowedMentionType{}}
}

// Quiet makes NoPings the REST client's default, for every send and edit
// that sets no mentions of its own. disgo's default parses users, roles and
// everyone, and an edit without allowed_mentions lets Discord read every
// mention in the text afresh: a reminder's done button turned the tags its
// owner wrote into real pings.
func Quiet() rest.ConfigOpt {
	return rest.WithDefaultAllowedMentions(*NoPings())
}
