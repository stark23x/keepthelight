package main

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ---------- ASS/SSA subtitles with a shortened line layout ----------
//
// Every ASS line has a fixed set of fields before its words: layer, times,
// style, name, three margins, effect. Some old files leave a few out and say so
// in their own "Format:" line. FFmpeg does not read that line: it always counts
// off the full set, so it takes the words for the missing fields and the
// converted track comes out empty. Such a track is copied out first, its lines
// are written with the full set, and that file is converted instead.

var assFields = []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}

const assFormat = "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"

func isASS(codec string) bool {
	return strings.EqualFold(codec, "ass") || strings.EqualFold(codec, "ssa")
}

// convertsASS: an ASS/SSA track of the source that FFmpeg turns into plain text.
func (s outSub) convertsASS() bool { return !s.External && isASS(s.Src.Codec) && s.Codec != "copy" }

func (p *Plan) convertsASS() bool {
	for _, s := range p.Subs {
		if s.convertsASS() {
			return true
		}
	}
	return false
}

// assLayout reads the "Format:" line of the [Events] part (nil: there is none).
func assLayout(text string) []string {
	events := false
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			events = strings.EqualFold(l, "[events]")
			continue
		}
		if !events || len(l) < 7 || !strings.EqualFold(l[:7], "format:") {
			continue
		}
		var f []string
		for _, x := range strings.Split(l[7:], ",") {
			switch x = strings.ToLower(strings.TrimSpace(x)); x {
			case "marked":
				x = "layer" // the older SSA's first field
			case "actor":
				x = "name"
			}
			f = append(f, x)
		}
		return f
	}
	return nil
}

// oddASSLayout: a layout FFmpeg would misread, and that can be put right (the words are the last field).
func oddASSLayout(f []string) bool {
	return len(f) > 0 && f[len(f)-1] == "text" && strings.Join(f, ",") != strings.Join(assFields, ",")
}

// a line that has the full set of fields whatever its "Format:" says: after
// the style come a name, three numbers and an effect
var reFullASSLine = regexp.MustCompile(`^[^,]*,[^,]*,[^,]*,[^,]*,[^,]*,\s*\d+\s*,\s*\d+\s*,\s*\d+\s*,[^,]*,`)

// fullASSLayout writes every line with the full set of fields. copied: the text
// was copied out of a video by FFmpeg, which always writes layer, start and end
// first. ok is false when nothing had to be done or could be.
func fullASSLayout(text string, copied bool) (out string, ok bool) {
	layout := assLayout(text)
	if !oddASSLayout(layout) {
		return text, false
	}
	if copied {
		f := []string{"layer", "start", "end"}
		for _, x := range layout {
			if x != "layer" && x != "start" && x != "end" {
				f = append(f, x)
			}
		}
		layout = f
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	const dialogue = "Dialogue:"
	total, full := 0, 0
	for _, l := range lines {
		if strings.HasPrefix(l, dialogue) {
			total++
			if reFullASSLine.MatchString(strings.TrimSpace(l[len(dialogue):])) {
				full++
			}
		}
	}
	if total == 0 {
		return text, false
	}
	already := full*2 > total // only the "Format:" line is odd; the lines themselves are complete
	events := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "["):
			events = strings.EqualFold(t, "[events]")
		case events && len(t) >= 7 && strings.EqualFold(t[:7], "format:"):
			lines[i] = assFormat
		case events && !already && strings.HasPrefix(l, dialogue):
			v := strings.SplitN(strings.TrimLeft(l[len(dialogue):], " "), ",", len(layout))
			if len(v) < len(layout) {
				continue // not a whole line: left as it is
			}
			has := map[string]string{"layer": "0", "style": "Default", "marginl": "0", "marginr": "0", "marginv": "0"}
			for j, name := range layout {
				has[name] = v[j]
			}
			row := make([]string, len(assFields))
			for j, name := range assFields {
				row[j] = has[name]
			}
			lines[i] = dialogue + " " + strings.Join(row, ",")
		}
	}
	return strings.Join(lines, "\n"), true
}

// prepareASS looks at each ASS/SSA track that becomes plain text. One with a
// shortened layout is copied out of the source and rewritten in tmp; the job
// then converts that file. The usual kind costs only a look at its header.
func prepareASS(r *runner, cfg *Config, plan *Plan, tmp string) error {
	if r.dry {
		return nil
	}
	done := map[int]string{} // source track -> file ("" = nothing to put right)
	for i := range plan.Subs {
		s := &plan.Subs[i]
		if !s.convertsASS() {
			continue
		}
		n := s.Src.N
		if _, ok := done[n]; !ok {
			done[n] = ""
			from := fmt.Sprintf("0:s:%d", n-1)
			head, err := toolCommand(r.ctx, cfg.Ffmpeg, "-hide_banner", "-nostdin", "-v", "error", "-i", cfg.Input,
				"-map", from, "-c", "copy", "-t", "0", "-f", "ass", "-").Output()
			if r.ctx.Err() != nil {
				return r.ctx.Err()
			}
			if err != nil || !oddASSLayout(assLayout(string(head))) {
				continue
			}
			text, err := toolCommand(r.ctx, cfg.Ffmpeg, "-hide_banner", "-nostdin", "-v", "error", "-i", cfg.Input,
				"-map", from, "-c", "copy", "-f", "ass", "-").Output()
			if r.ctx.Err() != nil {
				return r.ctx.Err()
			}
			if err != nil {
				return fmt.Errorf("copying subtitle track %d out failed: %w", n, err)
			}
			if fixed, ok := fullASSLayout(string(text), true); ok {
				f := filepath.Join(tmp, fmt.Sprintf("subs%d.ass", n))
				if err := os.WriteFile(f, []byte(fixed), 0o644); err != nil {
					return err
				}
				done[n] = f
				fmt.Printf("Subtitle track %d: its lines are stored in a shortened way FFmpeg misreads, so they are put right before converting (%s)\n", n, countLines(assWords(fixed)))
			}
		}
		if done[n] != "" {
			s.Rebuilt, s.SRTFile = true, done[n]
		}
	}
	return nil
}

