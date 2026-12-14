package astro

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
)

// fakeConsole is the server's console as the real one behaves: the
// password first, a closed connection if it is wrong, then a line of JSON
// per command. answers maps a command's first word to its reply.
type fakeConsole struct {
	addr    string
	mu      sync.Mutex
	got     []string
	answers map[string]string
}

func newFakeConsole(t *testing.T, answers map[string]string) *fakeConsole {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	f := &fakeConsole{addr: l.Addr().String(), answers: answers}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeConsole) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewScanner(c)
	if !r.Scan() || r.Text() != "secret" {
		return
	}
	for r.Scan() {
		f.mu.Lock()
		f.got = append(f.got, r.Text())
		f.mu.Unlock()
		if a, ok := f.answers[strings.Fields(r.Text())[0]]; ok {
			_, _ = c.Write([]byte(a + "\n"))
		}
	}
}

func (f *fakeConsole) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

const (
	statsJSON   = `{"build":"1.45.1.0","maxInGamePlayers":8,"playersInGame":1,"saveGameName":"SAVE_1","secondsInGame":3725,"averageFPS":29.6,"hasServerPassword":true,"isEnforcingWhitelist":true,"creativeMode":false}`
	playersJSON = `{"playerInfo":[{"playerName":"steve","playerCategory":"Whitelisted","inGame":true},{"playerName":"tester","playerCategory":"Unlisted","inGame":false}]}`
)

func TestStatusReadsStatisticsAndPlayers(t *testing.T) {
	f := newFakeConsole(t, map[string]string{"DSServerStatistics": statsJSON, "DSListPlayers": playersJSON})
	s, err := Console{Addr: f.addr, Password: "secret"}.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Stats.Build != "1.45.1.0" || s.Stats.PlayersInGame != 1 || !s.Stats.Whitelist || s.Stats.FPS != 29.6 {
		t.Fatalf("stats = %+v", s.Stats)
	}
	if len(s.Players) != 2 || s.Players[0].Name != "steve" || !s.Players[0].InGame || s.Players[1].Category != Unlisted {
		t.Fatalf("players = %+v", s.Players)
	}
}

func TestWrongPasswordFails(t *testing.T) {
	f := newFakeConsole(t, map[string]string{"DSServerStatistics": statsJSON})
	if _, err := (Console{Addr: f.addr, Password: "guess"}).Status(context.Background()); err == nil {
		t.Fatal("a wrong password read a status")
	}
}

func TestUnreachableFails(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	_ = l.Close()
	if _, err := (Console{Addr: addr, Password: "secret"}).Status(context.Background()); err == nil {
		t.Fatal("a closed port read a status")
	}
}

func TestGarbageAnswerFails(t *testing.T) {
	f := newFakeConsole(t, map[string]string{"DSServerStatistics": "UAstroServerCommExecutor: nope"})
	if _, err := (Console{Addr: f.addr, Password: "secret"}).Status(context.Background()); err == nil {
		t.Fatal("a log line was read as statistics")
	}
}

func TestSetCategory(t *testing.T) {
	f := newFakeConsole(t, map[string]string{"DSSetPlayerCategoryForPlayerName": `{"_message":"added first join: player=steve, category=Whitelisted","status":true}`})
	c := Console{Addr: f.addr, Password: "secret"}
	if err := c.SetCategory(context.Background(), "steve", Whitelisted); err != nil {
		t.Fatal(err)
	}
	if got := f.commands(); len(got) != 1 || got[0] != "DSSetPlayerCategoryForPlayerName steve Whitelisted" {
		t.Fatalf("sent %q", got)
	}
}

func TestSetCategoryRefused(t *testing.T) {
	f := newFakeConsole(t, map[string]string{"DSSetPlayerCategoryForPlayerName": `{"_message":"no","status":false}`})
	err := Console{Addr: f.addr, Password: "secret"}.SetCategory(context.Background(), "steve", Whitelisted)
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v", err)
	}
	f = newFakeConsole(t, map[string]string{"DSSetPlayerCategoryForPlayerName": `not json`})
	if err := (Console{Addr: f.addr, Password: "secret"}).SetCategory(context.Background(), "steve", Whitelisted); err == nil {
		t.Fatal("garbage was taken as a yes")
	}
}

// A name is one argument: nothing that could end the command and start
// another reaches the console.
func TestSetCategoryRefusesInjection(t *testing.T) {
	f := newFakeConsole(t, nil)
	c := Console{Addr: f.addr, Password: "secret"}
	for _, name := range []string{"", "two words", "steve\nDSServerShutdown", "tab\tname", "del\x7f", strings.Repeat("a", 65)} {
		if err := c.SetCategory(context.Background(), name, Whitelisted); !errors.Is(err, errBadName) {
			t.Errorf("%q: err = %v", name, err)
		}
	}
	if got := f.commands(); len(got) != 0 {
		t.Fatalf("sent %q", got)
	}
}

func TestDenyUnlisted(t *testing.T) {
	f := newFakeConsole(t, map[string]string{"DSSetDenyUnlisted": "UAstroServerCommExecutor::DSSetDenyUnlisted: SetDenyUnlistedPlayers changed: 1"})
	if err := (Console{Addr: f.addr, Password: "secret"}).DenyUnlisted(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if got := f.commands(); len(got) != 1 || got[0] != "DSSetDenyUnlisted true" {
		t.Fatalf("sent %q", got)
	}
}
