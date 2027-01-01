package pp

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/pixel"
)

// /pp is one reply, the status screen, and everything else is a button on
// it, the way an old rpg's menu opens from one key.

var (
	errNotServer = core.Tell("/pp works in a server, where the points are")
	errNotAClass = core.Tell("that isn't one of the classes; open /pp and pick again")
	errBeta      = core.Tell("/pp is in closed beta here for now: admins and the beta testers only")
	errNotAdmin  = core.Tell("only this server's admins change how /pp runs here")
)

// screenFile is a screen's file on its message: a moving screen is a WebP,
// a still one a JPEG.
func screenFile(pic []byte) string {
	if bytes.HasPrefix(pic, []byte("RIFF")) {
		return "pp.webp"
	}
	return "pp.jpg"
}

// screenItem is pic in a message's gallery, described for a reader that
// can't see it, and screenAttachment the file it names: the two always
// agree on the file.
func screenItem(pic []byte, desc string) discord.MediaGalleryItem {
	return discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + screenFile(pic)}, Description: desc}
}

func screenAttachment(pic []byte, alt string) *discord.File {
	return discord.NewFile(screenFile(pic), alt, bytes.NewReader(pic))
}

func (m *Module) Commands() []core.Command {
	return []core.Command{{
		Create: discord.SlashCommandCreate{Name: "pp", Description: "your pot points, your level and how your day is going"},
		Tier:   core.Public,
		Run: func(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
			guild := e.GuildID()
			if guild == nil {
				return errNotServer
			}
			if !m.plays(e) {
				msg, err := m.closedMessage(*guild, e.User().ID)
				if err != nil {
					return err
				}
				return e.CreateMessage(msg)
			}
			m.enlist(*guild, e.Member())
			m.opened(*guild, e.User().ID)
			if sheet, due := m.morning(*guild, e.User().ID); due {
				// The sheet moves, so it's answered at once and drawn after,
				// unless there's no REST to edit it in through.
				if e.Client().Rest == nil {
					msg, err := morningMessage(sheet)
					if err != nil {
						return err
					}
					return e.CreateMessage(msg.WithEphemeral(true))
				}
				if err := e.DeferCreateMessage(true); err != nil {
					return err
				}
				m.later(ctx, func(ctx context.Context) {
					msg, err := morningMessage(sheet)
					m.answerLater(ctx, *guild, e, e.Client(), msg, err, "the morning sheet", "the presses jammed; run /pp again")
				})
				return nil
			}
			msg, err := m.status(*guild, e.Member(), true)
			if err != nil {
				return err
			}
			return e.CreateMessage(m.withMenu(*guild, e.User().ID, m.Admin != nil && m.Admin(e), msg, "pp:status").WithEphemeral(true))
		},
	}}
}

func (m *Module) Components() []core.Component {
	return []core.Component{{ID: "pp", Run: m.press}}
}

// opened counts user's first /pp of the day.
func (m *Module) opened(guild, user snowflake.ID) {
	today := DayOf(m.now())
	s := m.st.server(guild)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opened(user, m.st.member(s, guild, user, today).classSeason != -1, today)
}

