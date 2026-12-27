package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- TVDB: episode numbers with the owner's own key ----------
//
// The owner asked for TVDB (9 December 2026) with their own API key and
// subscriber PIN, kept in Windows' Credential Manager like the TMDB key. TVDB
// is a third opinion on how a season is numbered, beside TMDB and TVmaze: on
// the Plex names tab the three are compared side by side and the owner picks
// which one each show and season follows (remembered, as "tvdb" in
// tvNumbering). TVDB's aired order (season type "official"; the series' default
// order when TVDB has no aired order for it) is the one Plex's TVDB ordering
// uses. Films stay on TMDB, and TVDB is never asked without a key.
//
// Since 1.50.0 a show can also be looked up on TVDB altogether (the owner's
// request, 9 December 2026): chosen per show in the queue or the "Which one?"
// window and remembered (tvAgents); then the show's name, year, poster, episode
// titles, dates, descriptions and the NFO all come from TVDB (tvdbDetails).

var tvdbAPI = "https://api4.thetvdb.com/v4"

var tvdbClient = &http.Client{Timeout: 20 * time.Second}

// tvdbAuth is the key and PIN to log in with ("" key: TVDB is not used).
type tvdbAuth struct{ Key, PIN string }

func (a tvdbAuth) on() bool { return a.Key != "" }

var errTVDBLogin = errors.New("TVDB did not accept the key or PIN (check both in Settings, ⚙)")

// tvdb keeps the login (a token lasts a month; a new one is asked for when it
// is refused), the shows found and the episodes read.
var tvdb = struct {
	mu     sync.Mutex
	tokens map[tvdbAuth]string
	shows  map[string]int       // "tmdb:<id>" or "name:<query>" → TVDB's series number (0: not found)
	at     map[string]time.Time // when a show was looked up, so "not found" is asked again later
	eps    map[string][]tvmazeEp
	all    map[string][]tvdbEpisode   // a show's whole translated list, by show, language and order
	series map[string]*tvdbSeriesInfo // by show and language
}{tokens: map[tvdbAuth]string{}, shows: map[string]int{}, at: map[string]time.Time{}, eps: map[string][]tvmazeEp{},
	all: map[string][]tvdbEpisode{}, series: map[string]*tvdbSeriesInfo{}}

// tvdbForget empties what was read from TVDB (the tests start clean with it).
func tvdbForget() {
	tvdb.mu.Lock()
	defer tvdb.mu.Unlock()
	tvdb.tokens, tvdb.shows, tvdb.at = map[tvdbAuth]string{}, map[string]int{}, map[string]time.Time{}
	tvdb.eps, tvdb.all, tvdb.series = map[string][]tvmazeEp{}, map[string][]tvdbEpisode{}, map[string]*tvdbSeriesInfo{}
}

// tvdbLogin asks TVDB for a token.
func tvdbLogin(ctx context.Context, a tvdbAuth) (string, error) {
	body := map[string]string{"apikey": a.Key}
	if a.PIN != "" {
		body["pin"] = a.PIN
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", tvdbAPI+"/login", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Keep the Light (Plex file names)")
	resp, err := tvdbClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach TVDB: %v", shortNetErr(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized: // TVDB's answer to a wrong key or PIN
		return "", errTVDBLogin
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("TVDB answered %s", resp.Status)
	}
	var r struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Data.Token == "" {
		return "", fmt.Errorf("TVDB's answer to the login could not be read")
	}
	return r.Data.Token, nil
}

// tvdbToken is the remembered token, or a new one (fresh=true: always a new one).
func tvdbToken(ctx context.Context, a tvdbAuth, fresh bool) (string, error) {
	tvdb.mu.Lock()
	t := tvdb.tokens[a]
	tvdb.mu.Unlock()
	if t != "" && !fresh {
		return t, nil
	}
	t, err := tvdbLogin(ctx, a)
	if err != nil {
		return "", err
	}
	tvdb.mu.Lock()
	tvdb.tokens[a] = t
	tvdb.mu.Unlock()
	return t, nil
}

