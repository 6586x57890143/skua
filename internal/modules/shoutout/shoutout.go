// Package shoutout posts a card about an x account in a channel every so
// many hours, set up on its /help page. A new card takes the place of the last, and
// a channel nobody has talked in since keeps the one it has.
package shoutout

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/intents"
	"github.com/6586x57890143/skua/internal/modules/fix"
)

const (
	name = "shoutout"
	// perGuild is the most accounts one server shouts out.
	perGuild = 10
	// tick is how often skua looks for a card that's due.
	tick = time.Minute
	// postBy is how long one card may take, its account's lookup included.
	postBy = 30 * time.Second
	most   = 7 * 24
)

// Accounts is the slice of fix.API shoutout reads x with.
type Accounts interface {
	Profile(ctx context.Context, handle string) (fix.Profile, error)
}

// Poster is the slice of rest.Rest a card needs.
type Poster interface {
	GetChannel(channel snowflake.ID, opts ...rest.RequestOpt) (discord.Channel, error)
	CreateMessage(channel snowflake.ID, m discord.MessageCreate, opts ...rest.RequestOpt) (*discord.Message, error)
	DeleteMessage(channel, message snowflake.ID, opts ...rest.RequestOpt) error
}

type Module struct {
	log   *slog.Logger
	guard *guard.Guard
	db    DB
	x     Accounts
	on    func(guild snowflake.ID) bool
	now   func() time.Time
	// spawn runs what follows a deferred reply off the gateway's goroutine.
	spawn func(func())
	boot  sync.Once

	// Admin is the router's check, for the controls on the /help page.
	Admin func(discord.Interaction) bool

	mu     sync.Mutex
	have   map[snowflake.ID][]shout // what the database holds, for /help
	failed map[key]string           // why an account's last card didn't go up
}

type key struct {
	guild   snowflake.ID
	account string
}

// New is shoutout on db, which it needs: without one it isn't offered.
func New(ctx context.Context, log *slog.Logger, g *guard.Guard, db DB, x Accounts) (*Module, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	all, err := loadAll(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("shoutout: loading: %w", err)
	}
	m := &Module{
		log: log, guard: g, db: db, x: x, now: time.Now, spawn: func(f func()) { go f() },
		on: func(snowflake.ID) bool { return true }, failed: map[key]string{}, have: map[snowflake.ID][]shout{},
	}
	for _, s := range all {
		m.have[s.guild] = append(m.have[s.guild], s)
	}
	return m, nil
}

// kept is what guild shouts out.
func (m *Module) kept(guild snowflake.ID) []shout {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.have[guild])
}

