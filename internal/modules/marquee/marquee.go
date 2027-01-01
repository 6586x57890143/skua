// Package marquee is /movie: movie nights. A host schedules a film, skua
// announces it with its art, makes the server's event, pings the people
// who asked to be pinged, opens a thread when it starts and keeps the
// history. Films come from TMDB, the database Letterboxd is built on.
package marquee

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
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
	"github.com/6586x57890143/skua/internal/when"
)

// filmFresh is how long a kept film is shown before TMDB is asked again.
const filmFresh = 7 * 24 * time.Hour

type Module struct {
	log   *slog.Logger
	guard *guard.Guard
	db    DB
	tmdb  *tmdb
	now   func() time.Time
	boot  sync.Once
	// Admin is the router's rule, checked again on every admin control.
	Admin func(discord.Interaction) bool

	mu    sync.Mutex
	rest  rest.Rest
	self  snowflake.ID
	set   map[snowflake.ID]settings
	hosts map[snowflake.ID]map[snowflake.ID]snowflake.ID // guild -> host -> role
	// nights are the open ones, scheduled or live; busy those a step is
	// working on.
	nights map[int64]night
	busy   map[int64]bool
	// reminding are the nights whose interested members are being dmed:
	// apart from busy, so a night's own steps never wait on the dms.
	reminding map[int64]bool
	// lbTrouble is what letterboxd last said when it failed, "" when it
	// answers; linked how many members link letterboxd in each server, so
	// only those servers hear of it.
	lbTrouble string
	linked    map[snowflake.ID]int
	// votes are the open votes on the clock; closing those being closed,
	// tallying those whose card is about to be redrawn.
	votes    map[int64]vote
	closing  map[int64]bool
	tallying map[int64]bool
	// voteEdits holds a lock per vote, so its card is edited one at a time.
	voteEdits sync.Map
	after     func(time.Duration, func()) *time.Timer
	// trouble is the last thing that went wrong in a server, for /help.
	trouble map[snowflake.ID]string
	films   map[int64]Film
	// seats are where each member sits in voice, per server; bots the
	// accounts never counted; watch each open night's seconds per member,
	// counted at every sample.
	seats   map[snowflake.ID]map[snowflake.ID]snowflake.ID
	bots    map[snowflake.ID]bool
	watch   map[int64]map[snowflake.ID]int
	resumed map[int64]bool
	sampled time.Time
}

// New is marquee on db with a TMDB key. It loads every server's settings,
// hosts and open nights; the clock starts when skua is up.
func New(ctx context.Context, log *slog.Logger, g *guard.Guard, db DB, key string) (*Module, error) {
	m := &Module{
		log: log, guard: g, db: db, tmdb: newTMDB(key), now: time.Now,
		set: map[snowflake.ID]settings{}, hosts: map[snowflake.ID]map[snowflake.ID]snowflake.ID{},
		nights: map[int64]night{}, busy: map[int64]bool{}, reminding: map[int64]bool{},
		votes: map[int64]vote{}, closing: map[int64]bool{}, tallying: map[int64]bool{}, after: time.AfterFunc, trouble: map[snowflake.ID]string{}, films: map[int64]Film{},
		seats: map[snowflake.ID]map[snowflake.ID]snowflake.ID{}, bots: map[snowflake.ID]bool{}, watch: map[int64]map[snowflake.ID]int{}, resumed: map[int64]bool{},
	}
	var err error
	if m.set, err = loadSettings(ctx, db); err != nil {
		return nil, err
	}
	if m.linked, err = linkedCounts(ctx, db); err != nil {
		return nil, err
	}
	if m.hosts, err = loadHosts(ctx, db); err != nil {
		return nil, err
	}
	if err := m.refillVotes(ctx); err != nil {
		return nil, err
	}
	return m, m.refill(ctx)
}

func (*Module) Name() string { return "marquee" }

// Want is guilds, for its channels, roles and leaving one.
// Want is guilds, voice states for who comes, and scheduled events for a
// night's event changed in discord.
func (*Module) Want() intents.Want {
	return intents.Want{Required: gateway.IntentGuilds | gateway.IntentGuildVoiceStates | gateway.IntentGuildScheduledEvents}
}

// Perms is a night's card and its thread in the movie channel, and its
// event. Handing out roles takes Manage Roles too, which a server may
// leave off: the ping buttons say so.
func (*Module) Perms() discord.Permissions {
	return discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionCreatePublicThreads |
		discord.PermissionSendMessagesInThreads | discord.PermissionManageEvents | discord.PermissionManageRoles
}

