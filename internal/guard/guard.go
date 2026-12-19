// Package guard is skua's own throttle on writes to Discord, independent of
// Discord's rate limits: a guild driving the bot far past anything a
// correct feature does is a bug, a bad config or an attack, and none of
// those should get the application rate limited or flagged by Discord.
//
// It is built for the hot path. Each
// (guild, op) budget is a GCRA cell: a single int64 holding the
// theoretical arrival time, advanced with one compare-and-swap. No mutex,
// no allocation after a key's first use, and no background refill
// goroutine, since the refill is arithmetic on the clock.
package guard

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

var (
	ErrRateLimited = errors.New("guard: per-guild cap exceeded")
	ErrCircuitOpen = errors.New("guard: circuit open for this guild")
)

// Op names a kind of write.
type Op uint8

const (
	MessageSend Op = iota
	MessageDelete
	ChannelEdit
	MemberEdit
	// SpamMessageDelete has its own runaway ceiling so spam cleanup does not
	// change the budget for ordinary module deletions.
	SpamMessageDelete
	// SpamTimeout is separate from ordinary member edits so role updates
	// cannot spend the budget that contains an active flood.
	SpamTimeout
	WebhookExecute
	WebhookCreate
	// WhisperMember is keyed by member ID, not guild: one member's share of
	// the guild's WebhookExecute budget.
	WhisperMember
	// Purge is one /purge write call, so a bulk delete of 100 counts once.
	Purge
	// PurgeMember is keyed by member ID: how often one member can start
	// /purge now.
	PurgeMember
	// Reaction is one reaction added or removed.
	Reaction
	// CommandSync is one overwrite of a guild's command list after a module
	// is turned on or off.
	CommandSync
	// EmojiCreate is one application emoji uploaded, keyed by guild 0:
	// they belong to the app, not a guild.
	EmojiCreate
	// AttachmentRefresh is one call to re-sign the Discord attachment links
	// pasted in a bridged message. Not a write, but the endpoint is
	// undocumented and the links come from members, so it is capped and
	// breakered like one.
	AttachmentRefresh
	// FixCard is one /fix card write: a send, an edit or hiding the source's
	// preview. Its own budget, so a link-heavy guild can't starve the
	// alerts and warnings that share MessageSend.
	FixCard
	// RoleWrite is one role made, changed, moved or deleted.
	RoleWrite
	// MemberRole is one role added to or taken from a member.
	MemberRole
	// Count is one reaction on a counting game's message. Its own budget,
	// so a busy counting channel can't starve preen's or the reverse.
	Count
	// CountTimeout is one member timed out for breaking a count.
	CountTimeout
	// EventWrite is one of the server's scheduled events made, changed or
	// deleted: a movie night's calendar entry.
	EventWrite
	// VoteEdit is a vote's card redrawn as votes come in, apart from
	// MessageSend so a busy vote never silences a night's pings.
	VoteEdit
	// FairRole is one stall role given or taken by the midwinter fair. Its own
	// budget, so the first deal can't spend the one liveries are worn on.
	FairRole
	// FairGame is one post or edit of the fair's small games: a carol, a
	// cracker, a parcel. Its own budget, so a stall pulling crackers can't
	// starve a night's case or the server's alerts.
	FairGame
	// FairBoard is one post or edit of a team's card for the night. Its own
	// budget, so nine busy teams can't hold up the games themselves.
	FairBoard
	opCount
)