// press is a button or select on a /pp reply: class opens the picker, pick
// takes a class, show posts the screen for the channel, and every other
// screen opens through answer with the menu under it.
func (m *Module) press(ctx context.Context, e *events.ComponentInteractionCreate) error {
	guild := e.GuildID()
	if guild == nil {
		return errNotServer
	}
	// Anything but a buy or its confirm voids a confirm still open.
	if id := e.Data.CustomID(); !buys(id) && !strings.HasSuffix(id, sure) {
		m.forget(*guild, e.User().ID)
	}
	switch id := e.Data.CustomID(); {
	case id == "pp:beta":
		return m.setBeta(ctx, *guild, e)
	case id == "pp:log":
		return m.setLog(ctx, *guild, e)
	case id == "pp:selfies":
		return m.setSelfies(ctx, *guild, e)
	case id == "pp:house", id == "pp:tidenews":
		return m.setHouse(ctx, *guild, e)
	case id == "pp:anchor", id == "pp:heralds", id == "pp:slots":
		return m.setLivery(ctx, *guild, e)
	case id == "pp:liveries":
		return m.liveryPanel(*guild, e)
	case id == "pp:arm":
		return m.armLaunch(ctx, *guild, e)
	case id == "pp:opengate":
		return m.openGate(ctx, *guild, e)
	case id == "pp:openyard":
		return m.openYard(ctx, *guild, e)
	case id == "pp:keys":
		return m.openKeys(e)
	case id == "pp:letters":
		return m.openLetters(e)
	case id == "pp:vouched":
		return m.joinOnWord(ctx, *guild, e)
	case id == "pp:redeem":
		if m.Grant == nil {
			return errBeta
		}
		return e.Modal(redeemModal())
	case id == "pp:grant":
		if m.Admin == nil || !m.Admin(e) {
			return errNotAdmin
		}
		return e.Modal(grantModal())
	case strings.HasPrefix(id, "pp:herald:"):
		return m.herald(ctx, *guild, e)
	case strings.HasPrefix(id, "pp:approve:"), strings.HasPrefix(id, "pp:refuse:"):
		return m.settle(ctx, *guild, e, strings.HasPrefix(id, "pp:approve:"))
	}
	if !m.plays(e) {
		return errBeta
	}
	m.opened(*guild, e.User().ID)
	id := e.Data.CustomID()
	if launchOnly(id) && !m.seesNew(e, *guild) {
		return errNotYet
	}
	switch {
	case strings.HasPrefix(id, "pp:reroll:"):
		return m.rerollPicked(*guild, e)
	case id == "pp:post":
		return m.postPact(*guild, e)
	case strings.HasPrefix(id, "pp:sign:"), id == "pp:signpick":
		return m.signPact(*guild, e)
	case id == "pp:rally":
		return m.rally(*guild, e)
	case id == "pp:withdraw":
		return m.withdrawPact(*guild, e)
	case id == "pp:gate", strings.HasPrefix(id, "pp:gate:"), id == "pp:fwhere", strings.HasPrefix(id, "pp:fout:"),
		strings.HasPrefix(id, "pp:fread:"), strings.HasPrefix(id, "pp:book:"), id == "pp:peat":
		return m.gate(*guild, e)
	case id == "pp:fshare":
		return m.shareForay(*guild, e)
	case id == "pp:famber":
		return m.gateCandle(ctx, *guild, e)
	case id == "pp:table", id == "pp:rail":
		return m.openTable(ctx, *guild, e)
	case strings.HasPrefix(id, "pp:sit:"):
		return m.sitAt(*guild, e)
	case id == "pp:start", strings.HasPrefix(id, "pp:start:"):
		return m.startPact(*guild, e)
	case buys(id):
		return m.confirm(*guild, e)
	case strings.HasSuffix(id, sure) && !m.spend(*guild, e):
		return errStale
	}
	id = pressed(e)
	if current, ok := strings.CutPrefix(id, "pp:view:"); ok {
		m.toggleView(*guild, e.User().ID)
		id = "pp:status"
		if redrawn(current) {
			id = current
		}
	}
	var msg discord.MessageCreate
	var err error
	switch {
	case strings.HasPrefix(id, "pp:lore:"):
		// The custom ID comes from the client, so it may name no class.
		i, page, ok := parseLore(id)
		if !ok {
			return errNotAClass
		}
		id = "pp:class"
		msg, err = m.lore(*guild, e.User().ID, i, page)
	case strings.HasPrefix(id, "pp:pick:"):
		if err := m.pick(*guild, e.User().ID, strings.TrimPrefix(id, "pp:pick:")); err != nil {
			return err
		}
		id = "pp:status"
		msg, err = m.status(*guild, e.Member(), true)
	case id == "pp:status":
		msg, err = m.status(*guild, e.Member(), true)
	case id == "pp:crown", strings.HasPrefix(id, "pp:crown:"):
		if err := m.wearCrown(ctx, *guild, e.User().ID, strings.TrimPrefix(strings.TrimPrefix(id, "pp:crown"), ":")); err != nil {
			return err
		}
		id = "pp:status"
		msg, err = m.status(*guild, e.Member(), true)
	case id == "pp:class":
		msg, err = m.lore(*guild, e.User().ID, -1, 0)
	case id == "pp:show":
		msg, err := m.status(*guild, e.Member(), false)
		if err != nil {
			return err
		}
		return e.CreateMessage(msg)
	case id == "pp:board", strings.HasPrefix(id, "pp:board:"):
		return m.answerSlow(*guild, e, "pp:board", func() (discord.MessageCreate, error) { return m.boardMessage(*guild, e.User().ID, id) })
	case id == "pp:treasury", strings.HasPrefix(id, "pp:treasury:"):
		if m.Admin == nil || !m.Admin(e) {
			return errNotAdmin
		}
		msg, err = m.sheetMessage(ctx, *guild, parseSheet(id))
		id = "pp:treasury"
	case id == "pp:quests":
		msg, err = m.questsMessage(*guild, e.Member())
	case id == "pp:notices", id == "pp:company":
		id = "pp:notices"
		msg, err = m.noticesMessage(*guild, e.Member())
	case id == "pp:buffs":
		msg, err = m.buffsMessage(*guild, e.Member())
	case id == "pp:shop", id == "pp:climb", id == "pp:look", id == "pp:back", id == "pp:ladder":
		return m.shop(ctx, *guild, e)
	case strings.HasPrefix(id, "pp:yard"), id == "pp:dye", strings.HasPrefix(id, "pp:lease:"), strings.HasPrefix(id, "pp:own"):
		return m.yard(ctx, *guild, e)
	case id == "pp:ledger":
		msg, err = m.journal(ctx, *guild, e.Member())
	case id == "pp:tide":
		return m.answerSlow(*guild, e, id, func() (discord.MessageCreate, error) { return m.tideMessage(*guild, e.User().ID) })
	case id == "pp:seal":
		if err := m.breakSeal(ctx, *guild, e.User().ID); err != nil {
			return err
		}
		id = "pp:letter"
		msg, err = m.letterMessage(*guild, e.User().ID)
	case id == "pp:letter":
		msg, err = m.letterMessage(*guild, e.User().ID)
	default:
		return errNotAClass
	}
	if err != nil {
		return err
	}
	return m.answer(*guild, e, msg, id)
}

