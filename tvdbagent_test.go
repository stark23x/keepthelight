package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// agentTMDB answers like TMDB for the shows the stand-in TVDB has: Laverne &
// Shirley (1985, one clear result), The Office (two results of that name:
// 2316 from 2005 and 2996 from 2001) and nothing else.
func agentTMDB(t *testing.T) {
	t.Helper()
	name := func(n int) string {
		switch n {
		case 9:
			return "We're in the Army, Now (1)"
		case 10:
			return "We're in the Army, Now (2)"
		case 11:
			return "Take Two, They're Small"
		}
		return fmt.Sprintf("Episode %d", n)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		q := strings.ToLower(r.URL.Query().Get("query"))
		switch {
		case p == "/3/search/tv" && strings.Contains(q, "laverne"):
			_, _ = w.Write([]byte(`{"results":[{"id":1985,"name":"Laverne & Shirley","first_air_date":"1976-01-27"}]}`))
		case p == "/3/search/tv" && strings.Contains(q, "office"):
			_, _ = w.Write([]byte(`{"results":[{"id":2316,"name":"The Office","first_air_date":"2005-03-24"},{"id":2996,"name":"The Office","first_air_date":"2001-07-09"}]}`))
		case p == "/3/search/tv" || p == "/3/search/movie":
			_, _ = w.Write([]byte(`{"results":[]}`))
		case p == "/3/tv/1985/external_ids":
			_, _ = w.Write([]byte(`{"tvdb_id":77777}`))
		case p == "/3/tv/2316/external_ids":
			_, _ = w.Write([]byte(`{"tvdb_id":73244}`))
		case p == "/3/tv/1985":
			_, _ = w.Write([]byte(`{"name":"Laverne & Shirley","first_air_date":"1976-01-27","overview":"Milwaukee."}`))
		case p == "/3/tv/2316":
			_, _ = w.Write([]byte(`{"name":"The Office","first_air_date":"2005-03-24","overview":"Scranton."}`))
		case p == "/3/tv/2316/season/1":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"name":"Pilot"},{"episode_number":2,"name":"Diversity Day (TMDB)"}]}`))
		case p == "/3/tv/2316/season/1/episode/2":
			_, _ = w.Write([]byte(`{"episode_number":2,"name":"Diversity Day (TMDB)","air_date":"2005-03-29","overview":"TMDB's."}`))
		case strings.HasPrefix(p, "/3/tv/1985/season/5/episode/"):
			var n int
			fmt.Sscan(p[strings.LastIndex(p, "/")+1:], &n)
			b, _ := json.Marshal(map[string]any{"name": name(n), "air_date": "1979-11-15", "overview": "Ep " + itoa(n) + "."})
			_, _ = w.Write(b)
		case p == "/3/tv/1985/season/5":
			var eps []map[string]any
			for n := 1; n <= 24; n++ {
				eps = append(eps, map[string]any{"episode_number": n, "name": name(n), "runtime": 25})
			}
			b, _ := json.Marshal(map[string]any{"episodes": eps})
			_, _ = w.Write(b)
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"status_message":"not found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	oldAPI, oldImg := tmdbAPI, tmdbImages
	tmdbAPI, tmdbImages = srv.URL+"/3", srv.URL+"/img/"
	t.Cleanup(func() { tmdbAPI, tmdbImages = oldAPI, oldImg })
	fakeTVmaze(t, nil)
}

func TestTVDBAutoMatch(t *testing.T) {
	office := []tvdbHit{
		{TVDBID: "73244", Name: "The Office (US)", Year: "2005", Aliases: []string{"The Office US"}},
		{TVDBID: "78107", Name: "The Office", Year: "2001"}}
	// two shows go by "The Office": neither is picked without asking
	if h := tvdbAutoMatch(office, tmdbGuess{Kind: "tv", Query: "The Office"}); h != nil {
		t.Errorf("picked %s for a name two shows have", h.Name)
	}
	// the name says which
	if h := tvdbAutoMatch(office, tmdbGuess{Kind: "tv", Query: "the office us"}); h == nil || h.num() != 73244 {
		t.Errorf("The Office US: %+v", h)
	}
	// or the year does
	if h := tvdbAutoMatch(office, tmdbGuess{Kind: "tv", Query: "The Office", Year: "2001"}); h == nil || h.num() != 78107 {
		t.Errorf("The Office 2001: %+v", h)
	}
	// a lone result that is another show is not taken
	if h := tvdbAutoMatch([]tvdbHit{{TVDBID: "5", Name: "Officer Down"}}, tmdbGuess{Query: "The Office"}); h != nil {
		t.Errorf("a loosely related show was taken: %+v", h)
	}
	// a translation, "&" for "and", a year in TVDB's name
	hits := []tvdbHit{{ID: "series-42", Name: "La casa de papel", Translations: map[string]string{"eng": "Money Heist"}},
		{TVDBID: "77777", Name: "Laverne & Shirley"}, {TVDBID: "999", Name: "Laverne & Shirley & Friends"},
		{TVDBID: "78804", Name: "Doctor Who (2005)", FirstAir: "2005-03-26"}}
	for q, want := range map[string]int{"Money Heist": 42, "laverne and shirley": 77777, "Doctor Who": 78804, "Doctor Who 2005": 78804, "Nothing Like It": 0} {
		got := 0
		if h := tvdbAutoMatch(hits, tmdbGuess{Query: q}); h != nil {
			got = h.num()
		}
		if got != want {
			t.Errorf("%q → %d, want %d", q, got, want)
		}
	}
}

func TestTVDBSeriesAndDetails(t *testing.T) {
	f := fakeTVDB(t)
	ctx := context.Background()
	defer tmdbLang.Store(tmdbLanguage())
	tmdbLang.Store("en-US")
	dir := t.TempDir()
	s, err := tvdbSeries(ctx, tvdbKey1, 77777)
	if err != nil || s.Name != "Laverne & Shirley" || s.Overview != "Two friends in Milwaukee." || s.Year != "1976" || s.FirstAired != "1976-01-27" ||
		s.Image != f.url+"/img/poster-77777.jpg" || s.SeasonImage[5] != f.url+"/img/s5.jpg" || s.SeasonImage[6] != "" || s.Animation ||
		s.link() != "https://thetvdb.com/series/laverne-and-shirley" {
		t.Fatalf("series: %+v %v", s, err)
	}
	n := len(f.paths)
	if _, err := tvdbSeries(ctx, tvdbKey1, 77777); err != nil || len(f.paths) != n {
		t.Error("the show was asked for twice")
	}
	if f.count("GET /v4/series/77777/translations") != 0 {
		t.Error("the translation was asked for separately though the record had it")
	}
	if _, err := tvdbSeries(ctx, tvdbKey1, 12345); err == nil {
		t.Error("a show TVDB does not have gave no error")
	}
	// one episode: everything from TVDB, the season's poster
	d, err := tvdbDetails(ctx, tvdbKey1, 77777, 5, tmdbEp{First: 10}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Laverne & Shirley – S05E10 – Take Two, They're Small" || d.Date != "1979-11-01" || d.Description != "TVDB story 10." ||
		d.PlexName != "Laverne & Shirley (1976).S05E10.Take Two, They're Small."+plexDetailsMark || d.Link != "https://thetvdb.com/series/laverne-and-shirley" {
		t.Errorf("episode: %+v", d)
	}
	if d.NFO == nil || len(d.NFO.Episodes) != 1 || d.NFO.Episodes[0].withNoCrew() != (nfoEpisodeKey{"Take Two, They're Small", 5, 10, "TVDB story 10.", "1979-11-01"}) {
		t.Errorf("NFO: %+v", d.NFO)
	}
	if b, _ := os.ReadFile(d.Cover); filepath.Base(d.Cover) != "tmdb-tvdb-77777-s5.jpg" || string(b) != "JPEG:/img/s5.jpg" {
		t.Errorf("cover: %s %q", d.Cover, b)
	}
	// a season without a poster of its own: the show's
	d, err = tvdbDetails(ctx, tvdbKey1, 77777, 6, tmdbEp{First: 1}, dir)
	if b, _ := os.ReadFile(d.Cover); err != nil || filepath.Base(d.Cover) != "tmdb-tvdb-77777.jpg" || string(b) != "JPEG:/img/poster-77777.jpg" || !strings.Contains(d.Title, "S06E01 – Season Six Opener") {
		t.Errorf("season 6: %+v %v", d, err)
	}
	// a double episode in one file, and one half of a split one
	d, err = tvdbDetails(ctx, tvdbKey1, 77777, 5, tmdbEp{First: 9, Last: 10}, dir)
	if err != nil || d.Title != "Laverne & Shirley – S05E09-E10 – We're in the Army, Now / Take Two, They're Small" ||
		!strings.HasPrefix(d.PlexName, "Laverne & Shirley (1976).S05E09-E10.") || len(d.NFO.Episodes) != 2 || d.Description != "TVDB story 9. TVDB story 10." {
		t.Errorf("double: %+v %v", d, err)
	}
	d, err = tvdbDetails(ctx, tvdbKey1, 77777, 5, tmdbEp{First: 9, Part: 2}, dir)
	if err != nil || d.Title != "Laverne & Shirley – S05E09 – We're in the Army, Now (part 2)" || !strings.HasSuffix(d.PlexName, plexDetailsMark+"-pt2") {
		t.Errorf("split: %+v %v", d, err)
	}
	// the show alone (a file without an episode number), without a folder for covers
	d, err = tvdbDetails(ctx, tvdbKey1, 77777, 0, tmdbEp{}, "")
	if err != nil || d.Title != "Laverne & Shirley" || d.Date != "1976-01-27" || d.PlexName != "" || d.NFO != nil || d.Cover != "" {
		t.Errorf("show: %+v %v", d, err)
	}
	// an episode or a season TVDB does not have
	if _, err := tvdbDetails(ctx, tvdbKey1, 77777, 5, tmdbEp{First: 40}, dir); err == nil || !strings.Contains(err.Error(), "TVDB has no episode 40 in season 5 of Laverne & Shirley") {
		t.Errorf("missing episode: %v", err)
	}
	if _, err := tvdbDetails(ctx, tvdbKey1, 77777, 9, tmdbEp{First: 1}, dir); err == nil || !strings.Contains(err.Error(), "TVDB has no season 9 of Laverne & Shirley") {
		t.Errorf("missing season: %v", err)
	}
	// an older record: the poster's path only; a name that ends in "(US)" stays as TVDB has it
	d, err = tvdbDetails(ctx, tvdbKey1, 73244, 1, tmdbEp{First: 2}, dir)
	if b, _ := os.ReadFile(d.Cover); err != nil || string(b) != "JPEG:/banners/posters/73244-1.jpg" || d.PlexName != "The Office (US) (2005).S01E02.Diversity Day."+plexDetailsMark {
		t.Errorf("The Office (US): %+v %v %q", d, err, b)
	}
	// a name that already ends in the year gets it once; no poster at all; anime counts as animation
	d, err = tvdbDetails(ctx, tvdbKey1, 78804, 1, tmdbEp{First: 1}, dir)
	if err != nil || d.PlexName != "Doctor Who (2005).S01E01.Rose."+plexDetailsMark || d.Cover != "" || d.Note != "" || !d.Animation ||
		d.Link != "https://thetvdb.com/dereferrer/series/78804" {
		t.Errorf("Doctor Who: %+v %v", d, err)
	}
	// another language: the name from the record, the description asked for by itself, episode titles as TVDB has them
	tmdbLang.Store("fr-FR")
	s, err = tvdbSeries(ctx, tvdbKey1, 77777)
	if err != nil || s.Name != "Laverne et Shirley" || s.Overview != "Deux amies à Milwaukee." {
		t.Errorf("in French: %+v %v", s, err)
	}
	d, err = tvdbDetails(ctx, tvdbKey1, 77777, 5, tmdbEp{First: 12}, dir)
	if err != nil || d.Title != "Laverne et Shirley – S05E12 – The TVDB Twelve" {
		t.Errorf("episode in French: %+v %v", d, err)
	}
}

// withNoCrew: an NFO episode without its director and writers, for comparing.
func (e nfoEpisode) withNoCrew() nfoEpisodeKey {
	return nfoEpisodeKey{e.Title, e.Season, e.Episode, e.Plot, e.Aired}
}

type nfoEpisodeKey struct {
	Title           string
	Season, Episode int
	Plot, Aired     string
}

func TestTVDBSearchShows(t *testing.T) {
	f := fakeTVDB(t)
	defer tmdbLang.Store(tmdbLanguage())
	tmdbLang.Store("fr-FR")
	res, err := tvdbSearchShows(context.Background(), tvdbKey1, "Laverne & Shirley", "", true)
	if err != nil || len(res) != 2 || res[1].ID != 77777 || res[1].Kind != "tvdb" || res[1].Title != "Laverne et Shirley" || res[1].Year != "1976" ||
		res[1].Overview != "Deux amies." || !strings.HasPrefix(res[1].Thumb, "data:image/jpeg;base64,") || res[0].Thumb != "" {
		t.Fatalf("search: %+v %v", res, err)
	}
	// the year narrows it
	res, err = tvdbSearchShows(context.Background(), tvdbKey1, "The Office", "2001", false)
	if err != nil || len(res) != 1 || res[0].ID != 78107 || f.count("GET /v4/search?limit=8&query=The+Office&type=series&year=2001") != 1 {
		t.Errorf("with a year: %+v %v %v", res, err, f.paths)
	}
	// a year from the file's name that is not one is left out
	if _, err := tvdbSearchShows(context.Background(), tvdbKey1, "The Office", "20x1", false); err != nil || f.count("GET /v4/search?limit=8&query=The+Office&type=series&year=20x1") != 0 {
		t.Errorf("a bad year was sent (%v)", err)
	}
	// the window's search
	g := newGUIServer()
	g.prefsPath = filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if r := g.tmdbCall(context.Background(), "tmdbSearch", []byte(`{"kind":"tv","query":"The Office","source":"tvdb"}`)); r["ok"] == true {
		t.Error("searched TVDB without a key")
	}
	_ = g.setTVDB("key1", "1234")
	r := g.tmdbCall(context.Background(), "tmdbSearch", []byte(`{"kind":"tv","query":"The Office","source":"tvdb"}`))
	if list, _ := r["results"].([]tmdbResult); r["ok"] != true || len(list) != 2 || list[0].Kind != "tvdb" || list[0].Title != "The Office (US)" {
		t.Errorf("the window's search: %v", r)
	}
}

type queuedInfo struct {
	Note     string `json:"tmdbNote"`
	PlexName string `json:"plexName"`
	Meta     *struct {
		Tags  map[string]string `json:"tags"`
		Cover string            `json:"cover"`
	} `json:"meta"`
	NFO *nfoDoc `json:"nfo"`
}

func (q queuedInfo) title() string {
	if q.Meta == nil {
		return ""
	}
	return q.Meta.Tags["title"]
}

func queued(g *guiServer, id int) queuedInfo {
	g.mu.Lock()
	defer g.mu.Unlock()
	var q queuedInfo
	if it := g.findItemLocked(id); it != nil {
		_ = json.Unmarshal(it.Raw, &q)
	}
	return q
}

// lookedUp waits until no queued file is still being looked up.
func lookedUp(t *testing.T, g *guiServer, ids ...int) {
	t.Helper()
	waitFor(t, "the lookup", func() bool {
		for _, id := range ids {
			if n := queued(g, id).Note; n == "" || strings.Contains(n, "looking up") {
				return false
			}
		}
		return true
	})
}

func agentOf(g *guiServer, id int) (agent, show string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, it := range g.queueStatusLocked()["items"].([]queueItem) {
		if it.ID == id {
			return it.Agent, it.Show
		}
	}
	return "?", "?"
}

// The queue's switch: a show goes to TVDB and back, with every waiting episode
// of it; a show whose name two series share is asked about once, in the
// "Which one?" window, and the choice is remembered.
func TestQueueAgentSwitch(t *testing.T) {
	fakeTools(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	agentTMDB(t)
	fakeTVDB(t)
	defer tmdbLang.Store(tmdbLanguage())
	tmdbLang.Store("en-US")
	dir := t.TempDir()
	mk := func(n string) string { p := filepath.Join(dir, n); _ = os.WriteFile(p, []byte("x"), 0o644); return p }
	prefs := filepath.Join(t.TempDir(), "settings.json")
	g := newGUIServer()
	g.prefsPath = prefs
	_ = g.setTMDBKey("k3y")
	var raws []json.RawMessage
	for _, n := range []string{"Laverne & Shirley S05E09.mkv", "Laverne & Shirley S05E10.mkv", "The Office S01E02.mkv", "Heat 1995.mkv"} {
		raws = append(raws, itemSettings(mk(n), filepath.Join(dir, strings.TrimSuffix(n, ".mkv")+"_KTL.mkv")))
	}
	ids, errs := g.queueAdd(raws)
	if len(errs) > 0 || len(ids) != 4 {
		t.Fatal(errs)
	}
	lav9, lav10, office, heat := ids[0], ids[1], ids[2], ids[3]
	if r := g.queueTMDB(nil); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, ids...)
	if q := queued(g, lav10); q.title() != "Laverne & Shirley – S05E10 – We're in the Army, Now (2)" || !strings.HasPrefix(q.Note, "TMDB: ") {
		t.Fatalf("on TMDB: %+v", q)
	}
	if q := queued(g, office); !strings.HasPrefix(q.Note, "TMDB: needs a match (2 possible results") {
		t.Fatalf("The Office on TMDB: %+v", q)
	}
	if a, show := agentOf(g, lav10); a != "" || show != "Laverne & Shirley" {
		t.Errorf("before the switch: %q %q", a, show)
	}

	// what cannot be switched
	if r := g.queueAgent(lav10, "tvdb"); r["ok"] == true {
		t.Error("switched to TVDB without a key")
	}
	_ = g.setTVDB("key1", "1234")
	if r := g.queueAgent(heat, "tvdb"); r["ok"] == true || !strings.Contains(r["error"].(string), "Only an episode") {
		t.Errorf("a film was switched: %v", r)
	}
	if r := g.queueAgent(lav10, "imdb"); r["ok"] == true {
		t.Error("an unknown source was accepted")
	}
	if r := g.queueAgent(9999, "tvdb"); r["ok"] == true {
		t.Error("a file that is not there was switched")
	}
	if len(g.tvAgents()) != 0 {
		t.Fatalf("something was remembered: %v", g.tvAgents())
	}

	// Laverne & Shirley to TVDB: both episodes, everything from TVDB
	r := g.queueAgent(lav10, "tvdb")
	if r["ok"] != true || r["files"] != 2 || r["agent"] != "tvdb" {
		t.Fatalf("switch: %v", r)
	}
	lookedUp(t, g, lav9, lav10)
	q := queued(g, lav10)
	if q.title() != "Laverne & Shirley – S05E10 – Take Two, They're Small" || q.Meta.Tags["description"] != "TVDB story 10." || q.Meta.Tags["date"] != "1979-11-01" ||
		q.PlexName != "Laverne & Shirley (1976).S05E10.Take Two, They're Small."+plexDetailsMark || filepath.Base(q.Meta.Cover) != "tmdb-tvdb-77777-s5.jpg" ||
		q.NFO == nil || len(q.NFO.Episodes) != 1 || q.NFO.Episodes[0].Title != "Take Two, They're Small" ||
		q.Note != "TVDB: Laverne & Shirley – S05E10 – Take Two, They're Small (check it with Edit)" {
		t.Errorf("on TVDB: %+v nfo %+v", q, q.NFO)
	}
	if q := queued(g, lav9); q.title() != "Laverne & Shirley – S05E09 – We're in the Army, Now" {
		t.Errorf("the other episode: %+v", q)
	}
	if a, _ := agentOf(g, lav9); a != "tvdb" {
		t.Errorf("the queue does not show TVDB: %q", a)
	}
	if a, _ := agentOf(g, office); a != "" {
		t.Errorf("another show was switched too: %q", a)
	}
	if q := queued(g, heat); !strings.HasPrefix(q.Note, "TMDB: nothing found") {
		t.Errorf("the film: %+v", q)
	}
	// remembered between sessions
	g2 := newGUIServer()
	g2.prefsPath = prefs
	if g2.tvAgents()[seriesKey(mk("Laverne & Shirley S05E01.mkv"))] != "tvdb" {
		t.Errorf("not remembered: %v", g2.tvAgents())
	}
	// "Look up metadata" again keeps to TVDB
	if r := g.queueTMDBAgain([]int{lav9}, true); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, lav9)
	if q := queued(g, lav9); !strings.HasPrefix(q.Note, "TVDB: Laverne & Shirley – S05E09") {
		t.Errorf("looked up again: %+v", q)
	}

	// The Office to TVDB: two series share the name, so it is asked about
	if r := g.queueAgent(office, "tvdb"); r["ok"] != true || r["files"] != 1 {
		t.Fatalf("switch The Office: %v", r)
	}
	lookedUp(t, g, office)
	if q := queued(g, office); !strings.HasPrefix(q.Note, "TVDB: needs a match (2 possible results") || q.title() != "" {
		t.Fatalf("The Office on TVDB: %+v", q)
	}
	showAsks := func() []tmdbAsk { // the shows still to choose (the film, which the stand-in TMDB lacks, is left out)
		var out []tmdbAsk
		for _, a := range g.tmdbUnsettled() {
			if a.Kind == "tv" {
				out = append(out, a)
			}
		}
		return out
	}
	asks := showAsks()
	if len(asks) != 1 || asks[0].Agent != "tvdb" || asks[0].Query != "The Office" || len(asks[0].IDs) != 1 {
		t.Fatalf("asks: %+v", asks)
	}
	if r := g.tmdbChoose(asks[0].Key, tmdbPick{Kind: "tvdb", ID: 73244, Title: "The Office (US) (2005)"}); r["ok"] != true || r["files"] != 1 {
		t.Fatalf("choose: %v", r)
	}
	lookedUp(t, g, office)
	q = queued(g, office)
	if q.title() != "The Office (US) – S01E02 – Diversity Day" || q.PlexName != "The Office (US) (2005).S01E02.Diversity Day."+plexDetailsMark ||
		!strings.HasSuffix(q.Note, "(as matched before; check it with Edit)") || !strings.HasPrefix(q.Note, "TVDB: ") {
		t.Errorf("The Office, chosen on TVDB: %+v", q)
	}
	if e := g.agentEntries()[asks[0].Key]; e.Agent != "tvdb" || e.ID != 73244 {
		t.Errorf("the choice: %+v", e)
	}
	if _, show := agentOf(g, office); show != "The Office (US) (2005)" {
		t.Errorf("the show's name in the queue: %q", show)
	}
	if len(showAsks()) != 0 {
		t.Errorf("still asked about: %+v", showAsks())
	}

	// back to TMDB: nothing of TVDB's stays on the file while TMDB still needs a choice
	if r := g.queueAgent(office, "tmdb"); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, office)
	q = queued(g, office)
	if !strings.HasPrefix(q.Note, "TMDB: needs a match") || q.title() != "" || q.PlexName != "" || q.NFO != nil || (q.Meta != nil && q.Meta.Cover != "") {
		t.Errorf("back on TMDB, TVDB's details were kept: %+v", q)
	}
	asks = showAsks()
	if len(asks) != 1 || asks[0].Agent != "" {
		t.Fatalf("asks on TMDB: %+v", asks)
	}
	// chosen on TMDB there
	if r := g.tmdbChoose(asks[0].Key, tmdbPick{Kind: "tv", ID: 2316, Title: "The Office (2005)"}); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, office)
	if q := queued(g, office); q.title() != "The Office – S01E02 – Diversity Day (TMDB)" || !strings.HasPrefix(q.Note, "TMDB: ") {
		t.Errorf("chosen on TMDB: %+v", q)
	}
	// and to TVDB once more: the series chosen before, without asking
	if r := g.queueAgent(office, "tvdb"); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, office)
	if q := queued(g, office); q.title() != "The Office (US) – S01E02 – Diversity Day" || !strings.Contains(q.Note, "as matched before") {
		t.Errorf("TVDB again: %+v", q)
	}
	// a TVDB choice made in the window while the show is on TVDB, then a TMDB one: the show goes back to TMDB
	g.setShowAgent(asks[0].Key, "tvdb", nil)
	g.mu.Lock()
	it := g.findItemLocked(office)
	setRawField(it, "meta", nil)
	setRawField(it, "tmdbNote", "TVDB: needs a match (2 possible results)")
	var s settings
	_ = json.Unmarshal(it.Raw, &s)
	it.s = s
	g.mu.Unlock()
	if r := g.tmdbChoose(asks[0].Key, tmdbPick{Kind: "tv", ID: 2316, Title: "The Office (2005)"}); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, office)
	if q := queued(g, office); !strings.HasPrefix(q.Note, "TMDB: The Office – S01E02") || g.tvAgents()[asks[0].Key] != "" {
		t.Errorf("a TMDB choice left the show on TVDB: %+v %v", q, g.tvAgents())
	}

	// Laverne & Shirley back to TMDB
	if r := g.queueAgent(lav9, "tmdb"); r["ok"] != true || r["files"] != 2 {
		t.Fatal(r)
	}
	lookedUp(t, g, lav9, lav10)
	if q := queued(g, lav10); q.title() != "Laverne & Shirley – S05E10 – We're in the Army, Now (2)" || !strings.HasPrefix(q.Note, "TMDB: ") ||
		!strings.HasPrefix(filepath.Base(q.Meta.Cover), "tmdb-") && q.Meta.Cover != "" {
		t.Errorf("back on TMDB: %+v", q)
	}
	if a, _ := agentOf(g, lav10); a != "" {
		t.Errorf("the queue still shows TVDB: %q", a)
	}

	// a title typed by hand is left alone by the switch
	g.mu.Lock()
	it = g.findItemLocked(lav9)
	setRawField(it, "meta", map[string]any{"tags": map[string]string{"title": "My own title"}})
	setRawField(it, "tmdbNote", "")
	_ = json.Unmarshal(it.Raw, &s)
	it.s = s
	g.mu.Unlock()
	if r := g.queueAgent(lav10, "tvdb"); r["ok"] != true || r["files"] != 1 {
		t.Fatalf("with a hand-typed title: %v", r)
	}
	lookedUp(t, g, lav10)
	if q := queued(g, lav9); q.title() != "My own title" {
		t.Errorf("a hand-typed title was replaced: %+v", q)
	}
	if q := queued(g, lav10); !strings.HasPrefix(q.Note, "TVDB: ") {
		t.Errorf("the other episode: %+v", q)
	}

	// the key removed: nothing is filled in from the wrong place, and the note says why
	_ = g.setTVDB("", "")
	if r := g.queueTMDBAgain([]int{lav10}, true); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, lav10)
	if q := queued(g, lav10); !strings.Contains(q.Note, "there is no TVDB key in Settings") {
		t.Errorf("without the key: %+v", q)
	}
	// "Forget remembered matches" keeps the shows on TVDB but forgets the series chosen by hand
	g.setShowAgent(asks[0].Key, "tvdb", &tmdbPick{Kind: "tvdb", ID: 73244, Title: "The Office (US)"})
	g.tmdbCall(context.Background(), "tmdbForget", nil)
	if e := g.agentEntries()[asks[0].Key]; e.Agent != "tvdb" || e.ID != 0 || len(g.tvdbPicks()) != 0 {
		t.Errorf("after forgetting: %+v", g.agentEntries())
	}
}

// How a show on TVDB is settled without asking: the TVDB number TMDB lists for
// a TMDB match made by hand; a clear TVDB result; or, when TVDB has several of
// the name, the one TMDB lists for a clear TMDB match.
func TestResolveTVDB(t *testing.T) {
	agentTMDB(t)
	f := fakeTVDB(t)
	ctx := context.Background()
	gsOffice := guessSearch("The Office S01E02.mkv", "")
	pkOffice := tmdbPickKey(gsOffice)
	// matched by hand on TMDB before: its TVDB number, no search
	lk := &tmdbLookup{key: "k3y", tvdb: tvdbKey1, picks: map[string]tmdbPick{pkOffice: {Kind: "tv", ID: 2316, Title: "The Office (2005)"}}}
	if fd := lk.resolveTVDB(ctx, gsOffice, pkOffice); fd.hit == nil || fd.hit.ID != 73244 || !fd.remembered || f.count("GET /v4/search") != 0 {
		t.Errorf("from the TMDB match: %+v", fd)
	}
	// chosen on TVDB by hand wins over that
	lk = &tmdbLookup{key: "k3y", tvdb: tvdbKey1, picks: map[string]tmdbPick{pkOffice: {Kind: "tv", ID: 2316}},
		tvdbPicks: map[string]tmdbPick{pkOffice: {Kind: "tvdb", ID: 78107, Title: "The Office"}}}
	if fd := lk.resolveTVDB(ctx, gsOffice, pkOffice); fd.hit == nil || fd.hit.ID != 78107 {
		t.Errorf("the TVDB choice: %+v", fd)
	}
	// nothing chosen: two series of that name on TVDB and two on TMDB, so it is asked about
	lk = &tmdbLookup{key: "k3y", tvdb: tvdbKey1}
	if fd := lk.resolveTVDB(ctx, gsOffice, pkOffice); fd.hit != nil || fd.n != 2 || fd.err != nil {
		t.Errorf("two of the name: %+v", fd)
	}
	if lk.resolveTVDB(ctx, gsOffice, pkOffice) != lk.foundTVDB[pkOffice] {
		t.Error("asked again within one lookup")
	}
	// a clear TVDB result
	gs := guessSearch("Laverne & Shirley S05E09.mkv", "")
	lk = &tmdbLookup{tvdb: tvdbKey1}
	if fd := lk.resolveTVDB(ctx, gs, tmdbPickKey(gs)); fd.hit == nil || fd.hit.ID != 77777 || fd.remembered {
		t.Errorf("a clear result: %+v", fd)
	}
	// nothing on TVDB
	gs = guessSearch("No Such Show S01E01.mkv", "")
	lk = &tmdbLookup{key: "k3y", tvdb: tvdbKey1}
	if fd := lk.resolveTVDB(ctx, gs, tmdbPickKey(gs)); fd.hit != nil || fd.n != 0 || fd.err != nil {
		t.Errorf("nothing: %+v", fd)
	}
	if note, m := (&tmdbLookup{key: "k3y", tvdb: tvdbKey1, agents: map[string]string{tmdbPickKey(gs): "tvdb"}}).file("No Such Show S01E01.mkv"); m != nil || !strings.HasPrefix(note, `TVDB: nothing found for "No Such Show"`) {
		t.Errorf("nothing found: %q", note)
	}
	// a wrong key: said plainly, nothing filled in
	gs = guessSearch("Laverne & Shirley S05E09.mkv", "")
	note, m := (&tmdbLookup{key: "k3y", tvdb: tvdbAuth{Key: "nope"}, agents: map[string]string{tmdbPickKey(gs): "tvdb"}}).file("Laverne & Shirley S05E09.mkv")
	if m != nil || !strings.Contains(note, "TVDB did not accept the key or PIN") {
		t.Errorf("a wrong key: %q", note)
	}
	// a double episode marked on the Plex names tab moves the later files one on, on TVDB too
	pk := tmdbPickKey(gs)
	lk = &tmdbLookup{tvdb: tvdbKey1, agents: map[string]string{pk: "tvdb"}, shifts: map[string][]epShift{shiftKey(pk, 5): {{At: 9, Kind: "double"}}}}
	note, m = lk.file("Laverne & Shirley S05E11.mkv")
	if m == nil || m.Tags["title"] != "Laverne & Shirley – S05E12 – The TVDB Twelve" || !strings.Contains(note, "(episode 12 on TVDB)") || m.tvdbID != 77777 || m.tvID != 0 {
		t.Errorf("after a double: %q %+v", note, m)
	}
	// a file with no title in its name, chosen on TVDB in the window (used once)
	lk = &tmdbLookup{tvdb: tvdbKey1, picks: map[string]tmdbPick{"file|S05E09.mkv": {Kind: "tvdb", ID: 77777, Title: "Laverne & Shirley"}}}
	if note, m := lk.file("S05E09.mkv"); m == nil || !strings.HasPrefix(note, "TVDB: Laverne & Shirley") {
		t.Errorf("a one-off TVDB choice: %q %+v", note, m)
	}
}

// The Plex names tab follows the show's choice: names from TVDB, no question
// about numbering, and back to TMDB's when the show is switched back.
func TestPlexNamesTabFollowsAgent(t *testing.T) {
	ffmpeg, e1 := exec.LookPath("ffmpeg")
	_, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("needs ffmpeg")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	agentTMDB(t)
	fakeTVDB(t)
	defer tmdbLang.Store(tmdbLanguage())
	tmdbLang.Store("en-US")
	dir := t.TempDir()
	var paths []string
	for n := 7; n <= 12; n++ {
		p := filepath.Join(dir, fmt.Sprintf("Laverne & Shirley S05E%02d.mkv", n))
		d := "2"
		if n == 9 {
			d = "4" // the hour-long one
		}
		if b, err := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=s=640x480:r=10:d="+d, "-c:v", "mpeg4", p).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		paths = append(paths, p)
	}
	g := newGUIServer()
	g.prefsPath = filepath.Join(t.TempDir(), "settings.json")
	_ = g.setTMDBKey("k3y")
	_ = g.setTVDB("key1", "1234")
	key := seriesKey(paths[0])
	g.setShowAgent(key, "tvdb", nil)
	g.renAddPaths(paths)
	var st []tvmStatus
	for i := 0; i < 200; i++ {
		renWait(t, g)
		if st, _ = g.renList()["tvmaze"].([]tvmStatus); len(st) > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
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
		if !strings.HasPrefix(r.Note, "TVDB: ") {
			t.Errorf("%s was not looked up on TVDB: %q", r.Name, r.Note)
		}
	}
	if len(st) != 1 || st[0].Source != "tvdb" || st[0].Kind != "chosen" || st[0].Text != "looked up on TVDB (23 episodes in this season)" {
		t.Errorf("what the tab says: %+v", st)
	}
	l := g.renList()
	if n, _ := l["numbering"].([]numberingSuggestion); len(n) != 0 {
		t.Errorf("a numbering question for a show on TVDB: %+v", n)
	}
	if d, _ := l["doubles"].([]doubleSuggestion); len(d) != 0 {
		t.Errorf("TVDB lists the long episode as one: no double to suggest, got %+v", d)
	}
	if f := g.renSizeFactor(paths[2]); f != 2 { // S05E09: one episode of twice the length on TVDB
		t.Errorf("size factor of the long episode: %v", f)
	}
	if f := g.renSizeFactor(paths[3]); f != 0 {
		t.Errorf("size factor of an ordinary episode: %v", f)
	}

	// back to TMDB: its names, and its question about the numbering comes back
	g.setShowAgent(key, "tmdb", nil)
	var ids []int
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	if r := g.renLookupAgain(ids, nil, true); r["ok"] != true {
		t.Fatal(r)
	}
	time.Sleep(50 * time.Millisecond)
	for _, r := range renWait(t, g) {
		if r.Name == "Laverne & Shirley S05E10.mkv" && (!strings.Contains(r.Proposed, "S05E10.We're in the Army, Now (2)") || !strings.HasPrefix(r.Note, "TMDB: ")) {
			t.Errorf("back on TMDB: %q %q", r.Proposed, r.Note)
		}
	}
	var sug []numberingSuggestion
	for i := 0; i < 200 && len(sug) == 0; i++ {
		renWait(t, g)
		sug, _ = g.renList()["numbering"].([]numberingSuggestion)
		time.Sleep(30 * time.Millisecond)
	}
	if len(sug) != 1 || strings.Join(sug[0].Differ, ",") != "tvdb" {
		t.Errorf("TMDB's numbering question: %+v", sug)
	}
}

// One odd field in TVDB's answer must not spoil the rest of it.
func TestTVDBTolerantReading(t *testing.T) {
	var r struct {
		Data []tvdbHit `json:"data"`
	}
	in := `{"data":[{"tvdb_id":73244,"id":"series-73244","name":"The Office (US)","year":2005,"overview":null,"thumbnail":{"x":1},
		"aliases":[{"name":"The Office US"},"Office, The",7],"translations":["eng"],"overviews":{"eng":"Paper.","spa":null}},
		{"id":"series-78107","name":"The Office","year":"2001","aliases":null,"translations":{"fra":"Le Bureau"}}]}`
	if err := json.Unmarshal([]byte(in), &r); err != nil {
		t.Fatal(err)
	}
	a, b := r.Data[0], r.Data[1]
	if a.num() != 73244 || a.Year != "2005" || a.Overview != "" || a.Thumbnail != "" || strings.Join(a.Aliases, "|") != "The Office US|Office, The" ||
		len(a.Translations) != 0 || a.Overviews["eng"] != "Paper." {
		t.Errorf("first: %+v", a)
	}
	if b.num() != 78107 || b.Year != "2001" || len(b.Aliases) != 0 || b.Translations["fra"] != "Le Bureau" || !b.named("le bureau") {
		t.Errorf("second: %+v", b)
	}
}
