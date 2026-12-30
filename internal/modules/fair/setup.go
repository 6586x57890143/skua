package fair

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// harmless is what a team's role may open in its own channel and the
// category round it: being in a channel and talking there, nothing over
// anyone else.
const harmless = discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionReadMessageHistory |
	discord.PermissionSendMessagesInThreads | discord.PermissionCreatePublicThreads | discord.PermissionCreatePrivateThreads |
	discord.PermissionAddReactions | discord.PermissionEmbedLinks | discord.PermissionAttachFiles |
	discord.PermissionUseExternalEmojis | discord.PermissionUseExternalStickers | discord.PermissionUseApplicationCommands |
	discord.PermissionSendVoiceMessages | discord.PermissionSendPolls | discord.PermissionConnect | discord.PermissionSpeak | discord.PermissionStream

// posting is what skua needs in a channel she posts a card to.
const posting = discord.PermissionViewChannel | discord.PermissionSendMessages

// found matches a server's roles and the channels of its category to the
// stalls by name. A stall two roles or two channels claim gets neither, so
// the check says so rather than skua picking one.
func found(category snowflake.ID, roles []discord.Role, chosen []snowflake.ID, channels []discord.GuildChannel) [Stalls]team {
	var out [Stalls]team
	var nr, nc [Stalls]int
	for _, r := range roles {
		if at := stallOf(r.Name); at >= 0 && slices.Contains(chosen, r.ID) {
			out[at].role, nr[at] = r.ID, nr[at]+1
		}
	}
	for _, ch := range channels {
		if ch == nil || ch.Type() != discord.ChannelTypeGuildText || category == 0 || parent(ch) != category {
			continue
		}
		if at := stallOf(ch.Name()); at >= 0 {
			out[at].channel, nc[at] = ch.ID(), nc[at]+1
		}
	}
	for i := range out {
		if nr[i] > 1 {
			out[i].role = 0
		}
		if nc[i] > 1 {
			out[i].channel = 0
		}
	}
	return out
}

func parent(ch discord.GuildChannel) snowflake.ID {
	if p := ch.ParentID(); p != nil {
		return *p
	}
	return 0
}

// matched is how many stalls have a role, and how many a channel.
func (s server) matched() (roles, channels int) {
	for _, t := range s.teams {
		if t.role != 0 {
			roles++
		}
		if t.channel != 0 {
			channels++
		}
	}
	return roles, channels
}

// self is skua as the server sees her: who she is, her roles, what they
// give her and the highest of them.
type self struct {
	id    snowflake.ID
	roles []snowflake.ID
	perms discord.Permissions
	top   int
}

// can is whether she has every one of want in ch, as Discord works it out:
// everyone's overwrite, then her roles' together, then her own.
func (me self) can(guild snowflake.ID, ch discord.GuildChannel, want discord.Permissions) bool {
	if me.perms.Has(discord.PermissionAdministrator) {
		return true
	}
	p, over := me.perms, ch.PermissionOverwrites()
	if o, ok := over.Role(guild); ok {
		p = p&^o.Deny | o.Allow
	}
	var allow, deny discord.Permissions
	for _, r := range me.roles {
		if o, ok := over.Role(r); ok {
			allow, deny = allow|o.Allow, deny|o.Deny
		}
	}
	p = p&^deny | allow
	if o, ok := over.Member(me.id); ok {
		p = p&^o.Deny | o.Allow
	}
	return p&want == want
}

