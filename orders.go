package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// ---------- episode orders: aired, DVD, absolute and others ----------
//
// A show's episodes can be numbered in more than one way. The aired order is
// what TMDB's seasons and TVDB's "official" season type are, and what Keep the
// Light always assumed. Files are often numbered another way: an anime in
// absolute order ("Show - 153", or S01E153), a series in DVD order.
//
// The owner chose (27 December 2026) two choices per show:
//
//   - the order the files use now (read), and
//   - the order the new files are named in (name).
//
// Both start as Aired. The episode itself is matched between the two orders,
// and the title, date, description, file name and NFO follow the second.
// The choice is made beside the TMDB | TVDB switch on a queued episode, in the
// "Which one?" window and on the Plex names tab, and has a default in Settings.
//
// A choice is a short text: "" (not chosen: the Settings default), "aired", or
// a kind ("dvd", "absolute", "alternate"...) with, for TMDB, the episode group
// after a colon ("dvd:5acf93e60e0a26346d0000ce"). TVDB calls its orders season
// types; TMDB calls them episode groups, and a show can have several of a kind.
// Double / split episode marks and the per-season TVDB / TVmaze numberings only
// make sense for the aired order: they are not used for a show read or named
// another way.

// orderLabels names each kind of order for the window.
var orderLabels = map[string]string{
	"aired": "Aired", "dvd": "DVD", "absolute": "Absolute", "alternate": "Alternate", "regional": "Regional",
	"altdvd": "Alternate DVD", "alttwo": "Alternate 2", "airdate": "Original air date", "digital": "Digital",
	"story": "Story arc", "production": "Production", "tv": "TV",
}

// tmdbGroupKinds: TMDB's seven kinds of episode group.
var tmdbGroupKinds = map[int]string{1: "airdate", 2: "absolute", 3: "dvd", 4: "digital", 5: "story", 6: "production", 7: "tv"}

// splitOrder: a choice's kind ("aired" when none) and, for TMDB, its group.
func splitOrder(v string) (kind, group string) {
	kind, group, _ = strings.Cut(strings.TrimSpace(v), ":")
	if kind = strings.ToLower(kind); kind == "" {
		kind = "aired"
	}
	return kind, group
}

func airedOrder(v string) bool {
	k, _ := splitOrder(v)
	return k == "aired"
}

