package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:generate go -C tools/mkres run . ../..

// appName is the product name; version comes from the VERSION file (the one
// place to change it for a release, see CHANGELOG.md).
const appName = "Keep the Light"

//go:embed VERSION
var versionFile string

var version = strings.TrimSpace(versionFile)

const usage = `Keep the Light %s - transcode HDR10 / HLG / Dolby Vision video and keep the HDR

Two programs are included:
  Keep the Light.exe     the window (double-click it, or drag a video onto it)
  keepthelight_cli.exe   this command-line version, for terminals and scripts

Usage:
  keepthelight_cli [options] <input> [output]   transcode
  keepthelight_cli -gui [input]      open the window
  keepthelight_cli -server [input]   open the window in Edge/Chrome through a local web
                                     server (fallback if the built-in window does not work)

Options:
  -o <file>            output file (.mkv or .mp4). Default: <input><tag>.mkv
  -tag <text>          what is added to the name for the default output file (default _KTL;
                       "" for none, then the output must go elsewhere or be .mp4)
  -crf <n>             quality, lower = better (default 18)
  -preset <name>       x265 preset: ultrafast..veryslow (default medium)
  -bitrate <rate>      target bitrate instead of CRF, e.g. 20M
  -target-size <size>  aim for this output file size, e.g. 8G or 4500M (1 GB = 1024^3 bytes,
                       as Windows shows it). x265 uses two passes; hardware encoders
                       re-encode with a corrected bitrate if the first try misses.
  -size-retries <n>    extra attempts for hardware encoders to hit the size (default 2)
  -quality-target <n>  aim for a quality instead: a VMAF score (97 excellent, 95 very good,
                       93 good). Three short stretches are tried at different settings and
                       the smallest one that reaches the score is used. Needs libvmaf.
  -quality-advice      only find the settings for those three qualities and their
                       estimated sizes; nothing is converted
  -thorough-check      after the job, read the whole new file through once (every frame
                       decodes, Dolby Vision data on every frame, the length matches)
  -codec <x265|nvenc|qsv>  encoder (default x265; nvenc = NVIDIA GPU, qsv = Intel QuickSync;
                       GPU encoders cannot keep HDR10+ and use a different quality scale)
  -audio <codec>       audio: copy (default), aac, eac3, ac3, flac, opus ...
  -audio-bitrate <r>   e.g. 640k (when not copying; default depends on the format and channels)

Choosing tracks (numbers as the window shows them: audio 1, 2, ...; subtitles 1, 2, ...):
  -audio-tracks <list> keep these audio tracks, each copied or converted:
                       1,2:eac3,3:aac:192k,4:eac3:5.1   (no format = the -audio setting), all, none
  -audio-default <n>   mark audio track n as the default
  -sub-tracks <list>   keep these subtitle tracks: 1,3:forced (":forced" sets the forced flag), all, none;
                       ":srt" converts an ASS/SSA, PGS or VobSub track to SRT, ":srt+" adds an SRT copy next to it
  -sub-default <n>     mark subtitle track n as the default, or "none"
  -add-sub <file>      add an SRT/ASS/SSA file as an extra subtitle track (language from its name, e.g.
                       Film.en.srt); can be given more than once. -ext-subs '<json>' sets language, name,
                       default/forced/SDH and a timing offset for each (as the window does)
 Rules, used when tracks are not listed (for example in scripts over many files):
  -audio-lang <list>   keep only audio in these languages, e.g. eng,jpn (tracks with no language
                       are kept; if nothing matches, the default track is kept)
  -drop-commentary     leave out commentary audio tracks
  -add-compatible-audio  when no kept track is AC-3, E-AC-3 or AAC (only TrueHD or DTS, say), add an
                       E-AC-3 copy of the main track for TVs and streamers; the original stays
  -audio-channels <5.1|stereo>  mix converted tracks down to at most 5.1, or to stereo (also per
                       track in -audio-tracks, e.g. 1:eac3:5.1 or 2:aac:192k:stereo; "orig" keeps them)
  -sub-lang <list>     keep only subtitles in these languages
  -subs <all|forced|none>  which subtitles to keep (default all)
  -subs-to-srt <replace|add>  convert ASS/SSA, PGS and VobSub subtitles to SRT (pictures need Tesseract OCR),
                       replacing them or added next to them
  -audio-one-per-language <best|compatible>  keep one audio track per language (commentary aside):
                       the best quality, or the most compatible (AC-3, E-AC-3, AAC)
  -sub-keep-names <words>  keep only subtitles whose name contains one of these words, e.g. "SDH,Full"
  -sub-drop-names <words>  drop subtitles whose name contains one of these words, e.g. "Signs"
                       ("SDH", "forced" and "commentary" also match the tracks' flags)
  -name-tracks         name untitled audio and subtitle tracks from what they are ("English AC-3 5.1")
  -fill-from-names     fill in a track's missing language and commentary / SDH / forced flags from words in its name
  -dv <auto|drop>      Dolby Vision: auto keeps it (default), drop = plain HDR10
  -scale <size>        shrink the video to fit 2160p, 1440p, 1080p, 720p, 576p or 480p, keeping its shape
                       (3840x1600 -> 1920x800 at 1080p) and its HDR10 / HDR10+ / Dolby Vision
                       data. Never enlarges.
  -denoise <level>     noise reduction: light, medium, strong (fast, CPU), or hq (high quality:
                       on the GPU when it can, else slower on the CPU). Keeps 10-bit HDR intact.
  -crop                with -scale 576p or 480p: cut black bars first (found by looking at the picture)
  -animation          anime and cartoons: x265's animation tune and more B-frames; NVENC and
                       QuickSync get more B-frames and a longer look ahead where the card allows
  -deinterlace <how>   for interlaced video (old TV, DVDs): smooth (default: a frame per field,
                       50/60 fps), standard (25/30 fps) or off. The picture itself is checked
                       (files are often labelled wrong), in SD files and files marked interlaced.
  -sample <seconds>    encode only a test of this length (e.g. 30), to check the settings
  -sample-start <time> where the test starts, e.g. 1:02:30 (default: 40%% into the video)
                       The same stretch of the original is kept next to the test, unchanged, for
                       comparing ("... (original clip).mkv"; -sample-original <file> to choose)
  -work-local <folder> files on a network drive are copied to this folder (on this PC) first,
                       converted there, and the result copied back
  -hw-decode           decode the source on the GPU, so the CPU only encodes (falls back to
                       the CPU if the GPU cannot decode the file)
  -allow-sleep         let the PC go to sleep during the job (normally it is kept awake while it
                       converts)
  -copy-video          do not re-encode video at all (keeps any HDR/DV exactly)
  -metadata-only       copy every kept stream unchanged and change only the metadata (a new
                       file is written: FFmpeg cannot change a file in place)
  -replace-original    with -metadata-only: the result takes the original's place; the original
                       goes to the Recycle Bin (renamed "... (original)" on drives without one)

Metadata (with any job):
  -title <text>        the file's title ("" removes it)
  -no-chapters         leave the chapters out
  -cover <image>       use this .jpg/.png as the cover (MKV); -no-cover leaves the cover out
  -meta-json <json>    all metadata changes at once, as the window sends them (or @file.json):
                       {"tags":{"title":"..","date":"2019","description":".."},
                        "tracks":[{"kind":"a","n":1,"title":"Main","lang":"eng","commentary":false}],
                        "chapters":{"names":{"1":"Opening"}}}
  -master-display <s>  override x265 master-display string
  -max-cll <a,b>       override MaxCLL,MaxFALL
  -profile <name>      use a profile saved in the window (its settings, name ending and format);
                       other options on the command line override it for this run
  -tmp <dir>           folder for temporary files (Dolby Vision needs space)
  -keep-temp           keep temporary files
  -dry-run             print the commands without running them
  -v                   verbose
  -low-priority        run at low priority: other programs come first, so the PC stays
                       responsive; full speed when the PC is otherwise idle
  -sound               play a sound at the end (the window's choices: Notify when done, Critical
                       stop when it failed)
  -pause               wait for Enter before exiting
  -ffmpeg -ffprobe -dovi-tool -mp4box -hdr10plus-tool -tesseract <path>   tool locations

Required tools (put them next to this exe, in a "tools" folder, or on PATH):
  ffmpeg + ffprobe              always
  dovi_tool + MP4Box            Dolby Vision sources
  hdr10plus_tool                optional, keeps HDR10+ dynamic metadata
  tesseract (Tesseract OCR)     only to convert picture subtitles (PGS, VobSub) to SRT
`

