package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The stand-in show for episode orders, "Long Run" (TMDB 500, TVDB 5000):
//
//	aired:    S00E01 (100)  S01E01-E03 (101 102 103)  S02E01-E03 (104 105 106)
//	absolute: S01E01-E06 (101 … 106); TVDB lists it, TMDB does not (it is counted)
//	DVD:      S01: 102 101 103 (the first two swapped)
//	          S02 on TMDB: 104 105 106;  on TVDB: 104, then 105 and 106 as one episode 2
//
// "Second Show" (TMDB 501) has an absolute group in two parts, with a part of specials.
type orderEp struct {
	id, s, n int
	name     string
}

var longRun = []orderEp{{100, 0, 1, "A Special"}, {101, 1, 1, "One"}, {102, 1, 2, "Two"}, {103, 1, 3, "Three"},
	{104, 2, 1, "Four"}, {105, 2, 2, "Five (1)"}, {106, 2, 3, "Five (2)"}}

func longRunEp(id int) orderEp {
	for _, e := range longRun {
		if e.id == id {
			return e
		}
	}
	return orderEp{}
}

// orderTMDB answers like TMDB for the two shows. groupsFail: the list of
// episode groups cannot be read.
func orderTMDB(t *testing.T, groupsFail *bool) *[]string {
	t.Helper()
	var asked []string
	var mu sync.Mutex // the queue's and the tab's lookups ask at the same time
	tmEp := func(e orderEp) map[string]any {
		return map[string]any{"id": e.id, "episode_number": e.n, "season_number": e.s, "name": e.name, "air_date": fmt.Sprintf("2004-10-%02d", e.id-99),
			"overview": e.name + " story.", "runtime": 24}
	}
	group := func(parts map[int][]int) []map[string]any {
		var out []map[string]any
		for order, ids := range parts {
			var eps []map[string]any
			for i, id := range ids {
				x := tmEp(longRunEp(id))
				x["order"] = i
				eps = append(eps, x)
			}
			out = append(out, map[string]any{"id": fmt.Sprint("part", order), "name": fmt.Sprint("Part ", order), "order": order, "episodes": eps})
		}
		return out
	}
	reSeason := regexp.MustCompile(`^/3/tv/500/season/(\d+)$`)
	reEp := regexp.MustCompile(`^/3/tv/500/season/(\d+)/episode/(\d+)$`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, p)
		write := func(v any) { b, _ := json.Marshal(v); _, _ = w.Write(b) }
		q := strings.ToLower(r.URL.Query().Get("query"))
		switch {
		case p == "/3/search/tv" && strings.Contains(q, "long run"):
			write(map[string]any{"results": []map[string]any{{"id": 500, "name": "Long Run", "first_air_date": "2004-10-05"}}})
		case p == "/3/search/tv" && strings.Contains(q, "second show"):
			write(map[string]any{"results": []map[string]any{{"id": 501, "name": "Second Show", "first_air_date": "2010-01-01"}}})
		case p == "/3/search/tv" || p == "/3/search/movie":
			write(map[string]any{"results": []any{}})
		case p == "/3/tv/500/external_ids":
			write(map[string]any{"tvdb_id": 5000})
		case p == "/3/tv/500":
			write(map[string]any{"name": "Long Run", "first_air_date": "2004-10-05", "overview": "A long show.",
				"seasons": []map[string]any{{"season_number": 2, "episode_count": 3}, {"season_number": 0, "episode_count": 1}, {"season_number": 1, "episode_count": 3}}})
		case p == "/3/tv/501":
			write(map[string]any{"name": "Second Show", "first_air_date": "2010-01-01",
				"seasons": []map[string]any{{"season_number": 1, "episode_count": 2}, {"season_number": 2, "episode_count": 2}}})
		case p == "/3/tv/500/episode_groups":
			if groupsFail != nil && *groupsFail {
				w.WriteHeader(500)
				write(map[string]any{"status_message": "Internal error"})
				return
			}
			write(map[string]any{"id": 500, "results": []map[string]any{
				{"id": "gprod", "name": "Production", "type": 6, "episode_count": 6, "group_count": 1},
				{"id": "gdvdsmall", "name": "UK DVDs", "type": 3, "episode_count": 3, "group_count": 1},
				{"id": "gdvd", "name": "US DVDs", "type": 3, "episode_count": 6, "group_count": 2}}})
		case p == "/3/tv/501/episode_groups":
			write(map[string]any{"id": 501, "results": []map[string]any{{"id": "gabs", "name": "Absolute Order", "type": 2, "episode_count": 5, "group_count": 3}}})
		case p == "/3/tv/episode_group/gdvd":
			write(map[string]any{"id": "gdvd", "type": 3, "groups": group(map[int][]int{2: {104, 105, 106}, 1: {102, 101, 103}})})
		case p == "/3/tv/episode_group/gprod":
			write(map[string]any{"id": "gprod", "type": 6, "groups": group(map[int][]int{0: {103, 101}, 1: {104}})})
		case p == "/3/tv/episode_group/gabs":
			// its own episodes: aired S01E01-E02 (201 202) and S02E01-E02 (203 204), and a special (200)
			mk := func(order int, eps ...[3]int) map[string]any {
				var list []map[string]any
				for i, e := range eps {
					list = append(list, map[string]any{"id": e[0], "season_number": e[1], "episode_number": e[2], "name": fmt.Sprint("Second ", e[0]), "order": i, "runtime": nil})
				}
				return map[string]any{"order": order, "episodes": list}
			}
			write(map[string]any{"id": "gabs", "type": 2, "groups": []map[string]any{
				mk(2, [3]int{203, 2, 1}, [3]int{204, 2, 2}), mk(0, [3]int{200, 0, 1}), mk(1, [3]int{201, 1, 1}, [3]int{202, 1, 2})}})
		case reSeason.MatchString(p):
			s, _ := strconv.Atoi(reSeason.FindStringSubmatch(p)[1])
			var eps []map[string]any
			for _, e := range longRun {
				if e.s == s {
					eps = append(eps, tmEp(e))
				}
			}
			if len(eps) == 0 {
				w.WriteHeader(404)
				write(map[string]any{"status_message": "not found"})
				return
			}
			write(map[string]any{"episodes": eps})
		case reEp.MatchString(p):
			m := reEp.FindStringSubmatch(p)
			s, _ := strconv.Atoi(m[1])
			n, _ := strconv.Atoi(m[2])
			for _, e := range longRun {
				if e.s == s && e.n == n {
					write(tmEp(e))
					return
				}
			}
			w.WriteHeader(404)
			write(map[string]any{"status_message": "not found"})
		default:
			w.WriteHeader(404)
			write(map[string]any{"status_message": "not found"})
		}
	}))
	t.Cleanup(srv.Close)
	oldAPI, oldImg := tmdbAPI, tmdbImages
	tmdbAPI, tmdbImages = srv.URL+"/3", srv.URL+"/img/"
	ordersForget()
	t.Cleanup(func() { tmdbAPI, tmdbImages = oldAPI, oldImg; ordersForget() })
	fakeTVmaze(t, nil)
	return &asked
}

