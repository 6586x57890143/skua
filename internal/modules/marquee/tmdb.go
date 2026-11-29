package marquee

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png" // title art is PNG
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Film is a film as the cards show it, from TMDB, the database Letterboxd
// itself is built on.
type Film struct {
	ID       int64    `json:"id"`
	Title    string   `json:"title"`
	Year     int      `json:"year,omitempty"`
	Runtime  int      `json:"runtime,omitempty"` // minutes
	Tagline  string   `json:"tagline,omitempty"`
	Overview string   `json:"overview,omitempty"`
	Genres   []string `json:"genres,omitempty"`
	Director string   `json:"director,omitempty"`
	Cast     []string `json:"cast,omitempty"`
	Poster   string   `json:"poster,omitempty"`   // TMDB path, "/abc.jpg"
	Logo     string   `json:"logo,omitempty"`     // square title art, TMDB path
	Backdrop string   `json:"backdrop,omitempty"` // TMDB path
	Score    float64  `json:"score,omitempty"`    // TMDB's, out of 10
	Trailer  string   `json:"trailer,omitempty"`  // a YouTube key
	// Letterboxd's page for it and its members' average, out of 5.
	LBPage   string  `json:"lb_page,omitempty"`
	LBRating float64 `json:"lb_rating,omitempty"`
}

// Name is "Title (Year)".
func (f Film) Name() string {
	if f.Year == 0 {
		return f.Title
	}
	return f.Title + " (" + strconv.Itoa(f.Year) + ")"
}

// imageBase is where TMDB serves its images; a test serves its own.
var imageBase = "https://image.tmdb.org/t/p/"

// tmdbImage is a TMDB tmdbImage at size ("w342", "w780"), or "" for none.
func tmdbImage(path, size string) string {
	if path == "" {
		return ""
	}
	return imageBase + size + path
}

// ArtURL is the art a card sets beside its text: Discord shows it square,
// so square title art when TMDB has some, which a square shows whole, and
// the poster otherwise.
func (f Film) ArtURL() string {
	if f.Logo != "" {
		return tmdbImage(f.Logo, "w300")
	}
	return f.PosterURL()
}

// PosterURL and BackdropURL are the film's art at the sizes a card shows.
func (f Film) PosterURL() string   { return tmdbImage(f.Poster, "w342") }
func (f Film) BackdropURL() string { return tmdbImage(f.Backdrop, "w1280") }

// Letterboxd is the film's page there, found by its TMDB id, where a member
// logs it.
func (f Film) Letterboxd() string {
	if f.LBPage != "" {
		return f.LBPage
	}
	return "https://letterboxd.com/tmdb/" + strconv.FormatInt(f.ID, 10) + "/"
}