// faults is everything that stops skua handing out the teams' roles, as
// the server is now. roles.CanGrant refuses a role with any channel access,
// which is all a team's role is for, so the fair has its own rule: the role
// gives nothing everyone doesn't have, it opens its own channel, and it
// touches no channel but that, the category and the fair's.
func faults(s server, all []discord.Role, channels []discord.GuildChannel, who snowflake.ID, mine []snowflake.ID) []string {
	var out []string
	me := self{id: who, roles: mine, top: -1}
	var everyone discord.Permissions
	byID := map[snowflake.ID]discord.Role{}
	for _, r := range all {
		byID[r.ID] = r
		if r.ID == s.id {
			everyone = r.Permissions
			me.perms |= r.Permissions
		} else if slices.Contains(mine, r.ID) {
			me.perms |= r.Permissions
			me.top = max(me.top, r.Position)
		}
	}
	chans := map[snowflake.ID]discord.GuildChannel{}
	for _, ch := range channels {
		if ch != nil {
			chans[ch.ID()] = ch
		}
	}
	if !me.perms.Has(discord.PermissionManageRoles) && !me.perms.Has(discord.PermissionAdministrator) {
		out = append(out, "skua needs manage roles")
	}
	if ch := chans[s.channel]; ch == nil {
		out = append(out, "pick the fair channel, where the leaderboard goes")
	} else if !me.can(s.id, ch, posting|discord.PermissionAttachFiles) {
		out = append(out, "skua can't post pictures in <#"+s.channel.String()+">")
	}
	if ch := chans[s.calls]; ch != nil && !me.can(s.id, ch, posting) {
		out = append(out, "skua can't post in <#"+s.calls.String()+">")
	}
	for i, t := range s.teams {
		name, role, ok := stalls[i].name, byID[t.role], byID[t.role].ID != 0
		at := "<@&" + t.role.String() + ">"
		switch {
		case !ok:
			out = append(out, "no role for the "+name+": pick one role with that in its name")
			continue
		case role.Managed || t.role == s.id:
			out = append(out, at+" can't be given to anyone")
			continue
		case role.Permissions&^everyone != 0:
			out = append(out, at+" has permissions that @everyone doesn't, so skua won't hand it out")
		case me.top <= role.Position:
			out = append(out, "skua's own role has to be above "+at)
		}
		own := chans[t.channel]
		if own == nil {
			out = append(out, "no channel for the "+name+": a channel in the category needs that in its name")
			continue
		}
		in := "<#" + t.channel.String() + ">"
		if !me.can(s.id, own, posting) {
			out = append(out, "skua can't post in "+in)
		}
		if o, _ := own.PermissionOverwrites().Role(t.role); !o.Allow.Has(discord.PermissionViewChannel) {
			out = append(out, at+" doesn't open "+in)
		}
		for _, ch := range channels {
			if ch == nil {
				continue
			}
			o, ok := ch.PermissionOverwrites().Role(t.role)
			if !ok || o.Allow == 0 && o.Deny == 0 {
				continue
			}
			switch ch.ID() {
			case t.channel, s.category, s.channel:
				if o.Allow&^harmless != 0 {
					out = append(out, at+" can do more than talk in <#"+ch.ID().String()+">")
				}
			default:
				out = append(out, at+" also changes what its team can do in <#"+ch.ID().String()+">")
			}
		}
	}
	return out
}

// survey is guild's roles and channels as they are now.
func (m *Module) survey(ctx context.Context, guild snowflake.ID) ([]discord.Role, []discord.GuildChannel, error) {
	r, _ := m.client()
	if r == nil {
		return nil, nil, errBooting
	}
	roles, err := r.GetRoles(guild, rest.WithCtx(ctx))
	if err != nil {
		return nil, nil, err
	}
	channels, err := r.GetGuildChannels(guild, rest.WithCtx(ctx))
	return roles, channels, err
}

// match is s with its stalls matched to the server as it is now. Once the
// teams are dealt a stall keeps the role and the channel it has, renamed or
// not, and only one that was deleted is looked for again.
func (s server) match(roles []discord.Role, channels []discord.GuildChannel) server {
	role := func(id snowflake.ID) bool {
		return slices.ContainsFunc(roles, func(r discord.Role) bool { return r.ID == id })
	}
	channel := func(id snowflake.ID) bool {
		return slices.ContainsFunc(channels, func(ch discord.GuildChannel) bool { return ch != nil && ch.ID() == id })
	}
	var picked []snowflake.ID
	for _, id := range s.picked {
		if role(id) {
			picked = append(picked, id)
		}
	}
	s.picked = picked
	if !channel(s.calls) {
		s.calls = 0
	}
	now := found(s.category, roles, picked, channels)
	if !s.dealt {
		s.teams = now
		return s
	}
	for i, n := range now {
		if !role(s.teams[i].role) && n.role != 0 && !slices.ContainsFunc(s.teams[:], func(t team) bool { return t.role == n.role }) {
			s.teams[i].role = n.role
		}
		if !channel(s.teams[i].channel) && n.channel != 0 && !slices.ContainsFunc(s.teams[:], func(t team) bool { return t.channel == n.channel }) {
			s.teams[i].channel = n.channel
		}
	}
	return s
}