func orderLabel(kind string) string {
	if l := orderLabels[kind]; l != "" {
		return l
	}
	if kind == "" {
		return "Aired"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

// orderOption is one order a show has, for the window's lists.
type orderOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ordEp is one episode in one order: its place there, and its place in the
// aired order (AirN 0: not in the aired order). ID is the source's own number
// for the episode, the same in every order (0: not known).
type ordEp struct {
	ID             int
	Season, Number int
	AirS, AirN     int
	Abs            int // TVDB: the absolute number on the episode's own record (0: none)
	Name, Air      string
	Overview       string
	Runtime        float64
}

// orderUse is what a choice comes to for one show on one source.
type orderUse struct {
	Kind    string // "aired", or the order's kind
	Group   string // TMDB: the episode group
	Label   string // "DVD", "Absolute", or a TMDB group's own name
	Synth   bool   // absolute, counted from the aired order (the show has no absolute order of its own)
	Missing string // the order asked for, which the show does not have: aired is used
}

func (u orderUse) aired() bool { return u.Kind == "aired" }

// ---------- what was read, remembered while Keep the Light runs ----------

var orderCache = struct {
	mu     sync.Mutex
	groups map[int][]tmdbGroupInfo
	lists  map[string][]ordEp
}{groups: map[int][]tmdbGroupInfo{}, lists: map[string][]ordEp{}}

// ordersForget empties it (the tests start clean with it).
func ordersForget() {
	orderCache.mu.Lock()
	defer orderCache.mu.Unlock()
	orderCache.groups, orderCache.lists = map[int][]tmdbGroupInfo{}, map[string][]ordEp{}
}

func cachedList(key string, read func() ([]ordEp, error)) ([]ordEp, error) {
	orderCache.mu.Lock()
	l, ok := orderCache.lists[key]
	orderCache.mu.Unlock()
	if ok {
		return l, nil
	}
	l, err := read()
	if err != nil {
		return nil, err
	}
	orderCache.mu.Lock()
	orderCache.lists[key] = l
	orderCache.mu.Unlock()
	return l, nil
}

// ---------- TMDB: episode groups ----------

type tmdbGroupInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     int    `json:"type"`
	Episodes int    `json:"episode_count"`
}

// tmdbShowGroups lists the episode groups TMDB has for a show.
func tmdbShowGroups(ctx context.Context, key string, id int) ([]tmdbGroupInfo, error) {
	orderCache.mu.Lock()
	g, ok := orderCache.groups[id]
	orderCache.mu.Unlock()
	if ok {
		return g, nil
	}
	var r struct {
		Results []tmdbGroupInfo `json:"results"`
	}
	if err := tmdbGet(ctx, key, fmt.Sprintf("/tv/%d/episode_groups", id), nil, &r); err != nil {
		return nil, err
	}
	g = r.Results
	sort.SliceStable(g, func(a, b int) bool { // the fullest of each kind first
		if g[a].Type != g[b].Type {
			return g[a].Type < g[b].Type
		}
		return g[a].Episodes > g[b].Episodes
	})
	orderCache.mu.Lock()
	orderCache.groups[id] = g
	orderCache.mu.Unlock()
	return g, nil
}

// tmdbGroupList reads one episode group as a list. Each part of the group is a
// season (its "order"), each episode numbered by its place in the part. An
// absolute group is one season, numbered straight through its parts. Every
// episode carries its aired season and number.
func tmdbGroupList(ctx context.Context, key, group, kind string) ([]ordEp, error) {
	return cachedList("tmdb|"+group+"|"+kind+"|"+tmdbLanguage(), func() ([]ordEp, error) {
		type gep struct {
			ID       int      `json:"id"`
			Name     string   `json:"name"`
			Overview string   `json:"overview"`
			AirDate  string   `json:"air_date"`
			Season   int      `json:"season_number"`
			Number   int      `json:"episode_number"`
			Order    int      `json:"order"`
			Runtime  *float64 `json:"runtime"`
		}
		var r struct {
			Groups []struct {
				Name     string `json:"name"`
				Order    int    `json:"order"`
				Episodes []gep  `json:"episodes"`
			} `json:"groups"`
		}
		if err := tmdbGet(ctx, key, "/tv/episode_group/"+group, nil, &r); err != nil {
			return nil, err
		}
		parts := r.Groups
		sort.SliceStable(parts, func(a, b int) bool { return parts[a].Order < parts[b].Order })
		// Part 0 is the specials when it is called so, or holds only aired specials.
		// Otherwise the parts are counted from 0, and part 0 is the first season.
		shift := 0
		for _, p := range parts {
			if p.Order != 0 {
				continue
			}
			specials := strings.Contains(strings.ToLower(p.Name), "special")
			if !specials && len(p.Episodes) > 0 {
				specials = true
				for _, e := range p.Episodes {
					specials = specials && e.Season == 0
				}
			}
			if !specials {
				shift = 1
			}
		}
		var out []ordEp
		run := 0
		for _, p := range parts {
			eps := p.Episodes
			sort.SliceStable(eps, func(a, b int) bool { return eps[a].Order < eps[b].Order })
			for i, e := range eps {
				x := ordEp{ID: e.ID, Season: p.Order + shift, Number: i + 1, AirS: e.Season, AirN: e.Number, Name: e.Name, Air: e.AirDate, Overview: e.Overview}
				if e.Runtime != nil {
					x.Runtime = *e.Runtime
				}
				if kind == "absolute" && x.Season > 0 {
					run++
					x.Season, x.Number = 1, run
				}
				out = append(out, x)
			}
		}
		return out, nil
	})
}

// tmdbCountedAbsolute is the absolute order of a show that has no absolute
// group: its aired episodes counted straight through, specials left out.
func tmdbCountedAbsolute(ctx context.Context, key string, id int) ([]ordEp, error) {
	return cachedList(fmt.Sprintf("tmdb-counted|%d", id), func() ([]ordEp, error) {
		var show struct {
			Seasons []struct {
				Number int `json:"season_number"`
				Count  int `json:"episode_count"`
			} `json:"seasons"`
		}
		if err := tmdbGet(ctx, key, fmt.Sprintf("/tv/%d", id), nil, &show); err != nil {
			return nil, err
		}
		s := show.Seasons
		sort.SliceStable(s, func(a, b int) bool { return s[a].Number < s[b].Number })
		var out []ordEp
		for _, x := range s {
			for n := 1; x.Number > 0 && n <= x.Count; n++ {
				out = append(out, ordEp{Season: 1, Number: len(out) + 1, AirS: x.Number, AirN: n})
			}
		}
		return out, nil
	})
}

// tmdbOrderOptions: the orders a show has on TMDB besides the aired one.
func tmdbOrderOptions(groups []tmdbGroupInfo) []orderOption {
	var out []orderOption
	absolute := false
	for _, g := range groups {
		kind := tmdbGroupKinds[g.Type]
		if kind == "" || g.ID == "" {
			continue
		}
		absolute = absolute || kind == "absolute"
		label := orderLabel(kind)
		if n := strings.TrimSpace(g.Name); n != "" && !strings.EqualFold(n, label) && !strings.EqualFold(n, label+" order") {
			label += ": " + n
		}
		out = append(out, orderOption{Value: kind + ":" + g.ID, Label: label})
	}
	if !absolute {
		out = append(out, orderOption{Value: "absolute", Label: "Absolute (counted)"})
	}
	return out
}

// resolveTMDBOrder: what a choice comes to for a show with these groups.
func resolveTMDBOrder(groups []tmdbGroupInfo, choice string) orderUse {
	kind, id := splitOrder(choice)
	if kind == "aired" {
		return orderUse{Kind: "aired", Label: "Aired"}
	}
	var hit *tmdbGroupInfo
	for i := range groups {
		if g := &groups[i]; tmdbGroupKinds[g.Type] == kind && (g.ID == id || (hit == nil && id == "")) {
			hit = g
		}
	}
	if hit == nil { // the group chosen is gone (or was another source's): the first of its kind
		for i := range groups {
			if tmdbGroupKinds[groups[i].Type] == kind && hit == nil {
				hit = &groups[i]
			}
		}
	}
	switch {
	case hit != nil:
		label := orderLabel(kind)
		if n := strings.TrimSpace(hit.Name); n != "" && !strings.EqualFold(n, label) && !strings.EqualFold(n, label+" order") {
			label += " (" + n + ")"
		}
		return orderUse{Kind: kind, Group: hit.ID, Label: label}
	case kind == "absolute":
		return orderUse{Kind: "absolute", Label: "Absolute", Synth: true}
	}
	return orderUse{Kind: "aired", Label: "Aired", Missing: orderLabel(kind)}
}

// ---------- TVDB: season types ----------

// tvdbAired names TVDB's aired order in a list's cache key.
const tvdbAired = "aired"

// tvdbTypeOrder is how TVDB's season types are listed.
var tvdbTypeOrder = []string{"dvd", "absolute", "alternate", "regional", "altdvd", "alttwo"}

// tvdbOrderOptions: the orders a show has on TVDB besides the aired one.
func tvdbOrderOptions(types []string) []orderOption {
	has := map[string]bool{}
	for _, t := range types {
		has[t] = true
	}
	var out []orderOption
	for _, t := range tvdbTypeOrder {
		if has[t] || t == "dvd" { // nearly every show on TVDB has a DVD order; one that has none says so when looked up
			out = append(out, orderOption{Value: t, Label: orderLabel(t)})
			delete(has, t)
		}
	}
	var rest []string
	for t := range has {
		rest = append(rest, t)
	}
	sort.Strings(rest)
	for _, t := range rest {
		out = append(out, orderOption{Value: t, Label: orderLabel(t)})
	}
	found := false
	for _, t := range types {
		found = found || t == "absolute"
	}
	if !found {
		out = append(out, orderOption{Value: "absolute", Label: "Absolute (counted)"})
	}
	return out
}

// resolveTVDBOrder: what a choice comes to for a show with these season types.
func resolveTVDBOrder(types []string, choice string) orderUse {
	kind, _ := splitOrder(choice)
	if kind == "aired" {
		return orderUse{Kind: "aired", Label: "Aired"}
	}
	for _, t := range types {
		if t == kind {
			return orderUse{Kind: kind, Label: orderLabel(kind)}
		}
	}
	if kind == "absolute" {
		return orderUse{Kind: "absolute", Label: "Absolute", Synth: true}
	}
	return orderUse{Kind: "aired", Label: "Aired", Missing: orderLabel(kind)}
}

// tvdbWhole reads every episode of a show in one of TVDB's orders (a season
// type), titles in the chosen language where TVDB has them.
func tvdbWhole(ctx context.Context, a tvdbAuth, show int, order string) ([]tvdbEpisode, error) {
	lang := tvdbLang()
	base := fmt.Sprintf("/series/%d/episodes/%s", show, order)
	ak := fmt.Sprintf("%d|%s|%s", show, lang, order)
	tvdb.mu.Lock()
	translated, foundT := tvdb.all[ak]
	plain, foundP := tvdb.all[ak+"|plain"]
	tvdb.mu.Unlock()
	if !foundT {
		var err error
		translated, foundT, err = tvdbEpisodes(ctx, a, base+"/"+lang, 0)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, errTVDBLogin):
			return nil, err
		case err != nil: // no translations to be had: TVDB's own titles below
			translated, foundT = nil, false
		case foundT:
			tvdb.mu.Lock()
			tvdb.all[ak] = translated
			tvdb.mu.Unlock()
		}
	}
	need := !foundT || len(translated) == 0
	for _, e := range translated {
		need = need || strOf(e.Name) == ""
	}
	if need && !foundP {
		var err error
		if plain, _, err = tvdbEpisodes(ctx, a, base, 0); err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tvdb.mu.Lock()
		tvdb.all[ak+"|plain"] = plain
		tvdb.mu.Unlock()
	}
	at := map[int]int{}
	var out []tvdbEpisode
	for _, list := range [][]tvdbEpisode{translated, plain} {
		for _, e := range list {
			i, ok := at[e.ID]
			if !ok {
				at[e.ID] = len(out)
				out = append(out, e)
				continue
			}
			x := &out[i] // the translated one came first: only what it lacks is filled in
			if strOf(x.Name) == "" {
				x.Name = e.Name
			}
			if strOf(x.Overview) == "" {
				x.Overview = e.Overview
			}
			if strOf(x.Aired) == "" {
				x.Aired = e.Aired
			}
			if x.Runtime == nil {
				x.Runtime = e.Runtime
			}
		}
	}
	return out, nil
}