func parseArgs() (*Config, bool) {
	cfg := &Config{}
	fs := flag.NewFlagSet("keepthelight", flag.ContinueOnError)
	fs.Usage = func() { fmt.Printf(usage, version) }
	fs.StringVar(&cfg.Output, "o", "", "")
	tag := fs.String("tag", "_KTL", "")
	fs.IntVar(&cfg.CRF, "crf", 18, "")
	fs.StringVar(&cfg.Preset, "preset", "medium", "")
	fs.StringVar(&cfg.Bitrate, "bitrate", "", "")
	targetSize := fs.String("target-size", "", "")
	fs.IntVar(&cfg.Retries, "size-retries", 2, "")
	fs.StringVar(&cfg.Codec, "codec", "x265", "")
	fs.StringVar(&cfg.Audio, "audio", "copy", "")
	fs.StringVar(&cfg.AudioBitrate, "audio-bitrate", "", "")
	audioTracks := fs.String("audio-tracks", "", "")
	subTracks := fs.String("sub-tracks", "", "")
	fs.IntVar(&cfg.AudioDefault, "audio-default", 0, "")
	subDefault := fs.String("sub-default", "", "")
	audioLang := fs.String("audio-lang", "", "")
	subLang := fs.String("sub-lang", "", "")
	fs.BoolVar(&cfg.DropCommentary, "drop-commentary", false, "")
	fs.BoolVar(&cfg.AddCompatAudio, "add-compatible-audio", false, "")
	fs.BoolVar(&cfg.ConvertCompatible, "convert-compatible", false, "") // also convert tracks already AC-3/E-AC-3/AAC
	fs.StringVar(&cfg.SubMode, "subs", "", "")
	fs.StringVar(&cfg.SubsToSRT, "subs-to-srt", "", "")
	fs.StringVar(&cfg.AudioOnePerLang, "audio-one-per-language", "", "")
	subKeepNames := fs.String("sub-keep-names", "", "")
	subDropNames := fs.String("sub-drop-names", "", "")
	fs.BoolVar(&cfg.NameTracks, "name-tracks", false, "")
	fs.BoolVar(&cfg.FillFromNames, "fill-from-names", false, "")
	fs.StringVar(&cfg.Tesseract, "tesseract", "", "")
	fs.StringVar(&cfg.AudioChannels, "audio-channels", "", "")
	fs.BoolVar(&cfg.MetaOnly, "metadata-only", false, "")
	fs.BoolVar(&cfg.ReplaceOriginal, "replace-original", false, "")
	metaJSON := fs.String("meta-json", "", "")
	extSubsJSON := fs.String("ext-subs", "", "")
	fs.Float64Var(&cfg.SizeFactor, "size-episodes", 0, "")
	var addSubs []ExtSub
	fs.Func("add-sub", "", func(v string) error { // a subtitle file to add (its language from its name)
		addSubs = append(addSubs, guessSubFile(v, ""))
		return nil
	})
	var title *string
	fs.Func("title", "", func(v string) error { title = &v; return nil })
	noChapters := fs.Bool("no-chapters", false, "")
	coverImg := fs.String("cover", "", "")
	noCover := fs.Bool("no-cover", false, "")
	fs.StringVar(&cfg.DV, "dv", "auto", "")
	fs.BoolVar(&cfg.CopyVideo, "copy-video", false, "")
	fs.StringVar(&cfg.MasterDisplay, "master-display", "", "")
	fs.StringVar(&cfg.MaxCLL, "max-cll", "", "")
	fs.StringVar(&cfg.Tmp, "tmp", "", "")
	fs.BoolVar(&cfg.Keep, "keep-temp", false, "")
	fs.BoolVar(&cfg.DryRun, "dry-run", false, "")
	fs.BoolVar(&cfg.Verbose, "v", false, "")
	showVersion := fs.Bool("version", false, "")
	fs.BoolVar(&cfg.Pause, "pause", false, "")
	fs.BoolVar(&cfg.Sound, "sound", false, "")
	fs.BoolVar(&cfg.LowPriority, "low-priority", false, "")
	fs.BoolVar(&cfg.HWDecode, "hw-decode", false, "")
	fs.BoolVar(&cfg.AllowSleep, "allow-sleep", false, "")
	fs.StringVar(&cfg.WorkLocal, "work-local", "", "")
	fs.StringVar(&cfg.Scale, "scale", "", "")
	fs.StringVar(&cfg.Denoise, "denoise", "", "")
	fs.StringVar(&cfg.Deinterlace, "deinterlace", "", "")
	fs.BoolVar(&cfg.Crop, "crop", false, "")
	fs.BoolVar(&cfg.Animation, "animation", false, "")
	fs.Float64Var(&cfg.QualityTarget, "quality-target", 0, "")
	fs.BoolVar(&cfg.QualityAdvice, "quality-advice", false, "")
	fs.BoolVar(&cfg.DeepCheck, "thorough-check", false, "")
	fs.IntVar(&cfg.SampleSecs, "sample", 0, "")
	fs.StringVar(&cfg.SampleOriginal, "sample-original", "", "")
	sampleStartArg := fs.String("sample-start", "", "")
	fs.StringVar(&cfg.Ffmpeg, "ffmpeg", "", "")
	fs.StringVar(&cfg.Ffprobe, "ffprobe", "", "")
	fs.StringVar(&cfg.DoviTool, "dovi-tool", "", "")
	fs.StringVar(&cfg.MP4Box, "mp4box", "", "")
	fs.StringVar(&cfg.HDR10Plus, "hdr10plus-tool", "", "")

	// Allow flags and positional arguments in any order.
	var pos []string
	args := os.Args[1:]
	profileFormat := ""
	if name, rest, found := takeProfileArg(args); found {
		if strings.TrimSpace(name) == "" {
			fmt.Fprintln(os.Stderr, "error: -profile needs the name of a profile saved in the window")
			return cfg, false
		}
		pa, format, err := profileArgs(defaultPrefsFile(), name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return cfg, false
		}
		args, profileFormat = append(pa, rest...), format // options given on the command line come later, so they win
	}
	sawFlag := false
	for len(args) > 0 {
		before := len(args)
		if err := fs.Parse(args); err != nil {
			return nil, false
		}
		rest := fs.Args()
		if len(rest) != before {
			sawFlag = true
		}
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	if *showVersion {
		fmt.Printf("Keep the Light %s\n", version)
		os.Exit(0)
	}
	if len(pos) == 0 || len(pos) > 2 {
		fs.Usage()
		cfg.Pause = len(os.Args) == 1 // double-clicked
		return cfg, false
	}
	cfg.Input = pos[0]
	if len(pos) == 2 {
		cfg.Output = pos[1]
	}
	if len(os.Args) == 2 && !sawFlag {
		cfg.Pause = true // drag-and-drop: keep the window open
	}
	cfg.Codec = strings.ToLower(cfg.Codec)
	cfg.DV = strings.ToLower(cfg.DV)
	if cfg.Codec != "x265" && cfg.Codec != "nvenc" && cfg.Codec != "qsv" {
		fmt.Fprintln(os.Stderr, "error: -codec must be x265, nvenc or qsv")
		return cfg, false
	}
	if cfg.DV != "auto" && cfg.DV != "drop" {
		fmt.Fprintln(os.Stderr, "error: -dv must be auto or drop")
		return cfg, false
	}
	if sc, ok := normScale(cfg.Scale); ok {
		cfg.Scale = sc
	} else {
		fmt.Fprintln(os.Stderr, "error: -scale must be 2160p, 1440p, 1080p, 720p, 576p or 480p")
		return cfg, false
	}
	if cfg.Crop && !cropAllowed(cfg.Scale) {
		fmt.Fprintln(os.Stderr, "error: -crop works only with -scale 576p or -scale 480p")
		return cfg, false
	}
	if cfg.Audio == "opus" {
		cfg.Audio = "libopus"
	}
	if cfg.Denoise = strings.ToLower(cfg.Denoise); cfg.Denoise == "off" {
		cfg.Denoise = ""
	}
	if cfg.Deinterlace = strings.ToLower(cfg.Deinterlace); !validDeinterlace(cfg.Deinterlace) {
		fmt.Fprintln(os.Stderr, "error: -deinterlace must be smooth, standard or off")
		return cfg, false
	}
	if !validDenoise(cfg.Denoise) {
		fmt.Fprintln(os.Stderr, "error: -denoise must be light, medium, strong or hq")
		return cfg, false
	}
	if cfg.SampleSecs < 0 || cfg.SampleSecs > 600 {
		fmt.Fprintln(os.Stderr, "error: -sample must be between 1 and 600 seconds")
		return cfg, false
	}
	if st, err := parseTimeArg(*sampleStartArg); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return cfg, false
	} else {
		cfg.SampleStart = st
	}
	var err error
	if cfg.AudioSel, err = parseAudioSel(*audioTracks); err == nil {
		cfg.SubSel, err = parseSubSel(*subTracks)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return cfg, false
	}
	switch d := strings.ToLower(*subDefault); d {
	case "":
	case "none":
		cfg.SubDefault = -1
	default:
		n, err := strconv.Atoi(d)
		if err != nil || n < 1 {
			fmt.Fprintln(os.Stderr, "error: -sub-default must be a track number or none")
			return cfg, false
		}
		cfg.SubDefault = n
	}
	cfg.AudioLangs, cfg.SubLangs = parseLangs(*audioLang), parseLangs(*subLang)
	if *extSubsJSON != "" {
		var es []ExtSub
		if err := json.Unmarshal([]byte(*extSubsJSON), &es); err != nil {
			fmt.Fprintln(os.Stderr, "ERROR: -ext-subs:", err)
			return nil, false
		}
		cfg.ExtSubs = append(cfg.ExtSubs, es...)
	}
	cfg.ExtSubs = append(cfg.ExtSubs, addSubs...)
	if cfg.Meta, err = parseMetaJSON(*metaJSON); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return cfg, false
	}
	if title != nil || *noChapters || *coverImg != "" || *noCover {
		if cfg.Meta == nil {
			cfg.Meta = &MetaEdit{}
		}
		if title != nil {
			if cfg.Meta.Tags == nil {
				cfg.Meta.Tags = map[string]string{}
			}
			cfg.Meta.Tags["title"] = *title
		}
		if *noChapters {
			cfg.Meta.Chapters = &ChapterEdit{Remove: true}
		}
		cfg.Meta.Cover, cfg.Meta.RemoveCover = *coverImg, *noCover
		if err := cfg.Meta.validate(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return cfg, false
		}
	}
	if cfg.MetaOnly {
		cfg.CopyVideo, cfg.Audio = true, "copy"
	}
	if cfg.ReplaceOriginal && !cfg.MetaOnly {
		fmt.Fprintln(os.Stderr, "error: -replace-original works only with -metadata-only")
		return cfg, false
	}
	if cfg.AudioChannels = strings.ToLower(cfg.AudioChannels); !validChannels(cfg.AudioChannels, false) {
		fmt.Fprintln(os.Stderr, "error: -audio-channels must be 5.1 or stereo")
		return cfg, false
	}
	switch cfg.SubMode = strings.ToLower(cfg.SubMode); cfg.SubMode {
	case "", "forced", "none":
	case "all":
		cfg.SubMode = ""
	default:
		fmt.Fprintln(os.Stderr, "error: -subs must be all, forced or none")
		return cfg, false
	}
	switch cfg.AudioOnePerLang = strings.ToLower(cfg.AudioOnePerLang); cfg.AudioOnePerLang {
	case "", "best", "compatible":
	default:
		fmt.Fprintln(os.Stderr, "error: -audio-one-per-language must be best or compatible")
		return cfg, false
	}
	switch {
	case *subKeepNames != "" && *subDropNames != "":
		fmt.Fprintln(os.Stderr, "error: use -sub-keep-names or -sub-drop-names, not both")
		return cfg, false
	case *subKeepNames != "":
		cfg.SubNameMode, cfg.SubNameWords = "keep", parseWords(*subKeepNames)
	case *subDropNames != "":
		cfg.SubNameMode, cfg.SubNameWords = "drop", parseWords(*subDropNames)
	}
	switch cfg.SubsToSRT = strings.ToLower(cfg.SubsToSRT); cfg.SubsToSRT {
	case "", "replace", "add":
	default:
		fmt.Fprintln(os.Stderr, "error: -subs-to-srt must be replace or add")
		return cfg, false
	}
	if *targetSize != "" {
		n, err := parseTargetSize(*targetSize)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return cfg, false
		}
		cfg.TargetBytes = n
	}
	if cfg.Retries < 0 || cfg.Retries > 5 {
		fmt.Fprintln(os.Stderr, "error: -size-retries must be between 0 and 5")
		return cfg, false
	}
	if cfg.ReplaceOriginal { // written next to the original first, then put in its place
		ext := strings.ToLower(filepath.Ext(cfg.Output))
		if cfg.Output == "" {
			if ext = strings.ToLower(filepath.Ext(cfg.Input)); ext != ".mkv" && ext != ".mp4" {
				ext = ".mkv"
			}
		}
		cfg.replaceFinal = replacedName(cfg.Input, ext)
		cfg.Output = partialName(cfg.replaceFinal)
	}
	if cfg.Output == "" {
		ext := filepath.Ext(cfg.Input)
		out := ".mkv"
		if profileFormat != "" {
			out = profileFormat
		}
		cfg.Output = strings.TrimSuffix(cfg.Input, ext) + cleanTag(*tag) + out
	}
	return cfg, true
}

