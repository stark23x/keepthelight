package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- video that cannot be read ----------
//
// Some files hold a picture FFmpeg has no decoder for. The usual case is a
// copy-protected (encrypted) one, packed into a file without being unlocked:
// its track is labelled "encv". Nothing can be converted from it, so it is
// said when the file is checked, before anything is copied or encoded. Keep
// the Light never unlocks such a file.

type unreadableVideo struct {
	encrypted bool
	tag       string // the track's four-letter label, when it has a readable one
}

func (e *unreadableVideo) Error() string {
	if e.encrypted {
		return "The picture in this file is encrypted (copy-protected), so it can't be converted. No setting changes that: a different copy is needed."
	}
	what := ""
	if e.tag != "" {
		what = " (\"" + e.tag + "\")"
	}
	return "The picture in this file is in a format FFmpeg does not know" + what + ", so it can't be converted."
}

// unreadable judges the video track from FFprobe's words: its codec, its
// label, and whether the first frame could be decoded. nil: it can be read.
func unreadable(codec, tag string, decoded bool) error {
	tag = strings.TrimSpace(tag)
	known := codec != "" && codec != "none" && codec != "unknown"
	if strings.EqualFold(tag, "encv") && !(known && decoded) { // an unlocked file can still carry the old label
		return &unreadableVideo{encrypted: true}
	}
	if known {
		return nil
	}
	if strings.HasPrefix(tag, "[") { // FFprobe's way of writing a label that is not text
		tag = ""
	}
	return &unreadableVideo{tag: tag}
}

// ---------- old XviD / DivX files ----------
//
// These (MPEG-4 Part 2, usually AVI) are always decoded by the processor. The
// GPU decoding Keep the Light uses on Windows has no decoder for them, so it
// never helped, and one crawled at about 1% of normal speed until GPU decoding
// was turned off (14 December 2026). FFmpeg's own decoder reads "packed
// B-frames" correctly by itself: no separate unpacking is needed.

func oldMPEG4(codec string) bool {
	return codec == "mpeg4" || strings.HasPrefix(codec, "msmpeg4")
}

const oldMPEG4Note = "GPU decoding: not used, because this is an old XviD/DivX file: the processor reads those reliably, and quickly"

// ---------- the real frame rate ----------
//
// Interlaced broadcast recordings are often labelled with their field rate:
// "50 fps" for a picture of 25 frames a second (each made of two fields). The
// encoder then plans its bitrate for twice the frames it gets, and the file
// comes out at about half the size asked for. So for a file labelled 40 fps or
// more, the times of some decoded frames are looked at, in two places.

var realRateCache sync.Map // path|size|time -> bool: labelled at twice the real rate

// fixFrameRate halves the probe's frame rate when the picture has half as many
// frames as the label says. It reports the label's rate (0: nothing changed).
func (p *Probe) fixFrameRate(ctx context.Context, ffprobe, path string) float64 {
	label := outFPS(p, nil)
	if label < 40 || label > 125 {
		return 0
	}
	key := path
	if st, err := os.Stat(path); err == nil {
		key = fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	}
	v, ok := realRateCache.Load(key)
	if !ok {
		starts := []float64{0}
		if p.Duration > 60 {
			starts = []float64{math.Floor(p.Duration * 0.25), math.Floor(p.Duration * 0.6)}
		}
		half := true
		for _, s := range starts {
			half = half && halfRate(frameTimes(ctx, ffprobe, path, s), label)
		}
		if ctx.Err() != nil {
			return 0
		}
		realRateCache.Store(key, half)
		v = half
	}
	if v != true {
		return 0
	}
	p.AvgFPS = halveRate(p.AvgFPS, p.RFPS)
	p.RFPS = p.AvgFPS
	p.LabelFPS = label
	return label
}

// halveRate halves "50/1" to "25/1" (the second rate is used when the first says nothing).
func halveRate(rate, other string) string {
	if v, err := parseRational(rate); err != nil || v <= 0 {
		rate = other
	}
	n, d, _ := strings.Cut(rate, "/")
	num, e1 := strconv.Atoi(n)
	den, e2 := strconv.Atoi(dflt(d, "1"))
	if e1 != nil || e2 != nil {
		return rate
	}
	if num%2 == 0 {
		return fmt.Sprintf("%d/%d", num/2, den)
	}
	return fmt.Sprintf("%d/%d", num, den*2)
}

// frameTimes decodes a short stretch and returns when its frames are shown.
func frameTimes(ctx context.Context, ffprobe, path string, start float64) []float64 {
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, _ := toolCommand(tctx, ffprobe, "-v", "error", "-select_streams", "v:0",
		"-read_intervals", strconv.FormatFloat(start, 'f', 0, 64)+"%+#240",
		"-show_entries", "frame=best_effort_timestamp_time", "-of", "csv=p=0", path).Output()
	return parseTimes(string(out))
}

func parseTimes(out string) []float64 {
	var ts []float64
	for _, l := range strings.Split(out, "\n") {
		if t, err := strconv.ParseFloat(strings.Trim(strings.TrimSpace(l), ","), 64); err == nil {
			ts = append(ts, t)
		}
	}
	return ts
}

// halfRate: nearly all the frames are two label-frames apart. A picture that
// really has the labelled rate, or a mixed one, does not pass.
func halfRate(ts []float64, label float64) bool {
	if len(ts) < 40 || label <= 0 {
		return false
	}
	n := 0
	for i := 1; i < len(ts); i++ {
		if gap := (ts[i] - ts[i-1]) * label; gap > 1.8 && gap < 2.2 {
			n++
		}
	}
	return float64(n) >= 0.9*float64(len(ts)-1)
}

// rateFilter tells the encoder the real frame rate (it goes by the label
// otherwise). Not for Dolby Vision or HDR10+, whose data must match the
// frames one for one.
func (plan *Plan) rateFilter(p *Probe) string {
	if p == nil || p.LabelFPS == 0 || plan.UseDV || plan.UseHDR10Plus {
		return ""
	}
	rate := p.AvgFPS
	if plan.Deint == "smooth" { // a frame per field
		n, d, _ := strings.Cut(rate, "/")
		if num, err := strconv.Atoi(n); err == nil {
			rate = fmt.Sprintf("%d/%s", num*2, dflt(d, "1"))
		}
	}
	return "fps=" + rate
}

func rateText(fps float64) string {
	return strconv.FormatFloat(math.Round(fps*100)/100, 'f', -1, 64)
}