// refresh reads guild's shouts again after a change, so /help shows them
// without asking the database.
func (m *Module) refresh(ctx context.Context, guild snowflake.ID) {
	have, err := load(ctx, m.db, guild)
	if err != nil {
		m.log.Warn("shoutout: reading a server's accounts", "guild", guild, "err", err)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.have[guild] = have; len(have) == 0 {
		delete(m.have, guild)
	}
}

func (*Module) Name() string { return "shoutout" }

// Want is guilds, for leaving one.
func (*Module) Want() intents.Want { return intents.Want{Required: gateway.IntentGuilds} }

// Perms is posting the cards; taking down her own needs none.
func (*Module) Perms() discord.Permissions {
	return discord.PermissionViewChannel | discord.PermissionSendMessages
}

// Gate is core.Gated: a server with shoutout off gets no cards.
func (m *Module) Gate(on func(guild snowflake.ID) bool) { m.on = on }

func (*Module) Help() core.Help {
	return core.Help{
		Color: brand.ColorNotice,
		Line:  "reminds a channel about an x account every few hours",
		About: "admins press add an account below and give her an x account, a channel and how many hours to leave between cards. the first one goes up right away with the account's picture, bio and follower count and a button to its profile. each new card takes the place of the last so they never pile up, and she skips a turn when nobody has talked since. the menu below takes an account off",
	}
}

// OnEvent starts the clock once skua is up, and forgets a server she
// leaves.
func (m *Module) OnEvent(ev bot.Event) {
	switch e := ev.(type) {
	case *events.Ready:
		m.boot.Do(func() { go m.run(context.Background(), e.Client().Rest) })
	case *events.GuildLeave:
		m.spawn(func() {
			ctx, cancel := context.WithTimeout(context.Background(), postBy)
			defer cancel()
			if err := dropGuild(ctx, m.db, e.GuildID); err != nil {
				m.log.Warn("shoutout: forgetting a server", "guild", e.GuildID, "err", err)
			}
			m.refresh(ctx, e.GuildID)
		})
	}
}

func (m *Module) run(ctx context.Context, p Poster) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		m.round(ctx, p)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// round posts every card that's due. Each is moved on to its next turn
// before it's posted, so a restart can miss a card but never doubles one,
// and an account x won't answer for waits its turn like the rest.
func (m *Module) round(ctx context.Context, p Poster) {
	due, err := claim(ctx, m.db, m.now())
	if err != nil {
		m.log.Warn("shoutout: reading what's due", "err", err)
		return
	}
	for _, s := range due {
		m.refresh(ctx, s.guild)
		if !m.on(s.guild) {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, postBy)
		if m.quiet(ctx, p, s) {
			cancel()
			continue
		}
		if err := m.post(ctx, p, s, s, putUp); err != nil {
			m.log.Warn("shoutout: posting", "guild", s.guild, "account", s.account, "err", err)
		}
		cancel()
	}
}

// quiet is whether nobody has talked in s's channel since a card went up
// there: s's own, or another of the server's, or two would take turns
// forever in an empty room.
func (m *Module) quiet(ctx context.Context, p Poster, s shout) bool {
	if s.message == 0 {
		return false
	}
	ch, err := p.GetChannel(s.channel, rest.WithCtx(ctx))
	if err != nil {
		return false // the post says what's wrong
	}
	c, ok := ch.(discord.MessageChannel)
	if !ok || c.LastMessageID() == nil {
		return false
	}
	return slices.ContainsFunc(m.kept(s.guild), func(h shout) bool { return h.message == *c.LastMessageID() })
}

var (
	// errX is x not answering, errGone an account removed or changed while
	// its card was on the way.
	errX    = errors.New("shoutout: x isn't answering")
	errGone = errors.New("shoutout: changed while its card went up")
)

// post puts s's card up, keeps which message it is and takes down the one
// was had up. A card that can't be kept comes down again.
func (m *Module) post(ctx context.Context, p Poster, s, was shout, keep func(context.Context, DB, shout) error) error {
	err := func() error {
		prof, err := m.x.Profile(ctx, s.account)
		switch {
		case errors.Is(err, fix.ErrNoAccount):
			return err
		case err != nil:
			return fmt.Errorf("%w: %w", errX, err)
		}
		if err := m.guard.Allow(s.guild, guard.MessageSend); err != nil {
			return err
		}
		msg, err := p.CreateMessage(s.channel, card(prof), rest.WithCtx(ctx))
		m.guard.Done(s.guild, err)
		if err != nil {
			return err
		}
		s.message = msg.ID
		err = keep(ctx, m.db, s)
		m.refresh(ctx, s.guild)
		if err != nil {
			m.takeDown(ctx, p, s)
		}
		return err
	}()
	if errors.Is(err, errGone) {
		return nil
	}
	m.mu.Lock()
	if err != nil {
		m.failed[key{s.guild, s.account}] = why(err)
	} else {
		delete(m.failed, key{s.guild, s.account})
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.takeDown(ctx, p, was)
	return nil
}

// takeDown deletes the card s has up. One that's gone already is fine.
func (m *Module) takeDown(ctx context.Context, p Poster, s shout) {
	if s.message == 0 || m.guard.Allow(s.guild, guard.MessageDelete) != nil {
		return
	}
	err := p.DeleteMessage(s.channel, s.message, rest.WithCtx(ctx))
	m.guard.Done(s.guild, err)
	if err != nil && status(err) != http.StatusNotFound {
		m.log.Warn("shoutout: taking down a card", "guild", s.guild, "channel", s.channel, "err", err)
	}
}

func status(err error) int {
	if re, ok := errors.AsType[*rest.Error](err); ok && re.Response != nil {
		return re.Response.StatusCode
	}
	return 0
}

// why is err in words an admin can act on.
func why(err error) string {
	switch {
	case errors.Is(err, fix.ErrNoAccount):
		return "x has no such account"
	case errors.Is(err, errX):
		return "x isn't answering skua right now"
	case status(err) == http.StatusForbidden:
		return "skua can't post in that channel"
	case status(err) == http.StatusNotFound:
		return "that channel is gone"
	}
	return "skua couldn't post the card"
}

// card is the shoutout itself, in x's colour as notify's cards wear their
// platform's.
func card(p fix.Profile) discord.MessageCreate {
	head := discord.NewTextDisplay(fmt.Sprintf("### [%s](%s)\n-# @%s · %s followers", p.Name, p.URL, p.Handle, p.Followers))
	var parts []discord.ContainerSubComponent
	if p.Avatar != "" {
		parts = append(parts, discord.NewSection(head).WithAccessory(discord.NewThumbnail(p.Avatar)))
	} else {
		parts = append(parts, head)
	}
	if p.Bio != "" {
		parts = append(parts, discord.NewTextDisplay(p.Bio))
	}
	if p.Banner != "" {
		parts = append(parts, discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: p.Banner}}))
	}
	button := discord.NewLinkButton("follow on x", p.URL)
	button.Emoji = brand.ComponentEmoji("pf_x")
	parts = append(parts, discord.NewActionRow(button))
	return discord.NewMessageCreateV2(discord.NewContainer(parts...).WithAccentColor(brand.PlatformColor("x"))).WithAllowedMentions(core.NoPings())
}

// at is an account as skua writes it: linked, its underscores left alone.
func at(account string) string {
	return "[@" + strings.ReplaceAll(account, "_", "\\_") + "](<https://x.com/" + account + ">)"
}