func main() {
	// "-gui [file]" / "-server [file]": open the window (both programs).
	// Keep the Light.exe also opens it with no arguments or a single dragged-on
	// file. Anything else is command-line mode.
	args := os.Args[1:]
	switch {
	case len(args) >= 1 && args[0] == "-dialog-helper": // one Browse window, for the window (dialoghelper_windows.go)
		os.Exit(dialogHelperMain(args[1:]))
	case len(args) >= 1 && (args[0] == "-gui" || args[0] == "-server"):
		os.Exit(runGUI(args[1:], args[0] == "-server"))
	case !cliBuild && len(args) == 0:
		os.Exit(runGUI(nil, false))
	case !cliBuild && allExistingFiles(args):
		os.Exit(runGUI(args, false)) // one or more videos dropped on the exe
	}
	if !attachParentConsole() {
		messageBox(0, "Keep the Light.exe is the window version, so it has nowhere to show command-line output.\n\n"+
			"Use keepthelight_cli.exe for command-line use, or start Keep the Light.exe without arguments to open the window.", true)
		os.Exit(2)
	}
	if len(args) == 2 && args[0] == "-fix-interleave" {
		os.Exit(runFixInterleave(args[1]))
	}
	os.Exit(run())
}

// allExistingFiles reports whether every argument is an existing file (so the
// exe was given dropped files, not command-line options).
func allExistingFiles(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			return false
		}
		if st, err := os.Stat(a); err != nil || st.IsDir() {
			return false
		}
	}
	return len(args) > 0
}

