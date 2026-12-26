package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const shortASS = `[Script Info]
ScriptType: v4.00+

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, Alignment
Style: Default,Arial,16,&Hffffff,2

[Events]
Format: Layer, Start, End, Style, Text
Dialogue: 0,0:00:01.00,0:00:02.00,Default,{\i1}Wracked with frustration,\Ncaught up in fads{\i0}
Dialogue: 0,0:00:03.00,0:00:04.00,Default,Ichigo, Ishida, Sado, Rukia, and Renji
Dialogue: 0,0:00:05.00,0:00:06.00,Default,I'll kill you...
`

func TestFullASSLayout(t *testing.T) {
	out, ok := fullASSLayout(shortASS, true)
	if !ok || !strings.Contains(out, assFormat) ||
		!strings.Contains(out, `Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,Ichigo, Ishida, Sado, Rukia, and Renji`) {
		t.Fatalf("not put right:\n%s", out)
	}
	if !strings.Contains(out, "Format: Name, Fontname, Fontsize, PrimaryColour, Alignment") {
		t.Error("the styles' own Format line was touched")
	}
	if _, again := fullASSLayout(out, true); again {
		t.Error("a complete layout is left alone")
	}
	if n := assWords(shortASS); n != 3 {
		t.Errorf("%d lines with words, want 3", n)
	}
	// the "Format:" line is short, but the lines are complete
	full := strings.Replace(out, assFormat, "Format: Layer, Start, End, Style, Text", 1)
	if got, ok := fullASSLayout(full, true); !ok || got != out {
		t.Errorf("complete lines were changed:\n%s", got)
	}
	// the older SSA's first field, other field order, Windows line ends, no layer
	for _, c := range []struct {
		format, line, want string
		copied             bool
	}{
		{"Marked, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text", "", "", true},
		{"Start, End, Style, Text", "0:00:01.00,0:00:02.00,Top,Hi, you", "0,0:00:01.00,0:00:02.00,Top,,0,0,0,,Hi, you", false},
		{"Start, End, Style, Text", "0,0:00:01.00,0:00:02.00,Top,Hi, you", "0,0:00:01.00,0:00:02.00,Top,,0,0,0,,Hi, you", true},
		{"Layer, Start, End, Style, Actor, Text", "0,0:00:01.00,0:00:02.00,Top,Nel,Hi, you", "0,0:00:01.00,0:00:02.00,Top,Nel,0,0,0,,Hi, you", true},
		{"Layer, Start, End, Text, Style", "0,0:00:01.00,0:00:02.00,Hi,Top", "", true},
	} {
		text := "[Events]\r\nFormat: " + c.format + "\r\nDialogue: " + c.line + "\r\n"
		out, ok := fullASSLayout(text, c.copied)
		if ok != (c.want != "") || (ok && !strings.Contains(out, "Dialogue: "+c.want+"\n")) {
			t.Errorf("%s (copied %v): %v\n%s", c.format, c.copied, ok, out)
		}
	}
}

func TestLostLines(t *testing.T) {
	for _, c := range []struct {
		got, want int
		lost      bool
	}{{0, 0, false}, {0, 1, true}, {1, 1, false}, {1, 239, true}, {200, 308, false}} {
		if lostLines(c.got, c.want) != c.lost {
			t.Errorf("%d of %d", c.got, c.want)
		}
	}
	if n := assWords("[Events]\n" + assFormat + "\nDialogue: 0,0:00:01.00,0:00:02.00,D,,0,0,0,,{\\p1}m 0 0 l 1 1{\\p0}\nDialogue: 0,0:00:01.00,0:00:02.00,D,,0,0,0,,{\\i1}{\\i0}\nDialogue: 0,0:00:01.00,0:00:02.00,D,,0,0,0,,{\\pos(1,2)}Sign"); n != 1 {
		t.Errorf("shapes and empty lines counted: %d", n)
	}
}

