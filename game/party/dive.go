package party

import (
	"cmp"
	"math"
	"slices"
	"time"
)

const (
	diveShortest = 8 * time.Second
	diveLongest  = 30 * time.Second
	// diveFrame is how often the card moves. Channels take about five edits
	// in five seconds, and the dive must not spend them all.
	diveFrame = 2 * time.Second
)

// dive is a game of nerve: the ground comes at a moment nobody knows, and the
// latest to pull up before it wins. One press each.
type dive struct {
	fall   time.Duration
	places []Place
	start  time.Time
	frame  time.Time // when the last one was asked for
	asked  bool
}

func newDive(intn func(int) int) *dive {
	span := int((diveLongest - diveShortest) / time.Millisecond)
	return &dive{fall: diveShortest + time.Duration(intn(span+1))*time.Millisecond}
}

// speed is how fast the bird falls after d. It levels off near the fastest
// dive on record, 389 km/h, so the number never says how long is left.
func speed(d time.Duration) int {
	return int(389 - 329*math.Exp(-max(d, 0).Seconds()/9))
}

func (d *dive) step(now time.Time) (Frame, bool) {
	if !d.asked {
		d.asked = true
		return Frame{Fresh: true, Speed: speed(0)}, true
	}
	ground := d.start.Add(d.fall)
	if now.After(ground.Add(Grace)) {
		d.rank()
		award(d.places, 4, 2, 1)
		return Frame{Over: true, Void: len(d.places) == 0, Speed: speed(d.fall), Places: d.places}, true
	}
	// Nothing new once it has landed: the next thing to see is the end.
	if now.Before(d.frame.Add(diveFrame)) || !now.Before(ground) {
		return Frame{}, false
	}
	d.frame = now
	up := make([]Place, len(d.places))
	for i, p := range d.places {
		up[i] = Place{User: p.User, Name: p.Name}
	}
	return Frame{Speed: speed(now.Sub(d.start)), Places: up}, true
}

// rank puts the latest clean pull-up first, then those who hit the ground,
// nearest miss first.
func (d *dive) rank() {
	slices.SortStableFunc(d.places, func(a, b Place) int {
		if a.Out != b.Out {
			if a.Out {
				return 1
			}
			return -1
		}
		if a.Out {
			a, b = b, a
		}
		return cmp.Compare(a.Score, b.Score)
	})
}

func (d *dive) shown(at time.Time) {
	if d.start.IsZero() {
		d.start, d.frame = at, at
	}
}

func (d *dive) play(p Play) Outcome {
	if d.start.IsZero() || p.At.Before(d.start) || p.Text != "" || len(d.places) >= maxPlayers {
		return Ignored
	}
	if find(d.places, p.User) >= 0 {
		return Already
	}
	left := d.start.Add(d.fall).Sub(p.At).Milliseconds()
	d.places = append(d.places, Place{User: p.User, Name: p.Name, Score: left, Out: left < 0})
	return Taken
}
