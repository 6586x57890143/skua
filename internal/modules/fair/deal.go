package fair

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// Stalls is how many stalls the fair has, each a team's.
const Stalls = 9

// stall is what one stall sells, which is what its team is called.
type stall struct {
	key  string // its emblem in pixel.Fair
	name string
	stem string // what its role and channel names hold, letters only
	// awning is its two colours, for the ladder.
	awning [2]uint32
}

// stalls in the order they stand, left to right.
var stalls = [Stalls]stall{
	{"candycanes", "candy canes", "candycane", [2]uint32{0xB8332B, 0xEDE6D6}},
	{"gingerbread", "gingerbread", "gingerbread", [2]uint32{0x8A5528, 0xE8D3A4}},
	{"milkandcookies", "milk and cookies", "milk", [2]uint32{0x4A7FB8, 0xF0ECE0}},
	{"reindeers", "reindeers", "reindeer", [2]uint32{0x6B4226, 0xA8322A}},
	{"snowglobes", "snowglobes", "snowglobe", [2]uint32{0x2F7F8C, 0xCFE4EA}},
	{"snowflakes", "snowflakes", "snowflake", [2]uint32{0x7FA8D8, 0xF2F6FA}},
	{"stockings", "stockings", "stocking", [2]uint32{0x9A2A2A, 0x3F7A48}},
	{"trees", "trees", "tree", [2]uint32{0x2F6A3A, 0x1F4A2C}},
	{"wreaths", "wreaths", "wreath", [2]uint32{0x3F7A48, 0xC99A3A}},
}

// stallOf is the stall a role's or a channel's name is for, or -1. Names
// come decorated (an emoji, dashes, capitals), so only letters count.
func stallOf(name string) int {
	letters := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r
		}
		return -1
	}, strings.ToLower(name))
	for i, s := range stalls {
		if strings.Contains(letters, s.stem) {
			return i
		}
	}
	return -1
}

// load is how full a stall is: how many regulars stand at it, and how many
// days they've been about between them.
type load struct{ size, days int }

// newcomer is a regular without a stall and the days they've been about.
type newcomer struct {
	user snowflake.ID
	days int
}

// deal gives each newcomer a stall, at random but evenly: the busiest
// first, ties shuffled, each to a stall with the fewest regulars, and among
// those to the one whose regulars are about least, drawn when they tie. So
// nine stalls dealt at once come out level in number and in keenness, and
// someone dealt later goes where a hand is short.
func deal(loads [Stalls]load, fresh []newcomer, r *rand.Rand) map[snowflake.ID]int {
	fresh = slices.Clone(fresh)
	r.Shuffle(len(fresh), func(i, j int) { fresh[i], fresh[j] = fresh[j], fresh[i] })
	slices.SortStableFunc(fresh, func(a, b newcomer) int { return cmp.Compare(b.days, a.days) })
	out := make(map[snowflake.ID]int, len(fresh))
	for _, n := range fresh {
		best := []int{0}
		for i := 1; i < Stalls; i++ {
			l, b := loads[i], loads[best[0]]
			switch c := cmp.Or(cmp.Compare(l.size, b.size), cmp.Compare(l.days, b.days)); {
			case c < 0:
				best = []int{i}
			case c == 0:
				best = append(best, i)
			}
		}
		at := best[r.IntN(len(best))]
		loads[at].size++
		loads[at].days += n.days
		out[n.user] = at
	}
	return out
}
