// Package astro is one Astroneer dedicated server, seen from Discord: a board
// in one channel kept current from the server's console, /astro for anyone
// and /whitelist for admins. It speaks to exactly one server in exactly one
// guild, named in its config, and refuses to run anywhere else: the console
// can let people into a real game, so no other server's admins get a say.
package astro

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"math"
	"os"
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
)

// Name is the module's name, for the toggles.
const Name = "astro"

// banner heads the board. Drawn by tools/sprites (astro.go); rerun it, don't
// edit the PNG.
//
//go:embed banner.png
var banner []byte

const bannerFile = "astro_banner.png"

// every is how often the board reads the server. The board is edited only
// when what it says has changed.
const every = time.Minute

// Config is the module's environment. Console and Password reach the
// server; Guild is the one server it answers in; Channel, if set, holds the
// board; Join is the address players type, shown on the board.
type Config struct {
	Console, Password, Join string
	Guild, Channel          snowflake.ID
}

// FromEnv reads SKUA_ASTRO_*.
func FromEnv() Config {
	id := func(k string) snowflake.ID {
		v, _ := snowflake.Parse(os.Getenv(k))
		return v
	}
	return Config{
		Console:  os.Getenv("SKUA_ASTRO_CONSOLE"),
		Password: os.Getenv("SKUA_ASTRO_PASSWORD"),
		Join:     os.Getenv("SKUA_ASTRO_JOIN"),
		Guild:    id("SKUA_ASTRO_GUILD"),
		Channel:  id("SKUA_ASTRO_CHANNEL"),
	}
}

// Configured is whether there is a server and a guild to answer in.
func (c Config) Configured() bool { return c.Console != "" && c.Password != "" && c.Guild != 0 }

// Server is what the module needs of the console, so tests can stand in.
type Server interface {
	Status(ctx context.Context) (Status, error)
	SetCategory(ctx context.Context, name, category string) error
	DenyUnlisted(ctx context.Context, on bool) error
}

type Module struct {
	cfg   Config
	srv   Server
	guard *guard.Guard
	log   *slog.Logger
	now   func() time.Time
	start sync.Once

	mu       sync.Mutex
	last     Status    // the last good read
	seen     time.Time // when it was read; zero before the first
	err      error     // the last read's error, nil when it answered
	board    snowflake.ID
	rendered string
}

func New(cfg Config, srv Server, g *guard.Guard, log *slog.Logger) *Module {
	return &Module{cfg: cfg, srv: srv, guard: g, log: log, now: time.Now}
}

func (*Module) Name() string { return "astro" }

func (*Module) Want() intents.Want { return intents.Want{Required: gateway.IntentGuilds} }

// Perms is what the board needs: to post in its channel, read it back after
// a restart to find its own message, attach the banner and pin it.
func (m *Module) Perms() discord.Permissions {
	if m.cfg.Channel == 0 {
		return 0
	}
	return discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionReadMessageHistory |
		discord.PermissionAttachFiles | discord.PermissionPinMessages
}

func (*Module) Help() core.Help {
	return core.Help{
		Color: brand.ColorNotice,
		Line:  "the astroneer server, live",
		About: "she watches one astroneer server through its console and keeps a board in its channel: who is aboard, the save, how smooth it runs and how to join. /astro shows the same to anyone who asks. admins keep the whitelist with /whitelist, by in-game name, even for someone who has never joined. she answers in one server only, the one the astroneer server belongs to",
	}
}

