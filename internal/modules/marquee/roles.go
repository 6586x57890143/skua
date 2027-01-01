package marquee

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
	rolecheck "github.com/6586x57890143/skua/internal/roles"
)

// controls are marquee's settings on its /help page: the movie channel, the
// movie role, the enjoyer role and the streak it takes.
func (m *Module) controls(guild snowflake.ID, s settings) []discord.ContainerSubComponent {
	channel := discord.ChannelSelectMenuComponent{CustomID: id + ":channel", Placeholder: "the movie channel", ChannelTypes: textChannels, MinValues: new(0), MaxValues: 1}
	if s.channel != 0 {
		channel.DefaultValues = []discord.SelectMenuDefaultValue{discord.NewSelectMenuDefaultChannel(s.channel)}
	}
	role := discord.NewRoleSelectMenu(id+":movierole", "the movie role: pinged for every night").WithMinValues(0)
	if s.movieRole != 0 {
		role = role.AddDefaultValue(s.movieRole)
	}
	enjoyer := discord.NewRoleSelectMenu(id+":enjoyerrole", "the enjoyer role: skua makes one if you don't pick").WithMinValues(0)
	if s.enjoyerRole != 0 {
		enjoyer = enjoyer.AddDefaultValue(s.enjoyerRole)
	}
	var bars []discord.StringSelectMenuOption
	for _, b := range streaks {
		v := strconv.Itoa(b[0]) + "/" + strconv.Itoa(b[1])
		bars = append(bars, discord.StringSelectMenuOption{
			Label:   "enjoyer: " + strconv.Itoa(b[0]) + " of the last " + strconv.Itoa(b[1]) + " nights",
			Value:   v,
			Default: s.need == b[0] && s.of == b[1],
		})
	}
	var leads []discord.StringSelectMenuOption
	for _, r := range reminds {
		leads = append(leads, discord.StringSelectMenuOption{Label: remindLabel(r), Value: strconv.Itoa(r), Default: s.remind == r})
	}
	return []discord.ContainerSubComponent{
		discord.NewActionRow(channel), discord.NewActionRow(role), discord.NewActionRow(enjoyer),
		discord.NewActionRow(discord.NewStringSelectMenu(id+":streak", "how often an enjoyer comes", bars...)),
		discord.NewActionRow(discord.NewStringSelectMenu(id+":remind", "when to remind who's interested", leads...)),
	}
}

// streaks are the bars an admin can set the enjoyer role at: come to need
// of the last of nights.
var streaks = [][2]int{{2, 3}, {3, 5}, {4, 6}, {5, 8}}

// setting is a control on the /help page, for admins.
func (m *Module) setting(ctx context.Context, e *events.ComponentInteractionCreate, what string) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins can change that")
	}
	guild := *e.GuildID()
	s := m.settingsOf(guild)
	text := ""
	switch what {
	case "channel":
		d, ok := e.Data.(discord.ChannelSelectMenuInteractionData)
		if !ok {
			return core.Tell("that control is from an older skua")
		}
		s.channel = 0
		text = "✓ no movie channel: nights can't be scheduled until there is one"
		if len(d.Values) == 1 {
			s.channel = d.Values[0]
			text = "✓ nights go in <#" + s.channel.String() + ">"
		}
	case "enjoyerrole":
		d, ok := e.Data.(discord.RoleSelectMenuInteractionData)
		if !ok {
			return core.Tell("that control is from an older skua")
		}
		s.enjoyerRole = 0
		text = "✓ skua makes the real ass movie enjoyer role the first time someone earns it"
		if len(d.Values) == 1 {
			if d.Values[0] == guild {
				return core.Tell("pick a role of its own, not everyone")
			}
			s.enjoyerRole = d.Values[0]
			text = "✓ whoever comes most gets <@&" + s.enjoyerRole.String() + ">"
		}
	case "streak":
		d, ok := e.Data.(discord.StringSelectMenuInteractionData)
		if !ok || len(d.Values) != 1 {
			return core.Tell("that control is from an older skua")
		}
		need, of, ok := strings.Cut(d.Values[0], "/")
		n, nerr := strconv.Atoi(need)
		o, oerr := strconv.Atoi(of)
		if !ok || nerr != nil || oerr != nil || !slices.Contains(streaks, [2]int{n, o}) {
			return core.Tell("that control is from an older skua")
		}
		s.need, s.of = n, o
		text = "✓ an enjoyer comes to " + need + " of the last " + of + " nights; it's counted again after the next one"
	case "remind":
		d, ok := e.Data.(discord.StringSelectMenuInteractionData)
		if !ok || len(d.Values) != 1 {
			return core.Tell("that control is from an older skua")
		}
		r, err := strconv.Atoi(d.Values[0])
		if err != nil || !slices.Contains(reminds, r) {
			return core.Tell("that control is from an older skua")
		}
		s.remind = r
		text = "✓ skua won't remind anyone; the role pings still go"
		if r > 0 {
			text = "✓ " + remindLabel(r) + " a night, in a dm"
		}
	case "movierole":
		d, ok := e.Data.(discord.RoleSelectMenuInteractionData)
		if !ok {
			return core.Tell("that control is from an older skua")
		}
		s.movieRole = 0
		text = "✓ no movie role: nights ping only their host's role"
		if len(d.Values) == 1 {
			if d.Values[0] == guild {
				return core.Tell("skua never pings everyone; pick a role people choose to take")
			}
			s.movieRole = d.Values[0]
			text = "✓ every night pings <@&" + s.movieRole.String() + ">, and anyone can take it from /movie next"
			if r, ok := d.Resolved.Roles[s.movieRole]; ok && !r.Mentionable {
				text += unmentionable
			}
		}
	}
	if err := saveSettings(ctx, m.db, guild, s); err != nil {
		return err
	}
	m.mu.Lock()
	m.set[guild] = s
	m.mu.Unlock()
	return e.CreateMessage(discord.MessageCreate{
		Components:      []discord.LayoutComponent{brand.Card(brand.ColorOK, "marquee", "", text)},
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		AllowedMentions: core.NoPings(),
	})
}

