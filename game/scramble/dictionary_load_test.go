package scramble

import (
	"testing"
	"unicode/utf8"
)

// TestLoadDictionaryUsesEmbedded covers the M0 fix: the dictionary used to be read from a
// relative path and a failure was log.Fatalf, so the bot only started from the repo root and a
// missing word list took down every unrelated feature with it. An empty path now means the
// embedded copy, which cannot go missing at runtime, so this is the test that fails if the
// embedded list breaks.
func TestLoadDictionaryUsesEmbedded(t *testing.T) {
	d, err := LoadDictionary("", DictionaryOptions{})
	if err != nil {
		t.Fatalf("LoadDictionary(\"\") on the embedded dictionary: %v", err)
	}
	if d.Len() == 0 {
		t.Fatal("embedded dictionary loaded but produced no words")
	}
	for _, w := range d.words {
		if n := utf8.RuneCountInString(w); n < 5 || n > 12 {
			t.Fatalf("word list contains %q with %d runes, outside the default bounds", w, n)
		}
	}
}

// TestLoadDictionaryMissingFileErrors: an explicit override that does not exist is an error,
// never a silent fallback. The caller turns it into "word games disabled", not process exit.
func TestLoadDictionaryMissingFileErrors(t *testing.T) {
	if _, err := LoadDictionary("testdata/does-not-exist.txt", DictionaryOptions{}); err == nil {
		t.Fatal("expected an error for a missing dictionary override, got nil")
	}
}

// TestTheRunTallyIsTakenSortedAndForgotten: a gauntlet's recap ranks by points, then wins, then
// user ID, refreshes a renamed player's name, and is gone once taken, since a tally left behind
// is a per-channel map growing with every run.
func TestTheRunTallyIsTakenSortedAndForgotten(t *testing.T) {
	m := NewManager(dictOf("peregrine"), seeded(1, 2), counting(0), testOpts())
	m.RecordRunWin("chan", "b", "bob", 3)
	m.RecordRunWin("chan", "a", "ann", 3)
	m.RecordRunWin("chan", "c", "cy", 4)
	m.RecordRunWin("chan", "a", "annie", 1)
	m.RecordRunWin("chan", "", "nobody", 9)

	got := m.TakeRunTally("chan")
	if len(got) != 3 {
		t.Fatalf("tally = %+v, want three players and no blank one", got)
	}
	if got[0].UserID != "a" || got[0].Points != 4 || got[0].Wins != 2 || got[0].Name != "annie" {
		t.Errorf("first = %+v, want a on 4 points from 2 wins under the newer name", got[0])
	}
	if got[1].UserID != "c" || got[2].UserID != "b" {
		t.Errorf("order = %v, %v; ties on points go to more wins", got[1].UserID, got[2].UserID)
	}
	if again := m.TakeRunTally("chan"); again != nil {
		t.Errorf("a taken tally came back: %+v", again)
	}
	if lo, hi := m.WordBounds(); lo <= 0 || hi < lo {
		t.Errorf("word bounds = %d..%d", lo, hi)
	}
}
