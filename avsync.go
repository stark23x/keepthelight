package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
)

// ---------- does the sound still line up with the picture? ----------
//
// Two checks on every new file (with the quick checks, before a copy back):
//   - each kept sound track starts at the same moment, relative to the picture,
//     as in the original (first packet times; a move of more than about one
//     frame is reported);
//   - an added compatible track (made from a track that is also kept as it
//     was) lines up with that track: a few short stretches of both are
//     compared by their sound waves.
// Neither can tell whether the original itself was out of sync.

const (
	syncTolerance   = 0.045 // seconds: just over one frame at 24 fps
	xcorrRate       = 4000  // samples per second for the comparison
	xcorrStretch    = 10    // seconds per stretch
	xcorrMaxLag     = 0.5   // seconds searched either way
	xcorrTolerance  = 0.010 // seconds: a converted track may be this far off
	xcorrMinQuality = 0.5   // a weaker match (quiet, very different mixes) is not trusted
)

// streamStarts: when the first picture and each sound track (in order) start,
// in seconds, from the first 30 seconds of packets.
func streamStarts(ctx context.Context, ffprobe, path string) (video float64, audio []float64, err error) {
	out, err := toolCommand(ctx, ffprobe, "-v", "error", "-read_intervals", "%+30",
		"-show_entries", "stream=index,codec_type:stream_disposition=attached_pic:packet=stream_index,pts_time",
		"-of", "json", path).Output()
	if err != nil {
		return 0, nil, err
	}
	return parseStreamStarts(out)
}