// keepSettings saves what changed from was to s, with m.setup held.
func (m *Module) keepSettings(ctx context.Context, was, s server) error {
	if was.teams == s.teams && was.category == s.category && was.channel == s.channel && was.calls == s.calls && slices.Equal(was.picked, s.picked) {
		return nil
	}
	for i := range s.teams {
		if s.dealt && was.teams[i].role != s.teams[i].role {
			if err := unwear(ctx, m.db, s.id, i); err != nil {
				return err
			}
		}
	}
	if err := saveServer(ctx, m.db, s); err != nil {
		return err
	}
	if err := saveTeams(ctx, m.db, s); err != nil {
		return err
	}
	m.change(s.id, true, func(now *server) {
		now.category, now.channel, now.calls, now.teams, now.picked = s.category, s.channel, s.calls, s.teams, s.picked
		delete(m.next, s.id) // seen to at the next turn of the clock
		if was.channel != s.channel {
			// Put up afresh in the new one.
			now.ladder = 0
			delete(m.hung, s.id)
		}
	})
	return nil
}

// refresh matches guild's stalls to the server as it is now, keeps what
// that changed and finds its faults. m.setup is held.
func (m *Module) refresh(ctx context.Context, guild snowflake.ID) (server, []string, error) {
	was := m.server(guild)
	roles, channels, err := m.survey(ctx, guild)
	if err != nil {
		return was, nil, err
	}
	r, who := m.client()
	me, err := r.GetMember(guild, who, rest.WithCtx(ctx))
	if err != nil {
		return was, nil, err
	}
	s := was.match(roles, channels)
	if err := m.keepSettings(ctx, was, s); err != nil {
		return was, nil, err
	}
	return s, faults(s, roles, channels, who, me.RoleIDs), nil
}

// look is refresh for a caller that doesn't hold m.setup.
func (m *Module) look(ctx context.Context, guild snowflake.ID) (server, []string, error) {
	m.setup.Lock()
	defer m.setup.Unlock()
	return m.refresh(ctx, guild)
}