func (*Module) Help() core.Help {
	return core.Help{
		Color: brand.ColorInfo,
		Line:  "movie nights: the film, the event, the pings and the thread",
		About: "an admin picks the movie channel and the movie role on this page, and makes hosts with /movie host, each with a role of their own for whoever wants their nights. a host runs /movie night with a film and a time the way you'd type it, fri 8pm or tomorrow 21:00, and she posts the film's card in the movie channel with its poster, its backdrop and what it's about, makes the server's event with the backdrop as its cover and pings the host's role and the movie role. an hour before, or when an admin says on this page, she dms whoever pressed interested on the event. when it starts she pings them again and opens a spoiler thread on the card, and when the film's runtime is up the night is done. whoever sat in the night's voice channel through half the film, or an hour, came, and the card she posts after the credits says who and takes everyone's rating, half stars like letterboxd. whoever came to three of the last five nights is a real ass movie enjoyer, with a role of its own in red carpet and gold, until they stop coming; an admin can pick the role and the bar on this page. the ping me button hands out the host's role, and anyone can take or drop the movie role from /movie next, which also gives the next nights as a calendar file. moving, starting, ending or cancelling a night's event in discord does it to the night. /movie film shows any film and what the server made of it, /movie log keeps a film you watched on your own, /movie history shows what the server has shown, by host. /movie want puts a film on the server's watchlist, as does the want to see button on any film's card, and /movie watchlist shows what's wanted most. a host opens a vote with /movie vote between films they pick, or the watchlist's top five: everyone votes from its card, changes their vote until it closes, and the winner can be scheduled from it. /movie letterboxd links your letterboxd: she reads your diary every 20 minutes, and the films you log there show on the cards of the nights you watched them and in the server's letterboxd rating. film data and art come from tmdb, the database letterboxd is built on, and every card shows the film's letterboxd rating and links its letterboxd page to log it there. this product uses the tmdb api but is not endorsed or certified by tmdb",
	}
}

// Report is this server's marquee: where nights go, who hosts, what's next.
func (m *Module) Report(guild snowflake.ID) core.Report {
	m.mu.Lock()
	s, ok := m.set[guild]
	if !ok {
		s = defaults()
	}
	hosts := len(m.hosts[guild])
	var next *night
	for _, n := range m.nights {
		if n.guild == guild && n.state == scheduled && (next == nil || n.start.Before(next.start)) {
			n := n
			next = &n
		}
	}
	trouble, lbTrouble := m.trouble[guild], m.lbTrouble
	if m.linked[guild] == 0 {
		lbTrouble = ""
	}
	m.mu.Unlock()
	r := core.Report{Controls: m.controls(guild, s)}
	if s.channel == 0 {
		r.Notes = append(r.Notes, "-# no movie channel yet: pick one below")
		return r
	}
	r.Rows = append(r.Rows, [2]string{"channel", "<#" + s.channel.String() + ">"}, [2]string{"hosts", strconv.Itoa(hosts)})
	if s.movieRole != 0 {
		r.Rows = append(r.Rows, [2]string{"movie role", "<@&" + s.movieRole.String() + ">"})
	}
	if next != nil {
		r.Rows = append(r.Rows, [2]string{"next night", stamp(next.start)})
	}
	if trouble != "" {
		r.Notes = append(r.Notes, "-# "+trouble)
	}
	if lbTrouble != "" {
		r.Notes = append(r.Notes, "-# letterboxd isn't answering skua, so linked diaries wait: "+clip(lbTrouble, 80))
	}
	return r
}