func (m *Module) Commands() []core.Command {
	name := discord.ApplicationCommandOptionString{Name: "name", Description: "their in-game name", Required: true, MaxLength: ptr(64)}
	return []core.Command{
		{
			Create: discord.SlashCommandCreate{Name: "astro", Description: "the astroneer server: who is aboard and how to join"},
			Tier:   core.Public,
			Run:    m.astro,
		},
		{
			Create: discord.SlashCommandCreate{Name: "whitelist", Description: "who may join the astroneer server", Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "add", Description: "let a player in", Options: []discord.ApplicationCommandOption{name}},
				discord.ApplicationCommandOptionSubCommand{Name: "remove", Description: "take a player off the list", Options: []discord.ApplicationCommandOption{name}},
				discord.ApplicationCommandOptionSubCommand{Name: "list", Description: "everyone on the list"},
				discord.ApplicationCommandOptionSubCommand{Name: "on", Description: "only listed players may join"},
				discord.ApplicationCommandOptionSubCommand{Name: "off", Description: "anyone with the password may join"},
			}},
			Tier: core.Admin,
			Run:  m.whitelist,
		},
	}
}

func ptr[T any](v T) *T { return &v }

// here refuses any guild but the configured one.
func (m *Module) here(e *events.ApplicationCommandInteractionCreate) error {
	if g := e.GuildID(); g == nil || *g != m.cfg.Guild {
		return core.Tell("the astroneer server isn't this server's")
	}
	return nil
}

func (m *Module) astro(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if err := m.here(e); err != nil {
		return err
	}
	m.poll(ctx)
	m.mu.Lock()
	card := m.card()
	m.mu.Unlock()
	return e.CreateMessage(discord.MessageCreate{
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		Components:      []discord.LayoutComponent{card},
		Files:           []*discord.File{discord.NewFile(bannerFile, "", bytes.NewReader(banner))},
		AllowedMentions: core.NoPings(),
	})
}

func (m *Module) whitelist(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if err := m.here(e); err != nil {
		return err
	}
	d := e.SlashCommandInteractionData()
	sub := ""
	if d.SubCommandName != nil {
		sub = *d.SubCommandName
	}
	var done string
	switch sub {
	case "add", "remove":
		who := strings.TrimSpace(d.String("name"))
		if !validName(who) {
			return core.Tell("names go in as one word, as the game shows them. a name with a space can be set once they've joined")
		}
		cat, verb := Whitelisted, "is on the list"
		if sub == "remove" {
			cat, verb = Unlisted, "is off the list"
		}
		if err := m.srv.SetCategory(ctx, who, cat); err != nil {
			return m.unreachable(err)
		}
		done = "**" + who + "** " + verb
	case "on", "off":
		if err := m.srv.DenyUnlisted(ctx, sub == "on"); err != nil {
			return m.unreachable(err)
		}
		done = "the whitelist is **" + sub + "**"
		if sub == "on" {
			done += ". only listed players get in"
		}
	case "list":
		s, err := m.srv.Status(ctx)
		if err != nil {
			return m.unreachable(err)
		}
		done = listed(s)
	default:
		return core.Tell("that isn't a whitelist command")
	}
	m.log.Info("astro: whitelist", "sub", sub, "by", e.User().ID)
	card := brand.Card(brand.ColorOK, Name, "whitelist", done)
	return e.CreateMessage(discord.MessageCreate{
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		Components:      []discord.LayoutComponent{card},
		AllowedMentions: core.NoPings(),
	})
}

func (m *Module) unreachable(err error) error {
	m.log.Warn("astro: console", "err", err)
	return core.Tell("the astroneer server didn't answer. it may be restarting, try again in a minute")
}

// listed is the whitelist as a reply: who is on it, admins apart.
func listed(s Status) string {
	var on, admins []string
	for _, p := range s.Players {
		switch p.Category {
		case Whitelisted:
			on = append(on, p.Name)
		case Admin, Owner:
			admins = append(admins, p.Name)
		}
	}
	state := "off: anyone with the password gets in"
	if s.Stats.Whitelist {
		state = "on: only these get in"
	}
	out := "the whitelist is " + state
	if len(admins) > 0 {
		out += "\n**admins** " + strings.Join(admins, ", ")
	}
	if len(on) == 0 {
		return out + "\nnobody is on it yet"
	}
	slices.Sort(on)
	return out + "\n**listed** " + strings.Join(on, ", ")
}