func run() int {
	cfg, ok := parseArgs()
	code := 0
	if !ok {
		code = 2
		if cfg != nil && len(os.Args) > 1 && cfg.Input != "" {
			code = 2
		}
	} else {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := transcode(ctx, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "\nERROR:", err)
			code = 1
			var stuck *gpuStuckError
			if errors.As(err, &stuck) {
				code = exitGPUStuck // the window pauses the queue
			}
		}
		if cfg.Sound && ctx.Err() == nil { // not after Ctrl+C
			sp := newGUIServer().soundPrefs() // the same choices as the window
			if id := map[bool]string{true: sp.Done, false: sp.Fail}[code == 0]; id != "" {
				playSoundFn(id, true)
			}
		}
	}
	if cfg != nil && cfg.Pause && hasConsole() {
		fmt.Print("\nPress Enter to exit...")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return code
}

func need(name, override string) (string, error) {
	p, err := findTool(name, override)
	if err != nil && !strings.HasSuffix(err.Error(), "not found") {
		return "", err // found, but it cannot start: say why
	}
	if err != nil {
		return "", fmt.Errorf("%s not found. Put %s next to Keep the Light.exe (or in a \"tools\" folder), add it to PATH, or pass its path with a flag", name, name)
	}
	return p, nil
}