// roles is the ping picker: a button for each role marquee hands out here.
func (m *Module) roles(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild := *e.GuildID()
	ours := m.ours(guild)
	if len(ours) == 0 {
		return core.Tell("this server has no movie roles yet; an admin picks one on marquee's /help page")
	}
	var mine []snowflake.ID
	if mem := e.Member(); mem != nil {
		mine = mem.RoleIDs
	}
	movie := m.settingsOf(guild).movieRole
	names := m.roleNames(ctx, guild, ours)
	var lines []string
	var buttons []discord.ActionRowSubComponent
	for _, r := range ours {
		what := "a host's nights"
		if r == movie {
			what = "every night"
		}
		has := slices.Contains(mine, r)
		mark := "○"
		if has {
			mark = "●"
		}
		lines = append(lines, mark+" <@&"+r.String()+"> · "+what)
		if len(buttons) < 25 {
			buttons = append(buttons, discord.NewSecondaryButton(names[r], id+":role:"+r.String()))
		}
	}
	extra := make([]discord.ContainerSubComponent, 0, 5)
	for i := 0; i < len(buttons); i += 5 {
		extra = append(extra, discord.NewActionRow(buttons[i:min(i+5, len(buttons))]...))
	}
	card := brand.Card(brand.ColorInfo, "marquee", "ping me for", strings.Join(lines, "\n")+"\n-# ● you have it. a button takes or drops it", extra...)
	return e.CreateMessage(discord.MessageCreate{
		Components:      []discord.LayoutComponent{card},
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		AllowedMentions: core.NoPings(),
	})
}

// roleNames are the roles' names for their buttons, read from Discord at
// the press (skua caches no roles): "movie role" or "a host's role" when
// Discord doesn't answer in time.
func (m *Module) roleNames(ctx context.Context, guild snowflake.ID, ids []snowflake.ID) map[snowflake.ID]string {
	movie := m.settingsOf(guild).movieRole
	out := make(map[snowflake.ID]string, len(ids))
	for _, r := range ids {
		out[r] = "a host's role"
		if r == movie {
			out[r] = "movie role"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	roles, err := m.client().GetRoles(guild, rest.WithCtx(ctx))
	if err != nil {
		m.log.Warn("marquee: reading role names", "err", err)
		return out
	}
	for _, r := range roles {
		if _, ok := out[r.ID]; ok && r.Name != "" {
			out[r.ID] = clip(r.Name, 80)
		}
	}
	return out
}

// unmentionable is the warning for a role whose pings reach nobody unless
// skua may mention every role.
const unmentionable = "\n-# it isn't mentionable, so its pings reach nobody unless skua can mention every role: switch on allow anyone to @mention this role in its settings"

// grab takes or drops one of the server's movie roles for whoever pressed.
func (m *Module) grab(ctx context.Context, e *events.ComponentInteractionCreate, parts []string) error {
	guild, member := *e.GuildID(), e.Member()
	if len(parts) != 3 || member == nil {
		return core.Tell("that button is from an older skua")
	}
	role, err := snowflake.Parse(parts[2])
	if err != nil || !slices.Contains(m.ours(guild), role) {
		return core.Tell("this server doesn't hand out that role from cards any more")
	}
	if err := m.guard.Allow(guild, guard.MemberEdit); err != nil {
		return core.Tell("too many role changes here this hour; try again in a bit")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	r := m.client()
	m.mu.Lock()
	self := m.self
	m.mu.Unlock()
	has := slices.Contains(member.RoleIDs, role)
	// Asked again at the press: the role may have gained permissions since
	// it was picked, and dropping one with channel denials can grant access.
	if has && !rolecheck.CanDrop(rolecheck.WithCtx{R: r, Ctx: ctx}, guild, role) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorWarn, "marquee", "", "that role can't be dropped from here; an admin needs to check its channel restrictions"))
	}
	if !has && !rolecheck.CanGrant(rolecheck.WithCtx{R: r, Ctx: ctx}, guild, self, role) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorWarn, "marquee", "", "skua can't hand out that role: it needs no permissions or channel overrides of its own, and skua needs manage roles above it"))
	}
	opts := []rest.RequestOpt{rest.WithCtx(ctx), rest.WithReason("marquee: the member asked")}
	if has {
		err = r.RemoveMemberRole(guild, member.User.ID, role, opts...)
	} else {
		err = r.AddMemberRole(guild, member.User.ID, role, opts...)
	}
	m.guard.Report(guild, guard.Struggling(err))
	if forbidden(err) {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorWarn, "marquee", "", "skua can't hand out that role right now; an admin needs to give her manage roles above it"))
	}
	if err != nil {
		return err
	}
	text := "✓ you'll be pinged with <@&" + role.String() + ">"
	if has {
		text = "✓ no more pings from <@&" + role.String() + ">"
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "", text))
}