// OnEvent starts the board once its guild is up.
func (m *Module) OnEvent(ev bot.Event) {
	if e, ok := ev.(*events.GuildReady); ok && e.GuildID == m.cfg.Guild && m.cfg.Channel != 0 {
		m.start.Do(func() { go m.Run(context.Background(), e.Client().Rest, e.Client().ApplicationID) })
	}
}

// Run keeps the board: finds the one she left, or posts one, then reads the
// server every minute and edits the board when it says something new.
// ponytail: lives for the process; give it the shutdown context if a clean
// stop ever matters, it only ever edits one message.
func (m *Module) Run(ctx context.Context, r rest.Rest, self snowflake.ID) {
	m.board = m.find(r, self)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		m.poll(ctx)
		m.publish(r)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// find is her board from before a restart: the newest Components V2 message
// of hers in the board channel.
// ponytail: looks at the last 50 messages, fine for a board channel; keep
// the id in Postgres if the board ever shares a busy channel.
func (m *Module) find(r rest.Rest, self snowflake.ID) snowflake.ID {
	msgs, err := r.GetMessages(m.cfg.Channel, 0, 0, 0, 50)
	if err != nil {
		m.log.Warn("astro: reading the board channel", "err", err)
		return 0
	}
	for _, msg := range msgs {
		if msg.Author.ID == self && msg.Flags.Has(discord.MessageFlagIsComponentsV2) {
			return msg.ID
		}
	}
	return 0
}

// poll reads the server once and keeps what it said, or why it didn't.
func (m *Module) poll(ctx context.Context) {
	s, err := m.srv.Status(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
	if err == nil {
		m.last, m.seen = s, m.now()
	}
}

// publish edits the board if it now says something new, or posts it.
func (m *Module) publish(r rest.Rest) {
	m.mu.Lock()
	card := m.card()
	key := cardKey(card)
	if key == m.rendered && m.board != 0 {
		m.mu.Unlock()
		return
	}
	board := m.board
	m.mu.Unlock()

	if m.guard.Allow(m.cfg.Guild, guard.MessageSend) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var err error
	if board != 0 {
		_, err = r.UpdateMessage(m.cfg.Channel, board, discord.NewMessageUpdateV2(card).WithAllowedMentions(core.NoPings()), rest.WithCtx(ctx))
		if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMessage) {
			board, err = 0, nil // somebody deleted it: post a new one
		}
	}
	if board == 0 && err == nil {
		var msg *discord.Message
		msg, err = r.CreateMessage(m.cfg.Channel, discord.MessageCreate{
			Flags:           discord.MessageFlagIsComponentsV2,
			Components:      []discord.LayoutComponent{card},
			Files:           []*discord.File{discord.NewFile(bannerFile, "", bytes.NewReader(banner))},
			AllowedMentions: core.NoPings(),
		}, rest.WithCtx(ctx))
		if err == nil {
			board = msg.ID
			if perr := r.PinMessage(m.cfg.Channel, board, rest.WithCtx(ctx)); perr != nil {
				m.log.Info("astro: pinning the board", "err", perr)
			}
		}
	}
	m.guard.Done(m.cfg.Guild, err)
	if err != nil {
		m.log.Warn("astro: keeping the board", "err", err)
		return
	}
	m.mu.Lock()
	m.board, m.rendered = board, key
	m.mu.Unlock()
}

// cardKey is what a card says, minus the "updated" line, which changes
// every minute and alone is not worth an edit.
func cardKey(c discord.ContainerComponent) string {
	var b strings.Builder
	for _, p := range c.Components {
		if t, ok := p.(discord.TextDisplayComponent); ok && !strings.HasPrefix(t.Content, "-# read ") {
			b.WriteString(t.Content)
		}
	}
	return fmt.Sprintf("%06x|%s", c.AccentColor, b.String())
}

// card is the server as the board and /astro show it. Called with mu held.
func (m *Module) card() discord.ContainerComponent {
	parts := []discord.ContainerSubComponent{
		discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + bannerFile}}),
	}
	color, body := m.body()
	head := brand.Card(color, Name, "weloveyou", body)
	parts = append(parts, head.Components...)
	if join := joinLines(m.cfg.Join); join != "" {
		parts = append(parts, discord.NewSmallSeparator(), discord.NewTextDisplay(
			"**join** in astroneer, open the server list, add a server and type\n"+
				join+"\nask an admin for the password and to put you on the whitelist"))
	}
	if !m.seen.IsZero() {
		parts = append(parts, discord.NewTextDisplay(fmt.Sprintf("-# read <t:%d:R>", m.seen.Unix())))
	}
	return discord.NewContainer(parts...).WithAccentColor(color)
}

