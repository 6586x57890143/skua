package fair

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

func TestWordBank(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range wordBank {
		if len(w) != wordLen || strings.Trim(w, "abcdefghijklmnopqrstuvwxyz") != "" || seen[w] {
			t.Fatal("a bad or repeated word:", w)
		}
		seen[w] = true
	}
	if len(wordBank) < Nights*Stalls {
		t.Fatal("too few words for every team every night", len(wordBank))
	}
	s := server{secret: []byte("words")}
	used := map[string]bool{}
	for night := 1; night <= Nights; night++ {
		for stall := range Stalls {
			w := s.wordOf(night, stall)
			if used[w] {
				t.Fatal("a word came up twice:", w)
			}
			used[w] = true
		}
	}
}

func TestMarks(t *testing.T) {
	for _, c := range []struct {
		guess, word string
		want        [wordLen]int
	}{
		{"frost", "frost", [wordLen]int{2, 2, 2, 2, 2}},
		{"steam", "frost", [wordLen]int{1, 1, 0, 0, 0}},
		// One s in the word: the s in place takes it, the other is out.
		{"sssss", "frost", [wordLen]int{0, 0, 0, 2, 0}},
		// Two l's guessed, one in the word: only the first is near.
		{"llama", "holly", [wordLen]int{1, 1, 0, 0, 0}},
		{"jolly", "holly", [wordLen]int{0, 2, 2, 2, 2}},
	} {
		if got := marks(c.guess, c.word); got != c.want {
			t.Errorf("%s against %s: %v, want %v", c.guess, c.word, got, c.want)
		}
	}
}

// A team shares six guesses, two a member, and a find pays by the guess it
// took, once.
func TestFrostedWord(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 4, 5, roleOf(0))
	fx.dealt(t)
	fx.clock = opening.Add(time.Hour)
	fx.keep()
	s := fx.m.server(guildID)
	word := s.wordOf(1, 0)
	if !strings.Contains(text(fx.r.posts[channelOf(0)]), "**the frosted word** guess a five-letter word") {
		t.Fatal("no word on the team's card")
	}
	wrong := "zzzzz"
	if word == wrong {
		wrong = "qqqqq"
	}
	if _, err := fx.form(t, 10, "fair:word", map[string]string{"word": "ab1de"}); err == nil {
		t.Fatal("took a guess that isn't letters")
	}
	for i, u := range []int{10, 10, 11, 11} {
		said, err := fx.form(t, snowflake.ID(u), "fair:word", map[string]string{"word": wrong})
		if err != nil || !strings.Contains(said, fmt.Sprintf("%d guesses left", wordGuesses-i-1)) {
			t.Fatal(i, said, err)
		}
	}
	if _, err := fx.form(t, 10, "fair:word", map[string]string{"word": wrong}); err == nil || !strings.Contains(err.Error(), "two guesses") {
		t.Fatal("a third guess", err)
	}
	said, err := fx.form(t, 12, "fair:word", map[string]string{"word": strings.ToUpper(word)})
	if err != nil || !strings.Contains(said, "found in 5 guesses for 4 lights") {
		t.Fatal(said, err)
	}
	if got := fx.lights(t, kindWord, 0); got != 4 {
		t.Fatal("lights", got)
	}
	if _, err := fx.form(t, 13, "fair:word", map[string]string{"word": word}); err == nil || !strings.Contains(err.Error(), "already found") {
		t.Fatal("guessed after the find", err)
	}
	// A find whose lights weren't written gets them on the next try.
	if _, err := fx.db.Exec(context.Background(), `delete from fair_light where kind = $1`, kindWord); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.form(t, 13, "fair:word", map[string]string{"word": word}); err == nil {
		t.Fatal("guessed after the find")
	}
	if got := fx.lights(t, kindWord, 0); got != 4 {
		t.Fatal("lights after the retry", got)
	}
	fx.later(tonightEvery)
	if got := fx.tonight(t, 1, 0); !strings.Contains(got, "found in 5 guesses") {
		t.Fatal("the team's card wasn't edited", got)
	}
}
