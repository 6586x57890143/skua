// Package fair is the midwinter fair: nine teams, each a stall on the pot
// square, from the longest night to new year's morning. skua deals the
// server's regulars into the teams evenly and at random, keeps dealing in
// whoever turns up later, and keeps the ladder: a painting of the square
// with each stall as brightly lit as its team has earned.
//
// Lights come only from what a team does at the fair, never from talking
// or sitting in voice, which only get someone a stall.
package fair

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/6586x57890143/skua/internal/filter"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/intents"
)

// Name is the module's, and its switch's in core.Toggles; Name() repeats
// it as a literal, which brand's icon test reads.
const Name = "fair"

// Regulars is who has been about in guild on enough of the last days to
// have a stall, and on how many of them: pp's, wired in main.
type Regulars func(ctx context.Context, guild snowflake.ID) (map[snowflake.ID]int, error)

// Module is the midwinter fair.
type Module struct {
	log      *slog.Logger
	guard    *guard.Guard
	db       DB
	regulars Regulars
	now      func() time.Time
	boot     sync.Once
	// Admin is the router's rule, checked again on every admin control.
	Admin func(discord.Interaction) bool
	// Portraits draws the suspects in a case's clues.
	Portraits Portraits
	// Pay pays each night out of the contest fund; nil pays nothing.
	Pay Pay
	// Operators are skua's bootstrap admins, admins everywhere: never paid.
	Operators func(snowflake.ID) bool
	// Screen reads what the envoys carry.
	Screen Screen
	// Match is pp's match on new year's morning; nil matches nothing.
	Match Match

	mu      sync.Mutex
	on      func(snowflake.ID) bool
	rest    rest.Rest
	self    snowflake.ID
	servers map[snowflake.ID]server
	// trouble is the last thing that stopped the dealing, for /help.
	trouble map[snowflake.ID]string
	// next is when a server is swept again; keeping those being seen to.
	next    map[snowflake.ID]time.Time
	keeping map[snowflake.ID]bool
	// stale are the ladders to draw again, hung what each last said and
	// when it was put up.
	stale map[snowflake.ID]bool
	hung  map[snowflake.ID]hanging
	// cases are the nights' cases as they're drawn, done the clock's
	// steps taken.
	cases  map[caseKey]theCase
	forged map[caseKey]forged
	done   map[string]bool
	// wait is when a step that failed is tried again.
	wait map[string]time.Time
	// setup is one settings change at a time; awards one award at a time,
	// so two at once can't both fit under a night's most; signing one
	// countersignature or clue at a time, so a stall never gets a fourth
	// try and nobody two clues for one.
	setup, awards, signing sync.Mutex
}

// New loads every server's fair; the clock starts when skua is up.
func New(ctx context.Context, log *slog.Logger, g *guard.Guard, db DB, regulars Regulars) (*Module, error) {
	m := &Module{
		log: log, guard: g, db: db, regulars: regulars, now: time.Now, Screen: filter.Default(),
		on:      func(snowflake.ID) bool { return true },
		trouble: map[snowflake.ID]string{}, next: map[snowflake.ID]time.Time{}, keeping: map[snowflake.ID]bool{},
		stale: map[snowflake.ID]bool{}, hung: map[snowflake.ID]hanging{},
		cases: map[caseKey]theCase{}, done: map[string]bool{}, wait: map[string]time.Time{},
	}
	var err error
	if m.servers, err = loadServers(ctx, db); err != nil {
		return m, err
	}
	m.forged, err = loadForgeries(ctx, db)
	return m, err
}

func (*Module) Name() string { return "fair" }

// Gate stops the clock in a server that turned the fair off.
func (m *Module) Gate(on func(snowflake.ID) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.on = on
}

// Want is guilds, and their members: without them skua can't see who
// already has a team.
func (*Module) Want() intents.Want {
	return intents.Want{Required: gateway.IntentGuilds | gateway.IntentGuildMembers}
}

// Perms is the ladder and the calls, and giving the teams' roles.
func (*Module) Perms() discord.Permissions {
	return discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionAttachFiles | discord.PermissionManageRoles
}

