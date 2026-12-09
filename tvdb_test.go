package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTVDBServer answers like TVDB's v4 API. The key is "key1" with the PIN
// "1234". It has:
//   - Laverne & Shirley (series 77777): season 5 numbered as TVDB has it (23
//     episodes: the hour-long "We're in the Army, Now" is one), season 6
//     episode 1, a season 4 episode and a special; a season 5 poster;
//   - The Office (US) (73244) and The Office (78107), which share a name;
//   - Doctor Who (2005) (78804), whose name ends in its year.
//
// expireOnce makes the next question answer 401 (a token that ran out), once.
// noLang: the translated list is refused; noOfficial: no aired order (an empty
// list), so the series' default order is used.
type fakeTVDBServer struct {
	mu         sync.Mutex
	logins     int
	token      string
	expireOnce bool
	paths      []string
	noLang     bool
	noOfficial bool
	url        string
}

func laverneTVDBEps() []map[string]any {
	var eps []map[string]any
	add := func(id, season, n int, name any, runtime int) {
		eps = append(eps, map[string]any{"id": id, "seasonNumber": season, "number": n, "name": name, "aired": fmt.Sprintf("1979-%02d-01", 1+n%12),
			"runtime": runtime, "overview": fmt.Sprintf("TVDB story %d.", n)})
	}
	add(400, 4, 9, "Other season", 25)
	add(1, 0, 1, "A special", 25)
	for n := 1; n <= 23; n++ {
		var name any = fmt.Sprintf("Episode %d", n)
		rt := 25
		switch {
		case n == 9:
			name, rt = "We're in the Army, Now", 50
		case n == 10:
			name = "Take Two, They're Small"
		case n == 12:
			name = "The TVDB Twelve"
		case n == 23:
			name = nil // no English title: TVDB's own is used
		case n > 10:
			name = fmt.Sprintf("Episode %d", n+1)
		}
		add(500+n, 5, n, name, rt)
	}
	add(601, 6, 1, "Season Six Opener", 25)
	return eps
}

func fakeTVDBEps(series int) []map[string]any {
	ep := func(id, season, n int, name string) map[string]any {
		return map[string]any{"id": id, "seasonNumber": season, "number": n, "name": name, "aired": "2005-03-24", "runtime": 22, "overview": name + " story."}
	}
	switch series {
	case 77777:
		return laverneTVDBEps()
	case 73244:
		return []map[string]any{ep(7301, 1, 1, "Pilot"), ep(7302, 1, 2, "Diversity Day")}
	case 78107:
		return []map[string]any{ep(7801, 1, 1, "Downsize"), ep(7802, 1, 2, "Work Experience")}
	case 78804:
		return []map[string]any{ep(7881, 1, 1, "Rose")}
	}
	return nil
}