func parseStreamStarts(data []byte) (video float64, audio []float64, err error) {
	var r struct {
		Streams []struct {
			Index int            `json:"index"`
			Type  string         `json:"codec_type"`
			Disp  map[string]int `json:"disposition"`
		} `json:"streams"`
		Packets []struct {
			Stream int    `json:"stream_index"`
			PTS    string `json:"pts_time"`
		} `json:"packets"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return 0, nil, err
	}
	first := map[int]float64{}
	for _, p := range r.Packets {
		t, err := strconv.ParseFloat(p.PTS, 64)
		if err != nil {
			continue
		}
		if v, ok := first[p.Stream]; !ok || t < v {
			first[p.Stream] = t
		}
	}
	vIdx := -1
	for _, s := range r.Streams {
		switch {
		case s.Type == "video" && s.Disp["attached_pic"] == 0 && vIdx < 0:
			vIdx = s.Index
		case s.Type == "audio":
			t, ok := first[s.Index]
			if !ok {
				t = math.NaN() // no packet in the first 30 seconds
			}
			audio = append(audio, t)
		}
	}
	v, ok := first[vIdx]
	if vIdx < 0 || !ok {
		return 0, audio, fmt.Errorf("no picture packets")
	}
	return v, audio, nil
}

// syncLines compares where each sound track starts against the picture, in
// the original and in the new file (pairs: new track number → source track number).
func syncLines(srcV float64, srcA []float64, outV float64, outA []float64, pairs map[int]int) []string {
	var lines []string
	ks := make([]int, 0, len(pairs))
	for k := range pairs {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	for _, k := range ks {
		n := pairs[k]
		if k < 1 || k > len(outA) || n < 1 || n > len(srcA) || math.IsNaN(outA[k-1]) || math.IsNaN(srcA[n-1]) {
			continue
		}
		was, now := srcA[n-1]-srcV, outA[k-1]-outV
		if d := now - was; math.Abs(d) > syncTolerance {
			dir := "later"
			if d < 0 {
				dir = "earlier"
			}
			lines = append(lines, fmt.Sprintf("WARNING: sound track %d starts %d ms %s, against the picture, than in the original: "+
				"it may be out of sync. Play the new file before relying on it.", k, int(math.Round(math.Abs(d)*1000)), dir))
		}
	}
	return lines
}

// decodeMono: a stretch of one sound track, mixed to mono at xcorrRate.
func decodeMono(ctx context.Context, ffmpeg, path string, track int, at float64) ([]float64, error) {
	out, err := toolCommand(ctx, ffmpeg, "-v", "error", "-nostdin", "-ss", fmt.Sprintf("%.3f", at), "-i", path,
		"-map", fmt.Sprintf("0:a:%d", track-1), "-t", strconv.Itoa(xcorrStretch), "-ac", "1", "-ar", strconv.Itoa(xcorrRate),
		"-f", "s16le", "-").Output()
	if err != nil {
		return nil, err
	}
	s := make([]float64, len(out)/2)
	for i := range s {
		s[i] = float64(int16(binary.LittleEndian.Uint16(out[2*i:])))
	}
	return s, nil
}

// bestLag: how many seconds b is behind a (positive: b is later), and how
// strong the match is (0..1). Both are mixed to mono at xcorrRate.
func bestLag(a, b []float64) (lag, quality float64) {
	n := min(len(a), len(b))
	maxLag := int(xcorrMaxLag * xcorrRate)
	if n < 4*maxLag {
		return 0, 0
	}
	norm := func(x []float64) []float64 { // without its average level
		var m float64
		for _, v := range x[:n] {
			m += v
		}
		m /= float64(n)
		y := make([]float64, n)
		for i := range y {
			y[i] = x[i] - m
		}
		return y
	}
	a, b = norm(a), norm(b)
	best, bestL := math.Inf(-1), 0
	for l := -maxLag; l <= maxLag; l++ {
		var s float64
		for i := maxLag; i < n-maxLag; i++ {
			s += a[i] * b[i+l]
		}
		if s > best {
			best, bestL = s, l
		}
	}
	var ea, eb float64
	for i := maxLag; i < n-maxLag; i++ {
		ea += a[i] * a[i]
		eb += b[i+bestL] * b[i+bestL]
	}
	if ea == 0 || eb == 0 {
		return 0, 0
	}
	return float64(bestL) / xcorrRate, best / math.Sqrt(ea*eb)
}

// compatSync: an added compatible track (k) against the kept track it was made
// from (ref), both in the new file, at a few points through the film.
func compatSync(ctx context.Context, ffmpeg, path string, ref, k int, duration float64) (string, bool) {
	if duration < 3*xcorrStretch {
		return "", false
	}
	var lags []float64
	for _, f := range []float64{0.2, 0.5, 0.8} {
		at := duration * f
		a, err1 := decodeMono(ctx, ffmpeg, path, ref, at)
		b, err2 := decodeMono(ctx, ffmpeg, path, k, at)
		if err1 != nil || err2 != nil || ctx.Err() != nil {
			continue
		}
		if lag, q := bestLag(a, b); q >= xcorrMinQuality {
			lags = append(lags, lag)
		}
	}
	if len(lags) == 0 {
		return "", false
	}
	sort.Float64s(lags)
	lag := lags[len(lags)/2]
	if math.Abs(lag) <= xcorrTolerance {
		return fmt.Sprintf("Sound track %d lines up with sound track %d, which it was made from", k, ref), true
	}
	dir := "late"
	if lag < 0 {
		dir = "early"
	}
	return fmt.Sprintf("WARNING: sound track %d is %d ms %s against sound track %d, which it was made from: it may be out of sync",
		k, int(math.Round(math.Abs(lag)*1000)), dir, ref), true
}

// checkSync runs both checks on the new file and prints what they found.
func checkSync(ctx context.Context, cfg *Config, plan *Plan) {
	if cfg.sample != "" || len(plan.Audio) == 0 {
		return
	}
	pairs := map[int]int{} // new track → source track
	for k, a := range plan.Audio {
		pairs[k+1] = a.Src.N
	}
	sv, sa, err1 := streamStarts(ctx, cfg.Ffprobe, cfg.Input)
	ov, oa, err2 := streamStarts(ctx, cfg.Ffprobe, cfg.Output)
	if err1 != nil || err2 != nil {
		fmt.Println("Sound sync: not checked (the start times could not be read)")
	} else if lines := syncLines(sv, sa, ov, oa, pairs); len(lines) > 0 {
		for _, l := range lines {
			fmt.Println(l)
		}
	} else {
		fmt.Println("Sound sync: every sound track starts where it did in the original")
	}
	duration := 0.0
	if plan.probe != nil {
		duration = plan.probe.Duration
	}
	for k, a := range plan.Audio { // added tracks made from a track that is also kept as it was
		if a.Codec == "copy" {
			continue
		}
		for r, b := range plan.Audio {
			if b.Codec == "copy" && b.Src.N == a.Src.N {
				if line, ok := compatSync(ctx, cfg.Ffmpeg, cfg.Output, r+1, k+1, duration); ok {
					fmt.Println(line)
				}
				break
			}
		}
	}
}