// answer shows msg, the screen current, with the menu under it: in place of
// the screen pressed on while the chat hasn't moved past it, or as a new
// one at the bottom once it has, so the menu is always at hand.
// answerSlow is answer for a screen that moves: drawing one takes longer
// on skua's host than a press waits, so the press is answered at once and
// the screen edited in once it's drawn, as is a refusal. With no REST to
// edit through it's drawn in place.
func (m *Module) answerSlow(guild snowflake.ID, e *events.ComponentInteractionCreate, current string, build func() (discord.MessageCreate, error)) error {
	if e.Client().Rest == nil {
		msg, err := build()
		if err != nil {
			return err
		}
		return m.answer(guild, e, msg, current)
	}
	var err error
	if moved(e) {
		err = e.DeferCreateMessage(true)
	} else {
		err = e.DeferUpdateMessage()
	}
	if err != nil {
		return err
	}
	admin := m.Admin != nil && m.Admin(e)
	m.later(context.Background(), func(ctx context.Context) {
		msg, err := build()
		if err == nil {
			msg = m.withMenu(guild, e.User().ID, admin, msg, current)
		}
		m.answerLater(ctx, guild, e, e.Client(), msg, err, "a screen", "that screen couldn't be drawn just now; try again")
	})
	return nil
}

func (m *Module) answer(guild snowflake.ID, e *events.ComponentInteractionCreate, msg discord.MessageCreate, current string) error {
	msg = m.withMenu(guild, e.User().ID, m.Admin != nil && m.Admin(e), msg, current)
	if moved(e) {
		return e.CreateMessage(msg.WithEphemeral(true))
	}
	return e.UpdateMessage(core.Edit(discord.NewMessageUpdateV2(msg.Components...), msg.Files...))
}

// moved is whether the channel has had a message since the one pressed on.
// Ephemeral replies don't count, so a member paging through /pp in a quiet
// channel keeps one message.
func moved(e *events.ComponentInteractionCreate) bool {
	ch := e.Channel().MessageChannel
	if ch == nil {
		return false
	}
	last := ch.LastMessageID()
	return last != nil && *last > e.Message.ID
}

// withMenu is msg with the menu added to its card, once user has picked a
// class; before that the title and the picker are all there is.
func (m *Module) withMenu(guild, user snowflake.ID, admin bool, msg discord.MessageCreate, current string) discord.MessageCreate {
	s := m.st.server(guild)
	s.mu.Lock()
	mem := m.st.member(s, guild, user, DayOf(m.now()))
	class, picked := mem.class, mem.classSeason != -1
	tide := admin || s.released(DayOf(m.now()))
	gate := admin || s.gateOpen
	l := s.letters[user]
	held, sealed := l != nil, l != nil && !l.opened
	compact := mem.compact
	s.mu.Unlock()
	if !picked || len(msg.Components) == 0 {
		return msg
	}
	card, ok := msg.Components[0].(discord.ContainerComponent)
	if !ok {
		return msg
	}
	card.Components = append(card.Components, menuRows(class, admin, current, tide, held, sealed, compact, gate)...)
	msg.Components = append([]discord.LayoutComponent{card}, msg.Components[1:]...)
	return msg
}