func (*Module) Help() core.Help {
	return core.Help{
		Color: brand.ColorNotice,
		Line:  "the midwinter fair: nine teams, ten nights and a new year",
		About: "from the longest night to new year's morning the pot square holds a fair, and each of its nine stalls is a team with a role and a channel of its own. she deals everyone who's been about on three of the last fourteen days a stall, at random and evenly, and keeps dealing as more people turn up. whoever an admin put on a team by hand stays there, and nobody she dealt is moved.\n\n" +
			"a stall's score is its lights, and the ladder is the square itself: the more lights a team has, the brighter its stall. talking and sitting in voice never earn any. they come from what a team does together.\n\n" +
			"every night but christmas each stall gets a case of its own: something went missing, and one of a few birds took it. each member takes a clue only they can see, so the team has to pool them. one files an answer and another countersigns it, with three tries a night, and the first right one is worth the most. a second clue each opens after six hours and the whole deck after eighteen, so a small team gets there too. from the sixth night everything counts half again.\n\n" +
			"christmas night has no case and no snow. everyone opens one present, and every stall dresses its window: a few lines to the night's theme, which a moderator reads first. in the small hours the windows go up in the fair channel without names, and everyone votes for one not their own. a stall's vote is the window most of its members chose, and the three windows with the most stalls' votes win 30, 20 and 10.\n\n" +
			"from the third night each stall also has six snow orders, two a member until the last four hours: throw a snowball at another stall, build a wall or send a gift. they're secret until the night closes and all land at once. a throw that hits takes lights off its target and puts some on the thrower, a gift answered with a gift is worth twice, and a stall that sends gifts is hit harder. on christmas eve there's a truce: gifts count double, and whoever throws gains a lot and is named. twice a night, at 21:00 and 01:00 utc, the bells ring in the fair channel: count the geese, and a stall's answer is the middle of its members'.\n\n" +
			"from the sixth night each stall has a power of its own in the snow, and skua's envoy carries three notes a night from a stall to others, signed or not. on the seventh one witness in every case lies. from the eighth a stall can pay 5 lights to slip a forged clue into a rival's case, and the stall that names it gains 10 and learns who sent it. on the ninth the stalls are drawn in threes, and each three shares a case with a third of the clues apiece.\n\n" +
			"when the last night closes the tenth stall opens: its lock is nine emblems in an order nobody has whole, and each case a stall solved told it one place, so stalls have to trade what they know, and they may lie. a wrong try costs 5 lights; the first three stalls in win 50, 30 and 20. on new year's eve a round rings at every midnight from berlin's to new york's, 23:00 to 05:00 utc, worth 20, 12 and 8. then the fair ends: the film of it, the secret every draw came from, a livery for the winners and pp's match of everything the fair paid, by final place and nights played. prize codes an admin loads are drawn among the winners who played five nights or more.\n\n" +
			"when a night closes, everyone who took part is paid pp out of the contest fund, more for a stall that won more lights that night, until the fund runs out on the last night. it's at most a pot day a night, it counts toward the season's grants, and admins play for the lights alone.\n\n" +
			"**/fair stall** is your team, **/fair ladder** is how the stalls stand. an admin running a game of their own gives a team lights with **/fair award**, up to 20 a stall a night, posted with the reason and never to their own team",
	}
}

func (m *Module) Commands() []core.Command {
	most, least, words := awardMost, 1, 100
	var which []discord.ApplicationCommandOptionChoiceInt
	for i, s := range stalls {
		which = append(which, discord.ApplicationCommandOptionChoiceInt{Name: s.name, Value: i})
	}
	return []core.Command{{
		Create: discord.SlashCommandCreate{
			Name:        "fair",
			Description: "the midwinter fair",
			Contexts:    []discord.InteractionContextType{discord.InteractionContextTypeGuild},
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "stall", Description: "your stall, and how it stands"},
				discord.ApplicationCommandOptionSubCommand{Name: "ladder", Description: "every stall and its lights"},
				discord.ApplicationCommandOptionSubCommand{Name: "award", Description: "give a stall lights for a game of your own (admins)", Options: []discord.ApplicationCommandOption{
					discord.ApplicationCommandOptionInt{Name: "stall", Description: "which stall", Required: true, Choices: which},
					discord.ApplicationCommandOptionInt{Name: "lights", Description: "how many, up to 20 a stall a night", Required: true, MinValue: &least, MaxValue: &most},
					discord.ApplicationCommandOptionString{Name: "why", Description: "what for; it's posted with the award", Required: true, MaxLength: &words},
				}},
			},
		},
		Tier: core.Public,
		Run:  m.command,
	}}
}