// tvdbGet fetches one API path into out. found=false: TVDB has no such entry.
// A refused token is replaced once; a busy TVDB is asked again after a pause.
func tvdbGet(ctx context.Context, a tvdbAuth, path string, out any) (found bool, err error) {
	if !a.on() {
		return false, errors.New("no TVDB key")
	}
	relogged := false
	for try := 0; ; try++ {
		tok, err := tvdbToken(ctx, a, false)
		if err != nil {
			return false, err
		}
		req, err := http.NewRequestWithContext(ctx, "GET", tvdbAPI+path, nil)
		if err != nil {
			return false, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Keep the Light (Plex file names)")
		resp, err := tvdbClient.Do(req)
		if err != nil {
			return false, fmt.Errorf("could not reach TVDB: %v", shortNetErr(err))
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusUnauthorized && !relogged: // the token ran out: log in again, once
			relogged = true
			if _, err := tvdbToken(ctx, a, true); err != nil {
				return false, err
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized:
			return false, errTVDBLogin
		case resp.StatusCode == http.StatusNotFound:
			return false, nil
		case resp.StatusCode == http.StatusTooManyRequests && try < 3:
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(time.Duration(2<<try) * time.Second):
			}
			continue
		case resp.StatusCode != http.StatusOK:
			return false, fmt.Errorf("TVDB answered %s", resp.Status)
		}
		if err := json.Unmarshal(body, out); err != nil {
			return false, fmt.Errorf("TVDB's answer could not be read")
		}
		return true, nil
	}
}

// tvdbTest checks a key and PIN by logging in with them.
func tvdbTest(ctx context.Context, a tvdbAuth) error {
	if !a.on() {
		return errors.New("type your TVDB API key first")
	}
	_, err := tvdbToken(ctx, a, true)
	return err
}

// tvdbShow finds a show on TVDB: by the TVDB number TMDB lists for it, else by
// name. 0 = not found.
func tvdbShow(ctx context.Context, a tvdbAuth, tmdbKey string, tmdbID int, name string) (int, error) {
	k := "name:" + strings.ToLower(name)
	if tmdbID != 0 {
		k = fmt.Sprintf("tmdb:%d", tmdbID)
	}
	tvdb.mu.Lock()
	id, ok := tvdb.shows[k]
	fresh := time.Since(tvdb.at[k]) < 30*time.Minute
	tvdb.mu.Unlock()
	if ok && (id != 0 || fresh) {
		return id, nil
	}
	id = 0
	if tmdbID != 0 && tmdbKey != "" {
		id = tmdbToTVDB(ctx, tmdbKey, tmdbID)
	}
	if id == 0 && name != "" {
		hits, err := tvdbSearchRaw(ctx, a, name, "", 5)
		if err != nil {
			return 0, err
		}
		id = tvdbSearchPick(hits, name)
	}
	tvdb.mu.Lock()
	tvdb.shows[k], tvdb.at[k] = id, time.Now()
	tvdb.mu.Unlock()
	return id, nil
}

// tmdbToTVDB is the TVDB number TMDB lists for one of its shows (0: none, or TMDB not reachable).
func tmdbToTVDB(ctx context.Context, tmdbKey string, tmdbID int) int {
	var ext struct {
		TVDB int `json:"tvdb_id"`
	}
	if tmdbID == 0 || tmdbKey == "" || tmdbGet(ctx, tmdbKey, fmt.Sprintf("/tv/%d/external_ids", tmdbID), nil, &ext) != nil {
		return 0
	}
	return ext.TVDB
}

// flexText reads a value TVDB documents as text even when it arrives as a
// number or as nothing, so one odd field cannot spoil a whole answer.
type flexText string

func (f *flexText) UnmarshalJSON(b []byte) error {
	var s string
	switch t := strings.TrimSpace(string(b)); {
	case t == "null" || t == "":
	case strings.HasPrefix(t, `"`):
		if err := json.Unmarshal(b, &s); err != nil {
			return nil
		}
	case strings.HasPrefix(t, "{") || strings.HasPrefix(t, "["):
	default:
		s = t // a number
	}
	*f = flexText(strings.TrimSpace(s))
	return nil
}

// flexNames reads a list of names (text, or records with a "name"); anything else is left out.
type flexNames []string

func (f *flexNames) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	for _, r := range raw {
		var s string
		var o struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(r, &s) == nil && s != "" {
			*f = append(*f, s)
		} else if json.Unmarshal(r, &o) == nil && o.Name != "" {
			*f = append(*f, o.Name)
		}
	}
	return nil
}

// flexByLang reads texts by language ({"eng": "...", ...}); anything else is left out.
type flexByLang map[string]string

func (f *flexByLang) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	m := flexByLang{}
	for k, v := range raw {
		var s string
		if json.Unmarshal(v, &s) == nil {
			m[k] = s
		}
	}
	*f = m
	return nil
}

// tvdbHit is one result of TVDB's search.
type tvdbHit struct {
	TVDBID       flexText   `json:"tvdb_id"`
	ID           flexText   `json:"id"` // "series-12345"
	Name         flexText   `json:"name"`
	Year         flexText   `json:"year"`
	FirstAir     flexText   `json:"first_air_time"`
	Overview     flexText   `json:"overview"`
	Thumbnail    flexText   `json:"thumbnail"`
	ImageURL     flexText   `json:"image_url"`
	Translations flexByLang `json:"translations"` // the name, by language
	Overviews    flexByLang `json:"overviews"`
	Aliases      flexNames  `json:"aliases"`
}

var reTrailingParen = regexp.MustCompile(`\s*\([^()]*\)\s*$`)

// named: the series goes by that name (its own, a translation or an alias).
// TVDB tells shows of one name apart with an ending such as "(US)" or "(2005)",
// which a file's name rarely has, so a name also counts without it.
func (h tvdbHit) named(query string) bool {
	q := normTitle(query)
	if q == "" {
		return false
	}
	names := append([]string{string(h.Name)}, h.Aliases...)
	for _, t := range h.Translations {
		names = append(names, t)
	}
	for _, n := range names {
		if normTitle(n) == q || normTitle(reTrailingParen.ReplaceAllString(n, "")) == q {
			return true
		}
	}
	return false
}

// tvdbAutoMatch picks the one clear result of a TVDB search for a file's show,
// or none: the only series that goes by the name searched for (and is of that
// year, when the file's name has one). TVDB's search also lists loosely
// related shows, so a lone result still has to be named so.
func tvdbAutoMatch(hits []tvdbHit, g tmdbGuess) *tvdbHit {
	var hit *tvdbHit
	n := 0
	for i := range hits {
		h := &hits[i]
		year := string(h.Year)
		if year == "" {
			year = yearOf(string(h.FirstAir))
		}
		if h.num() != 0 && h.named(g.Query) && (g.Year == "" || year == "" || year == g.Year) {
			if n++; n == 1 {
				hit = h
			}
		}
	}
	if n == 1 {
		return hit
	}
	return nil
}