// cost is what changing class costs mem today and the first day they may:
// nothing for the season's first pick or for changing it within ClassGrace
// days, then ClassFee pot days, each paid change starting a wait of
// ClassWait days. s.mu held.
func (m *Module) cost(mem *member, season, today int64) (cost, from int64) {
	b := m.st.bal()
	switch {
	case mem.classSeason != season:
		return 0, today
	case mem.classChanges == 0 && today < mem.classDay+b.ClassGrace:
		return 0, today
	case mem.classChanges > 0:
		from = max(today, mem.classDay+b.ClassWait)
	default:
		from = today
	}
	return b.ClassFee * m.st.pot(), from
}

// pick makes user a key: the season's first pick free, every change after
// it paid for from their purse.
func (m *Module) pick(guild, user snowflake.ID, key string) error {
	if ClassOf(key).Key != key {
		return errNotAClass
	}
	today := DayOf(m.now())
	season, _ := m.st.bal().Season(today)
	s := m.st.server(guild)
	s.mu.Lock()
	defer s.mu.Unlock()
	mem := m.st.member(s, guild, user, today)
	// Their class already, unless it's the wanderer they start as and
	// haven't picked yet: that first pick still counts.
	if mem.class == key && mem.classSeason != -1 {
		return nil
	}
	cost, from := m.cost(mem, season, today)
	first := mem.classSeason == -1
	if from > today {
		return core.Tell(fmt.Sprintf("you changed class lately; you can change again <t:%d:R>, or free when a new season starts", dayStart(from).Unix()))
	}
	if cost > mem.purse {
		return core.Tell(fmt.Sprintf("changing class now costs %s pp and you have %s; it's free again when a new season starts",
			grouped(cost/unit), grouped(mem.purse/unit)))
	}
	switch {
	case mem.classSeason != season:
		mem.classSeason, mem.classChanges, mem.classDay = season, 0, today
		s.count(today, statPick, 0, bit(first))
	case cost > 0:
		mem.purse -= cost
		mem.classChanges++
		mem.classDay = today
		m.st.burn(s, user, today, reasonClass, cost, nil)
		s.count(today, statPick, 1, 0)
	}
	mem.class, mem.dirty = key, true
	return nil
}

// lore is user's class browser at class i and page, or at their own class
// for i -1: the wanderer's until they've picked one.
func (m *Module) lore(guild, user snowflake.ID, i, page int) (discord.MessageCreate, error) {
	today := DayOf(m.now())
	season, _ := m.st.bal().Season(today)
	s := m.st.server(guild)
	s.mu.Lock()
	mem := m.st.member(s, guild, user, today)
	cost, from := m.cost(mem, season, today)
	purse := mem.purse
	mine := ""
	if mem.classSeason != -1 {
		mine = mem.class
	}
	know := learned(mem.signs)
	s.mu.Unlock()
	if i < 0 {
		i = classIndex(mine)
	}
	return loreMessage(i, page, mine, cost, purse, from-today, know)
}

// status is who's screen as a message: the card, the picture and, on their
// own copy, the buttons. It counts as a sign of life and refreshes what
// they wear.
func (m *Module) status(guild snowflake.ID, who *discord.ResolvedMember, buttons bool) (discord.MessageCreate, error) {
	now := m.now()
	today := DayOf(now)
	s := m.st.server(guild)
	s.mu.Lock()
	mem := m.st.member(s, guild, who.User.ID, today)
	mem.life = now
	seen(mem, &who.Member, who.User, guild)
	sh := m.sheet(s, mem, guild, who.User.ID, today)
	picked, quests := mem.classSeason != -1, held(mem.quests) > 0 && s.released(today)
	gate, tide := s.gateOpen, s.released(today)
	s.mu.Unlock()
	if !picked {
		return titleMessage(buttons, quests, gate, tide, strings.TrimPrefix(m.bellLine(guild), "\n"))
	}

	sh.Name = who.EffectiveName()
	if pixel.Plain(sh.Name) == "" {
		sh.Name = who.User.Username
	}
	pic, err := StatusScreen(sh)
	if err != nil {
		return discord.MessageCreate{}, err
	}
	alt := fmt.Sprintf("%s, %s, level %d, %s pp to spend", pixel.Plain(sh.Name), sh.Class.Name(), sh.Level, grouped(sh.Purse/unit))
	if sh.FirstRoll > 0 && wornRoll(sh.Season, sh.Week) {
		alt += fmt.Sprintf(", %s on the first roll", ordinal(sh.FirstRoll))
	}
	if sh.SeasonRoll > 0 && wornSeasonRoll(sh.Season, sh.Week) {
		alt += fmt.Sprintf(", %s on season %d's roll", ordinal(sh.SeasonRoll), sh.Season-1)
	}
	parts := []discord.ContainerSubComponent{discord.NewMediaGallery(screenItem(pic, alt))}
	if b := m.crownButtons(guild, who.User.ID, today); buttons && b != nil {
		parts = append(parts, b)
	}
	return discord.MessageCreate{
		Components:      []discord.LayoutComponent{brand.Card(brand.ColorNotice, "pp", "status", turnsOver(today)+m.bellLine(guild)+featLines(m.feats.of(guild, who.User.ID)), parts...)},
		Files:           []*discord.File{screenAttachment(pic, alt)},
		Flags:           discord.MessageFlagIsComponentsV2,
		AllowedMentions: core.NoPings(),
	}, nil
}