// tvdbOrderList is a show's episodes in one order, each with its aired season
// and number. kind "aired" is TVDB's aired order (its default one when it
// lists no aired order); synth: absolute, counted from the aired order.
func tvdbOrderList(ctx context.Context, a tvdbAuth, show int, kind string, synth bool) ([]ordEp, error) {
	key := fmt.Sprintf("tvdb|%d|%s|%v|%s", show, kind, synth, tvdbLang())
	return cachedList(key, func() ([]ordEp, error) {
		var aired []tvdbEpisode
		for _, order := range tvdbOrders {
			var err error
			if aired, err = tvdbWhole(ctx, a, show, order); err != nil {
				return nil, err
			}
			if len(aired) > 0 {
				break
			}
		}
		conv := func(e tvdbEpisode) ordEp {
			x := ordEp{ID: e.ID, Season: e.SeasonNumber, Number: e.Number, Abs: e.Absolute, Name: strOf(e.Name), Air: strOf(e.Aired), Overview: strOf(e.Overview)}
			if e.Runtime != nil {
				x.Runtime = float64(*e.Runtime)
			}
			return x
		}
		at := map[int]ordEp{}
		var airedList []ordEp
		for _, e := range aired {
			if e.Number <= 0 {
				continue
			}
			x := conv(e)
			x.AirS, x.AirN = x.Season, x.Number
			at[e.ID] = x
			airedList = append(airedList, x)
		}
		sort.SliceStable(airedList, func(i, j int) bool {
			if airedList[i].Season != airedList[j].Season {
				return airedList[i].Season < airedList[j].Season
			}
			return airedList[i].Number < airedList[j].Number
		})
		switch {
		case kind == tvdbAired:
			return airedList, nil
		case synth:
			var out []ordEp
			own := true // every episode's record has an absolute number of its own, and no two the same
			seen := map[int]bool{}
			for _, x := range airedList {
				if x.Season > 0 {
					own = own && x.Abs > 0 && !seen[x.Abs]
					seen[x.Abs] = true
					out = append(out, x)
				}
			}
			for i := range out {
				out[i].Season, out[i].Number = 1, i+1
				if own {
					out[i].Number = out[i].Abs
				}
			}
			return out, nil
		}
		list, err := tvdbWhole(ctx, a, show, kind)
		if err != nil {
			return nil, err
		}
		var out []ordEp
		for _, e := range list {
			if e.Number <= 0 {
				continue
			}
			x := conv(e)
			if av, ok := at[e.ID]; ok {
				x.AirS, x.AirN = av.AirS, av.AirN
				if x.Name == "" {
					x.Name = av.Name
				}
				if x.Overview == "" {
					x.Overview = av.Overview
				}
				if x.Air == "" {
					x.Air = av.Air
				}
			}
			out = append(out, x)
		}
		if kind == "absolute" {
			out = oneSeason(out)
		}
		return out, nil
	})
}

