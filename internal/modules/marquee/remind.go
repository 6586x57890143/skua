package marquee

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

const (
	// mostReminded is how many interested members one night reminds: a dm
	// each, and closed dms count against Discord's invalid request limit.
	mostReminded = 100
	// lateReminder is how close to the start a reminder still goes: any
	// later and the start ping says it.
	lateReminder = 5 * time.Minute
)

// reminds are the leads an admin can pick, in minutes; 0 is never.
var reminds = []int{0, 15, 30, 60, 120, 1440}

// remindLabel is a lead as the control says it.
func remindLabel(min int) string {
	switch {
	case min == 0:
		return "don't remind who's interested"
	case min == 1440:
		return "remind who's interested a day before"
	case min >= 60:
		return "remind who's interested " + strconv.Itoa(min/60) + "h before"
	}
	return "remind who's interested " + strconv.Itoa(min) + "m before"
}

// dueReminder is whether a night's reminder should go now: it has an
// event, the server reminds, and it's within the lead but not so close the
// start ping says it.
func dueReminder(n night, s settings, now time.Time) bool {
	if n.state != scheduled || n.reminded || n.event == 0 || s.remind == 0 {
		return false
	}
	lead := time.Duration(s.remind) * time.Minute
	return !now.Before(n.start.Add(-lead)) && n.start.Sub(now) > lateReminder
}

// claimReminder takes a night's reminder, once: of two skuas during a
// deploy only one sends it. It's the night as it now stands.
func claimReminder(ctx context.Context, db DB, id int64, at time.Time) (night, bool, error) {
	n, err := scanNight(db.QueryRow(ctx, `update marquee_night set reminded_at = $2 where id = $1 and reminded_at is null and state = 'scheduled' returning `+nightCols, id, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return night{}, false, nil
	}
	return n, err == nil, err
}

// markReminded marks the night on the clock as reminded, as it stands
// there now: never a copy taken before it moved.
func (m *Module) markReminded(nid int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.nights[nid]; ok {
		cur.reminded = true
		m.nights[nid] = cur
	}
}

// remindInterested dms everyone who pressed interested on a night's event:
// the film, when, where, and links to the event and the card.
func (m *Module) remindInterested(ctx context.Context, n night) error {
	r := m.client()
	if r == nil {
		return nil
	}
	// Who's interested is read before the reminder is taken: a read that
	// fails is tried again next tick, not lost.
	var users []snowflake.ID
	after := snowflake.ID(0)
	for len(users) < mostReminded {
		page, err := r.GetGuildScheduledEventUsers(n.guild, n.event, false, 0, after, 100, rest.WithCtx(ctx))
		if gone(err) {
			break // the event is gone: nobody to remind
		}
		if err != nil {
			return err
		}
		for _, u := range page {
			if !u.User.Bot && len(users) < mostReminded {
				users = append(users, u.User.ID)
			}
			after = max(after, u.User.ID)
		}
		if len(page) < 100 {
			break
		}
	}
	got, ok, err := claimReminder(ctx, m.db, n.id, m.now())
	if err != nil {
		return err
	}
	// Taken here or by another skua: either way it's done.
	m.markReminded(n.id)
	if !ok || len(users) == 0 {
		return nil
	}
	n = got
	f, err := m.film(ctx, n.film)
	if err != nil {
		f = Film{ID: n.film, Title: "the film"}
	}
	server := "the server"
	if g, err := r.GetGuild(n.guild, false, rest.WithCtx(ctx)); err == nil {
		server = "**" + g.Name + "**"
	}
	card := reminderCard(n, f, server)
	for _, u := range users {
		if m.guard.Allow(n.guild, guard.MessageSend) != nil {
			m.note(n.guild, "skua stopped a night's reminders partway: she has sent too much from here this hour")
			break
		}
		dm, err := r.CreateDMChannel(u, rest.WithCtx(ctx))
		if err == nil {
			_, err = r.CreateMessage(dm.ID(), discord.MessageCreate{
				Components: []discord.LayoutComponent{card}, Flags: discord.MessageFlagIsComponentsV2, AllowedMentions: core.NoPings(),
			}, rest.WithCtx(ctx))
		}
		m.guard.Report(n.guild, guard.Struggling(err) && !forbidden(err))
		// Closed dms are theirs to keep closed: never retried.
		if err != nil && !forbidden(err) {
			m.log.Warn("marquee: a reminder", "guild", n.guild, "err", err)
		}
	}
	return nil
}

// reminderCard is the dm: the film by its art, when and where, and the way
// to the event and the card.
func reminderCard(n night, f Film, server string) discord.ContainerComponent {
	// In a dm Discord writes a channel as "server › channel": the server
	// is said once, by the channel when there is one.
	where := server
	if n.voice != 0 {
		where = "<#" + n.voice.String() + ">"
	}
	text := head("starting soon") + "\n### " + f.Name() + "\n**starts** " + stamp(n.start) + "\n**in** " + where
	text += "\n-# you said you're interested in its event"
	row := []discord.ActionRowSubComponent{
		discord.NewLinkButton("event", "https://discord.com/events/"+n.guild.String()+"/"+n.event.String()),
	}
	if n.card != 0 {
		row = append(row, discord.NewLinkButton("the film's card", "https://discord.com/channels/"+n.guild.String()+"/"+n.channel.String()+"/"+n.card.String()))
	}
	return discord.NewContainer(withPoster(text, f), discord.NewActionRow(row...)).WithAccentColor(brand.ColorInfo)
}