// turnsOver is when the day after today starts, in the reader's own time:
// Discord shows a timestamp in each member's timezone.
func turnsOver(today int64) string {
	at := dayStart(today + 1).Unix()
	return fmt.Sprintf("-# the pot turns over <t:%d:t>, <t:%d:R>", at, at)
}

// menuRows are the menu under every /pp screen, as UX.md has them: first
// the screens it opens, then what the member does from it, every one
// wearing the icon of what it opens. The screen open now, current, is
// greyed out; on the status screen share takes the place of status.
// Compact, the buttons are their icons alone, as narrow as each other, so
// a phone keeps four to a row where names would wrap; the last button
// turns names on and off.
func menuRows(class string, admin bool, current string, tide, letter, sealed, compact, gate bool) []discord.ContainerSubComponent {
	named := func(label, icon string) discord.ButtonComponent {
		b := withIcon(discord.NewSecondaryButton(label, ""), icon)
		if compact && b.Emoji != nil {
			b.Label = ""
		}
		return b
	}
	btn := func(label, id, icon string) discord.ActionRowSubComponent {
		b := named(label, icon)
		b.CustomID = id
		if id == current {
			b = b.AsDisabled()
		}
		return b
	}
	home := btn("status", "pp:status", "lantern")
	if current == "pp:status" {
		home = btn("share", "pp:show", "bell")
	}
	rows := []discord.ContainerSubComponent{
		discord.NewActionRow(btn("quests", "pp:quests", "compass"), btn("notices", "pp:notices", "envelope"),
			btn("board", "pp:board", "laurel"), btn("shop", "pp:shop", "scales")),
		discord.NewActionRow(home, btn("lore", "pp:class", classIcons[class]), btn("buffs", "pp:buffs", "hearth"), btn("journal", "pp:ledger", "quill")),
	}
	var last []discord.ActionRowSubComponent
	if gate {
		last = append(last, btn("the gate", "pp:gate", "gate"))
	}
	if tide {
		last = append(last, btn("slack tide", "pp:tide", "bones"))
	}
	if letter {
		b := named("sealed letter", "envelope")
		b.CustomID = "pp:letter"
		if sealed {
			b = b.WithStyle(discord.ButtonStylePrimary)
		}
		if current == "pp:letter" {
			b = b.AsDisabled()
		}
		last = append(last, b)
	}
	if admin {
		last = append(last, btn("treasury", "pp:treasury", "pot"))
	}
	view := discord.NewSecondaryButton("icons only", viewID(current))
	if compact {
		view.Label = "Aa"
	}
	last = append(last, view)
	// Four to a row, so the places and the switches never wrap.
	for len(last) > 0 {
		n := min(len(last), 4)
		rows = append(rows, discord.NewActionRow(last[:n]...))
		last = last[n:]
	}
	return rows
}

// viewID is the press that turns the menu's names on or off and shows
// current again in the new view.
func viewID(current string) string { return "pp:view:" + current }

// redrawn is whether a press on a menu's view switch can show current
// again by its ID alone; the shop, the yard and the rest that need more
// go back to the status screen.
func redrawn(current string) bool {
	switch current {
	case "pp:status", "pp:class", "pp:board", "pp:treasury", "pp:quests", "pp:notices", "pp:buffs", "pp:ledger", "pp:tide", "pp:letter":
		return true
	}
	return false
}