// host is /movie host: an admin makes someone a host, with a role for their
// nights, or stops them being one.
func (m *Module) host(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only this server's admins make hosts")
	}
	guild := *e.GuildID()
	d := e.SlashCommandInteractionData()
	u, ok := d.OptUser("member")
	if !ok {
		return core.Tell("pick a member")
	}
	if u.Bot {
		return core.Tell("a bot can't host a movie night")
	}
	if remove, _ := d.OptBool("remove"); remove {
		if err := dropHost(ctx, m.db, guild, u.ID); err != nil {
			return err
		}
		m.mu.Lock()
		delete(m.hosts[guild], u.ID)
		m.mu.Unlock()
		return reply(e, brand.ColorOK, "✓ <@"+u.ID.String()+"> isn't a host any more. their role stays; delete it in server settings if nobody needs it")
	}
	role := snowflake.ID(0)
	if r, ok := d.OptRole("role"); ok {
		if r.ID == guild || r.Managed {
			return core.Tell("pick a role people choose to take, not everyone or a bot's")
		}
		role = r.ID
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if role == 0 {
		// Made a host again: they keep the role people already took.
		role = m.hostRole(guild, u.ID)
	}
	if role == 0 {
		name := u.Username
		if mem, ok := d.Resolved.Members[u.ID]; ok && mem.Nick != nil && *mem.Nick != "" {
			name = *mem.Nick
		} else if u.GlobalName != nil && *u.GlobalName != "" {
			name = *u.GlobalName
		}
		made, err := m.makeRole(ctx, guild, clip(name, 80)+"'s nights")
		if err != nil {
			return m.answer(ctx, e.ApplicationID(), e.Token(), tellOr(err, "skua couldn't make their role"))
		}
		role = made
	}
	if err := saveHost(ctx, m.db, guild, u.ID, role); err != nil {
		return err
	}
	m.mu.Lock()
	if m.hosts[guild] == nil {
		m.hosts[guild] = map[snowflake.ID]snowflake.ID{}
	}
	m.hosts[guild][u.ID] = role
	m.mu.Unlock()
	text := "✓ <@" + u.ID.String() + "> hosts now. their nights ping <@&" + role.String() + ">, which anyone can take from their cards or /movie next"
	if r, ok := d.OptRole("role"); ok && r.ID == role && !r.Mentionable {
		text += unmentionable
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "", text))
}

// makeRole makes a host's role: no permissions, mentionable, so it does one
// thing, ping the people who took it.
func (m *Module) makeRole(ctx context.Context, guild snowflake.ID, name string) (snowflake.ID, error) {
	if err := m.guard.Allow(guild, guard.RoleWrite); err != nil {
		return 0, core.Tell("skua has changed too many roles here this hour; try again in a bit")
	}
	none := discord.Permissions(0)
	made, err := m.client().CreateRole(guild, discord.RoleCreate{Name: name, Permissions: &none, Mentionable: true},
		rest.WithCtx(ctx), rest.WithReason("marquee: a host's role"))
	m.guard.Report(guild, guard.Struggling(err))
	if forbidden(err) {
		return 0, core.Tell("skua needs manage roles to make a host's role; give her that, or pick a role")
	}
	if err != nil {
		return 0, err
	}
	return made.ID, nil
}

// reply answers at once with one card, for the asker alone.
func reply(e *events.ApplicationCommandInteractionCreate, color int, text string) error {
	return e.CreateMessage(discord.MessageCreate{
		Components:      []discord.LayoutComponent{brand.Card(color, "marquee", "", text)},
		Flags:           discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral,
		AllowedMentions: core.NoPings(),
	})
}