// orderTVDB answers like TVDB for Long Run (5000), key "key1" and PIN "1234".
// noAbsolute: the show has no absolute order of its own.
func orderTVDB(t *testing.T, noAbsolute bool) {
	t.Helper()
	type place struct{ id, s, n int }
	orders := map[string][]place{
		"absolute": {{101, 1, 1}, {102, 1, 2}, {103, 1, 3}, {104, 1, 4}, {105, 1, 5}, {106, 1, 6}},
		"dvd":      {{102, 1, 1}, {101, 1, 2}, {103, 1, 3}, {104, 2, 1}, {105, 2, 2}, {106, 2, 2}},
	}
	for _, e := range longRun {
		orders["official"] = append(orders["official"], place{e.id, e.s, e.n})
	}
	if noAbsolute {
		delete(orders, "absolute")
	}
	reEps := regexp.MustCompile(`^/v4/series/5000/episodes/(\w+)(?:/(\w+))?$`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(v any) { b, _ := json.Marshal(v); _, _ = w.Write(b) }
		p := r.URL.Path
		switch {
		case p == "/v4/login":
			write(map[string]any{"data": map[string]string{"token": "tok"}})
		case r.Header.Get("Authorization") != "Bearer tok":
			w.WriteHeader(401)
		case p == "/v4/search":
			if strings.Contains(strings.ToLower(r.URL.Query().Get("query")), "long run") {
				write(map[string]any{"data": []map[string]any{{"id": "series-5000", "tvdb_id": "5000", "name": "Long Run", "year": "2004"}}})
			} else {
				write(map[string]any{"data": []any{}})
			}
		case p == "/v4/series/5000/extended":
			types := []map[string]any{{"type": "official", "name": "Aired Order"}, {"type": "dvd", "name": "DVD Order"}}
			seasons := []map[string]any{{"number": 1, "type": map[string]any{"type": "official"}}, {"number": 1, "type": map[string]any{"type": "dvd"}}}
			if !noAbsolute {
				seasons = append(seasons, map[string]any{"number": 1, "type": map[string]any{"type": "absolute"}})
			}
			write(map[string]any{"data": map[string]any{"id": 5000, "name": "Long Run", "overview": "A long show.", "firstAired": "2004-10-05", "year": "2004",
				"originalLanguage": "eng", "seasonTypes": types, "seasons": seasons}})
		case reEps.MatchString(p):
			m := reEps.FindStringSubmatch(p)
			var eps []map[string]any
			for _, x := range orders[m[1]] { // an order the show does not have: an empty list
				e := longRunEp(x.id)
				if s := r.URL.Query().Get("season"); s != "" && s != fmt.Sprint(x.s) {
					continue
				}
				eps = append(eps, map[string]any{"id": x.id, "seasonNumber": x.s, "number": x.n, "name": e.name, "aired": fmt.Sprintf("2004-10-%02d", x.id-99),
					"runtime": 24, "overview": e.name + " story."})
			}
			if eps == nil {
				eps = []map[string]any{}
			}
			write(map[string]any{"data": map[string]any{"series": map[string]any{"id": 5000}, "episodes": eps}, "links": map[string]any{"next": nil}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	old, oldArt := tvdbAPI, tvdbArtworks
	tvdbAPI, tvdbArtworks = srv.URL+"/v4", srv.URL
	tvdbForget()
	ordersForget()
	t.Cleanup(func() { tvdbAPI, tvdbArtworks = old, oldArt; tvdbForget(); ordersForget() })
}

func TestCrossOrders(t *testing.T) {
	abs := []ordEp{{ID: 1, Season: 1, Number: 1, AirS: 1, AirN: 1}, {ID: 2, Season: 1, Number: 2, AirS: 1, AirN: 2}, {ID: 3, Season: 1, Number: 3, AirS: 2, AirN: 1},
		{ID: 4, Season: 1, Number: 4, AirS: 2, AirN: 2}, {ID: 9, Season: 1, Number: 5}} // the last is not in the aired order
	dvd := []ordEp{{ID: 2, Season: 1, Number: 1, AirS: 1, AirN: 2}, {ID: 1, Season: 1, Number: 2, AirS: 1, AirN: 1},
		{ID: 3, Season: 2, Number: 1, AirS: 2, AirN: 1, Name: "Half"}, {ID: 4, Season: 2, Number: 1, AirS: 2, AirN: 2, Name: "Other Half"}}
	counted := []ordEp{{Season: 1, Number: 1, AirS: 1, AirN: 1}, {Season: 1, Number: 2, AirS: 1, AirN: 2}, {Season: 1, Number: 3, AirS: 2, AirN: 1}}
	for _, c := range []struct {
		what           string
		read, name     []ordEp
		s, first, last int
		wantS          int
		want           tmdbEp
		err            string
	}{
		{"absolute to aired", abs, nil, 1, 3, 0, 2, tmdbEp{First: 1}, ""},
		{"aired to absolute", nil, abs, 2, 2, 0, 1, tmdbEp{First: 4}, ""},
		{"absolute to DVD, by the episode itself", abs, dvd, 1, 1, 0, 1, tmdbEp{First: 2}, ""},
		{"a double in the name", abs, nil, 1, 3, 4, 2, tmdbEp{First: 1, Last: 2}, ""},
		{"one DVD episode of two aired ones", dvd, nil, 2, 1, 0, 2, tmdbEp{First: 1, Last: 2}, ""},
		{"two aired episodes in one file, one DVD episode", nil, dvd, 2, 1, 2, 2, tmdbEp{First: 1}, ""},
		{"a double across seasons", abs, nil, 1, 2, 3, 0, tmdbEp{}, "different seasons in the Aired order (S01E02 and S02E01)"},
		{"a double that is apart in the other order", abs, dvd, 1, 2, 3, 0, tmdbEp{}, "different seasons"},
		{"not in the read order", abs, nil, 3, 5, 0, 0, tmdbEp{}, "there is no S03E05 in this show's Absolute order"},
		{"not in the aired order", abs, nil, 1, 5, 0, 0, tmdbEp{}, "S01E05 (Absolute order) is not in the aired order"},
		{"not in the name order", nil, dvd, 3, 1, 0, 0, tmdbEp{}, "is not in this show's DVD order"},
		{"the counted absolute order (no ids), both ways", counted, nil, 1, 3, 0, 2, tmdbEp{First: 1}, ""},
		{"aired to counted", nil, counted, 1, 2, 0, 1, tmdbEp{First: 2}, ""},
		{"an id on one side only", counted, dvd, 1, 2, 0, 1, tmdbEp{First: 1}, ""},
	} {
		rl, nl := "Absolute", "Aired"
		if c.name != nil {
			nl = "DVD"
		}
		s, ep, eps, err := crossOrders(c.read, c.name, rl, nl, c.s, c.first, c.last)
		switch {
		case c.err != "":
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: error %v, want %q", c.what, err, c.err)
			}
		case err != nil || s != c.wantS || ep != c.want || len(eps) == 0:
			t.Errorf("%s: S%d %+v (%v), want S%d %+v", c.what, s, ep, err, c.wantS, c.want)
		}
	}
	// two episodes that share a number become one, with a joined title
	_, _, eps, _ := crossOrders(nil, dvd, "Aired", "DVD", 2, 1, 2)
	if l := seasonList(eps); len(l) != 1 || l[0].Name != "Half / Other Half" || l[0].Number != 1 {
		t.Errorf("joined: %+v", l)
	}
}

func TestOrderChoices(t *testing.T) {
	for v, want := range map[string][2]string{"": {"aired", ""}, "aired": {"aired", ""}, "DVD": {"dvd", ""}, "dvd:abc123": {"dvd", "abc123"}, " absolute ": {"absolute", ""}} {
		if k, g := splitOrder(v); k != want[0] || g != want[1] {
			t.Errorf("%q → %q %q", v, k, g)
		}
	}
	for v, want := range map[string]bool{"aired": true, "dvd": true, "dvd:5acf93e60e0a26346d0000ce": true, "story:x1": true, "custom7": true, "no good": false, "<b>": false, "dvd:../x": false, "dvd:" + strings.Repeat("a", 50): false} {
		if knownOrder(v) != want {
			t.Errorf("knownOrder(%q) != %v", v, want)
		}
	}
	groups := []tmdbGroupInfo{{ID: "g1", Name: "US DVDs", Type: 3}, {ID: "g2", Name: "UK DVDs", Type: 3}, {ID: "g3", Name: "Production", Type: 6}}
	if o := tmdbOrderOptions(groups); len(o) != 4 || o[0] != (orderOption{"dvd:g1", "DVD: US DVDs"}) || o[2] != (orderOption{"production:g3", "Production"}) ||
		o[3].Value != "absolute" || !strings.Contains(o[3].Label, "counted") {
		t.Errorf("TMDB options: %+v", o)
	}
	for choice, want := range map[string]orderUse{
		"":            {Kind: "aired", Label: "Aired"},
		"dvd":         {Kind: "dvd", Group: "g1", Label: "DVD (US DVDs)"},
		"dvd:g2":      {Kind: "dvd", Group: "g2", Label: "DVD (UK DVDs)"},
		"dvd:gone":    {Kind: "dvd", Group: "g1", Label: "DVD (US DVDs)"}, // the group is gone: the first of its kind
		"absolute":    {Kind: "absolute", Label: "Absolute", Synth: true},
		"digital":     {Kind: "aired", Label: "Aired", Missing: "Digital"},
		"alternate":   {Kind: "aired", Label: "Aired", Missing: "Alternate"},
		"production:": {Kind: "production", Group: "g3", Label: "Production"},
	} {
		if got := resolveTMDBOrder(groups, choice); got != want {
			t.Errorf("TMDB %q → %+v, want %+v", choice, got, want)
		}
	}
	types := []string{"alternate", "dvd"}
	if o := tvdbOrderOptions(types); len(o) != 3 || o[0].Value != "dvd" || o[1].Value != "alternate" || o[2].Value != "absolute" {
		t.Errorf("TVDB options: %+v", o)
	}
	if o := tvdbOrderOptions([]string{"absolute"}); len(o) != 2 || o[0].Value != "dvd" || o[1].Label != "Absolute" { // DVD is always offered
		t.Errorf("TVDB options with an absolute order: %+v", o)
	}
	for choice, want := range map[string]orderUse{
		"dvd:g1":   {Kind: "dvd", Label: "DVD"}, // a TMDB group's choice, on TVDB: its kind
		"absolute": {Kind: "absolute", Label: "Absolute", Synth: true},
		"regional": {Kind: "aired", Label: "Aired", Missing: "Regional"},
	} {
		if got := resolveTVDBOrder(types, choice); got != want {
			t.Errorf("TVDB %q → %+v, want %+v", choice, got, want)
		}
	}
}

func TestTMDBOrderLists(t *testing.T) {
	orderTMDB(t, nil)
	defer tmdbLang.Store(tmdbLanguage())
	tmdbLang.Store("en-US")
	ctx := context.Background()
	groups, err := tmdbShowGroups(ctx, "k", 500)
	if err != nil || len(groups) != 3 || groups[0].ID != "gdvd" || groups[1].ID != "gdvdsmall" { // by kind, the fullest first
		t.Fatalf("groups: %+v %v", groups, err)
	}
	dvd, err := tmdbGroupList(ctx, "k", "gdvd", "dvd")
	if err != nil || len(dvd) != 6 || dvd[0] != (ordEp{ID: 102, Season: 1, Number: 1, AirS: 1, AirN: 2, Name: "Two", Air: "2004-10-03", Overview: "Two story.", Runtime: 24}) ||
		dvd[3].ID != 104 || dvd[3].Season != 2 || dvd[3].Number != 1 {
		t.Fatalf("DVD group: %+v %v", dvd, err)
	}
	// an absolute group: one season numbered straight through its parts, specials apart
	abs, err := tmdbGroupList(ctx, "k", "gabs", "absolute")
	if err != nil || len(abs) != 5 {
		t.Fatalf("absolute group: %+v %v", abs, err)
	}
	for i, want := range [][3]int{{200, 0, 1}, {201, 1, 1}, {202, 1, 2}, {203, 1, 3}, {204, 1, 4}} {
		if e := abs[i]; e.ID != want[0] || e.Season != want[1] || e.Number != want[2] {
			t.Errorf("absolute %d: %+v, want %v", i, e, want)
		}
	}
	// parts counted from 0, none of them specials: part 0 is the first season
	prod, err := tmdbGroupList(ctx, "k", "gprod", "production")
	if err != nil || len(prod) != 3 || prod[0].Season != 1 || prod[0].Number != 1 || prod[2].Season != 2 || prod[2].ID != 104 {
		t.Fatalf("production group: %+v %v", prod, err)
	}
	// no absolute group: the aired episodes counted, specials left out
	c, err := tmdbCountedAbsolute(ctx, "k", 500)
	if err != nil || len(c) != 6 || c[3] != (ordEp{Season: 1, Number: 4, AirS: 2, AirN: 1}) {
		t.Fatalf("counted: %+v %v", c, err)
	}
}

// orderGUI is a window with the stand-in sources and files of Long Run queued.
func orderGUI(t *testing.T, names ...string) (*guiServer, []int, string) {
	t.Helper()
	fakeTools(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	tmdbLang.Store("en-US")
	dir := t.TempDir()
	g := newGUIServer()
	g.prefsPath = tempPrefs(t)
	_ = g.setTMDBKey("k3y")
	var raws []json.RawMessage
	for _, n := range names {
		p := filepath.Join(dir, n)
		_ = os.WriteFile(p, []byte("x"), 0o644)
		raws = append(raws, itemSettings(p, filepath.Join(dir, strings.TrimSuffix(n, ".mkv")+"_KTL.mkv")))
	}
	ids, errs := g.queueAdd(raws)
	if len(errs) > 0 || len(ids) != len(names) {
		t.Fatal(errs)
	}
	return g, ids, dir
}

func orderOf(g *guiServer, key string) orderView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.queueStatusLocked()["orders"].(map[string]orderView)[key]
}

// The queue: a show read in absolute order and named in aired order, the
// other way round, a DVD group, the Settings default, and files with only an
// episode number.
func TestQueueEpisodeOrdersTMDB(t *testing.T) {
	fail := false
	asked := orderTMDB(t, &fail)
	defer tmdbLang.Store(tmdbLanguage())
	g, ids, _ := orderGUI(t, "Long Run S01E05.mkv", "Long Run S01E02.mkv", "Long Run - 06.mkv", "Long Run S02E02-E03.mkv", "Heat 1995.mkv")
	e5, e2, bare, double := ids[0], ids[1], ids[2], ids[3]
	key := "tv|long run"
	if seriesKey(filepath.Join("x", "Long Run - 06.mkv")) != key {
		t.Fatal("a file with only an episode number is not of its show")
	}
	if r := g.queueTMDB(nil); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, ids...)
	// nothing chosen: the aired order, as before (season 1 has no episode 5)
	if q := queued(g, e5); !strings.HasPrefix(q.Note, "TMDB: season 1, episode 5:") || q.title() != "" {
		t.Errorf("aired S01E05: %+v", q)
	}
	if q := queued(g, e2); q.title() != "Long Run – S01E02 – Two" {
		t.Errorf("aired S01E02: %+v", q)
	}
	// a file with only an episode number is read in absolute order whatever is chosen
	if q := queued(g, bare); q.title() != "Long Run – S02E03 – Five (2)" || q.PlexName != "Long Run (2004).S02E03.Five (2)."+plexDetailsMark ||
		!strings.Contains(q.Note, "(read as episode 6 in Absolute order; named in Aired order)") {
		t.Errorf("Long Run - 06: %+v", q)
	}
	// the lookup told the window which orders the show has
	v := orderOf(g, key)
	if v.Read != "aired" || v.Name != "aired" || len(v.Options) != 5 || v.Options[0].Value != "aired" || v.Options[1] != (orderOption{"dvd:gdvd", "DVD: US DVDs"}) ||
		v.Options[4].Value != "absolute" {
		t.Fatalf("orders of the show: %+v", v)
	}

	// what cannot be chosen
	for _, bad := range [][3]string{{"movie|heat|1995", "read", "dvd"}, {key, "read", "side ways"}, {key, "both", "dvd"}, {"", "read", "dvd"}} {
		if r := g.setShowOrder(bad[0], bad[1], bad[2], true); r["ok"] == true {
			t.Errorf("accepted: %v", bad)
		}
	}

	// the files are in absolute order: every waiting episode of the show is looked up again
	r := g.setShowOrder(key, "read", "absolute", true)
	if r["ok"] != true || r["files"] != 4 {
		t.Fatalf("set read: %v", r)
	}
	lookedUp(t, g, e5, e2, bare, double)
	q := queued(g, e5)
	if q.title() != "Long Run – S02E02 – Five (1)" || q.Meta.Tags["date"] != "2004-10-06" || q.Meta.Tags["description"] != "Five (1) story." ||
		q.PlexName != "Long Run (2004).S02E02.Five (1)."+plexDetailsMark || q.NFO == nil || len(q.NFO.Episodes) != 1 ||
		q.NFO.Episodes[0].Season != 2 || q.NFO.Episodes[0].Episode != 2 ||
		!strings.Contains(q.Note, "(read as S01E05 in Absolute order; named in Aired order)") {
		t.Errorf("absolute S01E05 → aired: %+v nfo %+v", q, q.NFO)
	}
	if q := queued(g, e2); q.title() != "Long Run – S01E02 – Two" {
		t.Errorf("absolute S01E02: %+v", q)
	}
	if q := queued(g, double); !strings.HasPrefix(q.Note, "TMDB: there is no S02E02 in this show's Absolute order") || q.title() != "" || q.PlexName != "" {
		t.Errorf("a season the absolute order does not have: %+v", q)
	}
	if v := orderOf(g, key); v.Read != "absolute" || v.Name != "aired" {
		t.Errorf("after the choice: %+v", v)
	}
	if !g.customOrder(filepath.Join("x", "Long Run S01E05.mkv")) || g.customOrder(filepath.Join("x", "Other Show S01E05.mkv")) || g.customOrder(filepath.Join("x", "Heat 1995.mkv")) {
		t.Error("customOrder")
	}

	// named in absolute order too: the file's own numbers, the episode's own details
	if r := g.setShowOrder(key, "name", "absolute", true); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, e5, e2, bare, double)
	q = queued(g, e5)
	if q.title() != "Long Run – S01E05 – Five (1)" || q.PlexName != "Long Run (2004).S01E05.Five (1)."+plexDetailsMark || q.Meta.Tags["date"] != "2004-10-06" ||
		q.NFO.Episodes[0].Season != 1 || q.NFO.Episodes[0].Episode != 5 || q.NFO.Episodes[0].Title != "Five (1)" || !strings.Contains(q.Note, "(Absolute order)") {
		t.Errorf("absolute → absolute: %+v nfo %+v", q, q.NFO)
	}
	if q := queued(g, bare); q.title() != "Long Run – S01E06 – Five (2)" {
		t.Errorf("bare number, absolute name: %+v", q)
	}

	// files in aired order, named by the US DVDs: S01E02 is the first episode there; a double stays a double
	g.setShowOrder(key, "read", "aired", false)
	if r := g.setShowOrder(key, "name", "dvd:gdvd", true); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e2); q.title() != "Long Run – S01E01 – Two" || q.PlexName != "Long Run (2004).S01E01.Two."+plexDetailsMark ||
		!strings.Contains(q.Note, "(read as S01E02 in Aired order; named in DVD (US DVDs) order)") {
		t.Errorf("aired → DVD: %+v", q)
	}
	if q := queued(g, double); q.title() != "Long Run – S02E02-E03 – Five (Parts 1 & 2)" || q.PlexName != "Long Run (2004).S02E02-E03.Five."+plexDetailsMark ||
		len(q.NFO.Episodes) != 2 || q.NFO.Episodes[1].Episode != 3 {
		t.Errorf("a double, aired → DVD: %+v nfo %+v", q, q.NFO)
	}
	if v := orderOf(g, key); v.Read != "aired" || v.Name != "dvd:gdvd" {
		t.Errorf("DVD chosen: %+v", v)
	}
	// read by the DVDs, named as aired: the reverse
	g.setShowOrder(key, "read", "dvd:gdvd", false)
	g.setShowOrder(key, "name", "aired", true)
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e2); q.title() != "Long Run – S01E01 – One" {
		t.Errorf("DVD → aired: %+v", q)
	}

	// back to aired both ways: exactly as before, and remembered after a restart
	g.setShowOrder(key, "read", "aired", true)
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e5); !strings.HasPrefix(q.Note, "TMDB: season 1, episode 5:") || q.title() != "" || q.PlexName != "" {
		t.Errorf("back on aired, S01E05 kept the other order's details: %+v", q)
	}
	g2 := newGUIServer()
	g2.prefsPath = g.prefsPath
	if o := g2.orderState(); o.Shows[key].Read != "aired" || o.Shows[key].Name != "aired" || o.Seen[key].Src != "tmdb" || len(o.Seen[key].Opts) != 4 {
		t.Errorf("remembered: %+v", o)
	}

	// the Settings default: every show without a choice of its own. This show has one (aired), so it stays.
	if r := g.setOrderDefaults("absolute", "sideways"); r["ok"] == true {
		t.Error("an unknown default was accepted")
	}
	if r := g.setOrderDefaults("absolute", "aired"); r["ok"] != true || r["files"] != 4 {
		t.Fatalf("defaults: %v", r)
	}
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e5); q.title() != "" {
		t.Errorf("the default overrode the show's own choice: %+v", q)
	}
	g.changeOrders(func(p *orderPrefs) { delete(p.Shows, key) })
	if g.relookShow(key, false) != 4 {
		t.Fatal("relook")
	}
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e5); q.title() != "Long Run – S02E02 – Five (1)" {
		t.Errorf("default absolute: %+v", q)
	}
	if v := orderOf(g, key); v.Read != "absolute" || v.Name != "aired" {
		t.Errorf("default shown: %+v", v)
	}
	// a default the show does not have: aired is used, and the row says so
	g.setOrderDefaults("aired", "aired")
	g.changeOrders(func(p *orderPrefs) { p.Default = showOrder{Read: "digital"} })
	g.relookShow(key, false)
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e2); q.title() != "Long Run – S01E02 – Two" || !strings.Contains(q.Note, "(this show has no Digital order on TMDB: aired order used)") {
		t.Errorf("a missing default: %+v", q)
	}
	if v := orderOf(g, key); v.Read != "digital" || !strings.Contains(v.Options[len(v.Options)-1].Label, "not found for this show") {
		t.Errorf("a missing default in the list: %+v", v)
	}
	g.changeOrders(func(p *orderPrefs) { p.Default = showOrder{} })

	// the list of orders cannot be read: an aired show is looked up as ever, another order says why not
	ordersForget()
	fail = true
	g.relookShow(key, false)
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e2); q.title() != "Long Run – S01E02 – Two" {
		t.Errorf("aired, with the list of orders unreadable: %+v", q)
	}
	g.setShowOrder(key, "read", "absolute", true)
	lookedUp(t, g, e5, e2, bare, double)
	if q := queued(g, e5); !strings.HasPrefix(q.Note, "TMDB: ") || q.title() != "" {
		t.Errorf("another order, with the list unreadable: %+v", q)
	}
	fail = false
	n := 0
	for _, p := range *asked {
		if p == "/3/tv/episode_group/gdvd" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the DVD group was read %d times, want once", n)
	}
}