// oneSeason makes an absolute order one season, as files in absolute order are
// named (S01E153): the numbers are kept when they run through the whole list,
// and counted through when each part starts again at 1. Specials stay apart.
func oneSeason(list []ordEp) []ordEp {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Season != list[j].Season {
			return list[i].Season < list[j].Season
		}
		return list[i].Number < list[j].Number
	})
	regular := false
	for _, e := range list {
		regular = regular || e.Season > 0
	}
	through := true
	seen := map[int]bool{}
	for _, e := range list {
		if e.Season > 0 || !regular {
			through = through && !seen[e.Number]
			seen[e.Number] = true
		}
	}
	n := 0
	for i := range list {
		if list[i].Season <= 0 && regular {
			continue
		}
		n++
		list[i].Season = 1
		if !through {
			list[i].Number = n
		}
	}
	return list
}

// ---------- from one order to the other ----------

func se(season, n int) string { return fmt.Sprintf("S%02dE%02d", season, n) }

// crossOrders finds a file's episode(s) (season, first..last, as its name has
// them in the read order) in the name order. A nil list is the aired order,
// known only by its numbers (TMDB). It returns the season and episode(s) there
// and, when the name order is a list, those episodes.
func crossOrders(read, name []ordEp, readLabel, nameLabel string, season, first, last int) (int, tmdbEp, []ordEp, error) {
	var src []ordEp
	for n := first; n <= max(first, last); n++ {
		if read == nil {
			src = append(src, ordEp{AirS: season, AirN: n})
			continue
		}
		found := false
		for _, e := range read {
			if e.Season == season && e.Number == n {
				src, found = append(src, e), true
			}
		}
		if !found {
			return 0, tmdbEp{}, nil, fmt.Errorf("there is no %s in this show's %s order", se(season, n), readLabel)
		}
	}
	var out []ordEp
	for _, s := range src {
		was := se(season, first)
		if read != nil {
			was = se(s.Season, s.Number)
		}
		if name == nil {
			if s.AirN <= 0 {
				return 0, tmdbEp{}, nil, fmt.Errorf("%s (%s order) is not in the aired order", was, readLabel)
			}
			out = append(out, ordEp{ID: s.ID, Season: s.AirS, Number: s.AirN, AirS: s.AirS, AirN: s.AirN, Name: s.Name, Air: s.Air, Overview: s.Overview, Runtime: s.Runtime})
			continue
		}
		found := false
		for _, e := range name {
			if (s.ID != 0 && e.ID == s.ID) || ((s.ID == 0 || e.ID == 0) && s.AirN > 0 && e.AirS == s.AirS && e.AirN == s.AirN) {
				out, found = append(out, e), true
			}
		}
		if !found {
			return 0, tmdbEp{}, nil, fmt.Errorf("%s (%s order) is not in this show's %s order", was, readLabel, nameLabel)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Season != out[j].Season {
			return out[i].Season < out[j].Season
		}
		return out[i].Number < out[j].Number
	})
	lo, hi := out[0], out[len(out)-1]
	if lo.Season != hi.Season {
		return 0, tmdbEp{}, nil, fmt.Errorf("this file's episodes are in different seasons in the %s order (%s and %s)", nameLabel, se(lo.Season, lo.Number), se(hi.Season, hi.Number))
	}
	have := map[int]bool{}
	for _, e := range out {
		have[e.Number] = true
	}
	for n := lo.Number; n <= hi.Number; n++ {
		if !have[n] {
			return 0, tmdbEp{}, nil, fmt.Errorf("this file's episodes are not next to each other in the %s order (%s and %s)", nameLabel, se(lo.Season, lo.Number), se(hi.Season, hi.Number))
		}
	}
	ep := tmdbEp{First: lo.Number}
	if hi.Number > lo.Number {
		ep.Last = hi.Number
	}
	return lo.Season, ep, out, nil
}

