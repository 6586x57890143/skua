package fair

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/filter"
)

// The envoys: from the sixth night skua carries three short notes a night
// from each stall to the others' channels, signed with the stall's name or
// not. What a note says goes through the filter skua posts everything
// through, and an admin can always see who wrote one.

const (
	notes    = 3
	noteLong = 300
	deedNote = "note"
)

func hasEnvoys(night int) bool { return night >= powersFrom && (hasCase(night) || night == finale) }

// Screen is the slice of filter.Filter the envoys read notes with.
type Screen interface {
	Check(text string) filter.Verdict
}

// envoyNight is tonight, when the envoys run, for whoever pressed.
func (m *Module) envoyNight(ctx context.Context, guild, user snowflake.ID) (server, int, int, error) {
	if s := m.server(guild); s.lockOpen(m.now()) {
		s, at, err := m.lockMember(ctx, guild, user)
		return s, finale, at, err
	}
	s, night, at, err := m.member(ctx, guild, user)
	if err == nil && !hasEnvoys(night) {
		err = core.Tell(fmt.Sprintf("the envoys start on the sixth night, <t:%d:R>", s.opensAt(powersFrom).Unix()))
	}
	return s, night, at, err
}

// openNotes is the send a note button: who to, and signed or not.
func (m *Module) openNotes(ctx context.Context, e *events.ComponentInteractionCreate) error {
	s, night, at, err := m.envoyNight(ctx, *e.GuildID(), e.User().ID)
	if err != nil {
		return err
	}
	sent, err := notesSent(ctx, m.db, s.id, night, at)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("skua's envoy carries a note to another stall's channel, signed with your stall's name or not. it can't say who wrote it, but admins can\n-# %s left for your stall tonight", plural(max(notes-sent, 0), "note", "notes"))
	if sent >= notes {
		return e.CreateMessage(private(brand.Card(brand.ColorIdle, Name, "the envoy", body)))
	}
	var opts []discord.StringSelectMenuOption
	for i, st := range stalls {
		if i != at {
			opts = append(opts, discord.NewStringSelectMenuOption("to the "+st.name+", signed", strconv.Itoa(i)+".s"))
		}
	}
	for i, st := range stalls {
		if i != at {
			opts = append(opts, discord.NewStringSelectMenuOption("to the "+st.name+", unsigned", strconv.Itoa(i)+".u"))
		}
	}
	row := discord.NewActionRow(discord.NewStringSelectMenu(fmt.Sprintf("%s:noteto:%d", id, night), "who it's for", opts...))
	return e.CreateMessage(private(brand.Card(brand.ColorNotice, Name, "the envoy", body, row)))
}

// noteTo is the choice of who for: the form to write it in.
func (m *Module) noteTo(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	vals := e.StringSelectMenuInteractionData().Values
	if len(args) != 1 || len(vals) != 1 {
		return errOld
	}
	night, err := strconv.Atoi(args[0])
	to, sign, ok := parseTo(vals[0])
	if err != nil || !ok {
		return errOld
	}
	if _, _, _, err := m.envoyNight(ctx, *e.GuildID(), e.User().ID); err != nil {
		return err
	}
	how := "signed"
	if !sign {
		how = "unsigned"
	}
	return e.Modal(discord.ModalCreate{
		CustomID: fmt.Sprintf("%s:note:%d:%s", id, night, vals[0]),
		Title:    "a note to the " + stalls[to].name,
		Components: []discord.LayoutComponent{discord.NewLabel("your note, "+how, discord.TextInputComponent{
			CustomID: "note", Style: discord.TextInputStyleParagraph, Required: true, MaxLength: noteLong,
		})},
	})
}

// parseTo is a note's "<stall>.<s|u>".
func parseTo(v string) (to int, signed, ok bool) {
	n, how, found := strings.Cut(v, ".")
	to, err := strconv.Atoi(n)
	if !found || err != nil || to < 0 || to >= Stalls || how != "s" && how != "u" {
		return 0, false, false
	}
	return to, how == "s", true
}

