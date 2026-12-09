package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
// tvNumbering). TVDB's "aired" order (season type "default") is the one Plex's
// TVDB ordering uses. Films stay on TMDB, and TVDB is never asked without a key.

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
}{tokens: map[tvdbAuth]string{}, shows: map[string]int{}, at: map[string]time.Time{}, eps: map[string][]tvmazeEp{}}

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
		var ext struct {
			TVDB int `json:"tvdb_id"`
		}
		if tmdbGet(ctx, tmdbKey, fmt.Sprintf("/tv/%d/external_ids", tmdbID), nil, &ext) == nil {
			id = ext.TVDB
		}
	}
	if id == 0 && name != "" {
		var r struct {
			Data []struct {
				TVDBID string `json:"tvdb_id"`
				ID     string `json:"id"` // "series-12345"
				Name   string `json:"name"`
			} `json:"data"`
		}
		found, err := tvdbGet(ctx, a, "/search?type=series&limit=5&query="+url.QueryEscape(name), &r)
		if err != nil {
			return 0, err
		}
		if found {
			id = tvdbSearchPick(r.Data, name)
		}
	}
	tvdb.mu.Lock()
	tvdb.shows[k], tvdb.at[k] = id, time.Now()
	tvdb.mu.Unlock()
	return id, nil
}

// tvdbSearchPick: the series whose name matches the one searched for (the
// first such), else the first result.
func tvdbSearchPick(res []struct {
	TVDBID string `json:"tvdb_id"`
	ID     string `json:"id"`
	Name   string `json:"name"`
}, name string) int {
	num := func(i int) int {
		s := res[i].TVDBID
		if s == "" {
			s = strings.TrimPrefix(res[i].ID, "series-")
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	for i := range res {
		if titleKey(res[i].Name) == titleKey(name) {
			if n := num(i); n != 0 {
				return n
			}
		}
	}
	for i := range res {
		if n := num(i); n != 0 {
			return n
		}
	}
	return 0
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
	base := fmt.Sprintf("/series/%d/episodes/default", show)
	translated, foundT, err := tvdbEpisodes(ctx, a, base+"/"+lang, 0)
	if errors.Is(err, errTVDBLogin) {
		return nil, err
	} else if err != nil { // no translations to be had: TVDB's own titles below
		translated, foundT = nil, false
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
	tvdb.mu.Lock()
	tvdb.eps[ck] = out
	tvdb.mu.Unlock()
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