// seasonList turns a file's episodes in the name order into the form the
// title, name and NFO are made from. Two episodes that share a number there
// (one DVD episode of two aired ones) become one, with a joined title.
func seasonList(eps []ordEp) []tvmazeEp {
	var out []tvmazeEp
	names := map[int][]string{}
	for _, e := range eps {
		i := -1
		for j := range out {
			if out[j].Number == e.Number {
				i = j
			}
		}
		if i < 0 {
			out = append(out, tvmazeEp{Season: e.Season, Number: e.Number, Name: e.Name, Airdate: e.Air, Runtime: e.Runtime, Summary: e.Overview})
			names[e.Number] = []string{e.Name}
			continue
		}
		names[e.Number] = append(names[e.Number], e.Name)
		out[i].Name = joinTitles(names[e.Number])
		out[i].Runtime += e.Runtime
		if e.Overview != "" && e.Overview != out[i].Summary {
			out[i].Summary = strings.TrimSpace(out[i].Summary + " " + e.Overview)
		}
	}
	return out
}

// fillEpisodes writes an episode (or a double) into f from a season's list:
// the title, date, description, Plex-style name and NFO.
func fillEpisodes(f *tmdbFill, show, year string, eps []tvmazeEp, season int, ep tmdbEp) error {
	title, air, summary, ok := tvmazeTitle(eps, ep.First, ep.Last)
	if !ok {
		return fmt.Errorf("no %s in season %d of %s", ep, season, show)
	}
	nums := se(season, ep.First)
	if ep.Last > ep.First {
		nums += fmt.Sprintf("-E%02d", ep.Last)
	}
	f.Title = show + " – " + nums
	if title != "" {
		f.Title += " – " + title
	}
	f.Date, f.Description = air, summary
	plexTitle := title
	if ep.Last > ep.First && strings.Contains(title, " (Parts ") {
		plexTitle = withoutParts(title) // the name stays short: S05E09-E10 already says it is both
	}
	f.PlexName = plexEpisodeRangeName(show, year, season, ep, plexTitle)
	f.NFO = &nfoDoc{Episodes: tvmazeEpisodesNFO(eps, season, ep.First, ep.Last)}
	return nil
}

// orderNote says, for the list, how a file was read and named.
func orderNote(gs tmdbGuess, ru, nu orderUse, season int, ep tmdbEp) string {
	if ru.Kind == nu.Kind && ru.Group == nu.Group {
		return ru.Label + " order"
	}
	was := se(gs.Season, gs.Episode)
	if gs.Abs {
		was = fmt.Sprintf("episode %d", gs.Episode)
	}
	if gs.Episode2 > gs.Episode {
		was += fmt.Sprintf("-E%02d", gs.Episode2)
	}
	return fmt.Sprintf("read as %s in %s order; named in %s order", was, ru.Label, nu.Label)
}

func missingNote(source string, uses ...orderUse) string {
	for _, u := range uses {
		if u.Missing != "" {
			return fmt.Sprintf("this show has no %s order on %s: aired order used", u.Missing, source)
		}
	}
	return ""
}

// ---------- in a lookup ----------

// orderChoice is the two choices for a file's show, the Settings default where
// none was made. A file with only an episode number in its name ("Show - 153")
// is always read in absolute order.
func (lk *tmdbLookup) orderChoice(pk string, gs tmdbGuess) (read, name string) {
	o := lk.orders[pk]
	read, name = o.Read, o.Name
	if read == "" {
		read = lk.orderDef.Read
	}
	if name == "" {
		name = lk.orderDef.Name
	}
	if k, _ := splitOrder(read); gs.Abs && k != "absolute" {
		read = "absolute"
	}
	return read, name
}

func (lk *tmdbLookup) sawOrders(pk, src string, opts []orderOption) {
	if lk.seen != nil && !strings.HasPrefix(pk, "file|") {
		lk.seen(pk, src, opts)
	}
}

// orderedTMDB looks an episode up on TMDB for a show that is read or named in
// another order than the aired one. handled=false: both come to the aired
// order (note then says when an order was asked for that the show lacks).
func (lk *tmdbLookup) orderedTMDB(ctx context.Context, gs tmdbGuess, pk string, hit *tmdbResult) (f *tmdbFill, ep tmdbEp, note string, handled bool, err error) {
	read, name := lk.orderChoice(pk, gs)
	groups, gerr := tmdbShowGroups(ctx, lk.key, hit.ID)
	if gerr == nil {
		lk.sawOrders(pk, "tmdb", tmdbOrderOptions(groups))
	}
	if airedOrder(read) && airedOrder(name) {
		return nil, tmdbEp{}, "", false, nil
	}
	if gerr != nil {
		return nil, tmdbEp{}, "", true, gerr
	}
	ru, nu := resolveTMDBOrder(groups, read), resolveTMDBOrder(groups, name)
	if ru.aired() && nu.aired() {
		return nil, tmdbEp{}, missingNote("TMDB", ru, nu), false, nil
	}
	list := func(u orderUse) ([]ordEp, error) {
		switch {
		case u.aired():
			return nil, nil
		case u.Synth:
			return tmdbCountedAbsolute(ctx, lk.key, hit.ID)
		}
		return tmdbGroupList(ctx, lk.key, u.Group, u.Kind)
	}
	rl, err := list(ru)
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	nl, err := list(nu)
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	season, ep, eps, err := crossOrders(rl, nl, ru.Label, nu.Label, gs.Season, gs.Episode, gs.Episode2)
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	if nu.aired() { // named by the aired numbers: filled in as any episode is
		if season <= 0 {
			return nil, tmdbEp{}, "", true, fmt.Errorf("%s (%s order) is a special in the aired order (%s); specials are not looked up", se(gs.Season, gs.Episode), ru.Label, se(season, ep.First))
		}
		if ep.Last > ep.First {
			f, err = tmdbEpisodes(ctx, lk.key, hit.ID, season, ep, lk.coverDir)
		} else {
			f, err = tmdbDetails(ctx, lk.key, "tv", hit.ID, season, ep.First, lk.coverDir)
		}
	} else {
		f, err = tmdbOrderedFill(ctx, lk.key, hit.ID, eps, season, ep, lk.coverDir)
	}
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	note = orderNote(gs, ru, nu, season, ep)
	if m := missingNote("TMDB", ru, nu); m != "" {
		note += "; " + m
	}
	return f, ep, note, true, nil
}

