package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// ---------- an encode that has nearly stopped ----------
//
// Now and then an encode crawls instead of failing: one file ran at about 1%
// of normal speed, and would have taken days. Keep the Light watches how many
// frames FFmpeg has done. When a few minutes pass at a tiny fraction of normal
// speed, it stops the encode; if the graphics card was decoding, the file is
// tried again with the processor decoding, else the job fails, so the queue
// goes on.
//
// Slow is not stuck: x265 on 4K film can honestly run at a fiftieth of normal
// speed, so the limits are far below that.

var (
	stallWindow = 4 * time.Minute // this long at a crawl counts as stopped
	stallTick   = 5 * time.Second
)

func init() { // tests shorten the wait in the jobs they start
	if ms, err := strconv.Atoi(os.Getenv("KTL_STALL_WINDOW_MS")); err == nil && ms > 0 {
		stallWindow = time.Duration(ms) * time.Millisecond
		stallTick = stallWindow / 10
	}
}

// stallRetryWords mark the retry in the log (the queue and the report look for them).
const stallRetryWords = "Trying again with GPU decoding off"

// stallLimit is the lowest believable speed (1 = as fast as it plays).
func stallLimit(cfg *Config) float64 {
	if (cfg.Codec == "nvenc" || cfg.Codec == "qsv") && cfg.Denoise != "hq" {
		return 0.02
	}
	return 0.004 // x265, and the slow high-quality noise reduction
}

// stallError is the job's error when an encode was stopped for crawling.
type stallError struct{ speed float64 }

func (e *stallError) Error() string {
	how := "had stopped moving"
	if e.speed > 0 {
		how = fmt.Sprintf("had nearly stopped (about %.1f%% of normal speed)", e.speed*100)
	}
	return "The encode " + how + ", so it was ended instead of being left to run for days"
}

// stallGuard says how to watch the encodes of a job (nil: not watched).
type stallGuard struct {
	fps      float64 // the new picture's frame rate
	duration float64 // and its length in seconds
	limit    float64
}

var (
	reFrameNo = regexp.MustCompile(`frame=\s*(\d+)`)
	reFrameAt = regexp.MustCompile(`time=(\d+):(\d+):(\d+(?:\.\d+)?)`)
)

// stallWatch passes FFmpeg's error output through and reads its progress.
type stallWatch struct {
	w      io.Writer
	g      *stallGuard
	mu     sync.Mutex
	tail   string
	frames float64
	at     float64 // the time= value
}

func (s *stallWatch) Write(b []byte) (int, error) {
	s.mu.Lock()
	t := s.tail + string(b)
	// (the last match may be cut short by the write's end: it is read again, whole, with the next one)
	if m := reFrameNo.FindAllStringSubmatch(t, -1); m != nil {
		if n, _ := strconv.ParseFloat(m[len(m)-1][1], 64); n > s.frames {
			s.frames = n
		}
	}
	if m := reFrameAt.FindAllStringSubmatch(t, -1); m != nil {
		l := m[len(m)-1]
		h, _ := strconv.ParseFloat(l[1], 64)
		mi, _ := strconv.ParseFloat(l[2], 64)
		sec, _ := strconv.ParseFloat(l[3], 64)
		s.at = max(s.at, h*3600+mi*60+sec)
	}
	if len(t) > 200 {
		t = t[len(t)-200:]
	}
	s.tail = t
	s.mu.Unlock()
	return s.w.Write(b)
}

// done is the frames so far, and whether the picture is all but finished: what
// follows then (writing the index, moving it to the front) shows no progress.
func (s *stallWatch) done() (frames float64, ending bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.g.duration > 0 {
		ending = s.frames >= 0.97*s.g.duration*s.g.fps || s.at >= 0.97*s.g.duration
	}
	return s.frames, ending
}

// watch waits until the encode crawls (its speed is returned, and ok) or ctx
// ends. It counts its own ticks, not the clock: while the job is paused, or
// the PC sleeps, no ticks pass.
func (s *stallWatch) watch(ctx context.Context) (speed float64, crawls bool) {
	t := time.NewTicker(stallTick)
	defer t.Stop()
	need := int(stallWindow / stallTick)
	var seen []float64
	for {
		select {
		case <-ctx.Done():
			return 0, false
		case <-t.C:
		}
		n, ending := s.done()
		if ending {
			return 0, false
		}
		seen = append(seen, n)
		if len(seen) <= need {
			continue
		}
		seen = seen[len(seen)-need-1:]
		speed := (seen[need] - seen[0]) / s.g.fps / stallWindow.Seconds()
		if speed < s.g.limit {
			return speed, true
		}
	}
}

// watched runs one encode under the guard: step gets a context that ends when
// the encode is found crawling, and the error then says so.
func (g *stallGuard) watched(ctx context.Context, stderr io.Writer, step func(ctx context.Context, stderr io.Writer) error) error {
	if g == nil || g.fps <= 0 {
		return step(ctx, stderr)
	}
	wctx, cancel := context.WithCancel(ctx)
	w := &stallWatch{w: stderr, g: g}
	type verdict struct {
		speed  float64
		crawls bool
	}
	found := make(chan verdict, 1)
	go func() {
		sp, c := w.watch(wctx)
		if c {
			cancel()
		}
		found <- verdict{sp, c}
	}()
	err := step(wctx, w)
	cancel()
	if v := <-found; v.crawls && err != nil && ctx.Err() == nil {
		return &stallError{speed: v.speed}
	}
	return err
}
