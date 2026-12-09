package scramble

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func puzzle() Puzzle {
	return Puzzle{Kind: "math", Prompt: "37 × 19", Answer: "703", Hints: []string{"a", "b", "c", "d"},
		Accept: func(s string) bool { return s == "703" || s == "= 703" }}
}

// clocked is a manager with no dictionary, which a puzzle does not need, on a clock the test moves.
func clocked(opts Options) (*Manager, *time.Time) {
	m := NewManager(nil, nil, nil, opts)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	return m, &now
}

func TestAPuzzlePlaysByTheScramblesRules(t *testing.T) {
	m, now := clocked(Options{Timeout: time.Minute, HintAfter: 30 * time.Second, HintLevels: 3})
	g, err := m.StartPuzzle("c", puzzle())
	if err != nil {
		t.Fatal(err)
	}
	m.Announced("c", "m1")
	if _, err := m.StartPuzzle("c", puzzle()); !errors.Is(err, ErrGameInProgress) {
		t.Errorf("a second puzzle started: %v", err)
	}
	if kind, live := m.LiveKind("c"); !live || kind != "math" || !m.Playing("c") {
		t.Errorf("live kind = %q, %v", kind, live)
	}
	// Three of the four hints, a quarter of the time apart.
	if g.Rungs() != 3 || len(g.Hints()) != 0 {
		t.Fatalf("rungs = %d, hints = %v", g.Rungs(), g.Hints())
	}
	for level, want := range [][]string{{"a"}, {"a", "b"}, {"a", "b", "c"}} {
		*now = now.Add(15*time.Second - time.Millisecond)
		if due := m.DueHints(); len(due) != 0 {
			t.Fatalf("hint %d came early", level+1)
		}
		*now = now.Add(time.Millisecond)
		due := m.DueHints()
		if len(due) != 1 || !slices.Equal(due[0].Hints(), want) {
			t.Fatalf("hint %d = %+v", level+1, due)
		}
		m.HintDelivered("c", level+1)
	}
	if _, ok := m.Guess("c", "704"); ok {
		t.Error("a wrong answer won")
	}
	if won, ok := m.Guess("c", "= 703"); !ok || won.Kind != "math" || won.HintLevel != 3 {
		t.Errorf("won = %+v, %v", won, ok)
	}
	if m.Playing("c") {
		t.Error("still playing after the win")
	}
	if _, live := m.LiveKind("c"); live {
		t.Error("still live after the win")
	}
}

func TestAPuzzleWithoutAcceptComparesItsAnswer(t *testing.T) {
	m, _ := clocked(Options{Timeout: time.Minute})
	g, err := m.StartPuzzle("c", Puzzle{Kind: "k", Prompt: "p", Answer: "Yes", Hints: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Rungs() != 0 || !g.NextHintAt.IsZero() {
		t.Error("hints are off, and the puzzle has some")
	}
	if _, ok := m.Guess("c", " yes "); !ok {
		t.Error("the answer was refused")
	}
	if _, err := m.StartPuzzle("c", Puzzle{Kind: "k", Prompt: "p"}); !errors.Is(err, ErrBadPuzzle) {
		t.Errorf("a puzzle with no answer: %v", err)
	}
}

func TestARunRemembersItsKind(t *testing.T) {
	m, now := clocked(Options{Timeout: time.Minute, GauntletGap: time.Second})
	if _, err := m.Queue("c", 2); !errors.Is(err, ErrNoDictionary) {
		t.Errorf("a word run with no dictionary: %v", err)
	}
	if n, err := m.QueueKind("c", "math", 2); n != 2 || err != nil {
		t.Fatalf("queued %d, %v", n, err)
	}
	for round := 1; round <= 2; round++ {
		if due := m.DueStarts(); len(due) != 1 || m.GauntletKind("c") != "math" {
			t.Fatalf("round %d: due %v, kind %q", round, due, m.GauntletKind("c"))
		}
		g, err := m.StartPuzzle("c", puzzle())
		if err != nil || g.Round != round || g.Rounds != 2 {
			t.Fatalf("round %d = %+v, %v", round, g, err)
		}
		m.Guess("c", "703")
		if m.Playing("c") != (round == 1) {
			t.Errorf("playing after round %d = %v", round, m.Playing("c"))
		}
		*now = now.Add(2 * time.Second)
	}
	if m.GauntletKind("c") != "" {
		t.Error("the kind outlived its run")
	}
}

func TestARunKeepsOtherKindsOutOfItsGaps(t *testing.T) {
	dict, err := LoadDictionary("", DictionaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(dict, nil, nil, Options{GauntletGap: time.Hour})
	if _, err := m.QueueKind("c", "math", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartPuzzle("c", puzzle()); err != nil {
		t.Fatal(err)
	}
	m.Guess("c", "703")
	if _, err := m.Start("c"); !errors.Is(err, ErrGauntletInProgress) {
		t.Errorf("a word started inside a math run: %v", err)
	}
	other := puzzle()
	other.Kind = "other"
	if _, err := m.StartPuzzle("c", other); !errors.Is(err, ErrGauntletInProgress) {
		t.Errorf("another kind started inside a math run: %v", err)
	}
	for range 2 {
		if _, err := m.StartPuzzle("c", puzzle()); err != nil {
			t.Fatal(err)
		}
		m.Guess("c", "703")
	}
	if len(m.readyAt) != 0 {
		t.Errorf("a finished run left %v behind", m.readyAt)
	}
}

func TestHintsCannotBeWrittenThrough(t *testing.T) {
	m, _ := clocked(Options{Timeout: time.Minute, HintAfter: time.Second, HintLevels: 3})
	p := puzzle()
	g, err := m.StartPuzzle("c", p)
	if err != nil {
		t.Fatal(err)
	}
	p.Hints[2] = "changed"
	g.HintLevel = 1
	_ = append(g.Hints(), "over b")
	g.HintLevel = 3
	if !slices.Equal(g.Hints(), []string{"a", "b", "c"}) {
		t.Errorf("hints = %v", g.Hints())
	}
}

func TestDrainHandsOverEveryMessage(t *testing.T) {
	m, _ := clocked(Options{AnnounceTTL: time.Hour})
	m.DeleteLater("c", "1")
	if _, err := m.QueueKind("c", "math", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartPuzzle("c", puzzle()); err != nil {
		t.Fatal(err)
	}
	m.Announced("c", "2")
	if _, err := m.StartPuzzle("unannounced", puzzle()); err != nil {
		t.Fatal(err)
	}
	got := m.Drain()
	if len(got) != 2 || got[0].MessageID != "1" || got[1].MessageID != "2" || got[1].ChannelID != "c" {
		t.Errorf("drained %+v", got)
	}
	if m.Active() != 0 || m.Playing("c") || len(m.DueStarts()) != 0 || len(m.Drain()) != 0 {
		t.Error("something survived the drain")
	}
}
