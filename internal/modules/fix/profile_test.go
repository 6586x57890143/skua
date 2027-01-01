package fix

import (
	"errors"
	"net/http"
	"testing"
)

func TestXHandle(t *testing.T) {
	for in, want := range map[string]string{
		"jack": "jack", "@Jack": "jack", " https://x.com/Jack/ ": "jack", "twitter.com/a_b": "a_b", "https://www.x.com/jack": "jack",
		"": "", "two words": "", "https://x.com/jack/status/1": "", "https://evil.example/jack": "", "sixteencharacter": "", "../user": "",
	} {
		if got, ok := XHandle(in); got != want || ok != (want != "") {
			t.Errorf("%q reads as %q", in, got)
		}
	}
}

func TestProfile(t *testing.T) {
	type answer struct {
		status int
		body   string
	}
	var fx, vx answer
	var asked []string
	a := apiFor(t, func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		say := fx
		if r.URL.Host == "api.vxtwitter.com" {
			say = vx
		}
		res := response(say.body)
		res.StatusCode = say.status
		return res, nil
	})
	missing := answer{404, `{"error":"User not found."}`}

	fx, vx = answer{200, `{"user":{"name":"A [bird]","screen_name":"A_Bird","description":"hello @everyone","followers":12400,"avatar_url":"https://pbs.example/a_normal.jpg","banner_url":"http://plain.example/b"}}`}, missing
	p, err := a.Profile(t.Context(), "@a_bird")
	if err != nil || len(asked) != 1 || asked[0] != "https://api.fxtwitter.com/a_bird" {
		t.Fatal(asked, err)
	}
	if p.Name != `A \[bird\]` || p.Handle != `A\_Bird` || p.URL != "https://x.com/A_Bird" || p.Followers == "12400" || p.Followers == "" || p.Avatar != "https://pbs.example/a_400x400.jpg" || p.Banner != "" || p.Bio == "" {
		t.Fatalf("%+v", p)
	}

	// The first service denies an account the second has.
	fx, vx = missing, answer{200, `{"name":" ","screen_name":"a_bird","description":"","followers_count":7,"profile_image_url":"https://pbs.example/b_normal.png"}`}
	if p, err = a.Profile(t.Context(), "a_bird"); err != nil || p.Name != `a\_bird` || p.Followers != "7" || p.Avatar != "https://pbs.example/b_400x400.png" {
		t.Fatalf("%+v %v", p, err)
	}

	for name, c := range map[string]struct {
		fx, vx answer
		none   bool
	}{
		"both say no":         {missing, missing, true},
		"empty answers":       {answer{200, `{}`}, answer{200, `{}`}, true},
		"the second is down":  {missing, answer{500, ``}, false},
		"down, then a denial": {answer{500, ``}, missing, true},
	} {
		fx, vx = c.fx, c.vx
		if _, err := a.Profile(t.Context(), "a_bird"); err == nil || errors.Is(err, ErrNoAccount) != c.none {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err = a.Profile(t.Context(), "../x"); !errors.Is(err, ErrNoAccount) {
		t.Fatal(err)
	}
}
