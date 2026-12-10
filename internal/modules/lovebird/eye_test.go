package lovebird

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/disgoorg/snowflake/v2"
)

// watchedBy gives h an automatic check that answers say, and returns what it
// was last asked.
func (h *house) watchedBy(say func(http.ResponseWriter)) *string {
	asked := new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		*asked = r.Header.Get("Authorization") + "\n" + string(raw)
		say(w)
	}))
	h.t.Cleanup(srv.Close)
	h.m.eyeURL = srv.URL
	h.m.Keeper = func(u snowflake.ID) bool { return u == finch }
	return asked
}

func finds(finding string, sure bool) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		got, _ := json.Marshal(map[string]any{"finding": finding, "sure": sure})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(got)}}}})
	}
}

func TestTheAutomaticCheck(t *testing.T) {
	h := newHouse(t)
	say := finds("fine", true)
	asked := h.watchedBy(func(w http.ResponseWriter) { say(w) })
	h.m.watch(eyeSet{"sk-test", eyeModels})
	h.settle(wren, "wren", "woman")
	at := h.camera()
	them := h.profile(wren).id.String()
	send := func() { h.submit(wren, "photos", map[string]any{"photos": upload{at + "/me.jpg"}, "mine": true}) }
	up := func() int {
		got, err := h.m.book.photos(t.Context(), h.profile(wren), true)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	kept := func() int { n, _, _ := h.m.book.photoCount(t.Context(), h.profile(wren).id); return n }

	send()
	if kept() != 1 || up() != 0 {
		t.Fatalf("a photo the check likes: %d kept, %d up; only a person puts one up", kept(), up())
	}
	for _, want := range []string{"Bearer sk-test", `"zdr":true`, `"data_collection":"deny"`, `"require_parameters":true`, `"reasoning":{"effort":"low"}`, `"max_tokens":4000`, "data:image/jpeg;base64,"} {
		if !strings.Contains(*asked, want) {
			t.Errorf("it was asked without %s", want)
		}
	}
	for _, nope := range []string{`"wren`, them, at, `"user":`} {
		if strings.Contains(*asked, nope) {
			t.Errorf("it was told %q", nope)
		}
	}
	h.press(admin, custom("check", them)).hasnt(t, "! photo")

	// Not sure, not its call, or no answer: a person is told and decides.
	for name, c := range map[string]struct {
		say  func(http.ResponseWriter)
		want string
	}{
		"unsure":  {finds("explicit", false), "may be sexual"},
		"a child": {finds("child", true), "may have someone under 18"},
		"down":    {func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }, "couldn't be checked"},
		"refused": {func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"i can't help with wren's face"}}]}`))
		}, "couldn't be checked"},
		"made up": {finds("blind", true), "couldn't be checked"},
		"moved": {func(w http.ResponseWriter) {
			w.Header().Set("Location", at+"/me.jpg")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}, "couldn't be checked"},
	} {
		say, h.m.sent = c.say, sends{}
		send()
		if up() != 0 {
			t.Fatalf("%s: it went up", name)
		}
		h.press(admin, custom("check", them)).has(t, "photo 1 "+c.want)
	}
	if strings.Contains(h.logs.String(), "wren's face") {
		t.Error("what the model said was logged")
	}

	// Plainly bad: nothing is kept, what was there stays, staff aren't asked.
	h.submit(wren, "photos", map[string]any{"photos": upload{}})
	delete(h.rest.sent, staffCh)
	h.m.sent = sends{}
	for _, bad := range []string{"explicit", "gross"} {
		say = finds(bad, true)
		send()
		if last := h.rest.told[len(h.rest.told)-1]; !strings.Contains(last, label(refusals, bad)) || !strings.Contains(last, testConfig.Contact) {
			t.Errorf("%s: told %q", bad, last)
		}
	}
	if kept() != 0 || len(h.rest.sent[staffCh]) != 0 || h.profile(wren).Refused != 0 {
		t.Errorf("%d kept, %d cards, %d strikes", kept(), len(h.rest.sent[staffCh]), h.profile(wren).Refused)
	}
	nobody := newEye("http://127.0.0.1:1", eyeSet{"k", eyeModels})
	if d, refuse, err := nobody.look(t.Context(), snap(64, 64)); d != blind || refuse || err == nil || strings.Contains(err.Error(), "127") {
		t.Errorf("nobody there: %q %v %v", d, refuse, err)
	}
	if d, _, err := nobody.look(t.Context(), []byte("junk")); d != blind || err == nil {
		t.Error("junk was looked at")
	}
}

// TestSettingTheCheck: the keeper alone, a key that works, kept sealed, and
// everyone asked again.
func TestSettingTheCheck(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	h.press(wren, within("notice")).hasnt(t, "openrouter")
	before := noticeVersion()
	say := finds("person", true)
	asked := h.watchedBy(func(w http.ResponseWriter) { say(w) })
	set := func(user snowflake.ID, key, models string, off bool) string {
		h.rest.told = nil
		r := h.submit(user, "eye", map[string]any{"key": key, "models": models, "off": off})
		return r.text + strings.Join(h.rest.told, "")
	}
	says := func(got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("it said %q, want %q", got, want)
		}
	}
	// A server's admin is not who decides where photos go.
	h.press(admin, custom("eye")).has(t, "only skua's keeper")
	says(set(admin, "sk-theirs", "", false), "only skua's keeper")
	h.press(finch, custom("eye"))
	says(set(finch, "", "", false), "needs an openrouter key")
	says(set(finch, "sk-mine", "a/b c/d e/f g/h", false), "up to three")
	says(set(finch, "sk-mine", "nonsense", false), "up to three")
	if *asked != "" {
		t.Error("it was asked before the form made sense")
	}
	for code, want := range map[int]string{401: "doesn't know that key", 402: "no credit", 404: "without keeping them", 500: "usable answer"} {
		say = func(w http.ResponseWriter) { w.WriteHeader(code) }
		says(set(finch, "sk-mine", "", false), want)
	}
	if h.m.eye.Load() != nil || noticeVersion() != before {
		t.Fatal("a key that doesn't work was put to use")
	}

	say = finds("person", true)
	says(set(finch, "sk-mine", "a/b, c/d", false), "✓ photos go to a/b, then c/d")
	says(*asked, "Bearer sk-mine")
	h.run(wren).has(t, "the privacy notice changed")
	h.press(wren, within("notice")).has(t, "openrouter")
	if h.profile(wren).ready() {
		t.Error("she's still dealt without having agreed")
	}
	// A form or button from before the change agrees to nothing.
	old := strconv.Itoa(before)
	h.submit(wren, "join:"+old, yes).has(t, "notice just changed")
	h.press(wren, custom("join", old)).has(t, "the privacy notice changed")
	// Photos already on their way don't go to a check she hadn't agreed to.
	*asked = ""
	ph := []photo{{image: snap(64, 64)}}
	if h.m.glance(t.Context(), h.profile(wren), ph) != -1 || ph[0].doubt != blind || *asked != "" {
		t.Error("her photo was sent without her yes")
	}

	// The key is sealed, never shown, and there after a restart.
	var body []byte
	if err := h.db.QueryRow(t.Context(), `select key || body from lovebird_eye`).Scan(&body); err != nil || strings.Contains(string(body), "sk-mine") {
		t.Errorf("kept as %q, %v", body, err)
	}
	if f, _ := json.Marshal(h.press(finch, custom("eye")).modal); strings.Contains(string(f), "sk-mine") || !strings.Contains(string(f), "a/b, c/d") {
		t.Errorf("the form: %s", f)
	}
	if strings.Contains(h.logs.String(), "sk-mine") || strings.Contains(fmt.Sprint(h.m.Report(guildID)), "sk-mine") {
		t.Error("the key got out")
	}
	newer := testConfig
	newer.Keys = key(9) + "," + testConfig.Keys
	for _, cfg := range []Config{testConfig, newer, {Keys: key(9), Keeper: "a", Contact: "b"}} {
		again, err := New(t.Context(), h.m.log, h.m.guard, h.db, cfg)
		if err != nil || again.eye.Load() == nil || again.eye.Load().key != "sk-mine" || !watched.Load() {
			t.Fatalf("after a restart: %v", err)
		}
		h.m.book = again.book
	}

	says(set(finch, "", "e/f", false), "✓ photos go to e/f")
	if y := h.m.eye.Load(); y.key != "sk-mine" || len(y.models) != 1 {
		t.Error("changing the models lost the key")
	}
	says(set(finch, "", "", true), "✓ the photo check is off")
	var n int
	if err := h.db.QueryRow(t.Context(), `select count(*) from lovebird_eye`).Scan(&n); err != nil || n != 0 || h.m.eye.Load() != nil || noticeVersion() != before {
		t.Errorf("%d rows left, %v", n, err)
	}
}