// joinLines is SKUA_ASTRO_JOIN, comma separated, as one copyable address a
// line; the first is the one to try, any after it the fallbacks.
func joinLines(join string) string {
	var lines []string
	for a := range strings.SplitSeq(join, ",") {
		if a = strings.TrimSpace(a); a != "" {
			if len(lines) > 0 {
				a = "or `" + a + "`"
			} else {
				a = "`" + a + "`"
			}
			lines = append(lines, a)
		}
	}
	return strings.Join(lines, "\n")
}

// body is the status as facts, and the colour of its mood.
func (m *Module) body() (int, string) {
	if m.seen.IsZero() {
		return brand.ColorIdle, "she hasn't reached the server yet"
	}
	s := m.last.Stats
	if m.err != nil {
		return brand.ColorError, fmt.Sprintf("the server isn't answering. last seen <t:%d:R>", m.seen.Unix())
	}
	var aboard []string
	for _, p := range m.last.Players {
		if p.InGame {
			aboard = append(aboard, p.Name)
		}
	}
	slices.Sort(aboard)
	color := brand.ColorOK
	if len(aboard) == 0 {
		color = brand.ColorIdle
	}
	rows := [][2]string{
		{"aboard", fmt.Sprintf("%d of %d", s.PlayersInGame, s.MaxPlayers)},
		{"save", s.Save},
		{"running", core.Duration(time.Duration(s.SecondsInGame) * time.Second)},
		{"smooth", smooth(s.FPS, len(aboard) > 0)},
		{"whitelist", onOff(s.Whitelist)},
		{"version", s.Build},
	}
	if s.Creative {
		rows = append(rows, [2]string{"mode", "creative"})
	}
	out := core.Readout(rows)
	if len(aboard) > 0 {
		out += "\n" + strings.Join(aboard, " · ")
	}
	return color, out
}

// smooth is the server's frame rate as a player would feel it. An empty
// server idles at a few fps on purpose (MaxServerIdleFramerate), which is
// not worth alarming anyone over.
func smooth(fps float64, busy bool) string {
	if !busy {
		return "idle"
	}
	f := int(math.Round(fps))
	switch {
	case f >= 25:
		return fmt.Sprintf("%d fps, smooth", f)
	case f >= 15:
		return fmt.Sprintf("%d fps, a little rough", f)
	default:
		return fmt.Sprintf("%d fps, struggling", f)
	}
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// Report is the console as this guild's admins see it on /help.
func (m *Module) Report(guild snowflake.ID) core.Report {
	if guild != m.cfg.Guild {
		return core.Report{Notes: []string{"she answers for the astroneer server in one other server only"}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := [][2]string{{"console", "not read yet"}}
	if m.err != nil {
		rows[0][1] = "not answering"
	} else if !m.seen.IsZero() {
		rows[0][1] = "answering, read " + core.Duration(m.now().Sub(m.seen)) + " ago"
	}
	board := "off: no channel set"
	if m.cfg.Channel != 0 {
		board = fmt.Sprintf("<#%d>", m.cfg.Channel)
	}
	return core.Report{Rows: append(rows, [2]string{"board", board})}
}