// tmdbOrderedFill fills in an episode named in one of TMDB's episode groups
// (or the counted absolute order): the show from TMDB, the episode(s) from eps.
func tmdbOrderedFill(ctx context.Context, key string, id int, eps []ordEp, season int, ep tmdbEp, coverDir string) (*tmdbFill, error) {
	var f *tmdbFill
	var err error
	if a := eps[0].AirS; a > 0 { // the poster of the season it was first shown in
		f, err = tmdbDetails(ctx, key, "tv", id, a, 0, coverDir)
	}
	if f == nil || err != nil {
		if f, err = tmdbDetails(ctx, key, "tv", id, 0, 0, coverDir); err != nil {
			return nil, err
		}
	}
	seasons := map[int][]tmdbEpisode{}
	for i := range eps {
		e := &eps[i]
		if e.Name != "" || e.AirN <= 0 || e.AirS <= 0 {
			continue
		}
		s, ok := seasons[e.AirS] // the counted absolute order knows only the numbers
		if !ok {
			if s, err = tmdbSeason(ctx, key, id, e.AirS); err != nil {
				return nil, err
			}
			seasons[e.AirS] = s
		}
		for _, x := range s {
			if x.Number == e.AirN {
				e.Name, e.Air, e.Overview, e.Runtime = x.Name, x.AirDate, x.Overview, x.Runtime
			}
		}
	}
	show, year := f.Title, yearOf(f.Date)
	f.Link = fmt.Sprintf("https://www.themoviedb.org/tv/%d", id)
	if err := fillEpisodes(f, show, year, seasonList(eps), season, ep); err != nil {
		return nil, err
	}
	return f, nil
}

// tvdbKinds: the season types TVDB may have for a show.
var tvdbKinds = map[string]bool{"dvd": true, "absolute": true, "alternate": true, "regional": true, "altdvd": true, "alttwo": true}

// tvdbSettleOrder is what a choice comes to for a show on TVDB, with the
// episodes in that order. The show's record is not relied on alone: an order
// it does not list is still asked for, and one it lists without episodes is
// not used (absolute is then counted from the aired order).
func tvdbSettleOrder(ctx context.Context, a tvdbAuth, show int, types []string, choice string) (orderUse, []ordEp, error) {
	u := resolveTVDBOrder(types, choice)
	kind, _ := splitOrder(choice)
	aired := func(missing string) (orderUse, []ordEp, error) {
		l, err := tvdbOrderList(ctx, a, show, tvdbAired, false)
		return orderUse{Kind: "aired", Label: "Aired", Missing: missing}, l, err
	}
	if kind == "aired" {
		return aired("")
	}
	listed := false
	for _, t := range types {
		listed = listed || t == kind
	}
	if tvdbKinds[kind] || listed {
		l, err := tvdbOrderList(ctx, a, show, kind, false)
		if err != nil {
			return u, nil, err
		}
		if len(l) > 0 {
			return orderUse{Kind: kind, Label: orderLabel(kind)}, l, nil
		}
	}
	if kind == "absolute" {
		l, err := tvdbOrderList(ctx, a, show, kind, true)
		return orderUse{Kind: "absolute", Label: "Absolute", Synth: true}, l, err
	}
	return aired(orderLabel(kind))
}

// orderedTVDB is orderedTMDB for a show looked up on TVDB.
func (lk *tmdbLookup) orderedTVDB(ctx context.Context, gs tmdbGuess, pk string, show int) (f *tmdbFill, ep tmdbEp, note string, handled bool, err error) {
	read, name := lk.orderChoice(pk, gs)
	info, ierr := tvdbSeries(ctx, lk.tvdb, show)
	if ierr == nil {
		lk.sawOrders(pk, "tvdb", tvdbOrderOptions(info.Types))
	}
	if airedOrder(read) && airedOrder(name) {
		return nil, tmdbEp{}, "", false, nil
	}
	if ierr != nil {
		return nil, tmdbEp{}, "", true, ierr
	}
	ru, rl, err := tvdbSettleOrder(ctx, lk.tvdb, show, info.Types, read)
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	nu, nl, err := tvdbSettleOrder(ctx, lk.tvdb, show, info.Types, name)
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	if ru.aired() && nu.aired() {
		return nil, tmdbEp{}, missingNote("TVDB", ru, nu), false, nil
	}
	if len(rl) == 0 || len(nl) == 0 {
		return nil, tmdbEp{}, "", true, fmt.Errorf("TVDB lists no episodes for %s", info.Name)
	}
	season, ep, eps, err := crossOrders(rl, nl, ru.Label, nu.Label, gs.Season, gs.Episode, gs.Episode2)
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	if nu.aired() {
		if season <= 0 {
			return nil, tmdbEp{}, "", true, fmt.Errorf("%s (%s order) is a special in the aired order (%s); specials are not looked up", se(gs.Season, gs.Episode), ru.Label, se(season, ep.First))
		}
		f, err = tvdbDetails(ctx, lk.tvdb, show, season, ep, lk.coverDir)
	} else {
		f, err = tvdbDetailsFrom(ctx, lk.tvdb, show, season, ep, lk.coverDir, seasonList(eps))
	}
	if err != nil {
		return nil, tmdbEp{}, "", true, err
	}
	note = orderNote(gs, ru, nu, season, ep)
	if m := missingNote("TVDB", ru, nu); m != "" {
		note += "; " + m
	}
	return f, ep, note, true, nil
}

