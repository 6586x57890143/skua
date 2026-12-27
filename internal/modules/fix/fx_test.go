package fix

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The bitrates are X's own. At 155.8s the 1080p is the 172 MB video Discord
// wouldn't load.
func TestVideoFitsWhatDiscordLoads(t *testing.T) {
	const v = `{"type":"video","url":"https://cdn.example/1080.mp4","thumbnail_url":"%s","duration":%g,"formats":[
		{"container":"m3u8","url":"https://cdn.example/hls"},
		{"container":"mp4","bitrate":10368000,"url":"https://cdn.example/1080.mp4"},
		{"container":"mp4","bitrate":256000,"url":"https://cdn.example/270.mp4"},
		{"container":"mp4","bitrate":2176000,"url":"https://cdn.example/720.mp4"}]}`
	const thumb = "https://cdn.example/thumb.jpg"
	l, _ := Parse("https://x.com/foo/status/123")
	for _, tc := range []struct {
		name, thumb, want string
		seconds           float64
		note              bool
	}{
		{"short", thumb, "1080.mp4", 30, false},
		{"unknown length", thumb, "1080.mp4", 0, false},
		{"1080p too big", thumb, "720.mp4", 155.8, false},
		{"only the smallest fits", thumb, "270.mp4", 1200, false},
		{"nothing fits", thumb, "thumb.jpg", 7200, true},
		{"nothing fits, no thumbnail", "", "270.mp4", 7200, false},
	} {
		video := fmt.Sprintf(v, tc.thumb, tc.seconds)
		for where, body := range map[string]string{
			"post":  `"media":{"all":[` + video + `]}`,
			"quote": `"quote":{"id":"9","text":"q","media":{"all":[` + video + `]}}`,
		} {
			t.Run(tc.name+"/"+where, func(t *testing.T) {
				a := apiFor(t, func(*http.Request) (*http.Response, error) {
					return response(`{"code":200,"status":{"id":"123","text":"hi",` + body + `}}`), nil
				})
				p, err := a.Resolve(context.Background(), l)
				if err != nil {
					t.Fatal(err)
				}
				media := p.Media
				if where == "quote" {
					media = p.Sections[0].Media
				}
				if len(media) != 1 || !strings.HasSuffix(media[0].URL, "/"+tc.want) || (p.Context != "") != tc.note {
					t.Fatalf("want %s, note %t: %+v %q", tc.want, tc.note, media, p.Context)
				}
			})
		}
	}
}