// OnEvent starts the clock once skua is up, answers the film, time and zone
// lists as they're typed, and forgets a server she leaves.
func (m *Module) OnEvent(ev bot.Event) {
	switch e := ev.(type) {
	case *events.Ready:
		m.boot.Do(func() {
			c := e.Client()
			m.mu.Lock()
			m.rest = c.Rest
			m.self = e.User.ID
			m.mu.Unlock()
			go m.run(context.Background())
		})
	case *events.Raw:
		if e.EventType == gateway.EventTypeGuildCreate {
			if err := m.seated(e.Payload); err != nil {
				m.log.Warn("marquee: reading who's in voice", "err", err)
			}
		}
	case *events.GuildVoiceStateUpdate:
		m.sit(e.VoiceState.GuildID, e.VoiceState.UserID, e.VoiceState.ChannelID, e.Member.User.Bot)
	case *events.GuildScheduledEventUpdate:
		m.eventChanged(e.GuildScheduled, false)
	case *events.GuildScheduledEventDelete:
		m.eventChanged(e.GuildScheduled, true)
	case *events.AutocompleteInteractionCreate:
		if e.Data.CommandName == "movie" {
			if err := m.suggest(e); err != nil {
				m.log.Warn("marquee: answering a list", "err", err)
			}
		}
	case *events.GuildLeave:
		m.mu.Lock()
		delete(m.set, e.GuildID)
		delete(m.hosts, e.GuildID)
		for id, n := range m.nights {
			if n.guild == e.GuildID {
				delete(m.nights, id)
			}
		}
		m.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := dropGuild(ctx, m.db, e.GuildID); err != nil {
				m.log.Warn("marquee: forgetting a server", "guild", e.GuildID, "err", err)
			}
		}()
	}
}

// id is every component's custom ID prefix: "marquee:<verb>[:<arg>...]".
const (
	id     = "marquee"
	moveID = "marquee-move"
)

var (
	voiceChannels = []discord.ChannelType{discord.ChannelTypeGuildVoice, discord.ChannelTypeGuildStageVoice}
	textChannels  = []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews}
)