func transcode(ctx context.Context, cfg *Config) (retErr error) {
	if _, err := os.Stat(cfg.Input); err != nil {
		return fmt.Errorf("input file: %w", err)
	}
	if abs1, e1 := filepath.Abs(cfg.Input); e1 == nil {
		if abs2, e2 := filepath.Abs(cfg.Output); e2 == nil && strings.EqualFold(abs1, abs2) {
			return fmt.Errorf("output would overwrite the input file")
		}
	}
	ffmpeg, err := need("ffmpeg", cfg.Ffmpeg)
	if err != nil {
		return err
	}
	ffprobe, err := need("ffprobe", cfg.Ffprobe)
	if err != nil {
		return err
	}
	cfg.Ffmpeg, cfg.Ffprobe = ffmpeg, ffprobe
	// Two-pass encodes and the Dolby Vision base layer need every source frame exactly
	// once: a duplicated or dropped frame breaks pass 2 and misaligns the per-frame RPU.
	cfg.vsyncArgs = []string{"-fps_mode", "passthrough"}
	if !supportsFpsMode(ctx, ffmpeg) {
		cfg.vsyncArgs = []string{"-vsync", "passthrough"}
	}
	cfg.cuesFront = supportsCuesToFront(ctx, ffmpeg)
	// child processes may run in the temp folder (x265 two-pass), so paths must be absolute
	for _, f := range []*string{&cfg.Input, &cfg.Output, &cfg.Tmp, &cfg.replaceFinal} {
		if *f != "" {
			if a, err := filepath.Abs(*f); err == nil {
				*f = a
			}
		}
	}

	var origSize int64 // for "space saved"
	if st, err := os.Stat(cfg.Input); err == nil {
		origSize = st.Size()
	}
	defer func() { // a test's sample
		for _, f := range cfg.cleanup {
			removeTemp(f)
		}
	}()
	if cfg.WorkLocal != "" && cfg.SampleSecs == 0 { // before a long copy: can the picture be read at all?
		var no *unreadableVideo
		if _, err := probeFile(ctx, ffprobe, cfg.Input); errors.As(err, &no) {
			return err
		}
	}
	if cfg.SampleSecs > 0 {
		if err := prepareSample(ctx, cfg); err != nil {
			return err
		}
	}
	lw, err := startLocal(cfg)
	if err != nil {
		return err
	}
	if lw != nil {
		defer func() {
			switch {
			case retErr != nil && lw.dir != "" && cfg.encoded: // keep finished work
				lw.keep = true
				fmt.Fprintln(os.Stderr, "\nThe local working folder was KEPT, so finished work is not lost:\n  "+lw.dir)
			case retErr != nil && lw.dir != "":
				fmt.Fprintln(os.Stderr, "\nThe local working folder was deleted (nothing had been finished yet).")
			}
			lw.cleanup()
		}()
	}
	if !cfg.CopyVideo {
		if name := map[string]string{"x265": "libx265", "nvenc": "hevc_nvenc", "qsv": "hevc_qsv"}[cfg.Codec]; name != "" && !hasEncoder(ctx, ffmpeg, name) {
			return fmt.Errorf("this ffmpeg build does not include the %s encoder; use a full ffmpeg build or pick another encoder", name)
		}
	}
	p, err := probeFile(ctx, ffprobe, cfg.Input)
	if err != nil {
		return err
	}
	fmt.Println("Source:", p.Summary())
	if !cfg.CopyVideo {
		if label := p.fixFrameRate(ctx, ffprobe, cfg.Input); label > 0 {
			fmt.Printf("Frame rate: labelled %s fps, but the picture has %s frames a second, so that is what the encoder is told\n", rateText(label), rateText(outFPS(p, nil)))
		}
	}
	plan, err := makePlan(cfg, p)
	if err != nil {
		return err
	}
	if !cfg.CopyVideo && !cfg.DryRun { // old TV material: check the picture for interlacing
		d := detectInterlace(ctx, ffmpeg, cfg.Input, p.Height, p.FieldOrder, p.Duration)
		applyDeinterlace(cfg, plan, d)
		switch {
		case plan.Deint != "":
			fmt.Printf("Interlaced video found (%d of %d frames checked): %s\n", d.Combed, d.Frames, deintText(plan, outFPS(p, plan)))
			if cfg.Bitrate != "" { // the frame rate may have doubled: judge the bitrate again
				plan.Quality = qualityGuide(cfg, p, plan)
			}
		case d.Interlaced:
			fmt.Printf("Interlaced video found (%d of %d frames checked, %s); not deinterlaced\n", d.Combed, d.Frames, d.orderName())
		case d.Checked:
			fmt.Println(progressiveText(d))
		case worthChecking(p.Height, p.FieldOrder):
			fmt.Println("Interlace check: could not tell, so the picture is not deinterlaced (choose a 30-second test to look at it)")
		}
	}
	if cfg.Crop && !cfg.CopyVideo && !cfg.DryRun { // 576p / 480p: cut black bars (looked for in the whole film, even for a test)
		in, dur := cfg.Input, p.Duration
		if cfg.fullInput != "" {
			in = cfg.fullInput
			if fp, err := probeFile(ctx, ffprobe, in); err == nil {
				dur = fp.Duration
			}
		}
		applyCrop(cfg, p, plan, detectCrop(ctx, ffmpeg, in, p.Width, p.Height, dur))
		if plan.CropW > 0 {
			fmt.Println("Black bars:", cropText(p, plan))
		} else {
			fmt.Println("Black bars: none to crop")
		}
		if plan.Quality != nil { // the picture is smaller: judge the quality again
			plan.Quality = qualityGuide(cfg, p, plan)
		}
	}
	if err := chooseTracks(ctx, ffprobe, cfg, plan); err != nil {
		return err
	}
	if cfg.TargetBytes > 0 {
		if note := scaleTarget(cfg); note != "" { // a double episode gets twice the size
			fmt.Println(note)
		}
		var srcBytes int64
		if st, err := os.Stat(cfg.Input); err == nil {
			srcBytes = st.Size()
		}
		sp, err := planSize(ctx, cfg, p, plan, srcBytes)
		if err != nil {
			return err
		}
		plan.Size = sp
		plan.Warnings = append(plan.Warnings, sp.Warnings...)
	}
	mode := describeMode(cfg, plan)
	fmt.Println("Mode:  ", mode)
	if plan.Size != nil {
		fmt.Println(plan.Size.Describe())
	}
	if plan.Quality != nil && plan.Size == nil {
		fmt.Println("Quality guide:", plan.Quality.Text, "(rough rule of thumb)")
	}
	for _, n := range plan.Notes {
		fmt.Println("Note:", n)
	}
	for _, w := range plan.Warnings {
		fmt.Println("WARNING:", w)
	}

	if cfg.LowPriority {
		if err := setOwnLowPriority(); err != nil {
			fmt.Println("WARNING: could not lower the priority:", err)
		}
	}
	r := &runner{ctx: ctx, dry: cfg.DryRun, verbose: cfg.Verbose}
	if (cfg.Codec == "nvenc" || cfg.Codec == "qsv") && !cfg.CopyVideo && !cfg.DryRun {
		if err := checkEncoder(ctx, ffmpeg, cfg.Codec); err != nil {
			return err
		}
		if cfg.Animation {
			args, msg := animationOptions(ctx, ffmpeg, cfg.Codec)
			cfg.animHW = args
			fmt.Println(msg)
		}
		g, msg := chooseGPUPath(ctx, cfg, p, plan)
		cfg.gpu = g
		if msg != "" {
			fmt.Println(msg)
		}
	}
	if cfg.Animation && !cfg.CopyVideo && (cfg.Codec == "nvenc" || cfg.Codec == "qsv") && cfg.DryRun {
		cfg.animHW = animHWOptions[cfg.Codec][0] // not checked in a dry run: the fullest set is shown
	} else if cfg.Animation && !cfg.CopyVideo && cfg.Codec != "nvenc" && cfg.Codec != "qsv" {
		_, msg := animationOptions(ctx, ffmpeg, cfg.Codec)
		fmt.Println(msg)
	}
	if p.DV != nil && !plan.UseDV && !cfg.CopyVideo && !cfg.DryRun && hasBSF(ctx, ffmpeg, "dovi_rpu") {
		cfg.stripDV = true
	}
	if plan.Reshape && !cfg.CopyVideo {
		cfg.vulkan = true
		if !cfg.DryRun {
			if err := setupP5(ctx, ffmpeg, cfg, p.Duration); err != nil {
				return err
			}
		}
	}
	if cfg.HWDecode && !cfg.CopyVideo && cfg.gpu == nil && !plan.Reshape {
		switch {
		case oldMPEG4(p.Codec):
			fmt.Println(oldMPEG4Note)
		case cfg.DryRun:
			cfg.hwaccel = hwaccelArgs()
		default:
			args, msg := checkHWDecode(ctx, ffmpeg, cfg.Input)
			cfg.hwaccel = args
			fmt.Println(msg)
		}
	}
	if cfg.Denoise == "hq" && !cfg.CopyVideo && !cfg.DryRun {
		c, msg := chooseHQDenoise(ctx, ffmpeg, cfg.Input, cfg.hwaccel)
		if plan.Reshape {
			c, msg = chooseHQDenoiseP5(ctx, ffmpeg, cfg)
		}
		cfg.hqDenoise = &c
		fmt.Println(msg)
	} else if cfg.Denoise != "" && !cfg.CopyVideo {
		fmt.Println("Noise reduction:", denoiseNames[cfg.Denoise])
	}
	if !cfg.DryRun && !cfg.AllowSleep {
		defer preventSleep()() // a long encode must not be stopped by the PC going to sleep
	}
	markOK := func() {}

	// Temp dir (only really created when we need it).
	tmpBase := cfg.Tmp
	if tmpBase == "" {
		tmpBase = filepath.Dir(cfg.Output)
	}
	if !cfg.DryRun {
		cleanLeftovers(tmpBase) // what earlier jobs could not delete
	}
	aiming := (cfg.QualityTarget > 0 || cfg.QualityAdvice) && !cfg.CopyVideo
	needTmp := aiming || plan.UseDV || plan.Reshape || plan.UseHDR10Plus || plan.Size != nil || metaNeedsFiles(cfg, plan) || plan.needsOCR() || plan.hasExtSubs() || plan.convertsASS()
	tmp := filepath.Join(tmpBase, ".keepthelight-tmp")
	if needTmp && !cfg.DryRun {
		d, err := os.MkdirTemp(tmpBase, ".keepthelight-")
		if err != nil {
			return fmt.Errorf("cannot create temp folder: %w", err)
		}
		tmp = d
		succeeded := false
		defer func() {
			switch {
			case !succeeded && cfg.encoded:
				fmt.Fprintln(os.Stderr, "\nIntermediate files were KEPT so finished work is not lost:\n  "+tmp)
			case !succeeded && cfg.Keep:
				fmt.Fprintln(os.Stderr, "\nIntermediate files were kept (-keep):\n  "+tmp)
			case !succeeded:
				removeTemp(tmp) // nothing was finished: nothing worth keeping
			case !cfg.Keep:
				removeTemp(tmp)
			}
		}()
		markOK = func() { succeeded = true }
	}

	if aiming && cfg.DryRun {
		r.show("(the quality setting is found by trying three short stretches of the film)")
	} else if aiming {
		if cfg.QualityAdvice {
			if err := adviseQuality(ctx, cfg, p, plan, tmp); err != nil {
				return err
			}
			markOK()
			return nil // advice only: nothing is converted
		}
		best, err := aimQuality(ctx, cfg, p, plan, tmp)
		if err != nil {
			return err
		}
		cfg.CRF = best.Q
	}
	if err := prepareExtSubs(cfg, plan, tmp); err != nil {
		return err
	}
	if err := prepareASS(r, cfg, plan, tmp); err != nil {
		return err
	}
	if err := prepareOCR(r, cfg, plan, tmp); err != nil {
		return err
	}
	if plan.Reshape && !cfg.DryRun { // profile 5: the HDR10 information is inside its Dolby Vision data
		dovi, _ := findTool("dovi_tool", cfg.DoviTool)
		p5Static(r, cfg, dovi, tmp)
	}
	r.stall = &stallGuard{fps: outFPS(p, plan), duration: p.Duration, limit: stallLimit(cfg)}
	encode := func() error {
		if plan.UseDV {
			return runDV(r, cfg, p, plan, tmp)
		}
		return runSimple(r, cfg, p, plan, tmp)
	}
	err = encode()
	var notGPU notGPUError
	var stalled *stallError
	if errors.As(err, &stalled) && ctx.Err() == nil && !plan.Reshape && (cfg.gpu != nil || cfg.hwaccel != nil) {
		// the graphics card was decoding: once more with the processor doing that
		fmt.Printf("\nWARNING: %v. %s (the processor decodes).\n", err, stallRetryWords)
		cfg.gpu, cfg.hwaccel = nil, nil
		_ = os.Remove(cfg.Output)
		err = encode()
	}
	if err != nil && cfg.gpu != nil && ctx.Err() == nil && !cfg.DryRun && !errors.As(err, &notGPU) {
		// The full-GPU path passed its quick check but failed on the real file:
		// try again at once the normal way (frames through the CPU), instead of failing.
		fmt.Printf("\nThe full-GPU path failed on this file (%v).\nTrying again the normal way: frames go through the CPU, the graphics card still encodes.\n", err)
		cfg.gpu = nil
		_ = os.Remove(cfg.Output)
		if cfg.HWDecode && !cfg.CopyVideo {
			args, msg := checkHWDecode(ctx, ffmpeg, cfg.Input)
			cfg.hwaccel = args
			fmt.Println(msg)
		}
		err = encode()
	}
	if err != nil && plan.Reshape && cfg.hwaccel != nil && ctx.Err() == nil && !cfg.DryRun && !errors.As(err, &notGPU) {
		// the faster profile 5 way passed its check but failed on the real file: the processor decodes, as before
		fmt.Printf("\nDecoding this profile 5 file on the graphics card failed (%v).\nTrying again with the processor decoding (slower, the way that always works).\n", err)
		cfg.hwaccel, cfg.p5OnGPU = nil, false
		if cfg.hqDenoise != nil && cfg.hqDenoise.Global == nil && cfg.Denoise == "hq" {
			c, msg := chooseHQDenoiseP5(ctx, ffmpeg, cfg)
			cfg.hqDenoise = &c
			fmt.Println(msg)
		}
		_ = os.Remove(cfg.Output)
		err = encode()
	}
	if err != nil {
		return err
	}
	cfg.encoded = true
	markOK()
	if cfg.DryRun {
		return nil
	}
	work := tmp
	if work == "" {
		work = os.TempDir()
	}
	fixInterleaveNew(ctx, cfg.Ffmpeg, cfg.Ffprobe, cfg.Output, work)
	verify(ctx, cfg, plan)
	checkSync(ctx, cfg, plan)          // the sound still lines up with the picture (avsync.go)
	checkConvertedSubs(ctx, cfg, plan) // converted subtitles still have their lines (asstext.go)
	reportTarget(cfg)
	// The thorough check and the Plex check read the new file through. Working
	// locally, they read the file here, before it is copied back (the copy is
	// then proved by its fingerprint), not the copy on the network drive.
	checked := false
	checks := func(where string) error {
		checked = true
		if cfg.DeepCheck && cfg.sample == "" { // optional: the whole new file is read through once
			fmt.Println("\nThorough check" + where + ": reading the whole new file through (this takes a few minutes for a film)")
			res := deepCheck(ctx, cfg, plan, p, cfg.Output, work)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if len(res.Problems) > 0 {
				fmt.Println("WARNING: " + res.line() + ". The new file is kept: play it before relying on it.")
			} else {
				fmt.Println(res.line())
			}
		}
		if cfg.sample == "" { // the same Plex check as the library scan, on the new file
			fmt.Println()
			for _, l := range plexCheckFile(ctx, cfg.Ffprobe, cfg.Ffmpeg, cfg.Output, plan.Deint != "") {
				fmt.Println(l)
			}
		}
		return nil
	}
	if lw != nil && lw.finalOut != "" && cfg.sample == "" {
		if err := checks(" (on this PC, before copying back)"); err != nil {
			return err
		}
	}
	if lw != nil {
		if err := lw.finish(cfg); err != nil {
			return err
		}
	}
	if cfg.replaceFinal != "" {
		lines, err := replaceOriginal(ctx, ffprobe, cfg.Input, cfg.Output, cfg.replaceFinal)
		if err != nil {
			return err
		}
		for _, l := range lines {
			fmt.Println(l)
		}
		cfg.Output = cfg.replaceFinal
	}
	if cfg.sample != "" { // a test: measure it against the same stretch of the original
		fmt.Println("\nMeasuring the test's quality")
		w, h := plan.outSize(p)
		pre := plan.deintFilter() // the original gets the same deinterlacing and cropping, so like is compared with like
		if plan.Reshape {         // and a profile 5 original the same colour conversion
			pre = strings.Trim(reshapeFilter+","+pre, ",")
		}
		if c := plan.cropFilter(); c != "" {
			pre = strings.Trim(pre+","+c, ",")
		}
		if line, err := scoreTest(ctx, cfg.Ffmpeg, cfg.Output, cfg.sample, w, h, cfg.Denoise, pre); err == nil {
			fmt.Println(line)
		} else {
			fmt.Println("WARNING: could not measure the test's quality:", err)
		}
	}
	keepOriginalClip(cfg)
	if !checked {
		if err := checks(""); err != nil {
			return err
		}
	}
	if cfg.sample == "" && origSize > 0 {
		if st, err := os.Stat(cfg.Output); err == nil {
			fmt.Println("Size:", savedText(origSize, st.Size()))
		}
	}
	fmt.Println("\nDone:", cfg.Output)
	return nil
}

