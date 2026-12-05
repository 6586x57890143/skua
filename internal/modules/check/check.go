// Package check answers cygnet's skua.check: how many messages each member
// she asks about sent in a server over the last days, so her earning rules
// can give a role for being active (cygnet's SPEC, Earning). The count
// comes from purge's index, IDs and authors and never content, so no new
// copy of anything exists. It is a question, never data: the answer is a
// number a member, nothing about channels or words, and only cygnet is
// answered. A server opts in from /help; until then the answer is denied.
package check

import (
	"context"
	"time"

	"github.com/6586x57890143/cygnet/link"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/intents"
)

// Name is the module's, and its switch's in core.Toggles; Name() repeats
// it as a literal, which brand's icon test reads.
const Name = "check"

// Method is the link verb, which cygnet calls as skua.check.
const Method = "check"

const (
	// maxUsers bounds one ask; cygnet asks a big server in turns.
	maxUsers = 1000
	// maxDays bounds the window.
	maxDays = 90
)

// Ask is the call's body: a server, a window in days and who.
type Ask struct {
	Guild string   `json:"guild"`
	Days  int      `json:"days"`
	Users []string `json:"users"`
}

// Answer is the reply body: messages in the window, by member ID.
type Answer struct {
	Active map[string]int `json:"active"`
}

// Counter counts what each of users sent in guild since since: purge's
// Active, wired in main.
type Counter func(ctx context.Context, guild snowflake.ID, since time.Time, users []snowflake.ID) (map[snowflake.ID]int, error)

type Module struct {
	on    func(guild snowflake.ID) bool
	count Counter
	now   func() time.Time
}

// New takes whether a guild has check switched on and how to count.
func New(on func(guild snowflake.ID) bool, count Counter) *Module {
	return &Module{on: on, count: count, now: time.Now}
}

func (*Module) Name() string { return "check" }

// Want is nothing: purge's index already holds what check reads.
func (*Module) Want() intents.Want { return intents.Want{} }

// Perms is none: check only reads.
func (*Module) Perms() discord.Permissions { return 0 }

func (*Module) Commands() []core.Command { return nil }

// Help is check's page in /help.
func (*Module) Help() core.Help {
	return core.Help{
		Color: brand.ColorIdle,
		Line:  "tells cygnet how active members are",
		About: "off until an admin switches it on. then, when cygnet asks how many messages a member sent here over the last days, she counts them from the index purge already keeps, ids and authors only, and answers with the number. cygnet gives roles for being active from it. no channels or words leave, and nobody but cygnet gets an answer",
	}
}

// Answer is the link handler for skua.check.
func (m *Module) Answer(ctx context.Context, c link.Call) (any, error) {
	if c.From != "cygnet" {
		return nil, link.Err(link.Denied, "check only answers cygnet")
	}
	var ask Ask
	if err := c.Bind(&ask); err != nil {
		return nil, err
	}
	guild, err := snowflake.Parse(ask.Guild)
	if err != nil {
		return nil, link.Err(link.Invalid, "guild is not a snowflake")
	}
	if ask.Days < 1 || ask.Days > maxDays || len(ask.Users) > maxUsers {
		return nil, link.Err(link.Invalid, "days is 1 to 90, users at most 1000")
	}
	users := make([]snowflake.ID, len(ask.Users))
	for i, u := range ask.Users {
		if users[i], err = snowflake.Parse(u); err != nil {
			return nil, link.Err(link.Invalid, "users are snowflakes")
		}
	}
	if !m.on(guild) {
		return nil, link.Err(link.Denied, "this server hasn't switched check on")
	}
	n, err := m.count(ctx, guild, m.now().Add(-time.Duration(ask.Days)*24*time.Hour), users)
	if ctx.Err() != nil {
		return nil, link.Err(link.Busy, "still reading this server; ask again later")
	}
	if err != nil {
		return nil, err
	}
	out := Answer{Active: make(map[string]int, len(n))}
	for u, k := range n {
		out.Active[u.String()] = k
	}
	return out, nil
}
