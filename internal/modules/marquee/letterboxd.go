package marquee

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// lbBase is Letterboxd; a test serves its own.
var lbBase = "https://letterboxd.com"

// Letterboxd's film pages carry the film's average in schema.org data, the
// same a link preview reads; robots.txt leaves film pages open. skua reads
// one page per film when she fetches the film, and keeps it a week with it.
var (
	lbAverage = regexp.MustCompile(`"ratingValue":\s*([0-9.]+)`)
	lbCount   = regexp.MustCompile(`"ratingCount":\s*([0-9]+)`)
)

// lbPage is the most of a film page skua reads: the rating sits in its head.
const lbPage = 1 << 20

// letterboxd is a film's Letterboxd page and its members' average rating:
// the page found by TMDB id, its address once Letterboxd sent skua there.
// No page, or no rating yet, is no error: the card just goes without.
func (t *tmdb) letterboxd(ctx context.Context, id int64) (page string, avg float64, count int64) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lbBase+"/tmdb/"+strconv.FormatInt(id, 10)+"/", nil)
	if err != nil {
		return "", 0, 0
	}
	req.Header.Set("User-Agent", "skua (https://skua.lol)")
	res, err := t.http.Do(req)
	if err != nil {
		return "", 0, 0
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", 0, 0
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, lbPage))
	if strings.HasPrefix(res.Request.URL.String(), lbBase+"/film/") {
		page = res.Request.URL.String()
	}
	if m := lbAverage.FindSubmatch(body); m != nil {
		avg, _ = strconv.ParseFloat(string(m[1]), 64)
	}
	if m := lbCount.FindSubmatch(body); m != nil {
		count, _ = strconv.ParseInt(string(m[1]), 10, 64)
	}
	if avg <= 0 || avg > 5 {
		avg, count = 0, 0
	}
	return page, avg, count
}

// stars is a rating out of 5 as Letterboxd draws it, to the nearest half:
// "★★★★½".
func stars(r float64) string {
	halves := int(r*2 + 0.5)
	return strings.Repeat("★", halves/2) + strings.Repeat("½", halves%2)
}

// many is a count as a card says it: 6385159 is "6.4m", 12400 "12.4k".
func many(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "m"
	case n >= 1_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e3), ".0") + "k"
	}
	return strconv.FormatInt(n, 10)
}

// ratings is a film's scores line: letterboxd's members, then tmdb's, or ""
// for a film nobody has rated.
func ratings(f Film) string {
	var parts []string
	if f.LBRating > 0 {
		lb := fmt.Sprintf("**letterboxd** %s %.2f", stars(f.LBRating), f.LBRating)
		if f.LBCount > 0 {
			lb += " · " + many(f.LBCount) + " ratings"
		}
		parts = append(parts, lb)
	}
	if f.Score > 0 {
		parts = append(parts, fmt.Sprintf("**tmdb** %.1f/10", f.Score))
	}
	return strings.Join(parts, " · ")
}