func runSimple(r *runner, cfg *Config, p *Probe, plan *Plan, tmp string) error {
	hdr10plusJSON := ""
	if plan.UseHDR10Plus {
		tool, err := findTool("hdr10plus_tool", cfg.HDR10Plus)
		if err != nil {
			fmt.Println("WARNING: source has HDR10+ dynamic metadata but hdr10plus_tool was not found; output will be plain HDR10")
			plan.UseHDR10Plus = false
		} else {
			hdr10plusJSON = filepath.Join(tmp, "hdr10plus.json")
			fmt.Println("\n[1/2] Extracting HDR10+ metadata")
			if err := r.pipe(cfg.Ffmpeg, []string{"-v", "error", "-i", cfg.Input, "-map", "0:v:0", "-c:v", "copy", "-bsf:v", "hevc_mp4toannexb", "-f", "hevc", "-"},
				tool, []string{"extract", "-i", "-", "-o", hdr10plusJSON}); err != nil {
				return err
			}
		}
	}
	_, warns := buildVideoArgs(cfg, p, plan, hdr10plusJSON)
	for _, w := range warns {
		fmt.Println("WARNING:", w)
	}
	mp4 := isMP4(cfg.Output)
	meta, err := prepareMeta(r, cfg, plan, 0, 1, mp4, tmp)
	if err != nil {
		return err
	}
	// mk builds the ffmpeg command for one pass (0 = ordinary single pass).
	mk := func(pass int, out string) []string {
		cfg.Pass = pass
		vargs, _ := buildVideoArgs(cfg, p, plan, hdr10plusJSON)
		args := append([]string{"-hide_banner", "-y"}, cfg.inputPrefix()...)
		args = append(args, "-i", cfg.Input)
		if pass != 1 {
			args = append(args, meta.Inputs...)
			args = append(args, ocrInputs(plan.Subs, 1+countInputs(meta.Inputs))...)
		}
		args = append(args, "-map", "0:v:0")
		if pass > 0 {
			args = append(args, cfg.vsyncArgs...)
		}
		if pass == 1 { // analysis pass: video only, nothing written
			args = append(args, "-an", "-sn", "-dn")
			args = append(args, vargs...)
			return append(args, "-f", "null", "-")
		}
		args = append(args, audioArgs(plan.Audio, 0)...)
		args = append(args, subtitleArgs(plan.Subs, 0)...)
		args = append(args, meta.Args...)
		args = append(args, vargs...)
		if mp4 {
			tag := "hvc1"
			if cfg.CopyVideo && p.DV != nil { // the copied video keeps Dolby Vision: its MP4 box is written only with -strict unofficial
				tag = "dvh1"
				args = append(args, "-strict", "unofficial")
			}
			args = append(args, "-tag:v", tag, "-movflags", "+faststart+use_metadata_tags") // keeps the "already converted" tag
		} else {
			args = append(args, mkvIndexArgs(cfg, p.Duration)...)
		}
		return append(args, out)
	}

	tp := plan.Size
	switch {
	case tp == nil:
		fmt.Println("\nEncoding")
		return r.run(cfg.Ffmpeg, mk(0, cfg.Output)...)

	case cfg.Codec == "x265":
		r.dir = tmp // x265 keeps its first-pass statistics in the working directory
		defer func() { r.dir = "" }()
		fmt.Println("\nEncoding (pass 1 of 2)")
		if err := r.run(cfg.Ffmpeg, mk(1, "")...); err != nil {
			return err
		}
		fmt.Println("\nEncoding (pass 2 of 2)")
		return r.run(cfg.Ffmpeg, mk(2, cfg.Output)...)

	default: // hardware encoder: measure, and retry with a corrected bitrate if needed
		ext := filepath.Ext(cfg.Output)
		best, all, err := runAttempts(tp, cfg.Retries, func(n, kbps int) (int64, string, error) {
			cfg.Bitrate = fmt.Sprintf("%dk", kbps)
			out := filepath.Join(tmp, fmt.Sprintf("attempt%d%s", n+1, ext))
			fmt.Printf("\nEncoding (attempt %d of up to %d)\n", n+1, cfg.Retries+1)
			if err := r.run(cfg.Ffmpeg, mk(0, out)...); err != nil {
				return 0, "", err
			}
			sz, err := fileSizeFor(r, out, tp.Target)
			return sz, out, err
		}, logf)
		if err != nil {
			return err
		}
		return finishAttempts(r, best, all, cfg.Output)
	}
}