// setting is one of the selects on /help.
func (m *Module) setting(ctx context.Context, e *events.ComponentInteractionCreate, what string) error {
	m.setup.Lock()
	defer m.setup.Unlock()
	was := m.server(*e.GuildID())
	s := was
	switch d := e.Data.(type) {
	case discord.ChannelSelectMenuInteractionData:
		var ch snowflake.ID
		if len(d.Values) == 1 {
			ch = d.Values[0]
		}
		switch what {
		case "category":
			s.category = ch
		case "channel":
			if s.dealt && ch == 0 {
				return core.Tell("the leaderboard needs a channel while the fair is running")
			}
			s.channel = ch
		case "calls":
			s.calls = ch
		default:
			return errOld
		}
	case discord.RoleSelectMenuInteractionData:
		if what != "roles" {
			return errOld
		}
		s.picked = d.Values
	default:
		return errOld
	}
	roles, channels, err := m.survey(ctx, s.id)
	if err != nil {
		return err
	}
	s = s.match(roles, channels)
	if err := m.keepSettings(ctx, was, s); err != nil {
		return err
	}
	said := "✓ saved"
	if what == "category" || what == "roles" {
		nr, nc := s.matched()
		said = fmt.Sprintf("✓ matched %d of %d roles and %d of %d channels by name", nr, Stalls, nc, Stalls)
		if s.dealt {
			said = "✓ saved. the teams are already picked, so each team keeps its role and channel unless one was deleted"
		}
	}
	return e.CreateMessage(discord.MessageCreate{Content: said, Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// closed is said to an admin who comes to deal a fair that has ended.
const closed = "the fair is over, so there are no teams left to pick"

// slow is how long a deferred answer has.
const slow = time.Minute

// check is the look before the deal: what's matched, who's waiting and
// what stands in the way, with the button that deals when nothing does.
func (m *Module) check(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	card, err := m.checkCard(ctx, *e.GuildID())
	if err != nil {
		return err
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), card)
}

func (m *Module) checkCard(ctx context.Context, guild snowflake.ID) (discord.ContainerComponent, error) {
	const what = "before picking teams"
	if m.server(guild).over(m.now()) {
		return brand.Card(brand.ColorIdle, Name, "the teams", closed), nil
	}
	s, bad, err := m.look(ctx, guild)
	if err != nil {
		return discord.ContainerComponent{}, err
	}
	if len(bad) > 0 {
		more := ""
		if n := len(bad) - 12; n > 0 {
			more, bad = fmt.Sprintf("\n-# and %d more", n), bad[:12]
		}
		return brand.Card(brand.ColorWarn, Name, what, "! "+strings.Join(bad, "\n! ")+more), nil
	}
	p, err := m.plan(ctx, s)
	if err != nil {
		return discord.ContainerComponent{}, err
	}
	var b strings.Builder
	for i, t := range s.teams {
		fmt.Fprintf(&b, "<@&%s> in <#%s>, %d there already\n", t.role, t.channel, p.standing[i])
	}
	fmt.Fprintf(&b, "**to place** %d\n**per team** about %d\n", len(p.fresh), (p.regulars+Stalls-1)/Stalls)
	if p.doubled > 0 {
		fmt.Fprintf(&b, "-# %d have more than one team's role and will keep one\n", p.doubled)
	}
	if s.calls == 0 {
		b.WriteString("! no announcement channel picked, so only the teams will be told\n")
	}
	if s.dealt {
		b.WriteString("-# the teams are picked. skua checks for new players every ten minutes")
		return brand.Card(brand.ColorOK, Name, "the teams", b.String()), nil
	}
	b.WriteString("-# this gives everyone their team role, posts a welcome in each team channel and puts up the leaderboard. it can't be undone from here")
	return brand.Card(brand.ColorInfo, Name, what, b.String(),
		discord.NewActionRow(discord.NewPrimaryButton("pick the teams", id+":deal"))), nil
}

// startDealing is the press that deals the teams, once.
func (m *Module) startDealing(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	m.setup.Lock()
	defer m.setup.Unlock()
	guild := *e.GuildID()
	say := func(color int, body string) error {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(color, Name, "the teams", body))
	}
	if m.server(guild).over(m.now()) {
		return say(brand.ColorIdle, closed)
	}
	// Looked at again: the button may be an hour old.
	s, bad, err := m.refresh(ctx, guild)
	if err != nil {
		return err
	}
	if len(bad) > 0 {
		return say(brand.ColorWarn, "! "+bad[0]+"\n-# something changed since you looked. check again from /help")
	}
	secret := newSecret()
	first, err := startDeal(ctx, m.db, s.id, secret)
	if err != nil {
		return err
	}
	if !first {
		return say(brand.ColorIdle, "the teams are already picked")
	}
	m.change(s.id, false, func(s *server) { s.dealt, s.secret = true, secret })
	return say(brand.ColorOK, "✓ skua is picking the teams now. it takes a few minutes, and the leaderboard goes up in <#"+s.channel.String()+">")
}

// Report is how this server's fair is set up and how it's going.
func (m *Module) Report(guild snowflake.ID) core.Report {
	s := m.server(guild)
	m.mu.Lock()
	trouble := m.trouble[guild]
	m.mu.Unlock()
	nr, nc := s.matched()
	r := core.Report{Rows: [][2]string{
		{"fair", s.when(m.now())},
		{"roles", fmt.Sprintf("%d of %d", nr, Stalls)},
		{"channels", fmt.Sprintf("%d of %d", nc, Stalls)},
	}, Controls: controls(s)}
	if trouble != "" {
		r.Notes = append(r.Notes, "-# ! "+trouble)
	}
	return r
}

func controls(s server) []discord.ContainerSubComponent {
	pick := func(verb, hint string, at snowflake.ID, types ...discord.ChannelType) discord.ActionRowComponent {
		c := discord.ChannelSelectMenuComponent{CustomID: id + ":" + verb, Placeholder: hint, ChannelTypes: types, MinValues: new(0), MaxValues: 1}
		if at != 0 {
			c.DefaultValues = []discord.SelectMenuDefaultValue{discord.NewSelectMenuDefaultChannel(at)}
		}
		return discord.NewActionRow(c)
	}
	roles := discord.NewRoleSelectMenu(id+":roles", "the nine teams' roles").WithMinValues(0).WithMaxValues(Stalls)
	for _, r := range s.picked {
		roles = roles.AddDefaultValue(r)
	}
	label := "check, then pick the teams"
	if s.dealt {
		label = "look the teams over"
	}
	text := []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews}
	return []discord.ContainerSubComponent{
		discord.NewTextDisplay("### the midwinter fair\n-# the category with the team channels, the nine team roles, the channel for the leaderboard and the channel for announcements"),
		pick("category", "the teams' category", s.category, discord.ChannelTypeGuildCategory),
		discord.NewActionRow(roles),
		pick("channel", "the fair channel: the leaderboard and results", s.channel, text...),
		pick("calls", "the announcement channel", s.calls, text...),
		discord.NewActionRow(discord.NewSecondaryButton(label, id+":check"), discord.NewSecondaryButton("prize codes", id+":codes"), discord.NewSecondaryButton("the windows", id+":winq"), discord.NewSecondaryButton("crown the prank war", id+":"+prankCrowns.verb), discord.NewSecondaryButton("crown the fair", id+":"+winterCrowns.verb)),
	}
}