func fakeTVDB(t *testing.T) *fakeTVDBServer {
	t.Helper()
	f := &fakeTVDBServer{}
	reEps := regexp.MustCompile(`^/v4/series/(\d+)/episodes/(\w+)(?:/(\w+))?$`)
	reExt := regexp.MustCompile(`^/v4/series/(\d+)/extended$`)
	reTr := regexp.MustCompile(`^/v4/series/(\d+)/translations/(\w+)$`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.RequestURI())
		write := func(v any) { b, _ := json.Marshal(v); _, _ = w.Write(b) }
		if strings.HasPrefix(r.URL.Path, "/img/") || strings.HasPrefix(r.URL.Path, "/banners/") { // pictures need no login
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("JPEG:" + r.URL.Path))
			return
		}
		if r.URL.Path == "/v4/login" {
			var b map[string]string
			_ = json.NewDecoder(r.Body).Decode(&b)
			if r.Method != "POST" || b["apikey"] != "key1" || b["pin"] != "1234" {
				w.WriteHeader(401)
				write(map[string]any{"status": "failure", "message": "Unauthorized"})
				return
			}
			f.logins++
			f.token = fmt.Sprintf("tok-%d", f.logins)
			write(map[string]any{"status": "success", "data": map[string]string{"token": f.token}})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+f.token || f.expireOnce {
			f.expireOnce = false
			w.WriteHeader(401)
			return
		}
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/v4/search":
			if q.Get("type") != "series" {
				w.WriteHeader(400)
				return
			}
			var res []map[string]any
			switch name := strings.ToLower(q.Get("query")); {
			case strings.Contains(name, "laverne"):
				res = []map[string]any{
					{"id": "series-999", "tvdb_id": "999", "name": "Laverne & Shirley & Friends", "year": "1981"},
					{"id": "series-77777", "tvdb_id": "77777", "name": "Laverne & Shirley", "year": "1976", "overview": "Two friends.",
						"thumbnail": f.url + "/img/thumb-77777.jpg", "translations": map[string]string{"eng": "Laverne & Shirley", "fra": "Laverne et Shirley"},
						"overviews": map[string]string{"fra": "Deux amies."}}}
			case strings.Contains(name, "office"):
				res = []map[string]any{
					{"id": "series-73244", "tvdb_id": "73244", "name": "The Office (US)", "year": "2005", "aliases": []string{"The Office US"}},
					{"id": "series-78107", "tvdb_id": "78107", "name": "The Office", "year": "2001"}}
			case strings.Contains(name, "doctor who"):
				res = []map[string]any{{"id": "series-78804", "tvdb_id": "78804", "name": "Doctor Who (2005)", "first_air_time": "2005-03-26"}}
			}
			if y := q.Get("year"); y != "" {
				var keep []map[string]any
				for _, x := range res {
					if x["year"] == y {
						keep = append(keep, x)
					}
				}
				res = keep
			}
			write(map[string]any{"data": res, "status": "success"})
		case reExt.MatchString(r.URL.Path):
			if q.Get("meta") != "translations" {
				w.WriteHeader(400)
				return
			}
			switch reExt.FindStringSubmatch(r.URL.Path)[1] {
			case "77777":
				write(map[string]any{"data": map[string]any{"id": 77777, "name": "Laverne & Shirley", "overview": "Base overview.", "firstAired": "1976-01-27",
					"year": "1976", "image": f.url + "/img/poster-77777.jpg", "slug": "laverne-and-shirley", "originalLanguage": "eng",
					"genres": []map[string]any{{"id": 15, "name": "Comedy"}},
					"seasons": []map[string]any{
						{"number": 5, "image": f.url + "/img/dvd5.jpg", "type": map[string]any{"type": "dvd"}},
						{"number": 5, "image": f.url + "/img/s5.jpg", "type": map[string]any{"type": "official"}},
						{"number": 6, "image": nil, "type": map[string]any{"type": "official"}}},
					"translations": map[string]any{
						"nameTranslations":     []map[string]any{{"language": "eng", "name": "Laverne & Shirley"}, {"language": "fra", "name": "Laverne et Shirley"}},
						"overviewTranslations": []map[string]any{{"language": "eng", "overview": "Two friends in Milwaukee."}}}}})
			case "73244": // an older record: the picture's path only, no translations in the record
				write(map[string]any{"data": map[string]any{"id": 73244, "name": "The Office (US)", "overview": "A paper company.", "firstAired": "2005-03-24",
					"year": "2005", "image": "/banners/posters/73244-1.jpg", "originalLanguage": "eng", "genres": []map[string]any{{"name": "Comedy"}}}})
			case "78107":
				write(map[string]any{"data": map[string]any{"id": 78107, "name": "The Office", "firstAired": "2001-07-09", "year": "2001", "originalLanguage": "eng"}})
			case "78804":
				write(map[string]any{"data": map[string]any{"id": 78804, "name": "Doctor Who (2005)", "firstAired": "2005-03-26", "year": nil, "image": nil,
					"originalLanguage": "eng", "genres": []map[string]any{{"name": "Anime"}}}})
			default:
				w.WriteHeader(404)
			}
		case reTr.MatchString(r.URL.Path):
			if m := reTr.FindStringSubmatch(r.URL.Path); m[1] == "77777" && m[2] == "fra" {
				write(map[string]any{"data": map[string]any{"language": "fra", "name": "Laverne et Shirley", "overview": "Deux amies à Milwaukee."}})
			} else {
				w.WriteHeader(404)
			}
		case reEps.MatchString(r.URL.Path):
			m := reEps.FindStringSubmatch(r.URL.Path)
			id, _ := strconv.Atoi(m[1])
			order, lang := m[2], m[3]
			all := fakeTVDBEps(id)
			if all == nil {
				w.WriteHeader(404)
				return
			}
			if (order == "official" && f.noOfficial) || (order != "official" && order != "default") {
				all = []map[string]any{} // an order the series does not have: an empty list, not an error
			}
			series := map[string]any{"id": id}
			if lang != "" {
				if f.noLang || q.Has("season") { // the language version takes no season
					w.WriteHeader(400)
					return
				}
				if lang != "eng" { // no translation: the episodes come without titles
					for _, e := range all {
						e["name"], e["overview"] = nil, nil
					}
				}
				half := len(all) / 2
				if id != 77777 {
					half = len(all)
				}
				if q.Get("page") == "0" {
					var next any = fmt.Sprintf("https://api4.thetvdb.com/v4/series/%d/episodes/%s/%s?page=1", id, order, lang)
					if half == len(all) {
						next = nil
					}
					write(map[string]any{"data": map[string]any{"series": series, "episodes": all[:half]}, "links": map[string]any{"next": next}})
				} else {
					write(map[string]any{"data": map[string]any{"series": series, "episodes": all[half:]}, "links": map[string]any{"next": nil}})
				}
				return
			}
			eps := []map[string]any{}
			for _, e := range all {
				if fmt.Sprint(e["seasonNumber"]) == q.Get("season") {
					if e["name"] == nil {
						e["name"] = "Final Base Name"
					}
					eps = append(eps, e)
				}
			}
			write(map[string]any{"data": map[string]any{"series": series, "episodes": eps}, "links": map[string]any{"next": nil}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	old, oldArt := tvdbAPI, tvdbArtworks
	tvdbAPI, tvdbArtworks = srv.URL+"/v4", srv.URL
	tvdbForget()
	t.Cleanup(func() { tvdbAPI, tvdbArtworks = old, oldArt; tvdbForget() })
	return f
}

func (f *fakeTVDBServer) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

// tvdbForgetEpisodes: the episodes read are asked for again (the login is kept).
func tvdbForgetEpisodes() {
	tvdb.mu.Lock()
	tvdb.eps, tvdb.all = map[string][]tvmazeEp{}, map[string][]tvdbEpisode{}
	tvdb.mu.Unlock()
}

var tvdbKey1 = tvdbAuth{Key: "key1", PIN: "1234"}

func TestTVDBClient(t *testing.T) {
	f := fakeTVDB(t)
	ctx := context.Background()
	// the Check button: a wrong PIN, no key, then the right ones
	if err := tvdbTest(ctx, tvdbAuth{Key: "key1", PIN: "9999"}); !errors.Is(err, errTVDBLogin) {
		t.Errorf("wrong PIN: %v", err)
	}
	if err := tvdbTest(ctx, tvdbAuth{}); err == nil {
		t.Error("no key accepted")
	}
	if err := tvdbTest(ctx, tvdbKey1); err != nil {
		t.Fatalf("right key: %v", err)
	}
	// a show by name (the exact name wins over the first result)
	id, err := tvdbShow(ctx, tvdbKey1, "", 0, "Laverne & Shirley")
	if err != nil || id != 77777 {
		t.Fatalf("show: %d %v", id, err)
	}
	if f.logins != 1 {
		t.Errorf("logged in %d times; the token should be kept", f.logins)
	}
	// a season: both pages read, specials and other seasons left out, in order,
	// a missing English title filled in from TVDB's own
	eps, err := tvdbSeason(ctx, tvdbKey1, 77777, 5)
	if err != nil || len(eps) != 23 {
		t.Fatalf("season: %d episodes, %v", len(eps), err)
	}
	for i, e := range eps {
		if e.Season != 5 || e.Number != i+1 {
			t.Fatalf("order: %+v", eps)
		}
	}
	if eps[8].Name != "We're in the Army, Now" || eps[8].Runtime != 50 || eps[8].Summary != "TVDB story 9." || eps[8].Airdate == "" {
		t.Errorf("episode 9: %+v", eps[8])
	}
	if eps[22].Name != "Final Base Name" {
		t.Errorf("episode 23 (no English title): %+v", eps[22])
	}
	if f.count("GET /v4/series/77777/episodes/official/eng?page=1") != 1 || f.count("GET /v4/series/77777/episodes/default") != 0 {
		t.Errorf("second page not read: %v", f.paths)
	}
	// asked again: from memory, not TVDB
	n := len(f.paths)
	if _, err := tvdbSeason(ctx, tvdbKey1, 77777, 5); err != nil || len(f.paths) != n {
		t.Errorf("asked TVDB again (%v)", err)
	}
	// a token that ran out: one new login, and the question answered
	tvdbForgetEpisodes()
	f.mu.Lock()
	f.expireOnce = true
	f.mu.Unlock()
	if eps, err := tvdbSeason(ctx, tvdbKey1, 77777, 6); err != nil || len(eps) != 1 || eps[0].Name != "Season Six Opener" {
		t.Fatalf("after the token ran out: %+v %v", eps, err)
	}
	if f.logins != 2 { // the Check (its token is kept for the questions), then the new token
		t.Errorf("logins: %d", f.logins)
	}
	// a later season of the same show: the translated list is not read again
	n = f.count("GET /v4/series/77777/episodes/official/eng")
	if eps, err := tvdbSeason(ctx, tvdbKey1, 77777, 4); err != nil || len(eps) != 1 || f.count("GET /v4/series/77777/episodes/official/eng") != n {
		t.Errorf("season 4: %+v %v (asked again: %v)", eps, err, f.count("GET /v4/series/77777/episodes/official/eng") != n)
	}
	// no translations to be had: TVDB's own titles
	tvdbForgetEpisodes()
	f.mu.Lock()
	f.noLang = true
	f.mu.Unlock()
	if eps, err := tvdbSeason(ctx, tvdbKey1, 77777, 5); err != nil || len(eps) != 23 || eps[11].Name != "The TVDB Twelve" {
		t.Errorf("without translations: %d %v", len(eps), err)
	}
	// a show TVDB lists no aired order for: its default order
	tvdbForgetEpisodes()
	f.mu.Lock()
	f.noLang, f.noOfficial = false, true
	f.mu.Unlock()
	if eps, err := tvdbSeason(ctx, tvdbKey1, 77777, 5); err != nil || len(eps) != 23 || f.count("GET /v4/series/77777/episodes/default/eng") == 0 {
		t.Errorf("without an aired order: %d %v", len(eps), err)
	}
	f.mu.Lock()
	f.noOfficial = false
	f.mu.Unlock()
	// a wrong key never gets an answer
	if _, err := tvdbSeason(ctx, tvdbAuth{Key: "nope"}, 77777, 4); !errors.Is(err, errTVDBLogin) {
		t.Errorf("wrong key: %v", err)
	}
	if _, why := altSeason(ctx, "tvdb", "", tvdbAuth{Key: "nope"}, 0, "Laverne & Shirley & Co", 4); why != "login" {
		t.Errorf("altSeason with a wrong key: %q", why)
	}
	if _, why := altSeason(ctx, "tvdb", "", tvdbAuth{}, 0, "Laverne & Shirley", 5); why != "nokey" {
		t.Errorf("altSeason without a key: %q", why)
	}
	if _, why := altSeason(ctx, "tvdb", "", tvdbKey1, 0, "Laverne & Shirley", 9); why != "noseason" {
		t.Errorf("altSeason, a season TVDB lacks: %q", why)
	}
}

func TestTVDBHasNext(t *testing.T) {
	for in, want := range map[string]bool{`"https://api4.thetvdb.com/v4/x?page=1"`: true, `2`: true, `null`: false, `""`: false, ``: false, `0`: false} {
		if got := tvdbHasNext(json.RawMessage(in)); got != want {
			t.Errorf("%q → %v", in, got)
		}
	}
}

func TestTVDBLang(t *testing.T) {
	defer tmdbLang.Store(tmdbLanguage())
	for l, want := range map[string]string{"en-US": "eng", "en-GB": "eng", "fr-CA": "fra", "de-DE": "deu", "pt-BR": "pt", "pt-PT": "por",
		"nb-NO": "nor", "ja-JP": "jpn", "zh-CN": "zho", "zh-TW": "zhtw", "es-MX": "spa"} {
		tmdbLang.Store(l)
		if got := tvdbLang(); got != want {
			t.Errorf("%s → %s, want %s", l, got, want)
		}
	}
	tmdbLang.Store("en-US")
}

func TestCompareAll(t *testing.T) {
	tmdb := []tmdbEpisode{{Number: 1, Name: "Pilot"}, {Number: 2, Name: "The Army (1)"}, {Number: 3, Name: "The Army (2)"}, {Number: 4, Name: "Goodbye"}}
	tvm := []tvmazeEp{{Number: 1, Name: "Pilot"}, {Number: 2, Name: "The Army (1)"}, {Number: 3, Name: "The Army (2)"}, {Number: 4, Name: "Goodbye"}}
	tvdbEps := []tvmazeEp{{Number: 1, Name: "Pilot"}, {Number: 2, Name: "The Army"}, {Number: 3, Name: "Goodbye"}}
	d, rows := compareAll(tmdb, map[string][]tvmazeEp{"tvmaze": tvm, "tvdb": tvdbEps}, map[int]bool{3: true})
	if d["tvmaze"] || !d["tvdb"] || len(rows) != 4 {
		t.Fatalf("differ %v, %d rows", d, len(rows))
	}
	if r := rows[2]; !r.Differ || !r.File || r.TMDB != "The Army (2)" || r.TVmaze != "The Army (2)" || r.TVDB != "Goodbye" {
		t.Errorf("row 3: %+v", r)
	}
	if r := rows[3]; !r.Differ || r.TVDB != "" {
		t.Errorf("row 4: %+v", r)
	}
	if rows[1].Differ { // "The Army" and "The Army (1)" are the same episode
		t.Errorf("row 2: %+v", rows[1])
	}
	// a source with nothing is left out
	if d, _ := compareAll(tmdb, map[string][]tvmazeEp{"tvdb": nil}, nil); len(d) != 0 {
		t.Errorf("empty source compared: %v", d)
	}
}

// The Plex names tab with TVDB and TVmaze on: both disagree with TMDB about
// season 5; with TVDB's numbering the files keep their numbers and get TVDB's
// titles; the choice is remembered and can be undone.
func TestTVDBNumbering(t *testing.T) {
	ffmpeg, e1 := exec.LookPath("ffmpeg")
	_, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("needs ffmpeg")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	laverneTMDB(t)
	fakeTVmaze(t, laverneTVmaze())
	fakeTVDB(t)
	dir := t.TempDir()
	var paths []string
	for n := 7; n <= 12; n++ {
		p := filepath.Join(dir, fmt.Sprintf("Laverne & Shirley S05E%02d.mkv", n))
		d := "2"
		if n == 9 {
			d = "4"
		}
		if b, err := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=s=640x480:r=10:d="+d, "-c:v", "mpeg4", p).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		paths = append(paths, p)
	}
	g := newGUIServer()
	g.prefsPath = filepath.Join(t.TempDir(), "settings.json")
	_ = g.setTMDBKey("k3y")
	// without a key TVDB cannot be chosen
	if r := g.renNumbering("x|5", "tvdb"); r["ok"] == true {
		t.Error("TVDB chosen without a key")
	}
	if r := g.tvdbCall(context.Background(), "tvdbTestKey", []byte(`{"key":"key1","pin":"0000"}`)); r["ok"] == true {
		t.Error("a wrong PIN passed the Check")
	}
	if r := g.tvdbCall(context.Background(), "tvdbKeySet", []byte(`{"key":" key1 ","pin":"1234"}`)); r["ok"] != true {
		t.Fatalf("store: %v", r)
	}
	if a := g.tvdbAuth(); a != tvdbKey1 {
		t.Fatalf("stored: %+v", a)
	}
	if r := g.tvdbCall(context.Background(), "tvdbTestKey", []byte(`{"key":"key1","pin":"1234"}`)); r["ok"] != true {
		t.Errorf("Check: %v", r)
	}
	g.renAddPaths(paths)
	var sug []numberingSuggestion
	for i := 0; i < 200 && len(sug) == 0; i++ {
		renWait(t, g)
		sug, _ = g.renList()["numbering"].([]numberingSuggestion)
		time.Sleep(30 * time.Millisecond)
	}
	if len(sug) != 1 || sug[0].Season != 5 || sug[0].TMDB != 24 || sug[0].TVDB != 23 || sug[0].TVmaze != 23 ||
		strings.Join(sug[0].Sources, ",") != "tvdb,tvmaze" || strings.Join(sug[0].Differ, ",") != "tvdb,tvmaze" {
		t.Fatalf("suggestion: %+v", sug)
	}
	if sug[0].Summary != "TMDB has 24 episodes in this season, TVDB 23 and TVmaze 23" {
		t.Errorf("summary: %q", sug[0].Summary)
	}
	if r := sug[0].Rows[11]; r.N != 12 || r.TVDB != "The TVDB Twelve" || r.TVmaze != "Episode 13" || !r.File {
		t.Errorf("row 12: %+v", r)
	}
	st, _ := g.renList()["tvmaze"].([]tvmStatus)
	if len(st) != 2 || st[0].Source != "tvdb" || st[0].Kind != "differ" || st[1].Source != "tvmaze" || st[1].Kind != "differ" {
		t.Errorf("statuses: %+v", st)
	}
	if r := g.renNumbering(sug[0].Key, "tvdb"); r["ok"] != true {
		t.Fatalf("choose: %v", r)
	}
	time.Sleep(50 * time.Millisecond)
	rows := renWait(t, g)
	want := map[string]string{
		"Laverne & Shirley S05E09.mkv": "Laverne & Shirley (1976).S05E09.We're in the Army, Now.480p.MPEG4",
		"Laverne & Shirley S05E10.mkv": "Laverne & Shirley (1976).S05E10.Take Two, They're Small.480p.MPEG4",
		"Laverne & Shirley S05E12.mkv": "Laverne & Shirley (1976).S05E12.The TVDB Twelve.480p.MPEG4",
	}
	for _, r := range rows {
		if w, ok := want[r.Name]; ok && r.Proposed != w {
			t.Errorf("%s → %q, want %q (%s)", r.Name, r.Proposed, w, r.Note)
		}
		if r.Name == "Laverne & Shirley S05E12.mkv" && !strings.Contains(r.Note, "TVDB's numbering") {
			t.Errorf("note: %q", r.Note)
		}
	}
	if g.tvNumbering()[sug[0].Key] != "tvdb" {
		t.Error("not remembered")
	}
	l := g.renList()
	if n, _ := l["numbering"].([]numberingSuggestion); len(n) != 0 {
		t.Errorf("answered: %+v", n)
	}
	if d, _ := l["doubles"].([]doubleSuggestion); len(d) != 0 {
		t.Errorf("no double episode to suggest with TVDB's numbering: %+v", d)
	}
	if f := g.renSizeFactor(paths[2]); f != 2 { // S05E09: one long episode on TVDB
		t.Errorf("size factor: %v", f)
	}
	for i := 0; i < 100; i++ {
		st, _ := g.renList()["tvmaze"].([]tvmStatus)
		ok := len(st) == 2 && st[0].Kind == "chosen" && st[0].Text == "TVDB's numbering is used for this season" &&
			st[1].Kind == "chosen" && strings.Contains(st[1].Text, "TVDB's numbering is used, as you chose")
		if ok {
			break
		} else if i == 99 {
			t.Errorf("statuses after choosing: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
	raw, _ := json.Marshal(g.renList()["byTVmaze"])
	if !strings.Contains(string(raw), `"season":5`) || !strings.Contains(string(raw), `"source":"tvdb"`) || strings.Count(string(raw), `"key"`) != 1 {
		t.Errorf("seasons using another numbering: %s", raw)
	}
	// back to TMDB
	g.renNumbering(sug[0].Key, "tmdb")
	time.Sleep(50 * time.Millisecond)
	for _, r := range renWait(t, g) {
		if r.Name == "Laverne & Shirley S05E10.mkv" && !strings.Contains(r.Proposed, "S05E10.We're in the Army, Now") {
			t.Errorf("back to TMDB: %q", r.Proposed)
		}
	}
	// the key removed: TVDB is no longer asked or shown
	_ = g.setTVDB("", "")
	if a := g.tvdbAuth(); a.on() {
		t.Errorf("key still there: %+v", a)
	}
	if l := g.renList(); l["tvdbOn"] != false {
		t.Errorf("tvdbOn: %v", l["tvdbOn"])
	}
	for _, s := range g.renList()["tvmaze"].([]tvmStatus) {
		if s.Source == "tvdb" {
			t.Errorf("a TVDB line without a key: %+v", s)
		}
	}
}

// TMDB has the show but not the season: TVDB fills the episode in by the
// file's own number (before TVmaze), and a season set to TVDB's numbering
// in the queue's lookup gets TVDB's title and an NFO from TVDB.
func TestTVDBLookup(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	laverneTMDB(t)
	fakeTVmaze(t, laverneTVmaze())
	fakeTVDB(t)
	dir := t.TempDir()
	lk := &tmdbLookup{key: "k3y", found: map[string]*tmdbFound{}, tvmaze: true, tvdb: tvdbKey1}
	note, m := lk.file(filepath.Join(dir, "Laverne & Shirley S06E01.mkv"))
	if m == nil || !strings.Contains(m.plexName, "S06E01.Season Six Opener") || !strings.Contains(note, "episode from TVDB: TMDB does not have this episode") {
		t.Fatalf("fallback: %q %+v", note, m)
	}
	// without a TVDB key: TVmaze is asked (it has no season 6) and TMDB's error stays
	lk = &tmdbLookup{key: "k3y", found: map[string]*tmdbFound{}, tvmaze: true}
	if _, m := lk.file(filepath.Join(dir, "Laverne & Shirley S06E01.mkv")); m != nil {
		t.Errorf("filled in without TVDB: %+v", m)
	}
	// the same for TVmaze (before 1.49.0 a season TMDB lacks stopped it too)
	if note, m := lk.file(filepath.Join(dir, "Laverne & Shirley S04E09.mkv")); m == nil || !strings.Contains(m.plexName, "S04E09.Other season") ||
		!strings.Contains(note, "episode from TVmaze") {
		t.Errorf("TVmaze, a season TMDB lacks: %q %+v", note, m)
	}
	// a season set to TVDB's numbering
	gs := guessSearch(filepath.Join(dir, "Laverne & Shirley S05E12.mkv"), "")
	k := shiftKey(tmdbPickKey(gs), 5)
	lk = &tmdbLookup{key: "k3y", found: map[string]*tmdbFound{}, tvdb: tvdbKey1, numbering: map[string]string{k: "tvdb"}}
	note, m = lk.file(filepath.Join(dir, "Laverne & Shirley S05E12.mkv"))
	if m == nil || m.Tags["title"] != "Laverne & Shirley – S05E12 – The TVDB Twelve" || !strings.Contains(note, "this season uses TVDB's numbering") {
		t.Fatalf("by TVDB: %q %+v", note, m)
	}
	if m.nfo == nil || len(m.nfo.Episodes) != 1 || m.nfo.Episodes[0].Title != "The TVDB Twelve" || m.nfo.Episodes[0].Plot != "TVDB story 12." {
		t.Errorf("NFO: %+v", m.nfo)
	}
	// the season set to TVDB, but the key is gone: TMDB's numbering, and why
	lk = &tmdbLookup{key: "k3y", found: map[string]*tmdbFound{}, numbering: map[string]string{k: "tvdb"}}
	note, m = lk.file(filepath.Join(dir, "Laverne & Shirley S05E12.mkv"))
	if m == nil || !strings.Contains(note, "no TVDB key in Settings: TMDB's numbering used") {
		t.Errorf("no key: %q %+v", note, m)
	}
}