func (m *Module) Components() []core.Component { return []core.Component{{ID: id, Run: m.press}} }

func (m *Module) Modals() []core.Modal { return []core.Modal{{ID: id, Run: m.modal}} }

// id is every component's custom ID prefix: "fair:<verb>".
const id = "fair"

var (
	errShut    = core.Tell("the fair isn't open in this server yet")
	errServer  = core.Tell("the fair is only held in a server")
	errOld     = core.Tell("that control is from an older skua; open the page again")
	errBooting = core.Tell("skua is still starting; try again in a moment")
)

func (m *Module) command(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if e.GuildID() == nil {
		return errServer
	}
	sub := ""
	if n := e.SlashCommandInteractionData().SubCommandName; n != nil {
		sub = *n
	}
	switch sub {
	case "award":
		return m.award(ctx, e)
	case "ladder":
		return m.ladder(ctx, e)
	}
	msg, err := m.mine(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	return e.CreateMessage(msg)
}

// press is every button and select, by its verb: which stall is mine is
// anyone's, the rest are the settings on /help.
func (m *Module) press(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if e.GuildID() == nil {
		return errServer
	}
	parts := strings.Split(e.Data.CustomID(), ":")
	if len(parts) < 2 {
		return errOld
	}
	verb, args := parts[1], parts[2:]
	switch verb {
	case "mine":
		msg, err := m.mine(ctx, *e.GuildID(), e.User().ID)
		if err != nil {
			return err
		}
		return e.CreateMessage(msg)
	case "clue":
		return m.takeClue(ctx, e)
	case "form":
		return m.openForm(ctx, e)
	case "pick":
		return m.pick(ctx, e, args)
	case "file":
		return m.file(ctx, e, args)
	case "sign":
		return m.sign(ctx, e, args)
	case "orders":
		return m.openOrders(ctx, e)
	case "order":
		return m.giveOrder(ctx, e, args)
	case "bell":
		return m.askBell(ctx, e, args)
	case "notes":
		return m.openNotes(ctx, e)
	case "noteto":
		return m.noteTo(ctx, e, args)
	case "wrote":
		return m.wrote(ctx, e, args)
	case "forge":
		return m.openForge(ctx, e)
	case "forgeat":
		return m.forge(ctx, e, args)
	case "name":
		return m.openNaming(ctx, e)
	case "named":
		return m.nameForgery(ctx, e, args)
	case "lock":
		return m.openLockForm(ctx, e)
	case "lockpick":
		return m.lockPick(ctx, e, args)
	case "lockgo":
		return m.tryLock(ctx, e, args)
	case "prize":
		return m.prize(ctx, e)
	case "present":
		return m.openPresent(ctx, e)
	case "dress":
		return m.dress(ctx, e)
	case "vote":
		return m.vote(ctx, e)
	case "winq":
		return m.windowQueue(ctx, e)
	case "winok":
		return m.judgeWindow(ctx, e, args, true)
	case "winno":
		return m.judgeWindow(ctx, e, args, false)
	}
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins set up the fair")
	}
	switch verb {
	case "category", "channel", "calls", "roles":
		return m.setting(ctx, e, verb)
	case "check":
		return m.check(ctx, e)
	case "deal":
		return m.startDealing(ctx, e)
	case "codes":
		return m.askCodes(e)
	}
	return errOld
}