// The whole job on a file like the owner's: MKV and MP4, converted and with an
// SRT copy beside the original.
func TestShortASSConverted(t *testing.T) {
	ffmpeg, ffprobe := needFF(t)
	dir := t.TempDir()
	ass := filepath.Join(dir, "in.ass")
	if err := os.WriteFile(ass, []byte(shortASS), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "in.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc=s=320x240:r=24:d=8", "-f", "lavfi", "-i", "sine=d=8", "-i", ass,
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error", "-c:a", "aac", "-c:s", "copy", "-metadata:s:s:0", "language=eng", src)
	for _, c := range []struct {
		name, mode string
		track      int
	}{{"a.mkv", "replace", 0}, {"b.mkv", "add", 1}, {"c.mp4", "", 0}} {
		out := filepath.Join(dir, c.name)
		cfg := &Config{Input: src, Output: out, Ffmpeg: ffmpeg, Ffprobe: ffprobe, CopyVideo: true, AllowSleep: true}
		if c.mode != "" {
			cfg.SubSel = []trackSel{{N: 1, SRT: c.mode}}
		}
		if err := transcode(context.Background(), cfg); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		n, err := subLines(context.Background(), ffprobe, out)
		if err != nil || n[c.track] != 3 {
			t.Errorf("%s: subtitles %v (%v), want 3 in track %d", c.name, n, err, c.track+1)
		}
		srt := filepath.Join(dir, c.name+".srt")
		ff(t, ffmpeg, "-i", out, "-map", "0:s:"+string(rune('0'+c.track)), srt)
		b, _ := os.ReadFile(srt)
		if !strings.Contains(string(b), "Ichigo, Ishida, Sado, Rukia, and Renji") || !strings.Contains(string(b), "00:00:03,0") {
			t.Errorf("%s: words or times lost:\n%s", c.name, b)
		}
		tr, err := probeTracks(context.Background(), ffprobe, out)
		if err != nil || tr.Subs[c.track].Lang != "eng" {
			t.Errorf("%s: language lost (%v)", c.name, err)
		}
	}
}

func TestAudioEndsAndNullTiming(t *testing.T) {
	ffmpeg, ffprobe := needFF(t)
	dir := t.TempDir()
	// the second track really stops early, long before the last half-minute
	f := filepath.Join(dir, "a.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc=s=64x64:r=5:d=60", "-f", "lavfi", "-i", "sine=d=60", "-f", "lavfi", "-i", "sine=d=10",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-c:v", "mpeg4", "-c:a", "aac", f)
	e := audioEnds(context.Background(), ffprobe, f, 60)
	if len(e) != 2 || e[0].end < 59 || e[1].end < 9 || e[1].end > 11 {
		t.Errorf("sound ends at %v, want about 60 and 10", e)
	}
	cfg := &Config{Ffmpeg: ffmpeg, Ffprobe: ffprobe, Input: f}
	p, err := probeFile(context.Background(), ffprobe, f)
	if err != nil {
		t.Fatal(err)
	}
	only1 := filepath.Join(dir, "b.mkv") // a new file whose sound stops where the original's never did
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc=s=64x64:r=5:d=60", "-f", "lavfi", "-i", "sine=d=10", "-map", "0:v", "-map", "1:a", "-c:v", "mpeg4", "-c:a", "aac", only1)
	plan := &Plan{Audio: []outAudio{{Src: srcTrack{N: 1}}}}
	if res := deepCheck(context.Background(), cfg, plan, p, only1, dir); len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "sound track 1 stops at 0:00:10") {
		t.Errorf("lost sound not reported: %v", res.Problems)
	}
	plan.Audio[0].Src.N = 2 // ... and one that is as short as its original
	if res := deepCheck(context.Background(), cfg, plan, p, only1, dir); len(res.Problems) != 0 {
		t.Errorf("sound as short as the original's reported: %v", res.Problems)
	}
	if !nullTiming("[null @ 000001bec41b2000] Application provided invalid, non monotonically increasing dts to muxer in stream 0: 25 >= 25") ||
		nullTiming("[hevc @ 0x1] Could not find ref with POC 3") {
		t.Error("nullTiming")
	}
}