// ---------- the choices, remembered ----------

// showOrder is one show's two choices ("" = the Settings default).
type showOrder struct {
	Read      string `json:"read,omitempty"`
	Name      string `json:"name,omitempty"`
	ReadLabel string `json:"readLabel,omitempty"` // a TMDB group's name, for the list before the show is looked up
	NameLabel string `json:"nameLabel,omitempty"`
}

// showOrderOpts is the orders a show was last seen to have, on one source.
type showOrderOpts struct {
	Src  string        `json:"src"` // "tmdb" or "tvdb"
	Opts []orderOption `json:"opts"`
}

// orderPrefs is everything remembered about episode orders (one setting,
// "episodeOrders").
type orderPrefs struct {
	Default showOrder                `json:"default"`
	Shows   map[string]showOrder     `json:"shows,omitempty"`
	Seen    map[string]showOrderOpts `json:"seen,omitempty"`
}

// orderState reads the remembered orders (once). Caller must not change what
// it returns.
func (g *guiServer) orderState() *orderPrefs {
	g.ordersMu.Lock()
	defer g.ordersMu.Unlock()
	return g.orderStateLocked()
}

func (g *guiServer) orderStateLocked() *orderPrefs {
	if g.ordersC == nil {
		p := &orderPrefs{}
		_ = json.Unmarshal(g.loadPrefs()["episodeOrders"], p)
		if p.Shows == nil {
			p.Shows = map[string]showOrder{}
		}
		if p.Seen == nil {
			p.Seen = map[string]showOrderOpts{}
		}
		g.ordersC = p
	}
	return g.ordersC
}

// changeOrders replaces the remembered orders with what change makes of a copy, and saves them.
func (g *guiServer) changeOrders(change func(p *orderPrefs)) {
	g.ordersMu.Lock()
	defer g.ordersMu.Unlock()
	old := g.orderStateLocked()
	p := &orderPrefs{Default: old.Default, Shows: make(map[string]showOrder, len(old.Shows)+1), Seen: make(map[string]showOrderOpts, len(old.Seen)+1)}
	for k, v := range old.Shows {
		p.Shows[k] = v
	}
	for k, v := range old.Seen {
		p.Seen[k] = v
	}
	change(p)
	if len(p.Shows) > 1000 { // a long list is never needed; start again rather than grow without end
		p.Shows = map[string]showOrder{}
	}
	if len(p.Seen) > 400 {
		p.Seen = map[string]showOrderOpts{}
	}
	g.ordersC = p
	if b, err := json.Marshal(p); err == nil {
		_ = g.savePref("episodeOrders", b)
	}
}

// sawOrders remembers which orders a show has (told by a lookup).
func (g *guiServer) sawOrders(pk, src string, opts []orderOption) {
	if old, ok := g.orderState().Seen[pk]; ok && old.Src == src && len(old.Opts) == len(opts) {
		same := true
		for i := range opts {
			same = same && old.Opts[i] == opts[i]
		}
		if same {
			return
		}
	}
	g.changeOrders(func(p *orderPrefs) { p.Seen[pk] = showOrderOpts{Src: src, Opts: opts} })
}

// customOrder: the file's show is read or named in another order than the
// aired one (so double-episode marks and per-season numberings do not apply).
func (g *guiServer) customOrder(input string) bool {
	gs := guessSearch(input, "")
	if gs.Kind != "tv" {
		return false
	}
	if gs.Abs {
		return true
	}
	p := g.orderState()
	lk := &tmdbLookup{orders: p.Shows, orderDef: p.Default}
	read, name := lk.orderChoice(tmdbPickKey(gs), gs)
	return !airedOrder(read) || !airedOrder(name)
}

// orderView is a show's two choices and the orders to choose from, for the window.
type orderView struct {
	Key     string        `json:"key,omitempty"`
	Show    string        `json:"show,omitempty"`
	Read    string        `json:"read"`
	Name    string        `json:"name"`
	Options []orderOption `json:"options"`
}

// orderViewFor: agent is where the show is looked up ("tvdb", else TMDB).
func (g *guiServer) orderViewFor(key, agent string) orderView {
	if agent != "tvdb" {
		agent = "tmdb"
	}
	p := g.orderState()
	o := p.Shows[key]
	v := orderView{Key: key, Options: []orderOption{{Value: "aired", Label: "Aired"}}}
	if seen, ok := p.Seen[key]; ok && seen.Src == agent {
		v.Options = append(v.Options, seen.Opts...)
	} else { // not looked up there yet: the two every show can be asked for
		v.Options = append(v.Options, orderOption{Value: "dvd", Label: "DVD"}, orderOption{Value: "absolute", Label: "Absolute"})
	}
	place := func(choice, def, label string) string {
		if choice == "" {
			choice = def
		}
		kind, group := splitOrder(choice)
		if kind == "aired" {
			return "aired"
		}
		first := ""
		for _, opt := range v.Options {
			k, gr := splitOrder(opt.Value)
			if k != kind {
				continue
			}
			if gr == group || group == "" {
				return opt.Value
			}
			if first == "" {
				first = opt.Value
			}
		}
		if first != "" {
			return first
		}
		if label == "" {
			label = orderLabel(kind)
		}
		v.Options = append(v.Options, orderOption{Value: choice, Label: label + " (not found for this show: Aired is used)"})
		return choice
	}
	v.Read = place(o.Read, p.Default.Read, o.ReadLabel)
	v.Name = place(o.Name, p.Default.Name, o.NameLabel)
	return v
}