func runDV(r *runner, cfg *Config, p *Probe, plan *Plan, tmp string) error {
	dovi, err := need("dovi_tool", cfg.DoviTool)
	if err != nil {
		return err
	}
	mp4box, err := need("MP4Box", cfg.MP4Box)
	if err != nil {
		return err
	}
	fmt.Println("Using", dovi, "and", mp4box)
	rpu := filepath.Join(tmp, "rpu.bin")
	base := filepath.Join(tmp, "video.hevc")
	injected := filepath.Join(tmp, "video_dv.hevc")
	dvmp4 := filepath.Join(tmp, "video_dv.mp4")

	fmt.Println("\n[1/5] Extracting Dolby Vision RPU")
	if err := extractRPU(r, cfg, dovi, plan.RPUMode, rpu, tmp); err != nil {
		return err
	}

	if plan.ScaleW > 0 {
		scaled, err := scaleRPU(r, dovi, rpu, tmp, plan)
		if err != nil {
			return err
		}
		rpu = scaled
	}

	_, warns := buildVideoArgs(cfg, p, plan, "")
	for _, w := range warns {
		fmt.Println("WARNING:", w)
	}
	// mk builds the ffmpeg command that writes the video-only base layer.
	mk := func(pass int, out string) []string {
		cfg.Pass = pass
		vargs, _ := buildVideoArgs(cfg, p, plan, "")
		args := append([]string{"-hide_banner", "-y"}, cfg.inputPrefix()...)
		args = append(args, "-i", cfg.Input, "-map", "0:v:0", "-an", "-sn", "-dn")
		args = append(args, cfg.vsyncArgs...)
		args = append(args, vargs...)
		if pass == 1 {
			return append(args, "-f", "null", "-")
		}
		return append(args, "-f", "hevc", out)
	}
	inject := func(from, to string) error {
		cfg.encoded = true // the base layer is done: worth keeping if a later step fails
		fmt.Println("\n[3/5] Injecting RPU into the new stream")
		return r.run(dovi, "inject-rpu", "-i", from, "--rpu-in", rpu, "-o", to)
	}

	tp := plan.Size
	switch {
	case tp == nil:
		fmt.Println("\n[2/5] Encoding HDR base layer")
		if err := r.run(cfg.Ffmpeg, mk(0, base)...); err != nil {
			return err
		}
		if err := inject(base, injected); err != nil {
			return err
		}

	case cfg.Codec == "x265":
		r.dir = tmp
		fmt.Println("\n[2/5] Encoding HDR base layer (pass 1 of 2)")
		err := r.run(cfg.Ffmpeg, mk(1, "")...)
		if err == nil {
			fmt.Println("\n[2/5] Encoding HDR base layer (pass 2 of 2)")
			err = r.run(cfg.Ffmpeg, mk(2, base)...)
		}
		r.dir = ""
		if err != nil {
			return err
		}
		if err := inject(base, injected); err != nil {
			return err
		}

	default: // hardware encoder: each attempt = encode + inject; the injected size is what we measure
		best, all, err := runAttempts(tp, cfg.Retries, func(n, kbps int) (int64, string, error) {
			cfg.Bitrate = fmt.Sprintf("%dk", kbps)
			b := filepath.Join(tmp, fmt.Sprintf("base%d.hevc", n+1))
			inj := filepath.Join(tmp, fmt.Sprintf("video_dv%d.hevc", n+1))
			fmt.Printf("\n[2/5] Encoding HDR base layer (attempt %d of up to %d)\n", n+1, cfg.Retries+1)
			if err := r.run(cfg.Ffmpeg, mk(0, b)...); err != nil {
				return 0, "", err
			}
			if err := inject(b, inj); err != nil {
				return 0, "", err
			}
			if !r.dry {
				removeTemp(b)
			}
			sz, err := fileSizeFor(r, inj, tp.Target-tp.NonVideo())
			return sz + tp.NonVideo(), inj, err
		}, logf)
		if err != nil {
			return err
		}
		if err := finishAttempts(r, best, all, injected); err != nil {
			return err
		}
	}

	fmt.Println("\n[4/5] Packaging Dolby Vision video track")
	fps := p.AvgFPS
	if fps == "" || fps == "0/0" {
		fps = p.RFPS
	}
	src := injected + ":" + mp4boxDVOption(r.ctx, mp4box) + "=" + plan.DVProfile + ":hdr=none"
	if fps != "" && fps != "0/0" {
		src += ":fps=" + fps
	}
	if err := r.run(mp4box, "-add", src, "-new", dvmp4); err != nil {
		return err
	}

	fmt.Println("\n[5/5] Muxing with original audio/subtitles/chapters")
	mp4 := isMP4(cfg.Output)
	meta, err := prepareMeta(r, cfg, plan, 1, 2, mp4, tmp)
	if err != nil {
		return err
	}
	margs := []string{"-hide_banner", "-y", "-i", dvmp4, "-i", cfg.Input}
	margs = append(margs, meta.Inputs...)
	margs = append(margs, ocrInputs(plan.Subs, 2+countInputs(meta.Inputs))...)
	margs = append(margs, "-map", "0:v:0")
	margs = append(margs, audioArgs(plan.Audio, 1)...)
	margs = append(margs, subtitleArgs(plan.Subs, 1)...)
	margs = append(margs, meta.Args...)
	margs = append(margs, "-c:v", "copy", "-max_interleave_delta", "0") // picture and sound stored together (see interleave.go)
	if mp4 {
		margs = append(margs, "-tag:v", "dvh1", "-movflags", "+faststart+use_metadata_tags", "-strict", "unofficial") // FFmpeg writes MP4's Dolby Vision box only so
	} else {
		margs = append(margs, mkvIndexArgs(cfg, p.Duration)...)
	}
	margs = append(margs, cfg.Output)
	return r.run(cfg.Ffmpeg, margs...)
}

// verify re-probes the output and reports whether the HDR signalling survived.
func verify(ctx context.Context, cfg *Config, plan *Plan) {
	if cfg.CopyVideo {
		verifyCopied(ctx, cfg, plan)
		return
	}
	o, err := probeFile(ctx, cfg.Ffprobe, cfg.Output)
	if err != nil {
		fmt.Println("WARNING: could not verify output:", err)
		return
	}
	fmt.Println("\nOutput:", o.Summary())
	switch plan.Kind {
	case "hdr10":
		if o.Transfer != "smpte2084" {
			fmt.Println("WARNING: output is not tagged PQ (smpte2084) - HDR may not be recognised")
		}
		if o.Mastering == nil {
			fmt.Println("NOTE: no mastering-display metadata detected in the output")
		}
	case "hlg":
		if o.Transfer != "arib-std-b67" {
			fmt.Println("WARNING: output is not tagged HLG (arib-std-b67)")
		}
	}
	if !plan.UseDV && plan.probe != nil && plan.probe.DV != nil && (o.DV != nil || o.DVLabelOnly != nil) {
		fmt.Println("WARNING: the new file still carries the original's Dolby Vision label, without Dolby Vision data (this FFmpeg copies it). " +
			"Some players may then show the picture wrongly; FFmpeg 7.1 or newer leaves it out")
	}
	if plan.UseDV && o.DV == nil {
		fmt.Println("WARNING: ffprobe did not report a Dolby Vision configuration in the output. " +
			"Check with MediaInfo; if it is missing, Dolby Vision players may play only the HDR10 picture.")
	}
}