// num is the series' TVDB number.
func (h tvdbHit) num() int {
	s := string(h.TVDBID)
	if s == "" {
		s = strings.TrimPrefix(string(h.ID), "series-")
	}
	n, _ := strconv.Atoi(s)
	return n
}

// tvdbSearchRaw asks TVDB's search for series by name (and year, when given).
func tvdbSearchRaw(ctx context.Context, a tvdbAuth, name, year string, limit int) ([]tvdbHit, error) {
	q := url.Values{"type": {"series"}, "limit": {strconv.Itoa(limit)}, "query": {name}}
	if _, err := strconv.Atoi(year); err == nil && len(year) == 4 {
		q.Set("year", year)
	}
	var r struct {
		Data []tvdbHit `json:"data"`
	}
	if _, err := tvdbGet(ctx, a, "/search?"+q.Encode(), &r); err != nil {
		return nil, err
	}
	return r.Data, nil
}

// tvdbSearchPick: the series whose name matches the one searched for (the
// first such), else the first result.
func tvdbSearchPick(res []tvdbHit, name string) int {
	for _, h := range res {
		if titleKey(string(h.Name)) == titleKey(name) {
			if n := h.num(); n != 0 {
				return n
			}
		}
	}
	for _, h := range res {
		if n := h.num(); n != 0 {
			return n
		}
	}
	return 0
}

// tvdbSearchShows lists the shows TVDB has by a name (at most 8), as the
// searches show them: kind "tvdb", the name and description in the chosen
// language where TVDB has them. thumbs: with small posters (for a list on the page).
func tvdbSearchShows(ctx context.Context, a tvdbAuth, query, year string, thumbs bool) ([]tmdbResult, error) {
	hits, err := tvdbSearchRaw(ctx, a, query, year, 8)
	if err != nil {
		return nil, err
	}
	lang := tvdbLang()
	var out []tmdbResult
	for _, h := range hits {
		id := h.num()
		if id == 0 || len(out) == 8 {
			continue
		}
		it := tmdbResult{ID: id, Kind: "tvdb", Title: string(h.Name), Year: string(h.Year), Overview: string(h.Overview)}
		if t := strings.TrimSpace(h.Translations[lang]); t != "" {
			it.Title = t
		}
		if o := strings.TrimSpace(h.Overviews[lang]); o != "" {
			it.Overview = o
		}
		if it.Year == "" {
			it.Year = yearOf(string(h.FirstAir))
		}
		if u := tvdbImageURL(string(h.Thumbnail)); thumbs && u != "" {
			if b, mime, err := tvmazeImage(ctx, u, 1<<20); err == nil && len(b) > 0 {
				it.Thumb = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
			}
		}
		out = append(out, it)
	}
	return out, nil
}

var tvdbArtworks = "https://artworks.thetvdb.com"