func countLines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return thousands(n) + " lines"
}

// ---------- did the words survive? ----------

var (
	reASSTag     = regexp.MustCompile(`\{[^}]*\}`)
	reASSDrawing = regexp.MustCompile(`\{[^}]*\\p[1-9][^}]*\}`) // shapes, not words
)

// assWords counts the lines of an ASS text that show words.
func assWords(text string) int {
	layout := assLayout(text)
	if len(layout) == 0 {
		layout = assFields
	}
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if !strings.HasPrefix(l, "Dialogue:") {
			continue
		}
		v := strings.SplitN(l, ",", len(layout))
		t := v[len(v)-1]
		if reASSDrawing.MatchString(t) {
			continue
		}
		t = strings.NewReplacer(`\N`, " ", `\n`, " ", `\h`, " ").Replace(reASSTag.ReplaceAllString(t, ""))
		if strings.TrimSpace(t) != "" {
			n++
		}
	}
	return n
}

// subLines counts the subtitles in each subtitle track of a file (empty ones left out).
func subLines(ctx context.Context, ffprobe, path string) (map[int]int, error) {
	list, err := toolCommand(ctx, ffprobe, "-v", "error", "-select_streams", "s", "-show_entries", "stream=index", "-of", "csv=p=0", path).Output()
	if err != nil {
		return nil, err
	}
	order := map[string]int{}
	res := map[int]int{}
	for i, idx := range strings.Fields(string(list)) {
		order[strings.TrimRight(idx, ",")] = i
		res[i] = 0
	}
	out, err := toolCommand(ctx, ffprobe, "-v", "error", "-select_streams", "s", "-show_entries", "packet=stream_index,size", "-of", "csv=p=0", path).Output()
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Split(strings.TrimSpace(l), ",")
		if len(f) < 2 {
			continue
		}
		i, ok := order[f[0]]
		if size, err := strconv.Atoi(f[1]); ok && err == nil && size > 2 { // MP4 fills the gaps with 2-byte empty ones
			res[i]++
		}
	}
	return res, nil
}

// lostLines: a converted track with less than half the original's lines.
func lostLines(got, want int) bool { return want > 0 && got*2 < want }

// checkConvertedSubs compares each text track that was converted with its
// original, and warns when the lines did not come through. The original is only
// read when a track looks thin (less than two lines a minute).
func checkConvertedSubs(ctx context.Context, cfg *Config, plan *Plan) {
	any := false
	for _, s := range plan.Subs {
		any = any || (s.Codec != "copy" && !s.needsOCR())
	}
	if !any {
		return
	}
	got, err := subLines(ctx, cfg.Ffprobe, cfg.Output)
	if err != nil {
		return
	}
	minutes := 0.0
	if plan.probe != nil {
		minutes = plan.probe.Duration / 60
	}
	var orig map[int]int
	for i, s := range plan.Subs {
		if s.Codec == "copy" || s.needsOCR() {
			continue
		}
		n, ok := got[i]
		if !ok || (n > 0 && float64(n) >= math.Max(1, minutes*2)) {
			continue
		}
		want := 0
		switch {
		case s.SRTFile != "" && isASS(strings.TrimPrefix(filepath.Ext(s.SRTFile), ".")):
			if b, err := os.ReadFile(s.SRTFile); err == nil {
				want = assWords(string(b))
			}
		case s.External:
			if b, err := os.ReadFile(s.SRTFile); err == nil {
				want = len(reSRTCue.FindAll(b, -1))
			}
		case isASS(s.Src.Codec):
			var b bytes.Buffer
			c := toolCommand(ctx, cfg.Ffmpeg, "-hide_banner", "-nostdin", "-v", "error", "-i", cfg.Input,
				"-map", fmt.Sprintf("0:s:%d", s.Src.N-1), "-c", "copy", "-f", "ass", "-")
			c.Stdout = &b
			if c.Run() == nil {
				want = assWords(b.String())
			}
		default:
			if orig == nil {
				if orig, err = subLines(ctx, cfg.Ffprobe, cfg.Input); err != nil {
					orig = map[int]int{}
				}
			}
			want = orig[s.Src.N-1]
		}
		if ctx.Err() != nil {
			return
		}
		if lostLines(n, want) {
			has := "is empty"
			if n > 0 {
				has = "has only " + countLines(n)
			}
			advice := "Keep the original, and convert it again to MKV with this subtitle track kept as it is"
			if s.External {
				advice = "Look at the subtitle file that was added (" + filepath.Base(s.ExtPath) + ")"
			}
			fmt.Printf("WARNING: subtitle track %d of the new file %s, but the original has %s. %s.\n", i+1, has, countLines(want), advice)
		}
	}
}