// verifyCopied checks a file whose video was copied (Copy video untouched,
// Metadata only): every kind of HDR information the original had must still be
// there, since nothing was meant to change.
func verifyCopied(ctx context.Context, cfg *Config, plan *Plan) {
	src := plan.probe
	if src == nil {
		return
	}
	o, err := probeFile(ctx, cfg.Ffprobe, cfg.Output)
	if err != nil {
		fmt.Println("WARNING: could not check the new file:", err)
		return
	}
	lost := hdrLost(src, o)
	if len(lost) > 0 {
		fmt.Println("\nWARNING: the video was copied, but the new file has lost " + strings.Join(lost, ", ") +
			". Players may show the picture without it.")
		return
	}
	fmt.Println("\nHDR kept: " + hdrKinds(o))
}

// hdrKinds names the kinds of HDR information a file has ("HDR10 (mastering display, MaxCLL) + HDR10+ + Dolby Vision 8.1").
func hdrKinds(p *Probe) string {
	var parts []string
	if p.DV != nil && p.DV.Profile == 5 { // Dolby's own colours: no HDR10 or SDR picture underneath
		return fmt.Sprintf("Dolby Vision %d.%d", p.DV.Profile, p.DV.Compat)
	}
	switch p.Kind() {
	case "hdr10":
		h := "HDR10"
		var extra []string
		if p.Mastering != nil {
			extra = append(extra, "mastering display")
		}
		if p.CLL != nil {
			extra = append(extra, "MaxCLL")
		}
		if len(extra) > 0 {
			h += " (" + strings.Join(extra, ", ") + ")"
		}
		parts = append(parts, h)
	case "hlg":
		parts = append(parts, "HLG")
	default:
		parts = append(parts, "SDR (no HDR)")
	}
	if p.HDR10Plus {
		parts = append(parts, "HDR10+")
	}
	if p.DV != nil {
		parts = append(parts, fmt.Sprintf("Dolby Vision %d.%d", p.DV.Profile, p.DV.Compat))
	}
	return strings.Join(parts, " + ")
}

// hdrLost lists what the original had and the copy does not.
func hdrLost(src, o *Probe) []string {
	var lost []string
	if src.Kind() != o.Kind() {
		lost = append(lost, fmt.Sprintf("its %s colour tags (it is now marked %s)", strings.ToUpper(src.Kind()), strings.ToUpper(o.Kind())))
	}
	if src.Mastering != nil && o.Mastering == nil {
		lost = append(lost, "the HDR10 mastering-display information")
	}
	if src.CLL != nil && o.CLL == nil {
		lost = append(lost, "MaxCLL/MaxFALL")
	}
	if src.HDR10Plus && !o.HDR10Plus {
		lost = append(lost, "HDR10+")
	}
	if src.DV != nil && o.DV == nil {
		lost = append(lost, fmt.Sprintf("the Dolby Vision %d.%d label", src.DV.Profile, src.DV.Compat))
	}
	return lost
}

func describeMode(cfg *Config, plan *Plan) string {
	m := describeHDR(cfg, plan)
	if plan.Deint != "" {
		m += ", " + deintText(plan, 0)
	}
	if plan.CropW > 0 {
		m += fmt.Sprintf(", black bars cropped to %dx%d", plan.CropW, plan.CropH)
	}
	if plan.ScaleW > 0 {
		m += fmt.Sprintf(", resized %dx%d -> %dx%d", plan.SrcW, plan.SrcH, plan.ScaleW, plan.ScaleH)
	}
	return m
}

func describeHDR(cfg *Config, plan *Plan) string {
	switch {
	case cfg.MetaOnly:
		return "metadata only (every kept stream copied unchanged)"
	case cfg.CopyVideo:
		return "video stream copy"
	case plan.UseDV && plan.Reshape:
		return "Dolby Vision profile 5 -> HDR10 + Dolby Vision 8.1 (colours converted -> encode -> RPU to 8.1, inject -> mux)"
	case plan.UseDV:
		return fmt.Sprintf("Dolby Vision %s (RPU extract -> encode -> inject -> mux)", plan.DVProfile)
	case plan.Reshape:
		return "Dolby Vision profile 5 -> HDR10 (colours converted, Dolby Vision dropped)"
	case plan.UseHDR10Plus:
		return "HDR10+ (dynamic metadata preserved)"
	}
	return plan.Kind
}

func hasEncoder(ctx context.Context, ffmpeg, name string) bool {
	out, err := toolCommand(ctx, ffmpeg, "-hide_banner", "-encoders").Output()
	if err != nil {
		return true // cannot tell; let the real run report any problem
	}
	return strings.Contains(string(out), " "+name+" ")
}

// cleanTag removes characters a Windows file name cannot contain.
func cleanTag(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || r < 32 {
			return -1
		}
		return r
	}, s)
}

// supportsCuesToFront reports whether this ffmpeg can write an MKV's index
// (cues) at the start of the file (FFmpeg 5.1 and newer).
func supportsCuesToFront(ctx context.Context, ffmpeg string) bool {
	out, err := toolCommand(ctx, ffmpeg, "-hide_banner", "-h", "muxer=matroska").Output()
	return err == nil && strings.Contains(string(out), "cues_to_front")
}

// mkvIndexArgs puts the seek index at the front of an MKV, like MP4's
// "faststart", so a player or a Plex server can seek and resume without first
// reading the end of the file. Space for it is reserved up front (generously:
// about 64 bytes per second of video, a few hundred KB for a film); if that is
// ever not enough, ffmpeg moves the data to make room instead, so the index is
// never lost.
func mkvIndexArgs(cfg *Config, duration float64) []string {
	if !cfg.cuesFront {
		return nil
	}
	reserve := max(64<<10, int(duration*64))
	return []string{"-reserve_index_space", strconv.Itoa(reserve), "-cues_to_front", "1"}
}

// supportsFpsMode reports whether this ffmpeg knows -fps_mode (FFmpeg 5.1 and newer).
func supportsFpsMode(ctx context.Context, ffmpeg string) bool {
	out, err := toolCommand(ctx, ffmpeg, "-hide_banner", "-h", "full").Output()
	if err != nil {
		return true
	}
	return strings.Contains(string(out), "-fps_mode")
}

var mp4boxDV sync.Map // MP4Box path → its name for the Dolby Vision profile option

// mp4boxDVOption is how this MP4Box names the Dolby Vision profile of an
// imported track: "dvp" (GPAC 2 and newer, which call "dv-profile" deprecated)
// or "dv-profile" (older builds).
func mp4boxDVOption(ctx context.Context, mp4box string) string {
	if v, ok := mp4boxDV.Load(mp4box); ok {
		return v.(string)
	}
	name := "dv-profile"
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	out, _ := toolCommand(tctx, mp4box, "-h", "dvp").CombinedOutput()
	cancel()
	if mp4boxKnowsDVP(string(out)) {
		name = "dvp"
	}
	mp4boxDV.Store(mp4box, name)
	return name
}

// mp4boxKnowsDVP reads "MP4Box -h dvp": GPAC 2+ describes the option there.
func mp4boxKnowsDVP(help string) bool {
	h := strings.ToLower(help)
	return strings.Contains(h, "dvp") && strings.Contains(h, "dolby vision") && !strings.Contains(h, "unknown")
}