// A show looked up on TVDB: its season types.
func TestQueueEpisodeOrdersTVDB(t *testing.T) {
	orderTMDB(t, nil)
	orderTVDB(t, false)
	defer tmdbLang.Store(tmdbLanguage())
	g, ids, _ := orderGUI(t, "Long Run S01E05.mkv", "Long Run S02E02.mkv", "Long Run - 04.mkv")
	e5, s2e2, bare := ids[0], ids[1], ids[2]
	_ = g.setTVDB("key1", "1234")
	key := "tv|long run"
	if r := g.queueAgent(e5, "tvdb"); r["ok"] != true || r["files"] != 3 {
		t.Fatal(r)
	}
	lookedUp(t, g, ids...)
	if q := queued(g, s2e2); q.title() != "Long Run – S02E02 – Five (1)" || !strings.HasPrefix(q.Note, "TVDB: ") || strings.Contains(q.Note, "order") {
		t.Errorf("TVDB aired: %+v", q)
	}
	if q := queued(g, e5); !strings.HasPrefix(q.Note, "TVDB: TVDB has no episode 5 in season 1") {
		t.Errorf("TVDB aired S01E05: %+v", q)
	}
	if q := queued(g, bare); q.title() != "Long Run – S02E01 – Four" || !strings.Contains(q.Note, "read as episode 4 in Absolute order; named in Aired order") {
		t.Errorf("TVDB bare number: %+v", q)
	}
	if v := orderOf(g, key); len(v.Options) != 3 || v.Options[1] != (orderOption{"dvd", "DVD"}) || v.Options[2] != (orderOption{"absolute", "Absolute"}) {
		t.Fatalf("TVDB's orders: %+v", v)
	}
	// absolute files, aired names
	if r := g.setShowOrder(key, "read", "absolute", true); r["ok"] != true || r["files"] != 3 {
		t.Fatal(r)
	}
	lookedUp(t, g, ids...)
	q := queued(g, e5)
	if q.title() != "Long Run – S02E02 – Five (1)" || q.PlexName != "Long Run (2004).S02E02.Five (1)."+plexDetailsMark || q.Meta.Tags["description"] != "Five (1) story." ||
		q.NFO.Episodes[0].Season != 2 || q.NFO.Episodes[0].Episode != 2 || !strings.Contains(q.Note, "read as S01E05 in Absolute order; named in Aired order") {
		t.Errorf("TVDB absolute → aired: %+v", q)
	}
	// DVD files, aired names: DVD S02E02 is two aired episodes
	g.setShowOrder(key, "read", "dvd", true)
	lookedUp(t, g, ids...)
	if q := queued(g, s2e2); q.title() != "Long Run – S02E02-E03 – Five (Parts 1 & 2)" || q.PlexName != "Long Run (2004).S02E02-E03.Five."+plexDetailsMark {
		t.Errorf("TVDB DVD → aired, one DVD episode of two: %+v", q)
	}
	// aired files, absolute names: the numbers and details of TVDB's absolute order
	g.setShowOrder(key, "read", "aired", false)
	g.setShowOrder(key, "name", "absolute", true)
	lookedUp(t, g, ids...)
	q = queued(g, s2e2)
	if q.title() != "Long Run – S01E05 – Five (1)" || q.PlexName != "Long Run (2004).S01E05.Five (1)."+plexDetailsMark || q.Meta.Tags["date"] != "2004-10-06" ||
		q.NFO.Episodes[0].Season != 1 || q.NFO.Episodes[0].Episode != 5 || !strings.Contains(q.Note, "read as S02E02 in Aired order; named in Absolute order") {
		t.Errorf("TVDB aired → absolute: %+v nfo %+v", q, q.NFO)
	}
	// an order chosen on TMDB by its group keeps its kind on TVDB
	g.setShowOrder(key, "name", "dvd:gdvd", true)
	lookedUp(t, g, ids...)
	if q := queued(g, s2e2); q.title() != "Long Run – S02E02 – Five (1)" || !strings.Contains(q.Note, "named in DVD order") {
		t.Errorf("a TMDB group's choice on TVDB: %+v", q)
	}
	if v := orderOf(g, key); v.Name != "dvd" {
		t.Errorf("shown as TVDB's DVD order: %+v", v)
	}
	// back to TMDB: the same kinds there
	g.setShowOrder(key, "name", "aired", false)
	g.setShowOrder(key, "read", "absolute", false)
	if r := g.queueAgent(e5, "tmdb"); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, ids...)
	if q := queued(g, e5); q.title() != "Long Run – S02E02 – Five (1)" || !strings.HasPrefix(q.Note, "TMDB: ") {
		t.Errorf("back on TMDB, absolute: %+v", q)
	}
}