// TrailerURL is the trailer on YouTube, or "".
func (f Film) TrailerURL() string {
	if f.Trailer == "" {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + url.QueryEscape(f.Trailer)
}

// maxBody caps what skua reads of one TMDB answer.
const maxBody = 4 << 20

// tmdb is the TMDB client. A v4 read token (a JWT, with dots) goes as a
// bearer; a v3 key as api_key.
type tmdb struct {
	base string
	key  string
	http *http.Client

	mu    sync.Mutex
	found map[string]searched
}

type searched struct {
	at    time.Time
	films []Film
}

// searchFor is how long a search is kept, and searchKeep how many.
const (
	searchFor  = 10 * time.Minute
	searchKeep = 512
)

func newTMDB(key string) *tmdb {
	return &tmdb{base: "https://api.themoviedb.org/3", key: key, http: &http.Client{Timeout: 10 * time.Second}, found: map[string]searched{}}
}

// errNotFound is a film TMDB doesn't have.
var errNotFound = errors.New("tmdb: no such film")

func (t *tmdb) get(ctx context.Context, path string, q url.Values, v any) error {
	if !strings.Contains(t.key, ".") {
		q.Set("api_key", t.key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	if strings.Contains(t.key, ".") {
		req.Header.Set("Authorization", "Bearer "+t.key)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "skua (https://skua.lol)")
	res, err := t.http.Do(req)
	if err != nil {
		return quiet(path, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return err
	}
	switch {
	case res.StatusCode == http.StatusNotFound:
		return errNotFound
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("tmdb: %s answered %d", path, res.StatusCode)
	}
	return json.Unmarshal(body, v)
}

// quiet is a failed request's error without its URL, which carries a v3
// key in its query: the error goes to the log, the key must not.
func quiet(path string, err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("tmdb: %s: %w", path, ue.Err)
	}
	return err
}

// rawLogo is one of a film's title art images.
type rawLogo struct {
	Path   string  `json:"file_path"`
	Aspect float64 `json:"aspect_ratio"`
	Votes  float64 `json:"vote_average"`
}

// raw is a TMDB movie, search result or detail.
type raw struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	ReleaseDate string  `json:"release_date"`
	Runtime     int     `json:"runtime"`
	Tagline     string  `json:"tagline"`
	Overview    string  `json:"overview"`
	PosterPath  string  `json:"poster_path"`
	Backdrop    string  `json:"backdrop_path"`
	VoteAverage float64 `json:"vote_average"`
	Adult       bool    `json:"adult"`
	Genres      []struct {
		Name string `json:"name"`
	} `json:"genres"`
	Credits struct {
		Cast []struct {
			Name string `json:"name"`
		} `json:"cast"`
		Crew []struct {
			Name string `json:"name"`
			Job  string `json:"job"`
		} `json:"crew"`
	} `json:"credits"`
	Images struct {
		Logos []rawLogo `json:"logos"`
	} `json:"images"`
	Videos struct {
		Results []struct {
			Site     string `json:"site"`
			Type     string `json:"type"`
			Key      string `json:"key"`
			Official bool   `json:"official"`
		} `json:"results"`
	} `json:"videos"`
}

func (r raw) film() Film {
	f := Film{ID: r.ID, Title: r.Title, Runtime: r.Runtime, Tagline: r.Tagline, Overview: r.Overview, Poster: r.PosterPath, Backdrop: r.Backdrop, Score: r.VoteAverage}
	if len(r.ReleaseDate) >= 4 {
		f.Year, _ = strconv.Atoi(r.ReleaseDate[:4])
	}
	for _, g := range r.Genres {
		f.Genres = append(f.Genres, strings.ToLower(g.Name))
	}
	for _, c := range r.Credits.Crew {
		if c.Job == "Director" {
			f.Director = c.Name
			break
		}
	}
	for _, c := range r.Credits.Cast {
		if len(f.Cast) == 3 {
			break
		}
		f.Cast = append(f.Cast, c.Name)
	}

	// An official YouTube trailer first, then any trailer, then a teaser.
	best := 0
	for _, v := range r.Videos.Results {
		if v.Site != "YouTube" || v.Key == "" {
			continue
		}
		rank := 0
		switch {
		case v.Type == "Trailer" && v.Official:
			rank = 3
		case v.Type == "Trailer":
			rank = 2
		case v.Type == "Teaser":
			rank = 1
		}
		if rank > best {
			best, f.Trailer = rank, v.Key
		}
	}
	return f
}

// search is up to 8 films for what was typed, kept a while so the list
// answers at once while a member types on.
func (t *tmdb) search(ctx context.Context, q string) ([]Film, error) {
	q = strings.ToLower(strings.Join(strings.Fields(q), " "))
	if q == "" {
		return nil, nil
	}
	now := time.Now()
	t.mu.Lock()
	if s, ok := t.found[q]; ok && now.Sub(s.at) < searchFor {
		t.mu.Unlock()
		return s.films, nil
	}
	t.mu.Unlock()
	var out struct {
		Results []raw `json:"results"`
	}
	if err := t.get(ctx, "/search/movie", url.Values{"query": {q}, "include_adult": {"false"}}, &out); err != nil {
		return nil, err
	}
	var films []Film
	for _, r := range out.Results {
		if r.Adult || r.Title == "" {
			continue
		}
		films = append(films, r.film())
		if len(films) == 8 {
			break
		}
	}
	t.mu.Lock()
	// ponytail: dropped whole when full, an LRU if searches ever churn it.
	if len(t.found) >= searchKeep {
		clear(t.found)
	}
	t.found[q] = searched{at: now, films: films}
	t.mu.Unlock()
	return films, nil
}

// film is one film in full: credits, trailer and title art included.
func (t *tmdb) film(ctx context.Context, id int64) (Film, error) {
	var r raw
	if err := t.get(ctx, "/movie/"+strconv.FormatInt(id, 10), url.Values{"append_to_response": {"credits,videos,images"}, "include_image_language": {"en,null"}}, &r); err != nil {
		return Film{}, err
	}
	if r.ID == 0 || r.Adult {
		return Film{}, errNotFound
	}
	f := r.film()
	f.Logo = t.squareArt(ctx, r)
	return f, nil
}

// squareArt is the film's title art near square (3:4 to 4:3), which a
// square shows whole where a wide logo would be cut as the poster is: the
// best voted of the first three that read on Discord's dark cards, "" for
// none.
func (t *tmdb) squareArt(ctx context.Context, r raw) string {
	logos := slices.Clone(r.Images.Logos)
	logos = slices.DeleteFunc(logos, func(l rawLogo) bool { return l.Aspect < 0.75 || l.Aspect > 4.0/3 })
	slices.SortStableFunc(logos, func(a, b rawLogo) int { return cmp.Compare(b.Votes, a.Votes) })
	for _, l := range logos[:min(3, len(logos))] {
		b, err := t.art(ctx, tmdbImage(l.Path, "w92"))
		if err == nil && readsOnDark(b) {
			return l.Path
		}
	}
	return ""
}

// readsOnDark is whether a transparent logo shows on a dark card: the
// pixels it draws are bright enough on average. Black lettering doesn't.
func readsOnDark(b []byte) bool {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return false
	}
	var sum, n float64
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a < 0x8000 {
				continue
			}
			sum += (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / float64(a)
			n++
		}
	}
	return n > 0 && sum/n >= 0.35
}

// art is an image's bytes, for an event's cover: at most 4 MB, a JPEG.
func (t *tmdb) art(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "skua (https://skua.lol)")
	res, err := t.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tmdb: art answered %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxBody))
}
