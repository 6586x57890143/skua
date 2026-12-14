package astro

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Console is an Astroneer dedicated server's remote console: plain TCP, the
// password as the first line, then one command a line, each answered by one
// line of JSON. It can kick, ban and stop the server, so it lives on the
// tailnet and never on a public port.
//
// ponytail: a connection per call; the server takes several clients and a
// board polls once a minute. Keep one open if that ever shows in /perf.
type Console struct {
	Addr, Password string
}

// Stats is DSServerStatistics, the fields the board shows.
type Stats struct {
	Build          string  `json:"build"`
	MaxPlayers     int     `json:"maxInGamePlayers"`
	PlayersInGame  int     `json:"playersInGame"`
	Save           string  `json:"saveGameName"`
	SecondsInGame  float64 `json:"secondsInGame"`
	FPS            float64 `json:"averageFPS"`
	Password       bool    `json:"hasServerPassword"`
	Whitelist      bool    `json:"isEnforcingWhitelist"`
	Creative       bool    `json:"creativeMode"`
	NoAchievements bool    `json:"isAchievementProgressionDisabled"`
}

// Player is one row of DSListPlayers: everyone the server has seen or been
// told about, online or not.
type Player struct {
	Name     string `json:"playerName"`
	Category string `json:"playerCategory"`
	InGame   bool   `json:"inGame"`
}

// The categories the server knows. Unlisted is everyone by default.
const (
	Unlisted    = "Unlisted"
	Whitelisted = "Whitelisted"
	Blacklisted = "Blacklisted"
	Admin       = "Admin"
	Owner       = "Owner"
)

// Status is the server as one look: its numbers and who it knows.
type Status struct {
	Stats   Stats
	Players []Player
}

// Status reads statistics and the player list on one connection.
func (c Console) Status(ctx context.Context) (Status, error) {
	var s Status
	var list struct {
		Players []Player `json:"playerInfo"`
	}
	err := c.run(ctx, []string{"DSServerStatistics", "DSListPlayers"}, func(i int, line []byte) error {
		if i == 0 {
			return json.Unmarshal(line, &s.Stats)
		}
		return json.Unmarshal(line, &list)
	})
	s.Players = list.Players
	return s, err
}

// SetCategory puts a player, by their in-game name, in a category. It works
// for someone who has never joined: the server keeps the name for their
// first join.
func (c Console) SetCategory(ctx context.Context, name, category string) error {
	if !validName(name) {
		return errBadName
	}
	return c.run(ctx, []string{"DSSetPlayerCategoryForPlayerName " + name + " " + category}, func(_ int, line []byte) error {
		var r struct {
			OK      bool   `json:"status"`
			Message string `json:"_message"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		if !r.OK {
			return fmt.Errorf("the server refused: %s", r.Message)
		}
		return nil
	})
}

// DenyUnlisted turns the whitelist on or off, live. The server answers it
// with a log line rather than JSON, so only the connection is checked.
func (c Console) DenyUnlisted(ctx context.Context, on bool) error {
	return c.run(ctx, []string{fmt.Sprintf("DSSetDenyUnlisted %t", on)}, func(int, []byte) error { return nil })
}

var errBadName = errors.New("that isn't a player name")

// validName keeps a name to one console argument: no spaces, no line
// breaks, nothing a second command could ride in on. Steam names with
// spaces can't be whitelisted ahead; they join once and are set from the
// list instead.
func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// run sends the password and cmds, and hands each answer to read in order.
func (c Console) run(ctx context.Context, cmds []string, read func(i int, line []byte) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}
	if _, err := fmt.Fprintf(conn, "%s\n", c.Password); err != nil {
		return err
	}
	r := bufio.NewReader(conn)
	for i, cmd := range cmds {
		if _, err := fmt.Fprintf(conn, "%s\n", cmd); err != nil {
			return err
		}
		line, err := r.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			return fmt.Errorf("%s: %w", strings.Fields(cmd)[0], err)
		}
		if err := read(i, line); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(cmd)[0], err)
		}
	}
	return nil
}
