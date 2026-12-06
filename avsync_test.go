package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncLines(t *testing.T) {
	// the original: picture at 0, sound 1 at 0, sound 2 at 0.010; the new file: sound 2 moved 250 ms later
	lines := syncLines(0, []float64{0, 0.010}, 0.042, []float64{0.042, 0.302}, map[int]int{1: 1, 2: 2})
	if len(lines) != 1 || !strings.Contains(lines[0], "sound track 2 starts 250 ms later") {
		t.Errorf("%q", lines)
	}
	// AAC's few milliseconds of start-up, or a frame's rounding, are not reported
	if l := syncLines(0, []float64{0}, 0, []float64{-0.021}, map[int]int{1: 1}); len(l) != 0 {
		t.Errorf("small difference reported: %q", l)
	}
	// reordered and repeated tracks are compared with the track they came from
	if l := syncLines(0, []float64{0, 0.5}, 0, []float64{0.5, 0, 0.6}, map[int]int{1: 2, 2: 1, 3: 2}); len(l) != 1 || !strings.Contains(l[0], "track 3 starts 100 ms later") {
		t.Errorf("reordered: %q", l)
	}
}

func TestParseStreamStarts(t *testing.T) {
	v, a, err := parseStreamStarts([]byte(`{"streams":[{"index":0,"codec_type":"video","disposition":{"attached_pic":0}},
		{"index":1,"codec_type":"audio","disposition":{}},{"index":2,"codec_type":"audio","disposition":{}},
		{"index":3,"codec_type":"video","disposition":{"attached_pic":1}}],
		"packets":[{"stream_index":0,"pts_time":"0.083"},{"stream_index":0,"pts_time":"0.042"},{"stream_index":1,"pts_time":"0.000"},
		{"stream_index":1,"pts_time":"N/A"},{"stream_index":3,"pts_time":"0.000"}]}`))
	if err != nil || v != 0.042 || len(a) != 2 || a[0] != 0 || a[1] == a[1] { // track 2 has no packets: NaN
		t.Errorf("v=%v a=%v err=%v", v, a, err)
	}
}

// With real tools: a sound track moved 250 ms is found, and an added track that lags its source is found.
func TestSyncWithFFmpeg(t *testing.T) {
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg/ffprobe not found")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mkv")
	run := func(args ...string) {
		if out, err := exec.Command(ffmpeg, append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	// 40 s of picture and a varied sound (a sweep with bursts of noise), so the comparison has something to hold on to
	run("-f", "lavfi", "-i", "testsrc=s=320x240:r=24:d=40", "-f", "lavfi", "-i",
		"aevalsrc='0.4*sin(2*PI*(200+40*t)*t)*gt(mod(t,1.7),0.4)+0.2*random(0)*lt(mod(t,2.3),0.3)':s=48000:d=40",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "flac", src)
	moved := filepath.Join(dir, "moved.mkv")
	run("-i", src, "-itsoffset", "0.25", "-i", src, "-map", "0:v", "-map", "1:a", "-c", "copy", moved)
	sv, sa, err := streamStarts(context.Background(), ffprobe, src)
	if err != nil {
		t.Fatal(err)
	}
	ov, oa, err := streamStarts(context.Background(), ffprobe, moved)
	if err != nil {
		t.Fatal(err)
	}
	if l := syncLines(sv, sa, ov, oa, map[int]int{1: 1}); len(l) != 1 || !strings.Contains(l[0], "250 ms later") {
		t.Errorf("moved track: %q", l)
	}
	same := filepath.Join(dir, "same.mkv")
	run("-i", src, "-map", "0", "-c", "copy", same)
	ov, oa, _ = streamStarts(context.Background(), ffprobe, same)
	if l := syncLines(sv, sa, ov, oa, map[int]int{1: 1}); len(l) != 0 {
		t.Errorf("unchanged file reported: %q", l)
	}

	// an added AAC track made from track 1: lined up, and then 120 ms late
	good := filepath.Join(dir, "good.mkv")
	run("-i", src, "-map", "0:v", "-map", "0:a", "-map", "0:a", "-c:v", "copy", "-c:a:0", "copy", "-c:a:1", "aac", "-ac:a:1", "2", good)
	if line, ok := compatSync(context.Background(), ffmpeg, good, 1, 2, 40); !ok || strings.Contains(line, "WARNING") {
		t.Errorf("lined up: %v %q", ok, line)
	}
	late := filepath.Join(dir, "late.mkv")
	run("-i", src, "-map", "0:v", "-map", "0:a", "-map", "0:a", "-c:v", "copy", "-c:a:0", "copy", "-c:a:1", "aac",
		"-filter:a:1", "adelay=120:all=1", late)
	if line, ok := compatSync(context.Background(), ffmpeg, late, 1, 2, 40); !ok || !strings.Contains(line, "120 ms late") {
		t.Errorf("late: %v %q", ok, line)
	}
}