// TVDB without an absolute order of the show's own: counted from the aired one.
func TestTVDBCountedAbsolute(t *testing.T) {
	orderTVDB(t, true)
	defer tmdbLang.Store(tmdbLanguage())
	tmdbLang.Store("en-US")
	ctx := context.Background()
	info, err := tvdbSeries(ctx, tvdbKey1, 5000)
	if err != nil || len(info.Types) != 1 || info.Types[0] != "dvd" {
		t.Fatalf("types: %+v %v", info, err)
	}
	u := resolveTVDBOrder(info.Types, "absolute")
	if !u.Synth {
		t.Fatalf("%+v", u)
	}
	l, err := tvdbOrderList(ctx, tvdbKey1, 5000, u.Kind, u.Synth)
	if err != nil || len(l) != 6 || l[4].ID != 105 || l[4].Season != 1 || l[4].Number != 5 || l[4].AirS != 2 || l[4].AirN != 2 || l[4].Name != "Five (1)" {
		t.Fatalf("counted: %+v %v", l, err)
	}
	dvd, err := tvdbOrderList(ctx, tvdbKey1, 5000, "dvd", false)
	if err != nil || len(dvd) != 6 || dvd[0].ID != 102 || dvd[0].AirN != 2 || dvd[5].Number != 2 || dvd[5].AirN != 3 {
		t.Fatalf("dvd: %+v %v", dvd, err)
	}
	// the record is not relied on alone: an order it does not list is still found, one without episodes is not used
	if u, l, err := tvdbSettleOrder(ctx, tvdbKey1, 5000, nil, "dvd"); err != nil || u != (orderUse{Kind: "dvd", Label: "DVD"}) || len(l) != 6 {
		t.Errorf("an order the record does not list: %+v %d %v", u, len(l), err)
	}
	if u, l, err := tvdbSettleOrder(ctx, tvdbKey1, 5000, []string{"absolute", "alternate"}, "alternate"); err != nil || u.Missing != "Alternate" || !u.aired() || len(l) != 7 { // the aired list, specials too
		t.Errorf("an order without episodes: %+v %d %v", u, len(l), err)
	}
	if u, l, err := tvdbSettleOrder(ctx, tvdbKey1, 5000, []string{"absolute"}, "absolute"); err != nil || !u.Synth || len(l) != 6 {
		t.Errorf("an absolute order without episodes: %+v %d %v", u, len(l), err)
	}
	if u, _, err := tvdbSettleOrder(ctx, tvdbKey1, 5000, nil, "story:abc"); err != nil || u.Missing != "Story arc" {
		t.Errorf("a kind TVDB does not have: %+v %v", u, err)
	}
	lk := &tmdbLookup{tvdb: tvdbKey1, coverDir: t.TempDir(), orders: map[string]showOrder{"tv|long run": {Read: "absolute"}}}
	f, ep, note, handled, err := lk.orderedTVDB(ctx, tmdbGuess{Kind: "tv", Query: "Long Run", Season: 1, Episode: 6}, "tv|long run", 5000)
	if err != nil || !handled || ep.First != 3 || f.Title != "Long Run – S02E03 – Five (2)" || !strings.Contains(note, "Absolute order") {
		t.Errorf("%+v %+v %q %v %v", f, ep, note, handled, err)
	}
}

