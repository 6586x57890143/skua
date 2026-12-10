package lovebird

import (
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/filter"
)

// notices counts the privacy notices members have agreed to. Raise it
// when the notice changes what is kept or why: everyone is asked again
// before anything else, and nobody who hasn't agreed is dealt. Photos going
// to the automatic check is such a change, so each notice has two versions,
// and watched says which is true now.
const notices = 1

var watched atomic.Bool

func noticeVersion() int { return versionOf(watched.Load()) }

func versionOf(eye bool) int {
	if eye {
		return 2 * notices
	}
	return 2*notices - 1
}

const (
	adult     = 18
	prompts   = 3 // how many answers a profile has room for
	needed    = 2 // how many it takes to open
	eggs      = 3
	maxPhotos = 4
)

// A profile's state. Held is a moderator's: only they lift it.
const (
	draft  = "draft"
	open   = "open"
	paused = "paused"
	held   = "held"
)

// body is everything a member told skua, sealed as one value.
type body struct {
	User   snowflake.ID `json:"user"`
	Agreed int          `json:"agreed"` // the notice's version
	On     time.Time    `json:"agreed_on"`

	Name string `json:"name,omitempty"`
	Age  int    `json:"age,omitempty"`
	// Gender is "" for rather not say, and Into empty for anyone. Both
	// decide who meets whom and are never shown to another member.
	Gender string   `json:"gender,omitempty"`
	Into   []string `json:"into,omitempty"`
	For    string   `json:"here_for,omitempty"`

	Answers [prompts]answer `json:"answers"`
	// Eggs are three things about them in the order shown; Cuckoo is which
	// one is planted.
	Eggs   [eggs]string `json:"eggs"`
	Cuckoo int          `json:"cuckoo"`
	// Clutch counts the times they were laid, so a guess at one set is
	// never read against the next.
	Clutch int `json:"clutch"`

	// Refusal is a key of refusals, why a moderator took their last photos
	// down, and Refused how often one has.
	Refusal string `json:"photos_refused_for,omitempty"`
	Refused int    `json:"photos_refused,omitempty"`

	Still  bool      `json:"still_pictures,omitempty"`
	Nudge  bool      `json:"dm_me,omitempty"`
	Stolen time.Time `json:"last_steal"` // the day skua last brought a pass back
}

type answer struct {
	Prompt string `json:"prompt,omitempty"` // a key of asks
	Text   string `json:"text,omitempty"`
}

// choice is an option as it's kept and as it's read.
type choice struct{ key, label string }

var genders = []choice{{"woman", "a woman"}, {"man", "a man"}, {"nonbinary", "nonbinary"}}
var intos = []choice{{"woman", "women"}, {"man", "men"}, {"nonbinary", "nonbinary people"}}
var fors = []choice{
	{"love", "something real"}, {"dates", "dates, then we'll see"},
	{"friends", "friends first"}, {"chaos", "chaos, honestly"},
}

// asks are the prompts. A key is kept with the answer, so a line can be
// reworded but a key never reused.
var asks = []choice{
	{"steal", "the thing i'd steal off your plate"},
	{"call", "my mating call is"},
	{"nest", "you'll know it's my nest because"},
	{"migrate", "i'd migrate across the world for"},
	{"ruffle", "what ruffles my feathers"},
	{"hill", "the small hill i'll die on"},
	{"vc", "in voice at 2am i'm the one who"},
	{"green", "a green flag i'm weirdly into"},
	{"song", "a song i'll defend to anyone"},
	{"first", "our first date goes wrong when"},
	{"useless", "my most useless talent"},
	{"together", "we'll get along if"},
}

func label(list []choice, key string) string {
	for _, c := range list {
		if c.key == key {
			return c.label
		}
	}
	return ""
}

func (b *body) basics() bool { return b.Name != "" && b.Age >= adult && b.For != "" }

func (b *body) answered() int {
	n := 0
	for _, a := range b.Answers {
		if a.Text != "" {
			n++
		}
	}
	return n
}

func (b *body) laid() bool { return !slices.Contains(b.Eggs[:], "") }

// ready is whether the profile can be dealt.
func (b *body) ready() bool {
	return b.Agreed == noticeVersion() && b.basics() && b.answered() >= needed && b.laid()
}

// wants is whether a is open to meeting someone of b's gender. Whoever
// would rather not say meets only people open to anyone.
func (a *body) wants(b *body) bool {
	return len(a.Into) == 0 || b.Gender != "" && slices.Contains(a.Into, b.Gender)
}

// suits is whether two profiles may meet, the same read either way.
func suits(a, b *body) bool {
	return a.User != b.User && a.ready() && b.ready() && a.wants(b) && b.wants(a)
}

// A card's verdict.
const (
	dealt  = ""
	liked  = "like"
	passed = "pass"
)

// view is what a viewer made of one profile, sealed under the viewer's key.
type view struct {
	Verdict string `json:"verdict,omitempty"`
	Guess   int    `json:"guess"` // the egg they called, -1 for none yet
	Right   bool   `json:"right,omitempty"`
	Clutch  int    `json:"clutch,omitempty"` // the eggs they guessed at
	Part    string `json:"part,omitempty"`   // what they liked
	Note    string `json:"note,omitempty"`
	Seen    bool   `json:"seen,omitempty"` // they've been shown the match
}

// tidy is member text ready to keep: one line unless lines, no control or
// direction characters, screened like everything skua posts. It's refused
// rather than cut when it's over max.
func tidy(f *filter.Filter, what, s string, max int, lines bool) (string, error) {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && lines:
			return r
		case unicode.IsSpace(r):
			return ' '
		case r == '\u200d': // joins emoji
			return r
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Co, r):
			return -1
		}
		return r
	}, strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")))
	for strings.Contains(s, "\n\n") {
		s = strings.ReplaceAll(s, "\n\n", "\n")
	}
	switch {
	case strings.Trim(s, " \n\u200d") == "":
		return "", core.Tell(what + " can't be empty")
	case len([]rune(s)) > max:
		return "", core.Tell(what + " is too long")
	}
	v := f.Check(s)
	if v.Block != "" || v.Rewrote {
		// Rewriting somebody's own profile would put words in their mouth.
		return "", core.Tell(what + " has something in it skua won't post; change it and try again")
	}
	return s, nil
}

var markdown = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, ">", `\>`, "<", `\<`,
	"#", `\#`, "-", `\-`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "@", "@\u200b", "://", ":\u200b//",
)

// plain is member text as they typed it on a card: no markup, no mention
// and no link comes alive.
func plain(s string) string { return markdown.Replace(s) }