// withIcon is b wearing the pp_<icon> emoji, once the emoji have synced.
func withIcon(b discord.ButtonComponent, icon string) discord.ButtonComponent {
	if e := brand.ComponentEmoji("pp_" + icon); e != nil {
		return b.WithEmoji(*e)
	}
	return b
}

// titleMessage is the title screen as a message, for a member who hasn't
// picked a class: their own copy carries the button to pick one and, when
// they hold quests, the one to their quests, so a newcomer's first is a
// press away. The gate and the slack tide are open to a bird with no class
// (it walks as the wanderer it starts as), so they're a press away too.
func titleMessage(buttons, quests, gate, tide bool, note string) (discord.MessageCreate, error) {
	pic, err := TitleScreen()
	if err != nil {
		return discord.MessageCreate{}, err
	}
	const alt = "melting pot, a pot point journey: every class's bird in a row, and pick a class"
	extra := []discord.ContainerSubComponent{discord.NewMediaGallery(discord.MediaGalleryItem{
		Media: discord.UnfurledMediaItem{URL: "attachment://" + screenFile(pic)}, Description: alt,
	})}
	if buttons {
		row := []discord.ActionRowSubComponent{withIcon(discord.NewPrimaryButton("pick a class", "pp:class"), "lantern")}
		if quests {
			row = append(row, withIcon(discord.NewSecondaryButton("your quests", "pp:quests"), "compass"))
		}
		if gate {
			row = append(row, withIcon(discord.NewSecondaryButton("the gate", "pp:gate"), "gate"))
		}
		if tide {
			row = append(row, withIcon(discord.NewSecondaryButton("slack tide", "pp:tide"), "bones"))
		}
		extra = append(extra, discord.NewActionRow(row...))
	}
	return discord.MessageCreate{
		Components:      []discord.LayoutComponent{brand.Card(brand.ColorNotice, "pp", "melting pot", note, extra...)},
		Files:           []*discord.File{screenAttachment(pic, alt)},
		Flags:           discord.MessageFlagIsComponentsV2,
		AllowedMentions: core.NoPings(),
	}, nil
}

// sheet is mem's status screen. s.mu held.
func (m *Module) sheet(s *server, mem *member, guild, user snowflake.ID, today int64) Sheet {
	b := m.st.bal()
	l, into, need := b.Level(mem.total)
	vigor, phase := b.Vigor(mem.day, m.st.pools(guild, user, today))
	season, week := b.Season(today)
	sh := Sheet{
		Portrait: Portrait(ClassOf(mem.class)), Rung: mem.rung,
		Class: ClassOf(mem.class), Level: l, Into: into, Need: need, Total: mem.total, Purse: mem.purse,
		Vigor: vigor, Phase: phase, Season: season, Week: week, Held: held(mem.quests),
		Laurels: int(mem.laurels), FirstRoll: int(mem.firstRoll), SeasonRoll: int(mem.seasonRoll),
	}
	for _, w := range []struct {
		on   bool
		name string
	}{{mem.wear.Crest, "crest"}, {mem.wear.Banner, "banner"}, {mem.wear.Plume, "plume"}} {
		if w.on {
			sh.Buffs = append(sh.Buffs, Buff{Icon: w.name, Label: w.name})
		}
	}
	_, ever := m.st.vouched(s, user, today)
	sh.Key, _ = keyOf(ever)
	sh.Vouched, sh.Surety = int(ever), mem.wear.Guests > 0
	sh.Crown = crowned(m.feats.of(guild, user))
	if tier := s.hearth(); tier > 0 {
		sh.Buffs = append(sh.Buffs, Buff{Icon: "hearth", Label: hearthWord(tier)})
	}
	// The place on the board the screen's tab names: the season's race,
	// or before the first season the levels board, ranked by everything
	// earned as the board button shows it.
	switch {
	case season > 0 && mem.seasonPP > 0:
		sh.Place = 1
		for _, o := range s.members {
			if o.season == season && o.seasonPP > mem.seasonPP {
				sh.Place++
			}
		}
	case season <= 0 && mem.total > 0:
		sh.Place = 1
		for _, o := range s.members {
			if o.total > mem.total {
				sh.Place++
			}
		}
	}
	return sh
}

// toggleView turns user's menu between icons with names and icons only.
func (m *Module) toggleView(guild, user snowflake.ID) {
	s := m.st.server(guild)
	s.mu.Lock()
	mem := m.st.member(s, guild, user, DayOf(m.now()))
	mem.compact, mem.dirty = !mem.compact, true
	s.mu.Unlock()
}