func TestOneSeason(t *testing.T) {
	nums := func(l []ordEp) (out [][2]int) {
		for _, e := range l {
			out = append(out, [2]int{e.Season, e.Number})
		}
		return out
	}
	// numbered straight through already, in parts: one season, the numbers kept
	if got := fmt.Sprint(nums(oneSeason([]ordEp{{Season: 2, Number: 3}, {Season: 1, Number: 1}, {Season: 1, Number: 2}, {Season: 0, Number: 1}}))); got != "[[0 1] [1 1] [1 2] [1 3]]" {
		t.Error(got)
	}
	// each part starts again at 1: counted through
	if got := fmt.Sprint(nums(oneSeason([]ordEp{{Season: 1, Number: 1}, {Season: 1, Number: 2}, {Season: 2, Number: 1}, {Season: 2, Number: 2}}))); got != "[[1 1] [1 2] [1 3] [1 4]]" {
		t.Error(got)
	}
	// a gap is kept (an episode TVDB does not list)
	if got := fmt.Sprint(nums(oneSeason([]ordEp{{Season: 1, Number: 1}, {Season: 1, Number: 3}}))); got != "[[1 1] [1 3]]" {
		t.Error(got)
	}
}

// The "Which one?" window and the Plex names tab carry a show's orders.
func TestOrdersInAsksAndTab(t *testing.T) {
	orderTMDB(t, nil)
	defer tmdbLang.Store(tmdbLanguage())
	g, ids, dir := orderGUI(t, "Unknown Thing S01E02.mkv", "Long Run S01E02.mkv")
	if r := g.queueTMDB(nil); r["ok"] != true {
		t.Fatal(r)
	}
	lookedUp(t, g, ids...)
	asks := g.tmdbUnsettled()
	if len(asks) != 1 || asks[0].Orders == nil || asks[0].Orders.Read != "aired" || len(asks[0].Orders.Options) != 3 {
		t.Fatalf("asks: %+v", asks)
	}
	// chosen in the window before the show is matched: remembered, nothing looked up
	if r := g.setShowOrder(asks[0].Key, "read", "absolute", false); r["ok"] != true || r["files"] != 0 {
		t.Fatal(r)
	}
	if a := g.tmdbUnsettled(); a[0].Orders.Read != "absolute" {
		t.Errorf("after the choice: %+v", a[0].Orders)
	}
	// the tab lists each show once
	g.ren.mu.Lock()
	for i, n := range []string{"Long Run S01E01.mkv", "Long Run S01E03.mkv", "Film (1999).mkv"} {
		g.ren.rows = append(g.ren.rows, &renRow{ID: 100 + i, Path: filepath.Join(dir, n), Name: n, probed: true})
		g.ren.rows[len(g.ren.rows)-1].setEpisodeInfo()
	}
	g.ren.mu.Unlock()
	var views []orderView
	for _, v := range g.renList()["orders"].([]orderView) {
		if v.Key == "tv|long run" {
			views = append(views, v)
		}
	}
	if len(views) != 1 || views[0].Show != "Long Run" || views[0].Read != "aired" || len(views[0].Options) < 3 {
		t.Errorf("the tab's orders: %+v", views)
	}
	// a double episode cannot be marked for a show in another order
	g.setShowOrder("tv|long run", "read", "absolute", false)
	if r := g.renMark(100, "double"); r["ok"] == true || !strings.Contains(r["error"].(string), "aired order") {
		t.Errorf("marked: %v", r)
	}
	g.setShowOrder("tv|long run", "read", "aired", false)
	if r := g.renMark(100, "double"); r["ok"] != true {
		t.Errorf("not marked in aired order: %v", r)
	}
	waitFor(t, "the tab's lookups", func() bool { // they use the stand-in TMDB, which goes when the test ends
		g.ren.mu.Lock()
		defer g.ren.mu.Unlock()
		for _, r := range g.ren.rows {
			if r.looking {
				return false
			}
		}
		return true
	})
	lookedUp(t, g, ids...)
	time.Sleep(50 * time.Millisecond) // the tab's check for double episodes, started by renList
	renSpotting.Lock()
	renSpotting.Unlock()
}