// OnEvent starts the clock once skua is up, and forgets a server she leaves.
func (m *Module) OnEvent(ev bot.Event) {
	switch e := ev.(type) {
	case *events.Ready:
		m.boot.Do(func() {
			m.mu.Lock()
			m.rest, m.self = e.Client().Rest, e.User.ID
			m.mu.Unlock()
			go m.run(context.Background())
		})
	case *events.GuildLeave:
		m.mu.Lock()
		delete(m.servers, e.GuildID)
		for k := range m.done {
			if strings.HasPrefix(k, e.GuildID.String()+":") {
				delete(m.done, k)
			}
		}
		for k := range m.cases {
			if k.guild == e.GuildID {
				delete(m.cases, k)
			}
		}
		for k := range m.forged {
			if k.guild == e.GuildID {
				delete(m.forged, k)
			}
		}
		m.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := dropServer(ctx, m.db, e.GuildID); err != nil {
				m.log.Warn("fair: forgetting a server", "guild", e.GuildID, "err", err)
			}
		}()
	}
}

// client is the REST skua answers with, nil until she's up, and who she is.
func (m *Module) client() (rest.Rest, snowflake.ID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rest, m.self
}

// live is whether guild still has the fair on: a deal takes minutes, and an
// admin who turns it off means now.
func (m *Module) live(guild snowflake.ID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.servers[guild]
	return ok && m.on(guild)
}

// server is guild's fair, a bare one where none is set up.
func (m *Module) server(guild snowflake.ID) server {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.servers[guild]; ok {
		return s
	}
	return server{id: guild, opens: opening}
}

// change applies fn to guild's fair as it's kept in memory. A server left
// meanwhile stays forgotten unless fresh, which is an admin setting one up.
func (m *Module) change(guild snowflake.ID, fresh bool, fn func(*server)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.servers[guild]
	if !ok {
		if !fresh {
			return
		}
		s = server{id: guild, opens: opening}
	}
	fn(&s)
	m.servers[guild] = s
}

// redraw has guild's ladder drawn again at a turn of the clock.
func (m *Module) redraw(guild snowflake.ID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stale[guild] = true
}

// mine is the card of whoever asked: their stall, or how to get one.
func (m *Module) mine(ctx context.Context, guild, user snowflake.ID) (discord.MessageCreate, error) {
	s := m.server(guild)
	if !s.dealt {
		return discord.MessageCreate{}, errShut
	}
	at, ok, err := place(ctx, m.db, guild, user)
	if err != nil {
		return discord.MessageCreate{}, err
	}
	if !ok {
		body := "you don't have a stall yet. be about on three days out of fourteen, in chat or in voice, and she finds you one when the third is over"
		if s.over(m.now()) {
			body = "the fair is over, and you didn't have a stall at it"
		}
		return private(brand.Card(brand.ColorIdle, Name, "your stall", body)), nil
	}
	sum, err := totals(ctx, m.db, guild)
	if err != nil {
		return discord.MessageCreate{}, err
	}
	n, err := heads(ctx, m.db, guild)
	if err != nil {
		return discord.MessageCreate{}, err
	}
	rank := 0
	for _, st := range standings(sum) {
		if st.stall == at {
			rank = st.place
		}
	}
	head := "you're with the **" + stalls[at].name + "**"
	if e := brand.Mention("fair_" + stalls[at].key); e != "" {
		head = e + " " + head
	}
	body := fmt.Sprintf("%s\n**channel** <#%s>\n**team** %d\n**lights** %d\n**place** %s\n-# the fair: %s",
		head, s.teams[at].channel, n[at], sum[at], ordinal(rank), s.when(m.now()))
	var more []discord.ContainerSubComponent
	if night := s.tonight(m.now()); night > 0 {
		more = append(more, caseRows(night)...)
	} else if s.isChristmas(m.now()) {
		more = append(more, christmasRow(s, m.now()))
	} else if s.lockOpen(m.now()) {
		more = append(more, lockRow())
	}
	if s.over(m.now()) && len(s.won) > 0 {
		body += "\n" + stallNames(s.won) + " won the fair"
	}
	return private(brand.Card(brand.ColorNotice, Name, "your stall", body, more...)), nil
}

// awardMost is the most lights admins give a stall in one night.
const awardMost = 20

