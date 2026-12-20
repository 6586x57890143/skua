package fair

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// The small games run beside each night's case, every night of the ten:
// the carols, drop-in questions the whole stall answers in the fair
// channel; the crackers, a puzzle two members of a stall can only solve
// together; and the parcel, which takes three. None of them is a race:
// each stays open for its whole time, and what counts is getting it right
// together. They're worth less than the case, so the stall that thinks
// best still wins the night.

const (
	kindCarol   = "carol"
	kindCracker = "cracker"
	kindParcel  = "parcel"
	deedCarol   = "carol"
	deedCracker = "cracker"
	deedTag     = "tag"
	deedParcel  = "parcel"
)

// hasSmall is whether night has the small games.
func hasSmall(night int) bool { return night >= 1 && night <= Nights }

// smallTonight is the night whose small games are open at now, or 0:
// christmas night's too, which has no case.
func (s server) smallTonight(now time.Time) int {
	n := s.night(now)
	if !s.dealt || len(s.secret) == 0 || !hasSmall(n) || !now.Before(s.closesAt(n)) {
		return 0
	}
	return n
}

// smallClock is night's small games' steps: each carol rung and settled,
// and each stall's parcel set on its counter. All of them are settled
// before the night is paid: a carol closes before its night does.
func (m *Module) smallClock(ctx context.Context, s server, night int, now time.Time) {
	for k := range carolsANight {
		at := s.carolAt(night, k)
		if !now.Before(at) && now.Before(at.Add(carolLong)) {
			m.step(ctx, s.id, carolKey(night, k), func() error { return m.ringCarol(ctx, s, night, k) })
		}
		// Settled for as long as the night's pay waits on it.
		if end := at.Add(carolLong); !now.Before(end) && now.Sub(s.paysAt(night)) < resultsFor {
			m.step(ctx, s.id, fmt.Sprintf("carolend:%d:%d", night, k), func() error { return m.carolEnd(ctx, s, night, k) })
		}
	}
	for k := range popupsANight {
		at := s.popupAt(night, k)
		if s.channel != 0 && !now.Before(at) && now.Before(at.Add(popupLong)) {
			m.step(ctx, s.id, popupKey(night, k), func() error { return m.ringPopup(ctx, s, night, k) })
		}
		if end := at.Add(popupLong); !now.Before(end) && now.Sub(s.paysAt(night)) < resultsFor {
			m.step(ctx, s.id, fmt.Sprintf("popupend:%d:%d", night, k), func() error { return m.popupEnd(ctx, s, night, k) })
		}
	}
	// Settled for as long as the night's pay waits on it, after all else
	// that counts in the night's lights: the carols, the pop-ups and the
	// christmas windows. The snow it settles itself.
	if at := s.closesAt(night).Add(predictSettle); !now.Before(at) && now.Sub(s.paysAt(night)) < resultsFor && m.popupsSettled(s.id, night) &&
		m.carolsSettled(s.id, night) && (night != christmas || m.stepDone(s.id, "windowsend")) {
		m.step(ctx, s.id, fmt.Sprintf("predictend:%d", night), func() error { return m.settlePredictions(ctx, s, night) })
	}
}

// carolsSettled is whether night's carols have all been settled, so its
// pay counts their lights.
func (m *Module) carolsSettled(guild snowflake.ID, night int) bool {
	if !hasSmall(night) {
		return true
	}
	for k := range carolsANight {
		if !m.stepDone(guild, fmt.Sprintf("carolend:%d:%d", night, k)) {
			return false
		}
	}
	return true
}

// smallSettled is whether everything of night's small games that pays has
// been settled: the carols, the pop-ups and the predictions.
func (m *Module) smallSettled(guild snowflake.ID, night int) bool {
	if !hasSmall(night) {
		return true
	}
	return m.popupsSettled(guild, night) && m.carolsSettled(guild, night) && m.stepDone(guild, fmt.Sprintf("predictend:%d", night))
}

// popupsSettled is whether night's pop-ups have both been settled.
func (m *Module) popupsSettled(guild snowflake.ID, night int) bool {
	for k := range popupsANight {
		if !m.stepDone(guild, fmt.Sprintf("popupend:%d:%d", night, k)) {
			return false
		}
	}
	return true
}