// sendNote is the note's form: screened, counted and carried.
func (m *Module) sendNote(ctx context.Context, e *events.ModalSubmitInteractionCreate, args []string) error {
	if len(args) != 2 {
		return errOld
	}
	night, err := strconv.Atoi(args[0])
	to, sign, ok := parseTo(args[1])
	if err != nil || !ok {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, now, at, err := m.envoyNight(ctx, guild, user)
	switch {
	case err != nil:
		return err
	case now != night:
		return core.Tell("that night is over")
	case to == at:
		return errOld
	case s.teams[to].channel == 0:
		return core.Tell("the " + stalls[to].name + " have no channel for her to carry it to")
	}
	text := strings.TrimSpace(e.Data.Text("note"))
	if text == "" || len([]rune(text)) > noteLong {
		return core.Tell(fmt.Sprintf("a note is up to %d characters", noteLong))
	}
	v := m.Screen.Check(text)
	if v.Block != "" {
		return core.Tell("she won't carry that")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slow)
	defer cancel()
	m.signing.Lock()
	nid, err := addNote(ctx, m.db, guild, night, at, user, to, sign)
	m.signing.Unlock()
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Tell("your stall has sent its three notes tonight")
	}
	if err != nil {
		return err
	}
	if err := addDeed(ctx, m.db, guild, night, at, user, deedNote, 0); err != nil {
		return err
	}
	m.hand(ctx, guild, night, at, user)
	title := "an unsigned note"
	if sign {
		title = "a note from the " + stalls[at].name
	}
	row := discord.NewActionRow(discord.NewSecondaryButton("who wrote it (admins)", fmt.Sprintf("%s:wrote:%d", id, nid)))
	said := brand.Card(brand.ColorOK, Name, "the envoy", "✓ she carried it to the "+stalls[to].name)
	if err := m.send(ctx, guild, s.teams[to].channel, brand.Card(brand.ColorNotice, Name, title, v.Text+"\n-# carried by skua's envoy", row)); err != nil {
		m.log.Warn("fair: carrying a note", "guild", guild, "err", err)
		said = brand.Card(brand.ColorWarn, Name, "the envoy", "! she couldn't carry it to the "+stalls[to].name+". it still counts as one of tonight's three")
	}
	return m.answer(ctx, e.ApplicationID(), e.Token(), said)
}

// wrote is a note's who wrote it button, for admins alone.
func (m *Module) wrote(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only admins see who wrote a note")
	}
	if len(args) != 1 {
		return errOld
	}
	nid, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return errOld
	}
	var user int64
	var stall int
	err = m.db.QueryRow(ctx, `select user_id, stall from fair_note where id = $1 and guild_id = $2`, nid, int64(*e.GuildID())).Scan(&user, &stall)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Tell("she doesn't know that note any more")
	}
	if err != nil {
		return err
	}
	return e.CreateMessage(discord.MessageCreate{Content: fmt.Sprintf("<@%d> wrote it, for the %s", user, stalls[stall].name), Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
}

// addNote writes a note while the stall has one left tonight: no rows when
// it hasn't.
func addNote(ctx context.Context, db DB, guild snowflake.ID, night, stall int, user snowflake.ID, to int, signed bool) (int64, error) {
	var nid int64
	err := db.QueryRow(ctx, `insert into fair_note (guild_id, night, stall, user_id, to_stall, signed)
		select $1::bigint, $2::smallint, $3::smallint, $4::bigint, $5::smallint, $6::boolean
		where (select count(*) from fair_note where guild_id = $1 and night = $2 and stall = $3) < $7
		returning id`, int64(guild), night, stall, int64(user), to, signed, notes).Scan(&nid)
	return nid, err
}

func notesSent(ctx context.Context, db DB, guild snowflake.ID, night, stall int) (int, error) {
	var n int
	err := db.QueryRow(ctx, `select count(*) from fair_note where guild_id = $1 and night = $2 and stall = $3`, int64(guild), night, stall).Scan(&n)
	return n, err
}