func (m *Module) Commands() []core.Command {
	maxText := 100
	film := discord.ApplicationCommandOptionString{Name: "film", Description: "the film, by its title", Required: true, Autocomplete: true, MaxLength: &maxText}
	return []core.Command{{
		Create: discord.SlashCommandCreate{
			Name:        "movie",
			Description: "movie nights",
			Contexts:    []discord.InteractionContextType{discord.InteractionContextTypeGuild},
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "next", Description: "the next movie nights, and the roles that ping you for them"},
				discord.ApplicationCommandOptionSubCommand{Name: "film", Description: "a film's card: poster, synopsis, director, trailer", Options: []discord.ApplicationCommandOption{film}},
				discord.ApplicationCommandOptionSubCommand{Name: "night", Description: "schedule a movie night (hosts)", Options: []discord.ApplicationCommandOption{
					film,
					discord.ApplicationCommandOptionString{Name: "when", Description: "fri 8pm, tomorrow 21:00 or 7 dec 20:30", Required: true, Autocomplete: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionChannel{Name: "voice", Description: "the voice or stage channel it streams in", ChannelTypes: voiceChannels},
					discord.ApplicationCommandOptionUser{Name: "host", Description: "who hosts it, if not you (admins)"},
					discord.ApplicationCommandOptionString{Name: "zone", Description: "the timezone you mean, if not the one /remind keeps", Autocomplete: true, MaxLength: &maxText},
				}},
				discord.ApplicationCommandOptionSubCommand{Name: "log", Description: "log a film you watched, with a rating if you like", Options: []discord.ApplicationCommandOption{
					film,
					discord.ApplicationCommandOptionString{Name: "rating", Description: "out of five, in half stars", Choices: rateChoices()},
				}},
				discord.ApplicationCommandOptionSubCommand{Name: "letterboxd", Description: "link your letterboxd, so the films you log there show here", Options: []discord.ApplicationCommandOption{
					discord.ApplicationCommandOptionString{Name: "name", Description: "your letterboxd username, or off to unlink", Required: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionUser{Name: "member", Description: "unlink someone else's (admins, with off)"},
				}},
				discord.ApplicationCommandOptionSubCommand{Name: "want", Description: "put a film on your watchlist here, or take it off", Options: []discord.ApplicationCommandOption{film}},
				discord.ApplicationCommandOptionSubCommand{Name: "watchlist", Description: "the films this server most wants to see"},
				discord.ApplicationCommandOptionSubCommand{Name: "vote", Description: "a vote on what's next (hosts): the films you pick, or the watchlist's top", Options: []discord.ApplicationCommandOption{
					discord.ApplicationCommandOptionString{Name: "a", Description: "a film", Autocomplete: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionString{Name: "b", Description: "another", Autocomplete: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionString{Name: "c", Description: "another", Autocomplete: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionString{Name: "d", Description: "another", Autocomplete: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionString{Name: "e", Description: "another", Autocomplete: true, MaxLength: &maxText},
					discord.ApplicationCommandOptionString{Name: "closes", Description: "when it closes; a day from now if you don't say", Autocomplete: true, MaxLength: &maxText},
				}},
				discord.ApplicationCommandOptionSubCommand{Name: "history", Description: "the nights this server has shown", Options: []discord.ApplicationCommandOption{
					discord.ApplicationCommandOptionUser{Name: "host", Description: "only this host's nights"},
				}},
				discord.ApplicationCommandOptionSubCommand{Name: "host", Description: "make someone a host, with a role for their nights (admins)", Options: []discord.ApplicationCommandOption{
					discord.ApplicationCommandOptionUser{Name: "member", Description: "who streams films", Required: true},
					discord.ApplicationCommandOptionRole{Name: "role", Description: "the role their nights ping; skua makes one if you don't pick"},
					discord.ApplicationCommandOptionBool{Name: "remove", Description: "stop them being a host"},
				}},
			},
		},
		Tier: core.Public,
		Run:  m.command,
	}}
}

func (m *Module) Components() []core.Component { return []core.Component{{ID: id, Run: m.press}} }

func (m *Module) Modals() []core.Modal {
	return []core.Modal{{ID: moveID, Run: m.moved}, {ID: vscheduleID, Run: m.vscheduled}}
}

// command is /movie, by its subcommand.
func (m *Module) command(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if e.GuildID() == nil {
		return core.Tell("movie nights only work in a server")
	}
	d := e.SlashCommandInteractionData()
	sub := ""
	if d.SubCommandName != nil {
		sub = *d.SubCommandName
	}
	switch sub {
	case "next":
		return m.next(ctx, e)
	case "film":
		return m.filmCommand(ctx, e)
	case "night":
		return m.schedule(ctx, e)
	case "log":
		return m.logCommand(ctx, e)
	case "letterboxd":
		if u, ok := d.OptUser("member"); ok && u.ID != e.User().ID {
			if strings.ToLower(strings.TrimSpace(d.String("name"))) != "off" {
				return core.Tell("you can only link your own letterboxd; an admin can unlink someone's with off")
			}
			return m.unlinkFor(ctx, e, u.ID)
		}
		return m.linkCommand(ctx, e)
	case "want":
		return m.wantCommand(ctx, e)
	case "watchlist":
		return m.watchlistCommand(ctx, e)
	case "vote":
		return m.voteCommand(ctx, e)
	case "history":
		return m.historyCommand(ctx, e)
	case "host":
		return m.host(ctx, e)
	}
	return core.Tell("skua doesn't know that one")
}

// press is every button and select, by its verb.
func (m *Module) press(ctx context.Context, e *events.ComponentInteractionCreate) error {
	parts := strings.Split(e.Data.CustomID(), ":")
	if e.GuildID() == nil || len(parts) < 2 {
		return core.Tell("that only works in a server")
	}
	switch parts[1] {
	case "channel", "movierole":
		return m.setting(ctx, e, parts[1])
	case "role":
		return m.grab(ctx, e, parts)
	case "roles":
		return m.roles(ctx, e)
	case "night":
		return m.control(ctx, e, parts)
	case "want":
		return m.wantPress(ctx, e, parts)
	case "voteontop":
		return m.voteOnTop(ctx, e)
	case "ballot":
		return m.ballot(ctx, e, parts)
	case "vclose":
		return m.closePress(ctx, e, parts)
	case "vsched":
		return m.schedulePress(ctx, e, parts)
	case "rate":
		return m.rated(ctx, e, parts)
	case "calendar":
		return m.calendar(ctx, e)
	case "enjoyerrole", "streak", "remind":
		return m.setting(ctx, e, parts[1])
	}
	return core.Tell("that button is from an older skua; run /movie again")
}

// suggest answers the film, when and zone lists as a member types.
func (m *Module) suggest(e *events.AutocompleteInteractionCreate) error {
	f := e.Data.Focused()
	typed := e.Data.String(f.Name)
	now := m.now()
	switch f.Name {
	case "zone":
		return e.AutocompleteResult(when.ZoneChoices(typed, now))
	case "when", "closes":
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		tz := when.Known(e.Data.String("zone"))
		if tz == "" {
			tz = zoneOf(ctx, m.db, e.User().ID)
		}
		return e.AutocompleteResult(whenChoices(typed, tz, now))
	case "film", "a", "b", "c", "d", "e":
		// Discord stops waiting at three seconds: a slow TMDB answers
		// nothing rather than "loading options failed".
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		films, err := m.tmdb.search(ctx, typed)
		if err != nil {
			m.log.Warn("marquee: searching tmdb", "err", err)
		}
		out := make([]discord.AutocompleteChoice, 0, len(films))
		for _, f := range films {
			out = append(out, discord.AutocompleteChoiceString{Name: clip(f.Name(), 100), Value: pickedPrefix + strconv.FormatInt(f.ID, 10)})
		}
		return e.AutocompleteResult(out)
	}
	return e.AutocompleteResult(nil)
}

// whenChoices is how skua read a night's time, each reading a choice that
// carries back the exact moment it shows. Nights are one-offs: a repeat
// isn't offered.
func whenChoices(typed, tz string, now time.Time) []discord.AutocompleteChoice {
	loc := when.Zone(tz)
	suffix := ""
	if tz == "" {
		suffix = " · utc; set yours in /remind"
	}
	var rs []when.Reading
	if strings.TrimSpace(typed) == "" {
		for _, s := range []string{"today 8pm", "tomorrow 8pm", "fri 8pm", "sat 8pm"} {
			rs = append(rs, when.Read(s, now, loc)...)
		}
	} else {
		rs = when.Read(typed, now, loc)
	}
	out := make([]discord.AutocompleteChoice, 0, len(rs))
	for _, rd := range rs {
		if !rd.Rule.Once() || !rd.At.After(now) {
			continue
		}
		out = append(out, discord.AutocompleteChoiceString{Name: clip(rd.Label(now, loc)+suffix, 100), Value: rd.Value()})
	}
	if len(out) == 0 {
		out = append(out, discord.AutocompleteChoiceString{Name: "skua can't read that; try fri 8pm or 7 dec 20:30", Value: clip(typed, 100)})
	}
	return out
}

// pickedPrefix marks a film picked from the list: its value is the TMDB id,
// where a typed "1917" is a title.
const pickedPrefix = "tmdb:"

// filmFor is the film a member picked: a TMDB id from the list, or the
// first film TMDB finds for what they typed.
func (m *Module) filmFor(ctx context.Context, picked string) (Film, error) {
	if fid, err := strconv.ParseInt(strings.TrimPrefix(picked, pickedPrefix), 10, 64); strings.HasPrefix(picked, pickedPrefix) && err == nil && fid > 0 {
		f, err := m.film(ctx, fid)
		if errors.Is(err, errNotFound) {
			return Film{}, core.Tell("tmdb has no film with that id")
		}
		return f, err
	}
	films, err := m.tmdb.search(ctx, picked)
	if err != nil {
		return Film{}, err
	}
	if len(films) == 0 {
		return Film{}, core.Tell("tmdb has no film called " + clip(picked, 60) + "; pick one from the list")
	}
	return m.film(ctx, films[0].ID)
}

// film is one film in full, from memory, the database or TMDB, freshest
// that's at hand. A stale one still beats none when TMDB is down.
func (m *Module) film(ctx context.Context, fid int64) (Film, error) {
	now := m.now()
	m.mu.Lock()
	f, ok := m.films[fid]
	m.mu.Unlock()
	if ok {
		return f, nil
	}
	kept, at, err := cachedFilm(ctx, m.db, fid)
	if err == nil && now.Sub(at) < filmFresh {
		m.remember(kept)
		return kept, nil
	}
	f, ferr := m.tmdb.film(ctx, fid)
	if ferr != nil {
		if err == nil {
			return kept, nil
		}
		return Film{}, ferr
	}
	f.LBPage, f.LBRating = m.tmdb.letterboxd(ctx, fid)
	if err := keepFilm(ctx, m.db, f, now); err != nil {
		m.log.Warn("marquee: keeping a film", "err", err)
	}
	m.remember(f)
	return f, nil
}

// remember holds a film in memory for the cards that show it again.
func (m *Module) remember(f Film) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// ponytail: cleared when full; a server shows a few films a week.
	if len(m.films) >= 1024 {
		clear(m.films)
	}
	m.films[f.ID] = f
}

// filmCommand is /movie film: the film's card, for everyone in the channel.
func (m *Module) filmCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	f, err := m.filmFor(ctx, e.SlashCommandInteractionData().String("film"))
	if err != nil {
		return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't reach tmdb; try again in a bit"))
	}
	// What this server thinks of it, when it has shown it or rated it.
	avg, rated, shown, err := standing(ctx, m.db, *e.GuildID(), f.ID)
	if err != nil {
		m.log.Warn("marquee: reading a film's standing", "err", err)
	}
	lbAvg, lbN, err := lbHere(ctx, m.db, *e.GuildID(), f.ID)
	if err != nil {
		m.log.Warn("marquee: reading a film's letterboxd standing", "err", err)
	}
	_, err = m.client().UpdateInteractionResponse(e.ApplicationID(), e.Token(), discord.MessageUpdate{
		Components:      &[]discord.LayoutComponent{filmCard(f, joined(here(avg, rated, shown), lbMembers(lbAvg, lbN)))},
		Flags:           new(discord.MessageFlagIsComponentsV2),
		AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	return err
}

// tellOr is err as a member reads it: what a core.Tell says, or else.
func tellOr(err error, otherwise string) discord.ContainerComponent {
	text := otherwise
	if t, ok := errors.AsType[core.Tell](err); ok {
		text = string(t)
	}
	return brand.Card(brand.ColorWarn, "marquee", "", text)
}

// answer replaces a deferred reply with one card.
func (m *Module) answer(ctx context.Context, app snowflake.ID, token string, card discord.ContainerComponent) error {
	m.mu.Lock()
	r := m.rest
	m.mu.Unlock()
	if r == nil {
		return errors.New("marquee: not connected")
	}
	_, err := r.UpdateInteractionResponse(app, token, discord.MessageUpdate{
		Components:      &[]discord.LayoutComponent{card},
		Flags:           new(discord.MessageFlagIsComponentsV2),
		AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
	return err
}

// next is /movie next: the next nights and the roles that ping for them.
// Answered once worked out: a film skua hasn't seen in a week asks TMDB.
func (m *Module) next(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	guild := *e.GuildID()
	ns, err := upcoming(ctx, m.db, guild, 5)
	if err != nil {
		return err
	}
	var body strings.Builder
	var extra []discord.ContainerSubComponent
	if len(ns) == 0 {
		body.WriteString("nothing's scheduled. a host starts one with /movie night")
	}
	for i, n := range ns {
		f, err := m.film(ctx, n.film)
		if err != nil {
			f = Film{ID: n.film, Title: "a film"}
		}
		if i == 0 {
			extra = append(extra, nightSection(n, f))
			continue
		}
		fmt.Fprintf(&body, "**%s** %s · <@%s>\n", f.Name(), stamp(n.start), n.host)
	}
	row := []discord.ActionRowSubComponent{discord.NewSecondaryButton("ping me for", id+":roles").WithEmoji(emojiOf("mq_bell"))}
	if len(ns) > 0 {
		row = append(row, discord.NewSecondaryButton("calendar", id+":calendar"))
	}
	extra = append(extra, discord.NewActionRow(row...))
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorInfo, "marquee", "next up", strings.TrimSpace(body.String()), extra...))
}

// emojiOf is a component emoji, nil before the sync has it.
func emojiOf(key string) discord.ComponentEmoji {
	if e := brand.ComponentEmoji(key); e != nil {
		return *e
	}
	return discord.ComponentEmoji{}
}

// stamp is t as every member reads it in their own zone: "fri 5 dec
// 20:00 · in 3 days".
func stamp(t time.Time) string {
	u := strconv.FormatInt(t.Unix(), 10)
	return "<t:" + u + ":f> · <t:" + u + ":R>"
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-3])) + "..."
}

// isHost is whether user hosts in guild.
func (m *Module) isHost(guild, user snowflake.ID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.hosts[guild][user]
	return ok
}

// hostRole is the role a host's nights ping, 0 for none.
func (m *Module) hostRole(guild, user snowflake.ID) snowflake.ID {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hosts[guild][user]
}

// settingsOf is a server's settings.
func (m *Module) settingsOf(guild snowflake.ID) settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.set[guild]; ok {
		return s
	}
	return defaults()
}

// note keeps what went wrong in a server for its /help page.
func (m *Module) note(guild snowflake.ID, text string) {
	m.mu.Lock()
	m.trouble[guild] = text
	m.mu.Unlock()
}

// ours is the roles a server hands out from cards: the movie role and every
// host's.
func (m *Module) ours(guild snowflake.ID) []snowflake.ID {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []snowflake.ID
	if r := m.set[guild].movieRole; r != 0 {
		out = append(out, r)
	}
	for _, r := range m.hosts[guild] {
		if r != 0 && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}
