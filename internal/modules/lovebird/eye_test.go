package lovebird

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// watched gives h an automatic check that answers say, and returns what it
// was last asked.
func (h *house) watched(say func(http.ResponseWriter)) *string {
	asked := new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		*asked = r.Header.Get("Authorization") + "\n" + string(raw)
		say(w)
	}))
	h.t.Cleanup(srv.Close)
	h.m.eye = newEye("sk-test", "")
	h.m.eye.url = srv.URL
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
	h.settle(wren, "wren", "woman")
	at := h.camera()
	say := finds("fine", true)
	asked := h.watched(func(w http.ResponseWriter) { say(w) })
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
	for _, want := range []string{"Bearer sk-test", `"zdr":true`, `"data_collection":"deny"`, `"require_parameters":true`, "data:image/jpeg;base64,"} {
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
		say = c.say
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
	h.m.eye.url = "http://127.0.0.1:1"
	if d, refuse, err := h.m.eye.look(t.Context(), snap(64, 64)); d != blind || refuse || err == nil || strings.Contains(err.Error(), "127") {
		t.Errorf("nobody there: %q %v %v", d, refuse, err)
	}
	if d, _, err := h.m.eye.look(t.Context(), []byte("junk")); d != blind || err == nil {
		t.Error("junk was looked at")
	}
}

// TestTurningTheCheckOn asks everyone again, and the notice says so.
func TestTurningTheCheckOn(t *testing.T) {
	h := newHouse(t)
	h.settle(wren, "wren", "woman")
	h.press(wren, within("notice")).hasnt(t, "openrouter")
	cfg := testConfig
	cfg.EyeKey, cfg.EyeModels = "sk-test", "a/b, c/d"
	on, err := New(t.Context(), h.m.log, h.m.guard, h.db, cfg)
	t.Cleanup(func() { noticeVersion = versionOf(false) })
	if err != nil || len(on.eye.models) != 2 {
		t.Fatalf("%v, %v", on, err)
	}
	h.m.eye = on.eye
	h.run(wren).has(t, "the privacy notice changed")
	h.press(wren, within("notice")).has(t, "openrouter")
	if p := h.profile(wren); p.ready() {
		t.Error("she's still dealt without having agreed")
	}
}