// caps are per guild per hour: well above a
// bad afternoon, well below "the bot did something nobody asked for".
var caps = [opCount]int64{
	MessageSend:   120,
	MessageDelete: 300,
	ChannelEdit:   60,
	MemberEdit:    120,
	// Bulk delete calls remove up to one hundred messages each; five thousand
	// per hour permits large sweeps while retaining a firm runaway ceiling.
	SpamMessageDelete: 5000,
	// A thousand emergency timeouts per hour leaves room for a large incident.
	SpamTimeout:    1000,
	WebhookExecute: 300,
	// One per channel, ever, in normal use.
	WebhookCreate: 20,
	WhisperMember: 30,
	// A first sweep of a busy guild is thousands of single deletes of old
	// messages; Discord's per-channel limit is the real ceiling, this only
	// stops a runaway loop.
	Purge:       100000,
	PurgeMember: 6,
	// preen spends sixteen per self-react, fifteen birds and the removal:
	// about seventy-eight a guild an hour. It is a runaway stop, not a pace.
	Reaction: 1260,
	// Discord allows 200 command creates a guild a day.
	CommandSync: 8,
	// A fresh install uploads the complete icon set in one hour; later boots
	// upload only missing art. brand's tests keep the set under this cap,
	// and Discord holds 2000 an app.
	EmojiCreate: 256,
	// One per bridged message with a pasted link: WebhookExecute's pace.
	AttachmentRefresh: 300,
	// Up to three cards and one preview flag per message with links.
	FixCard: 600,
	// A livery is a role made, moved and later deleted: a busy day's
	// leases are a few dozen.
	RoleWrite: 60,
	// A lease starts and ends with one each.
	MemberRole: 120,
	// A channel counting flat out manages about two a second; a run's
	// milestones and records add a few more. Four channels at that pace
	// for an hour would be a runaway, not a game.
	Count: 7200,
	// One per broken run, and a run takes more than a few seconds to break.
	CountTimeout: 120,
	// A night makes one, starts it and ends it: a handful a night.
	EventWrite: 60,
	// One redraw every ten seconds at most, for an hour of steady voting.
	VoteEdit: 360,
	// The first deal is a few hundred at once; after it, a handful a day.
	FairRole: 900,
	// Nine stalls' crackers, tags and parcels, and the carols: about two
	// hundred a night, most in its busy evening hours.
	FairGame: 300,
	// Nine teams' cards, each brought up to date once a minute at most and
	// moved down once every seven.
	FairBoard: 660,
}

const (
	window = time.Hour
	// tripAfter consecutive 429/5xx answers open a guild's breaker for
	// coolDown. Writes fail fast while it is open rather than queueing
	// behind an API that is already refusing.
	tripAfter = 5
	coolDown  = 30 * time.Second
)

type key struct {
	guild snowflake.ID
	op    Op
}

type breaker struct {
	fails     atomic.Int32
	openUntil atomic.Int64
}

// Guard is safe for concurrent use. The zero value is not; use New.
type Guard struct {
	cells    sync.Map // key -> *atomic.Int64 (TAT, unix nanos)
	breakers sync.Map // snowflake.ID -> *breaker
	now      func() time.Time
}

func New() *Guard { return &Guard{now: time.Now} }

// Allow spends one unit of guild's op budget, or reports why it cannot.
func (g *Guard) Allow(guild snowflake.ID, op Op) error {
	now := g.now().UnixNano()
	if b, ok := g.breakers.Load(guild); ok && b.(*breaker).openUntil.Load() > now {
		return ErrCircuitOpen
	}
	v, ok := g.cells.Load(key{guild, op})
	if !ok {
		v, _ = g.cells.LoadOrStore(key{guild, op}, new(atomic.Int64))
	}
	cell := v.(*atomic.Int64)
	step := int64(Step(op))
	for {
		tat := cell.Load()
		next := max(tat, now) + step
		// A burst of the whole hour's cap is allowed; past that, one per
		// step as the window drains.
		if next-now > int64(window) {
			return ErrRateLimited
		}
		if cell.CompareAndSwap(tat, next) {
			return nil
		}
	}
}

// Step is how long one unit of op's budget takes to come back.
func Step(op Op) time.Duration { return window / time.Duration(caps[op]) }

// Report feeds a write's outcome back to the breaker. failed should be true
// only for answers that say Discord is struggling (429, 5xx), never for a
// 4xx that says the request itself was wrong.
func (g *Guard) Report(guild snowflake.ID, failed bool) {
	v, ok := g.breakers.Load(guild)
	if !ok {
		if !failed {
			return
		}
		v, _ = g.breakers.LoadOrStore(guild, new(breaker))
	}
	b := v.(*breaker)
	if !failed {
		b.fails.Store(0)
		return
	}
	if b.fails.Add(1) >= tripAfter {
		b.fails.Store(0)
		b.openUntil.Store(g.now().Add(coolDown).UnixNano())
	}
}

// Done is Report straight from a write's error: only a Discord answer that
// says Discord is struggling counts against the breaker.
func (g *Guard) Done(guild snowflake.ID, err error) { g.Report(guild, Struggling(err)) }

// Struggling is true only for answers that say Discord is (429, 5xx), not
// the request. Every writer once kept its own copy of this.
func Struggling(err error) bool {
	re, ok := errors.AsType[*rest.Error](err)
	if !ok || re.Response == nil {
		return false
	}
	s := re.Response.StatusCode
	return s == http.StatusTooManyRequests || s >= 500
}

// ponytail: cells and breakers are never evicted; a few hundred bytes per
// guild that has ever written. Add a sweep if skua joins thousands of guilds.
