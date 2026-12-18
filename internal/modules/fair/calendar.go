package fair

import (
	"fmt"
	"strings"
	"time"
)

// The fair runs ten nights and ends with the new year. A night opens at
// 17:00 utc and closes 23 hours later, so europe and the americas each get
// an evening of it, and the hour between is for what it came to.
const (
	Nights    = 10
	nightLong = 23 * time.Hour
	// runs is from the first night's opening to the last midnight, new
	// york's, on new year's morning.
	runs = Nights*24*time.Hour + 12*time.Hour
	// finale is new year's eve as a night: the tenth stall from the last
	// night's close, the seven midnights, and the end a quarter of an hour
	// after the last of them.
	finale  = Nights + 1
	endsLag = 15 * time.Minute
)

// lockOpens is when the tenth stall opens, and ends when the fair does.
func (s server) lockOpens() time.Time { return s.closesAt(Nights) }
func (s server) ends() time.Time      { return s.opens.Add(runs + endsLag) }

// opening is when the fair of 2026 opens.
// ponytail: this year's only. Next year's fair sets its own.
var opening = time.Date(2026, time.December, 21, 17, 0, 0, 0, time.UTC)

// night is which night it is at now, from 1, with Nights+1 the new year's,
// and 0 before the fair opens or once it's over.
func (s server) night(now time.Time) int {
	d := now.Sub(s.opens)
	if d < 0 || d >= runs {
		return 0
	}
	return int(d/(24*time.Hour)) + 1
}

// over is whether the fair has ended.
func (s server) over(now time.Time) bool { return now.Sub(s.opens) >= runs }

// when is the night as the ladder's tab has it.
func (s server) when(now time.Time) string {
	switch n := s.night(now); {
	case s.over(now):
		return "closed"
	case n == 0:
		return "opens " + strings.ToLower(s.opens.UTC().Format("2 Jan"))
	case n > Nights:
		return "new year's eve"
	default:
		return fmt.Sprintf("night %d of %d", n, Nights)
	}
}