// tvdbImageURL is a picture's full address (older records give only its path).
func tvdbImageURL(u string) string {
	if strings.HasPrefix(u, "/") {
		return tvdbArtworks + u
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	return ""
}

// tvdbSeriesInfo is what TVDB says about a show, in the chosen language where it has it.
type tvdbSeriesInfo struct {
	ID          int
	Name        string
	Overview    string
	FirstAired  string
	Year        string
	Image       string         // the poster
	SeasonImage map[int]string // each season's poster (aired order), where TVDB has one
	Slug        string
	Animation   bool
	Types       []string // its other episode orders (season types): "dvd", "absolute", "alternate"...
}

// link is the show's page on TVDB.
func (s *tvdbSeriesInfo) link() string {
	if s.Slug != "" {
		return "https://thetvdb.com/series/" + url.PathEscape(s.Slug)
	}
	return fmt.Sprintf("https://thetvdb.com/dereferrer/series/%d", s.ID)
}

// tvdbSeries reads a show from TVDB (remembered while Keep the Light runs).
func tvdbSeries(ctx context.Context, a tvdbAuth, id int) (*tvdbSeriesInfo, error) {
	lang := tvdbLang()
	ck := fmt.Sprintf("%d|%s", id, lang)
	tvdb.mu.Lock()
	cached := tvdb.series[ck]
	tvdb.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	type tr struct {
		Language flexText `json:"language"`
		Name     flexText `json:"name"`
		Overview flexText `json:"overview"`
	}
	var r struct {
		Data struct {
			Name             flexText  `json:"name"`
			Overview         flexText  `json:"overview"`
			FirstAired       flexText  `json:"firstAired"`
			Year             flexText  `json:"year"`
			Image            flexText  `json:"image"`
			Slug             flexText  `json:"slug"`
			OriginalLanguage flexText  `json:"originalLanguage"`
			Genres           flexNames `json:"genres"`
			Seasons          []struct {
				Number flexText `json:"number"`
				Image  flexText `json:"image"`
				Type   struct {
					Type flexText `json:"type"`
				} `json:"type"`
			} `json:"seasons"`
			SeasonTypes []struct {
				Type flexText `json:"type"`
			} `json:"seasonTypes"`
			Translations *struct {
				Names     []tr `json:"nameTranslations"`
				Overviews []tr `json:"overviewTranslations"`
			} `json:"translations"`
		} `json:"data"`
	}
	found, err := tvdbGet(ctx, a, fmt.Sprintf("/series/%d/extended?meta=translations&short=true", id), &r)
	if err != nil {
		return nil, err
	}
	if !found || r.Data.Name == "" {
		return nil, fmt.Errorf("TVDB has no show numbered %d", id)
	}
	d := r.Data
	s := &tvdbSeriesInfo{ID: id, Name: string(d.Name), Overview: string(d.Overview), FirstAired: string(d.FirstAired), Year: string(d.Year),
		Image: tvdbImageURL(string(d.Image)), Slug: string(d.Slug), SeasonImage: map[int]string{}}
	if s.Year == "" {
		s.Year = yearOf(s.FirstAired)
	}
	gotName, gotOverview := string(d.OriginalLanguage) == lang, string(d.OriginalLanguage) == lang
	if d.Translations != nil {
		for _, t := range d.Translations.Names {
			if string(t.Language) == lang && t.Name != "" {
				s.Name, gotName = string(t.Name), true
			}
		}
		for _, t := range d.Translations.Overviews {
			if string(t.Language) == lang && t.Overview != "" {
				s.Overview, gotOverview = string(t.Overview), true
			}
		}
	}
	if !gotName || !gotOverview { // the record came without that translation: ask for it by itself
		var t struct {
			Data tr `json:"data"`
		}
		if ok, err := tvdbGet(ctx, a, fmt.Sprintf("/series/%d/translations/%s", id, lang), &t); errors.Is(err, errTVDBLogin) {
			return nil, err
		} else if err == nil && ok {
			if n := string(t.Data.Name); n != "" && !gotName {
				s.Name = n
			}
			if o := string(t.Data.Overview); o != "" && !gotOverview {
				s.Overview = o
			}
		}
	}
	for _, g := range d.Genres {
		if n := strings.ToLower(g); n == "animation" || n == "anime" {
			s.Animation = true
		}
	}
	types := map[string]bool{}
	for _, x := range d.SeasonTypes {
		types[strings.ToLower(string(x.Type))] = true
	}
	for _, x := range d.Seasons {
		types[strings.ToLower(string(x.Type.Type))] = true
	}
	for t := range types {
		if t != "" && t != "official" && t != "default" {
			s.Types = append(s.Types, t)
		}
	}
	sort.Strings(s.Types)
	for _, x := range d.Seasons { // the aired order's season posters
		n, err := strconv.Atoi(string(x.Number))
		if img := tvdbImageURL(string(x.Image)); err == nil && img != "" && x.Type.Type == "official" {
			s.SeasonImage[n] = img
		}
	}
	tvdb.mu.Lock()
	tvdb.series[ck] = s
	tvdb.mu.Unlock()
	return s, nil
}

var reYearSuffix = regexp.MustCompile(`\s*\((\d{4})\)$`)

// tvdbDetails fills a file in from TVDB alone: the show, or its episode(s)
// (first..last for a double, or one part of a split one), with the season's
// poster (else the show's) saved to coverDir. The episode numbers are TVDB's
// aired order.
func tvdbDetails(ctx context.Context, a tvdbAuth, show, season int, ep tmdbEp, coverDir string) (*tmdbFill, error) {
	return tvdbDetailsFrom(ctx, a, show, season, ep, coverDir, nil)
}

// tvdbDetailsFrom: with list, the season's episodes as another order has them
// (orders.go); the numbers are then that order's, and the poster the show's.
func tvdbDetailsFrom(ctx context.Context, a tvdbAuth, show, season int, ep tmdbEp, coverDir string, list []tvmazeEp) (*tmdbFill, error) {
	s, err := tvdbSeries(ctx, a, show)
	if err != nil {
		return nil, err
	}
	f := &tmdbFill{Title: s.Name, Date: s.FirstAired, Description: s.Overview, Link: s.link(), Animation: s.Animation}
	poster := s.Image
	if season > 0 && s.SeasonImage[season] != "" && list == nil {
		poster = s.SeasonImage[season] // the season's poster suits an episode better
	}
	if season > 0 && ep.First > 0 {
		eps := list
		if eps == nil {
			if eps, err = tvdbSeason(ctx, a, show, season); err != nil {
				return nil, err
			}
		}
		if len(eps) == 0 {
			return nil, fmt.Errorf("TVDB has no season %d of %s", season, s.Name)
		}
		title, air, summary, ok := tvmazeTitle(eps, ep.First, ep.Last)
		if !ok {
			return nil, fmt.Errorf("TVDB has no %s in season %d of %s", ep, season, s.Name)
		}
		if ep.Part > 0 && title != "" {
			title = fmt.Sprintf("%s (part %d)", title, ep.Part)
		}
		nums := fmt.Sprintf("S%02dE%02d", season, ep.First)
		if ep.Last > ep.First {
			nums += fmt.Sprintf("-E%02d", ep.Last)
		}
		f.Title = s.Name + " – " + nums
		if title != "" {
			f.Title += " – " + title
		}
		f.Date, f.Description = air, summary
		plexTitle := title
		if ep.Last > ep.First && strings.Contains(title, " (Parts ") {
			plexTitle = withoutParts(title) // the name stays short: S05E09-E10 already says it is both
		}
		name, year := s.Name, s.Year
		if m := reYearSuffix.FindStringSubmatch(name); m != nil && (year == "" || m[1] == year) {
			name, year = strings.TrimSpace(reYearSuffix.ReplaceAllString(name, "")), m[1] // "Doctor Who (2005)": the year once, not twice
		}
		f.PlexName = plexEpisodeRangeName(name, year, season, ep, plexTitle)
		f.NFO = &nfoDoc{Episodes: tvmazeEpisodesNFO(eps, season, ep.First, ep.Last)}
	}
	if poster != "" && coverDir != "" {
		b, mime, err := tvmazeImage(ctx, poster, 15<<20)
		if err == nil && len(b) > 0 {
			ext := ".jpg"
			if strings.Contains(mime, "png") || strings.HasSuffix(strings.ToLower(poster), ".png") {
				ext = ".png"
			}
			name := filepath.Join(coverDir, fmt.Sprintf("tmdb-tvdb-%d", show)) // "tmdb-": cleaned up with the others
			if season > 0 && poster != s.Image {
				name += fmt.Sprintf("-s%d", season)
			}
			name += ext
			if err = os.MkdirAll(coverDir, 0o755); err == nil {
				err = os.WriteFile(name, b, 0o644)
			}
			if err == nil {
				f.Cover = name
			}
		}
		if err != nil {
			f.Note = "The poster could not be downloaded (" + err.Error() + "); the cover is unchanged."
		}
	}
	return f, nil
}

// tvdbLang is TVDB's three-letter code for the TMDB language setting.
func tvdbLang() string {
	l := tmdbLanguage()
	switch l {
	case "zh-TW":
		return "zhtw"
	case "pt-BR":
		return "pt"
	}
	codes := map[string]string{"en": "eng", "es": "spa", "fr": "fra", "de": "deu", "it": "ita", "pt": "por", "nl": "nld",
		"sv": "swe", "da": "dan", "nb": "nor", "fi": "fin", "pl": "pol", "ru": "rus", "ja": "jpn", "ko": "kor", "zh": "zho"}
	if c, ok := codes[strings.SplitN(l, "-", 2)[0]]; ok {
		return c
	}
	return "eng"
}

type tvdbEpisode struct {
	ID           int     `json:"id"`
	SeasonNumber int     `json:"seasonNumber"`
	Number       int     `json:"number"`
	Absolute     int     `json:"absoluteNumber"` // its number counted straight through the show (0: TVDB has none)
	Name         *string `json:"name"`
	Aired        *string `json:"aired"`
	Runtime      *int    `json:"runtime"`
	Overview     *string `json:"overview"`
}

func strOf(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// tvdbEpisodes reads a series' episodes in aired order, page by page, from
// path ("/series/<id>/episodes/default" with or without a language); season 0:
// every season.
func tvdbEpisodes(ctx context.Context, a tvdbAuth, path string, season int) ([]tvdbEpisode, bool, error) {
	var all []tvdbEpisode
	for page := 0; page < 50; page++ {
		var r struct {
			Data struct {
				Episodes []tvdbEpisode `json:"episodes"`
			} `json:"data"`
			Links struct {
				Next json.RawMessage `json:"next"` // a link, a page number, "" or null
			} `json:"links"`
		}
		q := fmt.Sprintf("%s?page=%d", path, page)
		if season > 0 { // only the version without a language takes a season
			q += fmt.Sprintf("&season=%d", season)
		}
		found, err := tvdbGet(ctx, a, q, &r)
		if err != nil {
			return nil, false, err
		}
		if !found {
			return all, page > 0, nil
		}
		all = append(all, r.Data.Episodes...)
		if len(r.Data.Episodes) == 0 || !tvdbHasNext(r.Links.Next) {
			break
		}
	}
	return all, true, nil
}

// tvdbHasNext: TVDB's "next" names another page.
func tvdbHasNext(next json.RawMessage) bool {
	n := strings.TrimSpace(string(next))
	return n != "" && n != "null" && n != `""` && n != "0"
}

// tvdbOrders are the episode orders asked for, in turn: the aired order, then
// the series' default one (for a show TVDB lists no aired order for).
var tvdbOrders = []string{"official", "default"}

// tvdbSeason lists a season's episodes on TVDB in aired order (specials left
// out), titles in the chosen language where TVDB has them (else as TVDB has
// them), in the same form as TVmaze's so the two compare the same way.
func tvdbSeason(ctx context.Context, a tvdbAuth, show, season int) ([]tvmazeEp, error) {
	lang := tvdbLang()
	ck := fmt.Sprintf("%d|%d|%s", show, season, lang)
	tvdb.mu.Lock()
	cached, ok := tvdb.eps[ck]
	tvdb.mu.Unlock()
	if ok {
		return cached, nil
	}
	var out []tvmazeEp
	for _, order := range tvdbOrders {
		var err error
		if out, err = tvdbSeasonIn(ctx, a, show, season, order, lang); err != nil {
			return nil, err
		}
		if ctx.Err() != nil { // ran out of time: nothing is remembered
			return nil, ctx.Err()
		}
		if len(out) > 0 {
			break
		}
	}
	tvdb.mu.Lock()
	tvdb.eps[ck] = out
	tvdb.mu.Unlock()
	return out, nil
}

// tvdbSeasonIn: one season in one of TVDB's orders.
func tvdbSeasonIn(ctx context.Context, a tvdbAuth, show, season int, order, lang string) ([]tvmazeEp, error) {
	base := fmt.Sprintf("/series/%d/episodes/%s", show, order)
	ak := fmt.Sprintf("%d|%s|%s", show, lang, order)
	tvdb.mu.Lock()
	translated, foundT := tvdb.all[ak] // the whole show in that language, read once
	tvdb.mu.Unlock()
	if !foundT {
		var err error
		translated, foundT, err = tvdbEpisodes(ctx, a, base+"/"+lang, 0)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		} else if errors.Is(err, errTVDBLogin) {
			return nil, err
		} else if err != nil { // no translations to be had: TVDB's own titles below
			translated, foundT = nil, false
		} else if foundT {
			tvdb.mu.Lock()
			tvdb.all[ak] = translated
			tvdb.mu.Unlock()
		}
	}
	names := map[int]tvdbEpisode{} // by TVDB's episode id
	need := !foundT
	for _, e := range translated {
		if e.SeasonNumber == season && e.Number > 0 {
			names[e.ID] = e
			need = need || strOf(e.Name) == ""
		}
	}
	var plain []tvdbEpisode
	if need || len(names) == 0 { // no translation (or some titles missing): TVDB's own titles
		var err error
		if plain, _, err = tvdbEpisodes(ctx, a, base, season); err != nil {
			return nil, err
		}
	}
	byID := map[int]tvmazeEp{}
	add := func(e tvdbEpisode, over bool) {
		if e.SeasonNumber != season || e.Number <= 0 {
			return
		}
		x, had := byID[e.ID]
		if !had {
			x = tvmazeEp{Season: e.SeasonNumber, Number: e.Number}
		}
		if n := strOf(e.Name); n != "" && (over || x.Name == "") {
			x.Name = n
		}
		if o := strOf(e.Overview); o != "" && (over || x.Summary == "") {
			x.Summary = o
		}
		if d := strOf(e.Aired); d != "" && x.Airdate == "" {
			x.Airdate = d
		}
		if e.Runtime != nil && *e.Runtime > 0 && x.Runtime == 0 {
			x.Runtime = float64(*e.Runtime)
		}
		byID[e.ID] = x
	}
	for _, e := range translated {
		add(e, true)
	}
	for _, e := range plain {
		add(e, false)
	}
	out := make([]tvmazeEp, 0, len(byID))
	for _, x := range byID {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out, nil
}

// ---------- the key and PIN, kept like the TMDB key ----------

const (
	tvdbKeyCred = "Keep the Light/TVDB API key"
	tvdbPINCred = "Keep the Light/TVDB PIN"
)

// tvdbAuth is the stored key and PIN (empty key: TVDB is not used).
func (g *guiServer) tvdbAuth() tvdbAuth {
	return tvdbAuth{Key: g.secretPref(tvdbKeyCred, "tvdbKey"), PIN: g.secretPref(tvdbPINCred, "tvdbPin")}
}

func (g *guiServer) setTVDB(key, pin string) error {
	if err := g.setSecretPref(tvdbKeyCred, "tvdbKey", key); err != nil {
		return err
	}
	return g.setSecretPref(tvdbPINCred, "tvdbPin", pin)
}

// secretPref reads a secret from Credential Manager (where there is none, the
// settings file).
func (g *guiServer) secretPref(cred, pref string) string {
	if secretStoreOK() {
		k, _ := readSecret(cred)
		return strings.TrimSpace(k)
	}
	var k string
	_ = json.Unmarshal(g.loadPrefs()[pref], &k)
	return strings.TrimSpace(k)
}

func (g *guiServer) setSecretPref(cred, pref, v string) error {
	v = strings.TrimSpace(v)
	if secretStoreOK() {
		var err error
		if v == "" {
			err = deleteSecret(cred)
		} else {
			err = writeSecret(cred, v)
		}
		return err
	}
	b, _ := json.Marshal(v)
	return g.savePref(pref, b)
}

// tvdbCall answers the window's TVDB requests (Settings).
func (g *guiServer) tvdbCall(ctx context.Context, name string, body []byte) map[string]any {
	var b struct{ Key, PIN string }
	_ = json.Unmarshal(body, &b)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch name {
	case "tvdbKeySet":
		if err := g.setTVDB(b.Key, b.PIN); err != nil {
			return failResult("could not store the TVDB key: " + err.Error())
		}
		return okResult()
	case "tvdbTestKey":
		if err := tvdbTest(ctx, tvdbAuth{Key: strings.TrimSpace(b.Key), PIN: strings.TrimSpace(b.PIN)}); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	}
	return failResult("unknown request")
}

// ---------- a show looked up on TVDB instead of TMDB ----------
//
// The choice is made per show (the queue's TMDB / TVDB switch, or the "Which
// one?" window) and remembered by the show's key (tmdbPickKey), with the TVDB
// series when it was chosen by hand.

type tvAgent struct {
	Agent string `json:"agent"`           // "tvdb" (looked up on TVDB) or "tmdb"
	ID    int    `json:"id,omitempty"`    // the TVDB series chosen by hand for it
	Title string `json:"title,omitempty"` // ... and its name
}

// agentEntries is the remembered choices. Caller must not change the map
// (a change makes a new one).
func (g *guiServer) agentEntries() map[string]tvAgent {
	g.agentsMu.Lock()
	defer g.agentsMu.Unlock()
	return g.agentsLocked()
}

func (g *guiServer) agentsLocked() map[string]tvAgent { // caller holds agentsMu
	if g.agentsC == nil {
		g.agentsC = map[string]tvAgent{}
		_ = json.Unmarshal(g.loadPrefs()["tvAgents"], &g.agentsC)
		if g.agentsC == nil {
			g.agentsC = map[string]tvAgent{}
		}
	}
	return g.agentsC
}

// changeAgents replaces the remembered choices with what change makes of a copy, and saves them.
func (g *guiServer) changeAgents(change func(m map[string]tvAgent)) {
	g.agentsMu.Lock()
	defer g.agentsMu.Unlock()
	old := g.agentsLocked()
	m := make(map[string]tvAgent, len(old)+1)
	for k, v := range old {
		m[k] = v
	}
	change(m)
	g.agentsC = m
	if b, err := json.Marshal(m); err == nil {
		_ = g.savePref("tvAgents", b)
	}
}

// tvAgents: the shows (by key) looked up on TVDB.
func (g *guiServer) tvAgents() map[string]string {
	m := map[string]string{}
	for k, v := range g.agentEntries() {
		if v.Agent == "tvdb" {
			m[k] = "tvdb"
		}
	}
	return m
}

// tvdbPicks: the TVDB series chosen by hand, by show key.
func (g *guiServer) tvdbPicks() map[string]tmdbPick {
	m := map[string]tmdbPick{}
	for k, v := range g.agentEntries() {
		if v.ID != 0 {
			m[k] = tmdbPick{Kind: "tvdb", ID: v.ID, Title: v.Title}
		}
	}
	return m
}

// setTVAgent remembers where a show is looked up ("tvdb" or "tmdb") and, with
// pick, the TVDB series chosen for it.
func (g *guiServer) setTVAgent(key, agent string, pick *tmdbPick) {
	if key == "" {
		return
	}
	g.changeAgents(func(m map[string]tvAgent) {
		if len(m) >= 1000 { // a long list is never needed; start again rather than grow without end
			for k := range m {
				delete(m, k)
			}
		}
		e := m[key]
		e.Agent = agent
		if pick != nil {
			e.ID, e.Title = pick.ID, pick.Title
		}
		m[key] = e
	})
}

// forgetTVDBPicks forgets the TVDB series chosen by hand (the shows stay on TVDB).
func (g *guiServer) forgetTVDBPicks() {
	g.changeAgents(func(m map[string]tvAgent) {
		for k, v := range m {
			if v.Agent == "tvdb" {
				m[k] = tvAgent{Agent: "tvdb"}
			} else {
				delete(m, k)
			}
		}
	})
}

// lookup notes begin with the source's name: "TMDB: ..." or "TVDB: ...".
func isLookupNote(note string) bool {
	return strings.HasPrefix(note, "TMDB: ") || strings.HasPrefix(note, "TVDB: ")
}

func noteNeedsMatch(note string) bool {
	return strings.HasPrefix(note, "TMDB: needs a match") || strings.HasPrefix(note, "TVDB: needs a match")
}

func noteNothingFound(note string) bool {
	return strings.HasPrefix(note, "TMDB: nothing found") || strings.HasPrefix(note, "TVDB: nothing found")
}

// lookingUpNote is the note of a file being looked up.
func lookingUpNote(agent string) string {
	if agent == "tvdb" {
		return "TVDB: looking up…"
	}
	return "TMDB: looking up…"
}

// resolveTVDB settles which TVDB series a file's show is, for a show looked up
// on TVDB: the one chosen by hand; else the one TMDB lists for the TMDB match
// chosen by hand; else the one clear result of TVDB's search; else, when that
// search is not clear, the one TMDB lists for a clear TMDB match.
func (lk *tmdbLookup) resolveTVDB(ctx context.Context, gs tmdbGuess, pk string) *tmdbFound {
	if fd := lk.foundTVDB[pk]; fd != nil {
		return fd
	}
	fd := &tmdbFound{}
	p, picked := lk.picks[pk]
	switch tp, ok := lk.tvdbPicks[pk]; {
	case picked && p.Kind == "tvdb": // chosen just now
		fd.hit, fd.remembered = &tmdbResult{ID: p.ID, Kind: "tvdb", Title: p.Title}, true
	case ok:
		fd.hit, fd.remembered = &tmdbResult{ID: tp.ID, Kind: "tvdb", Title: tp.Title}, true
	default:
		if picked && p.Kind == "tv" {
			if id := tmdbToTVDB(ctx, lk.key, p.ID); id != 0 {
				fd.hit, fd.remembered = &tmdbResult{ID: id, Kind: "tvdb", Title: p.Title}, true
				break
			}
		}
		if gs.Query == "" {
			break
		}
		res, err := tvdbSearchRaw(ctx, lk.tvdb, gs.Query, gs.Year, 8)
		if err == nil && len(res) == 0 && gs.Year != "" { // the year in a name is sometimes off by one
			res, err = tvdbSearchRaw(ctx, lk.tvdb, gs.Query, "", 8)
		}
		fd.err, fd.n = err, len(res)
		if err != nil {
			break
		}
		if h := tvdbAutoMatch(res, gs); h != nil {
			fd.hit = &tmdbResult{ID: h.num(), Kind: "tvdb", Title: string(h.Name), Year: string(h.Year)}
		}
		if fd.hit == nil && fd.n > 0 && lk.key != "" {
			// no clear one on TVDB: TMDB may have one clear match, and lists its TVDB number
			if tres, terr := tmdbSearch(ctx, lk.key, "tv", gs.Query, gs.Year); terr == nil {
				if th := tmdbAutoMatch(tres, gs); th != nil && th.Kind == "tv" && normTitle(th.Title) == normTitle(gs.Query) {
					if id := tmdbToTVDB(ctx, lk.key, th.ID); id != 0 {
						fd.hit = &tmdbResult{ID: id, Kind: "tvdb", Title: th.Title, Year: th.Year}
					}
				}
			}
		}
	}
	if fd.err == nil || ctx.Err() == nil { // a timeout is not remembered: the next file tries again
		if lk.foundTVDB == nil {
			lk.foundTVDB = map[string]*tmdbFound{}
		}
		lk.foundTVDB[pk] = fd
	}
	return fd
}

// fileTVDB fills a file in from TVDB (its show is looked up there): the note
// for the list, and the metadata when the show was settled.
func (lk *tmdbLookup) fileTVDB(ctx context.Context, input string, gs tmdbGuess, pk string) (string, *MetaEdit) {
	if !lk.tvdb.on() {
		return "TVDB: this show is set to be looked up on TVDB, but there is no TVDB key in Settings (⚙). Add the key, or switch the show to TMDB.", nil
	}
	fd := lk.resolveTVDB(ctx, gs, pk)
	if fd.err != nil {
		return "TVDB: " + fd.err.Error(), nil
	}
	hit := fd.hit
	if hit == nil {
		if gs.Query == "" {
			return "TVDB: needs a match (no title in the file name; choose it, or use Edit)", nil
		}
		if fd.n == 0 {
			return "TVDB: nothing found for \"" + gs.Query + "\" (choose it with another spelling, or switch the show to TMDB)", nil
		}
		return fmt.Sprintf("TVDB: needs a match (%d possible results for \"%s\"; choose it, and the other files of that title follow)", fd.n, gs.Query), nil
	}
	ep := tmdbEp{First: gs.Episode, Last: gs.Episode2}
	if _, renumbered := lk.shifts["fixed|"+strings.ToLower(input)]; gs.Kind == "tv" && !renumbered {
		ep = mapEpisode(gs.Episode, gs.Episode2, lk.shifts[shiftKey(pk, gs.Season)]) // double / split episodes marked on the Plex names tab
	}
	season := gs.Season
	if gs.Kind != "tv" {
		season, ep = 0, tmdbEp{}
	}
	var f *tmdbFill
	var err error
	ordered, ordNote := false, "" // the show is read or named in another order than the aired one (orders.go)
	if gs.Kind == "tv" {
		var oep tmdbEp
		if f, oep, ordNote, ordered, err = lk.orderedTVDB(ctx, gs, pk, hit.ID); err != nil {
			return "TVDB: " + err.Error(), nil
		}
		if ordered {
			ep = oep
		} else {
			ep = tmdbEp{First: gs.Episode, Last: gs.Episode2}
			if _, renumbered := lk.shifts["fixed|"+strings.ToLower(input)]; !renumbered {
				ep = mapEpisode(gs.Episode, gs.Episode2, lk.shifts[shiftKey(pk, gs.Season)])
			}
		}
	}
	if !ordered {
		if f, err = tvdbDetails(ctx, lk.tvdb, hit.ID, season, ep, lk.coverDir); err != nil {
			return "TVDB: " + err.Error(), nil
		}
	}
	m := &MetaEdit{Tags: map[string]string{}, Cover: f.Cover}
	for k, v := range map[string]string{"title": f.Title, "date": f.Date, "description": f.Description} {
		if v != "" { // nothing from TVDB: the file's own stays
			m.Tags[k] = v
		}
	}
	m.plexName, m.nfo = f.PlexName, f.NFO
	m.tvID, m.tmdbEp, m.tvdbID = 0, ep, hit.ID
	what := f.Title
	if gs.Kind == "tv" && !ordered && (ep.First != gs.Episode || ep.Last != gs.Episode2 || ep.Part > 0) {
		what += " (" + ep.String() + " on TVDB)"
	}
	if ordNote != "" {
		what += " (" + ordNote + ")"
	}
	if f.Note != "" {
		what += " (" + strings.TrimSuffix(f.Note, ".") + ")"
	}
	if fd.remembered {
		return "TVDB: " + what + " (as matched before; check it with Edit)", m
	}
	return "TVDB: " + what + " (check it with Edit)", m
}

// setShowAgent switches a show to TVDB or back to TMDB: the choice is
// remembered, and what the Plex names tab worked out for the show against the
// other source (double episodes marked or suggested, numbering questions) is
// dropped, as the two can number a season differently.
func (g *guiServer) setShowAgent(key, agent string, pick *tmdbPick) {
	g.setTVAgent(key, agent, pick)
	g.mu.Lock()
	for _, it := range g.q.items {
		if it.ShowKey == key {
			it.showDone = false // its name may be the other source's now
		}
	}
	g.mu.Unlock()
	g.renForgetShow(key)
}

// queueAgent: the switch on a queued episode. Its show is looked up on TVDB
// (or TMDB again) from now on, and the show's waiting episodes, here and on
// the Plex names tab, are looked up again there. Files whose title was typed
// by hand are left alone.
func (g *guiServer) queueAgent(id int, agent string) map[string]any {
	if agent != "tmdb" && agent != "tvdb" {
		return failResult("unknown source")
	}
	g.mu.Lock()
	it := g.findItemLocked(id)
	var input string
	if it != nil {
		input = it.Input
	}
	g.mu.Unlock()
	if it == nil {
		return failResult("that file is no longer in the queue")
	}
	key := seriesKey(input)
	if key == "" {
		return failResult("Only an episode of a show (a file with S01E02 in its name) can be switched between TMDB and TVDB.")
	}
	switch {
	case agent == "tvdb" && !g.tvdbAuth().on():
		return failResult("Add your TVDB API key and PIN in Settings (⚙) first.")
	case agent == "tmdb" && g.tmdbKey() == "":
		return failResult("Add your free TMDB API key in Settings (⚙) first.")
	}
	g.setShowAgent(key, agent, nil)
	n := g.relookShow(key, false)
	return map[string]any{"ok": true, "files": n, "show": g.seriesTitle(input), "agent": agent}
}
