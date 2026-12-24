package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func needFF(t *testing.T) (ffmpeg, ffprobe string) {
	t.Helper()
	a, e1 := exec.LookPath("ffmpeg")
	b, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("ffmpeg/ffprobe not found")
	}
	return a, b
}

func ff(t *testing.T, ffmpeg string, args ...string) {
	t.Helper()
	if b, err := exec.Command(ffmpeg, append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}

// relabel halves an MKV's frame duration, so a 25-frame picture says 50 fps.
func relabel(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte{0x23, 0xE3, 0x83, 0x84})
	if i < 0 {
		t.Skip("this FFmpeg writes no frame duration")
	}
	v := uint32(b[i+4])<<24 | uint32(b[i+5])<<16 | uint32(b[i+6])<<8 | uint32(b[i+7])
	v /= 2
	b[i+4], b[i+5], b[i+6], b[i+7] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnreadable(t *testing.T) {
	for _, c := range []struct {
		codec, tag string
		decoded    bool
		want       string
	}{
		{"", "encv", false, "encrypted"}, // The Mick
		{"none", "encv", false, "encrypted"},
		{"h264", "encv", false, "encrypted"}, // MP4 names the codec underneath
		{"h264", "encv", true, ""},           // unlocked, the old label kept
		{"h264", "avc1", false, ""},          // the first frame may just be damaged
		{"hevc", "[0][0][0][0]", true, ""},
		{"", "XYZW", false, `does not know ("XYZW")`},
		{"unknown", "[0][0][0][0]", false, "does not know, so"},
	} {
		err := unreadable(c.codec, c.tag, c.decoded)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	_, err := parseProbe([]byte(`{"streams":[{"codec_type":"video","codec_tag_string":"encv","width":1920,"height":1080}],"frames":[],"format":{"duration":"1295"}}`))
	var no *unreadableVideo
	if !errors.As(err, &no) || !no.encrypted {
		t.Errorf("probe: %v", err)
	}
}

// An encrypted file is a problem as soon as the queue checks it, and a job on
// it stops before anything is copied to this PC.
func TestEncryptedInQueue(t *testing.T) {
	fakeTools(t)
	probe, _ := exec.LookPath("ffprobe")
	bad := `{"streams":[{"codec_type":"video","codec_tag_string":"encv","width":1920,"height":1080,"avg_frame_rate":"24/1"}],"frames":[],"format":{"duration":"60"}}`
	if err := os.WriteFile(filepath.Join(filepath.Dir(probe), "probe.json"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "Mick.mkv")
	_ = os.WriteFile(in, []byte("video"), 0o644)
	g := newGUIServer()
	g.prefsPath = filepath.Join(dir, "settings.json")
	if _, errs := g.queueAdd([]json.RawMessage{itemSettings(in, filepath.Join(dir, "out.mkv"))}); len(errs) > 0 {
		t.Fatal(errs)
	}
	waitFor(t, "the check", func() bool { return statuses(g)[0] == "Mick.mkv=problem" })
	g.mu.Lock()
	note := g.q.items[0].Note
	g.mu.Unlock()
	if !strings.HasPrefix(note, "The picture in this file is encrypted (copy-protected), so it can't be converted") {
		t.Errorf("note: %q", note)
	}
	work := filepath.Join(dir, "work")
	_ = os.Mkdir(work, 0o755)
	cfg := &Config{Input: in, Output: filepath.Join(dir, "out.mkv"), WorkLocal: work, Codec: "nvenc", CRF: 20, Preset: "medium"}
	var no *unreadableVideo
	if err := transcode(context.Background(), cfg); !errors.As(err, &no) {
		t.Errorf("job: %v", err)
	}
	if left, _ := os.ReadDir(work); len(left) > 0 {
		t.Errorf("something was copied: %v", left)
	}
}

func TestCrashCode(t *testing.T) {
	code := func(u uint32) int { return int(int32(u)) }
	for u, want := range map[uint32]bool{
		0xC0000005: true, 0xC0000409: true, 0xC00000FD: true, 0xC06D007F: true,
		0xFFFFFFEA: false, // -22, "Invalid argument" (The Mick)
		0xFFFFFFFE: false, 0xBEBBB1B7: false, 0xDFABBCBB: false, 0xCFCFCB08: false, 1: false, 234: false,
	} {
		if crashCode(int(u)) != want || crashCode(code(u)) != want {
			t.Errorf("0x%X: want %v", u, want)
		}
	}
	if crashCode(-1) != (runtime.GOOS != "windows") {
		t.Error("-1")
	}
}

func TestFailureReason(t *testing.T) {
	mick := "Input #0, matroska\n  Stream #0:0: Video: none (encv / 0x76636E65)\n    Metadata:\n      BPS : 1\n" +
		"[vist#0:0/none @ 0000018db406ee40] Decoding requested, but no decoder found for: none\n" +
		"Error opening output file D:\\Temp\\attempt1.mkv.\nError opening output files: Invalid argument\n"
	if r := failureReason(mick); r != "Decoding requested, but no decoder found for: none" {
		t.Errorf("reason: %q", r)
	}
	if r := failureReason("[out#0/matroska @ 0x55] [warn @ 0x1] No space left on device.\nframe= 10 fps=1 time=00:00:01.00\rConversion failed!\n"); r != "No space left on device" {
		t.Errorf("reason: %q", r)
	}
	if r := failureReason("frame= 1\nConversion failed!\n"); r != "" {
		t.Errorf("nothing to say: %q", r)
	}
	if runtime.GOOS == "windows" {
		return
	}
	err := withGPURetry(context.Background(), "nvenc", func(w io.Writer) error {
		c := exec.Command("sh", "-c", "echo '[vist#0:0/none @ 0x1] Decoding requested, but no decoder found for: none' >&2; exit 234")
		c.Stderr = w
		return toolError("ffmpeg", c.Run())
	}, io.Discard)
	var crash *hwCrashError
	if errors.As(err, &crash) || err == nil || !strings.Contains(err.Error(), "no decoder found") {
		t.Errorf("a refusal: %v", err)
	}
}

func TestLastErrorReason(t *testing.T) {
	got := lastError([]string{"Error opening output files: Invalid argument", "ERROR: ffmpeg.exe failed: exit status 0xffffffea: Decoding requested, but no decoder found for: none"})
	if got != "Decoding requested, but no decoder found for: none (ffmpeg.exe)" {
		t.Error(got)
	}
}

func TestHalfRate(t *testing.T) {
	times := func(n int, step float64) []float64 {
		var ts []float64
		for i := 0; i < n; i++ {
			ts = append(ts, 100+math.Round(float64(i)*step*1000)/1000) // MKV's 1 ms clock
		}
		return ts
	}
	for _, c := range []struct {
		n    int
		step float64
		fps  float64
		want bool
	}{{120, 0.04, 50, true}, {240, 0.02, 50, false}, {120, 1001.0 / 30000, 60000.0 / 1001, true}, {240, 1001.0 / 60000, 60000.0 / 1001, false}, {10, 0.04, 50, false}, {120, 0.06, 50, false}} {
		if got := halfRate(times(c.n, c.step), c.fps); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	mixed := append(times(60, 0.04), times(60, 0.02)...)
	if halfRate(mixed, 50) {
		t.Error("a mixed picture was halved")
	}
	for in, want := range map[string]string{"50/1": "25/1", "60000/1001": "30000/1001", "50": "25/1", "119/2": "119/4"} {
		if got := halveRate(in, ""); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	p := &Probe{AvgFPS: "25/1", LabelFPS: 50}
	for want, plan := range map[string]*Plan{"fps=25/1": {}, "fps=50/1": {Deint: "smooth"}, "": {UseDV: true}} {
		if got := plan.rateFilter(p); got != want {
			t.Errorf("filter %q, want %q", got, want)
		}
	}
	if (&Plan{}).rateFilter(&Probe{AvgFPS: "50/1"}) != "" {
		t.Error("a rightly labelled file got a filter")
	}
}

// A 25-frame picture labelled 50: the size asked for is met, no frame is lost,
// and the thorough check has nothing to say about the wrongly labelled file.
func TestFieldRateRecording(t *testing.T) {
	ffmpeg, ffprobe := needFF(t)
	ctx := context.Background()
	dir := t.TempDir()
	right, wrong := filepath.Join(dir, "right.mkv"), filepath.Join(dir, "wrong.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=s=640x360:r=25:d=20,noise=alls=20:allf=t", "-f", "lavfi", "-i", "sine=440:d=20",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "50", "-c:a", "ac3", right)
	relabel(t, right, wrong)
	p, err := probeFile(ctx, ffprobe, wrong)
	if err != nil || outFPS(p, nil) != 50 {
		t.Fatalf("label: %v %v", outFPS(p, nil), err)
	}
	if p.fixFrameRate(ctx, ffprobe, wrong) != 50 || outFPS(p, nil) != 25 {
		t.Fatalf("not corrected: %+v", p)
	}
	real50 := filepath.Join(dir, "real50.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=s=640x360:r=50:d=8", "-c:v", "libx264", "-preset", "ultrafast", real50)
	if q, _ := probeFile(ctx, ffprobe, real50); q.fixFrameRate(ctx, ffprobe, real50) != 0 || outFPS(q, nil) != 50 {
		t.Errorf("a real 50 fps file was changed: %+v", q)
	}
	if res := deepCheck(ctx, &Config{Ffmpeg: ffmpeg, Ffprobe: ffprobe}, &Plan{}, p, wrong, dir); len(res.Problems) > 0 || res.Frames != 500 {
		t.Errorf("thorough check: %+v", res)
	}
	out := filepath.Join(dir, "out.mkv")
	cfg := &Config{Input: wrong, Output: out, Codec: "x265", Preset: "ultrafast", TargetBytes: 4_000_000, Audio: "copy", DV: "auto", DeepCheck: true}
	if err := transcode(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(out)
	if off := float64(st.Size())/4e6 - 1; math.Abs(off) > 0.12 {
		t.Errorf("the size is %.0f%% off (%d bytes)", off*100, st.Size())
	}
	o, _ := probeFile(ctx, ffprobe, out)
	if n, errs, _ := decodeAll(ctx, ffmpeg, out); n != 500 || len(errs) > 0 || outFPS(o, nil) != 25 {
		t.Errorf("%d frames, %v fps, %v", n, outFPS(o, nil), errs)
	}
}

// The picture that really stops early is still noticed, also when nothing of
// it is near the end.
func TestPictureEnd(t *testing.T) {
	ffmpeg, ffprobe := needFF(t)
	dir := t.TempDir()
	f := filepath.Join(dir, "early.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=s=320x180:r=25:d=10", "-f", "lavfi", "-i", "sine=440:d=60", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "ac3", f)
	res := deepCheck(context.Background(), &Config{Ffmpeg: ffmpeg, Ffprobe: ffprobe}, &Plan{}, nil, f, dir)
	if !strings.Contains(res.line(), "the picture stops early: at 0:00:09 in a file 0:01:00 long") {
		t.Errorf("%s", res.line())
	}
}

func TestOldMPEG4(t *testing.T) {
	for c, want := range map[string]bool{"mpeg4": true, "msmpeg4v3": true, "h264": false, "hevc": false, "mpeg2video": false} {
		if oldMPEG4(c) != want {
			t.Error(c)
		}
	}
	if g, msg := chooseGPUPath(context.Background(), &Config{Codec: "nvenc"}, &Probe{Codec: "mpeg4"}, &Plan{}); g != nil || msg != "" {
		t.Errorf("full-GPU path: %v %q", g, msg)
	}
}

func setStall(t *testing.T, window time.Duration) {
	w, k := stallWindow, stallTick
	stallWindow, stallTick = window, window/10
	t.Cleanup(func() { stallWindow, stallTick = w, k })
}

func TestStallGuard(t *testing.T) {
	setStall(t, 400*time.Millisecond)
	g := &stallGuard{fps: 25, duration: 1000, limit: 0.02}
	run := func(g *stallGuard, perSec float64, start int, d time.Duration) (error, time.Duration) {
		t0 := time.Now()
		err := g.watched(context.Background(), io.Discard, func(ctx context.Context, w io.Writer) error {
			for time.Since(t0) < d {
				n := start + int(perSec*time.Since(t0).Seconds())
				line := fmt.Sprintf("frame=%5d fps=1 q=1 size=1kB time=00:00:%05.2f speed=1x    \r", n, math.Min(59, float64(n)/25))
				_, _ = io.WriteString(w, line[:9]) // split across writes, as a pipe may
				_, _ = io.WriteString(w, line[9:])
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
			}
			return nil
		})
		return err, time.Since(t0)
	}
	var s *stallError
	if err, took := run(g, 0, 40, 5*time.Second); !errors.As(err, &s) || took > 3*time.Second {
		t.Errorf("stopped: %v after %v", err, took)
	}
	if err, _ := run(g, 25, 0, 1200*time.Millisecond); err != nil { // normal speed
		t.Errorf("normal: %v", err)
	}
	if err, _ := run(&stallGuard{fps: 25, duration: 40, limit: 0.02}, 0, 990, 1200*time.Millisecond); err != nil { // all frames done: writing the index
		t.Errorf("ending: %v", err)
	}
	if err, _ := run(nil, 0, 0, 100*time.Millisecond); err != nil {
		t.Errorf("no guard: %v", err)
	}
	if stallLimit(&Config{Codec: "nvenc"}) != 0.02 || stallLimit(&Config{Codec: "nvenc", Denoise: "hq"}) != 0.004 || stallLimit(&Config{Codec: "x265"}) != 0.004 {
		t.Error("limits")
	}
}

// A whole job: the encode crawls while the graphics card decodes, is stopped,
// and is done again with the processor decoding. When it crawls there too, the
// job fails with a plain reason, so the queue goes on.
func TestStalledJob(t *testing.T) {
	fakeTools(t)
	setStall(t, 500*time.Millisecond)
	ffmpeg, _ := exec.LookPath("ffmpeg")
	body, _ := os.ReadFile(ffmpeg)
	hook := `case "$*" in *hwaccel*null*) exit 0;; *hwaccel*crawl*|*crawlalways*libx265*) while :; do printf 'frame=    2 fps=0.0 q=1.0 size=1kB time=00:00:00.08 speed=0.01x\r' >&2; sleep 0.1; done;; esac` + "\n"
	_ = os.WriteFile(ffmpeg, []byte(strings.Replace(string(body), "#!/bin/sh\n", "#!/bin/sh\n"+hook, 1)), 0o755)
	dir := t.TempDir()
	job := func(name string) (string, error) {
		in := filepath.Join(dir, name+".mkv")
		_ = os.WriteFile(in, []byte("video"), 0o644)
		cfg := &Config{Input: in, Output: filepath.Join(dir, "new-"+name+"_KTL.mkv"), Codec: "x265", CRF: 20, Preset: "medium", Audio: "copy", DV: "auto", HWDecode: true}
		r, w, _ := os.Pipe()
		old := os.Stdout
		os.Stdout = w
		text := make(chan string)
		go func() { b, _ := io.ReadAll(r); text <- string(b) }()
		err := transcode(context.Background(), cfg)
		os.Stdout = old
		_ = w.Close()
		return <-text, err
	}
	log, err := job("crawl")
	if err != nil || !strings.Contains(log, "Trying again with GPU decoding off") || !strings.Contains(log, "nearly stopped") && !strings.Contains(log, "stopped moving") {
		t.Errorf("err %v\n%s", err, log)
	}
	if _, f, _ := jobFindings(strings.Split(log, "\n")); len(f) != 1 {
		t.Errorf("not in the run's report: %v", f)
	}
	_, err = job("crawlalways")
	var s *stallError
	if !errors.As(err, &s) {
		t.Errorf("crawls both times: %v", err)
	}
}

func TestProgressiveText(t *testing.T) {
	if s := progressiveText(&interlaceInfo{Checked: true, Combed: 3, Frames: 600}); !strings.Contains(s, "is progressive (only 3 of 600") {
		t.Error(s)
	}
	if s := progressiveText(&interlaceInfo{Checked: true, Combed: 400, Frames: 600}); !strings.Contains(s, "not in the steady pattern") {
		t.Error(s)
	}
}