// The small games' buttons.
func wordButton() discord.ButtonComponent {
	return withEmoji(discord.NewSecondaryButton("guess the word", id+":word"), "fair_window")
}
func tagButton() discord.ButtonComponent {
	return withEmoji(discord.NewSecondaryButton("read a parcel tag", id+":tag"), "fair_parcel")
}
func crackerButton() discord.ButtonComponent {
	return withEmoji(discord.NewSecondaryButton("pull a cracker", id+":cracker"), "fair_cracker")
}
func orderButton() discord.ButtonComponent {
	return withEmoji(discord.NewSecondaryButton("snowball orders", id+":orders"), "fair_snowball")
}
func predictButton() discord.ButtonComponent {
	return withEmoji(discord.NewSecondaryButton("make a prediction", id+":foresee"), "fair_light")
}

// smallRow is the small games on a member's own card.
func smallRow(s server, night int, now time.Time) discord.ActionRowComponent {
	row := discord.NewActionRow(wordButton(), tagButton(), crackerButton())
	if hasSnow(night) {
		row = row.AddComponents(orderButton())
	}
	if now.Before(s.opensAt(night).Add(predictOpen)) {
		row = row.AddComponents(predictButton())
	}
	return row
}

// withEmoji is b with skua's emoji called icon, once they're up.
func withEmoji(b discord.ButtonComponent, icon string) discord.ButtonComponent {
	if e := brand.ComponentEmoji(icon); e != nil {
		b.Emoji = e
	}
	return b
}

// sendID posts one of the small games' cards with its files, on their own
// budget, and says the message.
func (m *Module) sendID(ctx context.Context, guild, channel snowflake.ID, card discord.ContainerComponent, files ...*discord.File) (snowflake.ID, error) {
	return m.sendOn(ctx, guard.FairGame, guild, channel, card, files...)
}

// sendOn posts a card on op's budget and says the message.
func (m *Module) sendOn(ctx context.Context, op guard.Op, guild, channel snowflake.ID, card discord.ContainerComponent, files ...*discord.File) (snowflake.ID, error) {
	r, _ := m.client()
	if r == nil {
		return 0, errors.New("fair: not up yet")
	}
	if err := m.guard.Allow(guild, op); err != nil {
		return 0, err
	}
	msg, err := r.CreateMessage(channel, public(card, files...), rest.WithCtx(ctx))
	m.guard.Done(guild, err)
	if err != nil {
		return 0, err
	}
	return msg.ID, nil
}

// editMessage edits a small game's message, on their budget. One that was
// deleted is let be.
func (m *Module) editMessage(ctx context.Context, guild, channel, msg snowflake.ID, card discord.ContainerComponent, files ...*discord.File) error {
	return m.editOn(ctx, guard.FairGame, guild, channel, msg, edited(card, files...))
}

// editOn is editMessage on op's budget.
func (m *Module) editOn(ctx context.Context, op guard.Op, guild, channel, msg snowflake.ID, u discord.MessageUpdate) error {
	r, _ := m.client()
	if r == nil || channel == 0 || msg == 0 {
		return nil
	}
	if err := m.guard.Allow(guild, op); err != nil {
		return err
	}
	u.AllowedMentions = core.NoPings()
	_, err := r.UpdateMessage(channel, msg, u, rest.WithCtx(ctx))
	m.guard.Done(guild, err)
	if status(err, http.StatusNotFound) {
		return nil
	}
	return err
}

func savePost(ctx context.Context, db DB, guild snowflake.ID, key string, channel, msg snowflake.ID) error {
	_, err := db.Exec(ctx, `insert into fair_post (guild_id, key, channel_id, message_id) values ($1, $2, $3, $4)
		on conflict (guild_id, key) do update set channel_id = excluded.channel_id, message_id = excluded.message_id`,
		int64(guild), key, int64(channel), int64(msg))
	return err
}

func loadPost(ctx context.Context, db DB, guild snowflake.ID, key string) (channel, msg snowflake.ID, err error) {
	var c, g int64
	err = db.QueryRow(ctx, `select channel_id, message_id from fair_post where guild_id = $1 and key = $2`, int64(guild), key).Scan(&c, &g)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	return snowflake.ID(c), snowflake.ID(g), err
}