// award is /fair award.
func (m *Module) award(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins give lights")
	}
	guild := *e.GuildID()
	s := m.server(guild)
	night := s.night(m.now())
	if !s.dealt || night == 0 {
		return core.Tell("lights are only given while the fair is on")
	}
	d := e.SlashCommandInteractionData()
	at, n, why := d.Int("stall"), d.Int("lights"), strings.Join(strings.Fields(d.String("why")), " ")
	switch {
	case at < 0 || at >= Stalls:
		return core.Tell("pick one of the nine stalls")
	case n < 1 || n > awardMost:
		return core.Tell(fmt.Sprintf("a stall gets 1 to %d lights a night from admins", awardMost))
	case why == "":
		return core.Tell("say what it's for")
	}
	own, ok, err := place(ctx, m.db, guild, e.User().ID)
	if err != nil {
		return err
	}
	if ok && own == at {
		return core.Tell("that's your own stall; another admin has to give it lights")
	}
	m.awards.Lock()
	given, err := award(ctx, m.db, guild, light{night: night, stall: at, user: e.User().ID, kind: kindAward, lights: n, note: why, key: "award:" + e.ID().String()}, awardMost)
	m.awards.Unlock()
	if err != nil {
		return err
	}
	if !given {
		return core.Tell(fmt.Sprintf("that would put the %s past %d lights from admins tonight", stalls[at].name, awardMost))
	}
	m.redraw(guild)
	said := fmt.Sprintf("✓ %s to the %s, posted in <#%s>", lit(n), stalls[at].name, s.channel)
	body := fmt.Sprintf("**%s** to the **%s** for %s\n-# from <@%s>", lit(n), stalls[at].name, why, e.User().ID)
	if err := m.send(ctx, guild, s.channel, brand.Card(brand.ColorOK, Name, "lights", body)); err != nil {
		m.log.Warn("fair: posting an award", "guild", guild, "err", err)
		said = fmt.Sprintf("! %s to the %s, but she couldn't post it in <#%s>", lit(n), stalls[at].name, s.channel)
	}
	return e.CreateMessage(discord.MessageCreate{Content: said, Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// lit is n lights in words.
func lit(n int) string {
	if n == 1 {
		return "1 light"
	}
	return fmt.Sprintf("%d lights", n)
}

// send posts one card through the guard, pinging nobody.
func (m *Module) send(ctx context.Context, guild, channel snowflake.ID, card discord.ContainerComponent) error {
	r, _ := m.client()
	if r == nil {
		return errors.New("fair: not up yet")
	}
	if err := m.guard.Allow(guild, guard.MessageSend); err != nil {
		return err
	}
	_, err := r.CreateMessage(channel, public(card), rest.WithCtx(ctx))
	m.guard.Done(guild, err)
	return err
}

// sendFile posts one card with its picture through the guard.
func (m *Module) sendFile(ctx context.Context, guild, channel snowflake.ID, card discord.ContainerComponent, f *discord.File) error {
	r, _ := m.client()
	if r == nil {
		return errors.New("fair: not up yet")
	}
	if err := m.guard.Allow(guild, guard.MessageSend); err != nil {
		return err
	}
	_, err := r.CreateMessage(channel, public(card, f), rest.WithCtx(ctx))
	m.guard.Done(guild, err)
	return err
}

func public(card discord.ContainerComponent, files ...*discord.File) discord.MessageCreate {
	return discord.MessageCreate{Components: []discord.LayoutComponent{card}, Files: files, Flags: discord.MessageFlagIsComponentsV2, AllowedMentions: core.NoPings()}
}

func private(card discord.ContainerComponent) discord.MessageCreate {
	msg := public(card)
	msg.Flags |= discord.MessageFlagEphemeral
	return msg
}

// edited is a message's edit to card and its files, pinging nobody.
func edited(card discord.ContainerComponent, files ...*discord.File) discord.MessageUpdate {
	u := core.Edit(discord.NewMessageUpdateV2(card), files...)
	u.AllowedMentions = core.NoPings()
	return u
}

// answer fills in a reply that was deferred.
func (m *Module) answer(ctx context.Context, app snowflake.ID, token string, card discord.ContainerComponent, files ...*discord.File) error {
	r, _ := m.client()
	if r == nil {
		return errBooting
	}
	_, err := r.UpdateInteractionResponse(app, token, edited(card, files...), rest.WithCtx(ctx))
	return err
}

// newSecret is what a fair's every draw comes from.
func newSecret() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails: crypto/rand ends the process first
	return b
}