func knownOrder(v string) bool {
	kind, group := splitOrder(v)
	if len(kind) > 20 {
		return false
	}
	for _, r := range kind { // TVDB may list a kind of its own
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'z') {
			return false
		}
	}
	for _, r := range group {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return len(group) <= 40
}

// renForgetShow drops what the Plex names tab worked out for a show against
// the aired order of one source: double episodes marked or suggested, and the
// numbering questions.
func (g *guiServer) renForgetShow(key string) {
	pre := key + "|s"
	g.ren.mu.Lock()
	defer g.ren.mu.Unlock()
	for k := range g.ren.shifts {
		if strings.HasPrefix(k, pre) {
			delete(g.ren.shifts, k)
		}
	}
	for sig := range g.ren.spotted {
		if strings.HasPrefix(sig, pre) {
			delete(g.ren.spotted, sig)
		}
	}
	for k := range g.ren.tvmStatus {
		if strings.HasPrefix(k, pre) {
			delete(g.ren.tvmStatus, k)
		}
	}
	for k := range g.ren.tvmEps {
		if strings.HasPrefix(k, pre) {
			delete(g.ren.tvmEps, k)
		}
	}
	var ds []doubleSuggestion
	for _, x := range g.ren.suggest {
		if !strings.HasPrefix(x.Key, pre) {
			ds = append(ds, x)
		}
	}
	g.ren.suggest = ds
	var ns []numberingSuggestion
	for _, x := range g.ren.numSug {
		if !strings.HasPrefix(x.Key, pre) {
			ns = append(ns, x)
		}
	}
	g.ren.numSug = ns
}

// relookShow looks a show's waiting episodes up again, in the queue and on the
// Plex names tab (key ""/all: every show's). Files whose title was typed by
// hand are left alone. It returns how many files.
func (g *guiServer) relookShow(key string, all bool) int {
	var ids []int
	g.mu.Lock()
	for _, x := range g.q.items {
		if k := seriesKey(x.Input); !x.Editing && (x.pending() || x.Status == stProblem) && k != "" && (all || k == key) {
			ids = append(ids, x.ID)
		}
	}
	g.mu.Unlock()
	var rows []int
	g.ren.mu.Lock()
	for _, r := range g.ren.rows {
		if k := seriesKey(r.Path); r.QueueID == 0 && r.edited == "" && k != "" && (all || k == key) {
			rows = append(rows, r.ID)
		}
	}
	g.ren.mu.Unlock()
	n := 0
	if len(ids) > 0 {
		if r := g.queueLookup(ids, true, true); r["ok"] == true {
			n += r["files"].(int)
		}
	}
	if len(rows) > 0 {
		if r := g.renLookupAgain(rows, nil, true); r["ok"] == true {
			n += r["files"].(int)
		}
	}
	return n
}

// setShowOrder: one of a show's two choices was changed (which: "read" or
// "name"). It is remembered, and with relook the show's waiting episodes are
// looked up again.
func (g *guiServer) setShowOrder(key, which, value string, relook bool) map[string]any {
	if !strings.HasPrefix(key, "tv|") {
		return failResult("Only a show's episodes have an episode order.")
	}
	if (which != "read" && which != "name") || !knownOrder(value) {
		return failResult("unknown episode order")
	}
	if airedOrder(value) {
		value = "aired"
	}
	label := ""
	for _, opt := range g.orderState().Seen[key].Opts {
		if opt.Value == value {
			label = opt.Label
		}
	}
	g.changeOrders(func(p *orderPrefs) {
		o := p.Shows[key]
		if which == "read" {
			o.Read, o.ReadLabel = value, label
		} else {
			o.Name, o.NameLabel = value, label
		}
		p.Shows[key] = o
	})
	g.renForgetShow(key)
	n := 0
	if relook && (g.tmdbKey() != "" || g.tvdbAuth().on()) {
		n = g.relookShow(key, false)
	}
	return map[string]any{"ok": true, "files": n}
}

// setOrderDefaults: the Settings default for shows without a choice of their
// own (aired, DVD or absolute). Every waiting episode is looked up again.
func (g *guiServer) setOrderDefaults(read, name string) map[string]any {
	for _, v := range []string{read, name} {
		if k, group := splitOrder(v); group != "" || (k != "aired" && k != "dvd" && k != "absolute") {
			return failResult("unknown episode order")
		}
	}
	g.changeOrders(func(p *orderPrefs) {
		p.Default = showOrder{}
		if !airedOrder(read) {
			p.Default.Read = read
		}
		if !airedOrder(name) {
			p.Default.Name = name
		}
	})
	g.ren.mu.Lock()
	g.ren.spotted = map[string]bool{}
	g.ren.mu.Unlock()
	n := 0
	if g.tmdbKey() != "" || g.tvdbAuth().on() {
		n = g.relookShow("", true)
	}
	return map[string]any{"ok": true, "files": n}
}
