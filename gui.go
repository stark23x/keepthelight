package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var indexHTML []byte

//go:embed about.html
var aboutHTML []byte

//go:embed THIRD_PARTY_NOTICES.txt
var noticesText string

//go:embed res/about-icon.png
var aboutIcon []byte

func itoa(i int) string { return strconv.Itoa(i) }

type job struct {
	cmd      *exec.Cmd
	lines    []string
	base     int    // absolute index of lines[0]
	progress string // latest ffmpeg progress line
	prog     *progressTracker
	stage    string
	running  bool
	canceled bool
	paused   bool      // frozen by Pause until Resume
	pausedAt time.Time // when it was paused
	exitCode int
	output   string        // the finished file's name
	partial  string        // where it is written until it is complete
	id       int           // tells the page when the current job changes
	done     chan struct{} // closed when the job has ended
}

type guiServer struct {
	sched    schedule            // the queue's start / pause times
	watch    watchState          // the watch folder
	oneOff   map[string]tmdbPick // TMDB: a match chosen for one file with no title in its name (used once)
	token    string
	addr     string
	initial  []string // files given on the command line / dropped on the exe
	mu       sync.Mutex
	lastPing time.Time
	job      *job
	notify   func(msg string)      // shows a message from the page (window mode)
	ask      func(msg string) bool // asks a yes/no question (window mode)
	titleBar func(dark bool)       // the window's title bar, light or dark (window mode; Appearance)
	now      func() time.Time      // clock for the time estimate (nil = time.Now)

	q             batch // the queue; guarded by mu
	closing       bool  // the window is closing
	lowPrio       bool  // run transcodes at low priority (a remembered setting)
	hwDec         bool  // decode on the GPU (a remembered setting, used from the next file on)
	deepCheck     bool  // read every new file through once (a remembered setting, off to begin with)
	keepAwake     bool  // keep the PC awake while the queue runs (a remembered setting, on to begin with)
	keepScreen    bool  // and the screen on (on to begin with on PCs with Modern Standby)
	modernStandby bool  // this PC freezes programs when its screen turns off
	awakeState
	workLocal  bool     // copy network files to this PC to convert them (a remembered setting)
	savedTotal int64    // space saved by Keep the Light so far, on this PC (bytes)
	inbox      []string // files sent by a later start of Keep the Light, for the page
	opened     int      // how many times that happened (tests)
	raise      func()   // brings the window to the front (window mode)
	jobSeq     int
	scan       scanState // the library scan (its own lock)
	ren        renState  // the Plex names tab (its own lock; taken after mu, never before)
	tidy       tidyState // tidying up originals (its own lock)

	prefsMu   sync.Mutex
	prefsPath string // settings file (empty = the normal place); set by tests

	agentsMu sync.Mutex
	agentsC  map[string]tvAgent // the shows looked up on TVDB (tvdb.go); read from the settings once

	ordersMu sync.Mutex
	ordersC  *orderPrefs // the episode orders chosen (orders.go); read from the settings once
}

// request mirrors the settings form in the page.
type settings struct {
	Input, Output              string
	Mode                       string // encode | copy
	Codec                      string
	Quality                    string  // crf | bitrate | size | vmaf
	QualityTarget              float64 // the VMAF to aim for (when Quality is "vmaf")
	Advice                     bool    // only find the right setting (quality advice): nothing is converted
	CRF                        int
	Bitrate, Preset            string
	Audio, AudioBitrate, DV    string
	MasterDisplay, MaxCLL, Tmp string
	TargetSize                 string     // e.g. 8G, 4500M (when Quality is "size")
	Scale                      string     // "" (keep) or 2160p / 1440p / 1080p / 720p / 576p / 480p
	AudioTracks, SubTracks     []trackSel // chosen for this file; null = by the rules
	AudioDefault, SubDefault   int
	AudioLang, SubLang         string // rules: languages to keep, e.g. "eng, jpn" (empty = all)
	DropCommentary             bool
	AddCompatAudio             bool      // rule: add an E-AC-3 copy when no track plays everywhere
	CopyCompatible             *bool     // rule: copy tracks already AC-3/E-AC-3/AAC instead of converting them (nil: on)
	SubToSRT                   string    // rule: convert ASS/SSA and PGS subtitles to SRT: "", "replace" or "add"
	AudioOnePerLang            string    // rule: one audio track per language: "", "best", "compatible"
	SubNameMode, SubNameWords  string    // rule: keep only / drop subtitles whose name contains these words
	NameTracks                 bool      // name untitled tracks from what they are
	FillFromNames              bool      // fill in missing languages and flags from track names
	AudioChannels              string    // rules: channels for converted tracks: "" (as the source), "5.1", "stereo"
	SubMode                    string    // rules: "" all matching, "forced", "none"
	Meta                       *MetaEdit // metadata changes for this file (null = none)
	ExtSubs                    []ExtSub  // subtitle files to add to this file
	FindSubs                   bool      // queue: add the subtitle files named after each video (Settings)
	Denoise                    string    // noise reduction: "" off, light, medium, strong, hq
	Deinterlace                string    // "" (smooth), smooth, standard, off
	Crop                       bool      // cut black bars (576p and 480p only)
	Animation                  bool      // anime and cartoons (see animation.go)
	TestSeconds                int       // >0: only a test of this many seconds
	TestStart                  string    // where the test starts ("" = automatic)
	ReplaceOriginal            bool      // metadata only: the result takes the original's place
	NFO                        *nfoDoc   // what an NFO file for Plex says, from the TMDB lookup (written only with the "nfoFiles" setting; nfo.go)
	Retries                    int       // hardware encoders: extra attempts to hit the target
	Overwrite                  bool      // replace an existing output (the user confirmed it)
}

var (
	reBitrate = regexp.MustCompile(`^\d+(\.\d+)?[kKmM]?$`)
	reMaster  = regexp.MustCompile(`^[GBRWPL0-9(),]+$`)
	reCLL     = regexp.MustCompile(`^\d+,\d+$`)
	reTime    = regexp.MustCompile(`time=(\d+):(\d+):(\d+(?:\.\d+)?)`)
	reStage   = regexp.MustCompile(`^\[(\d)/(\d)\]\s*(.*)`)
	presets   = map[string]bool{"ultrafast": true, "superfast": true, "veryfast": true, "faster": true, "fast": true, "medium": true, "slow": true, "slower": true, "veryslow": true}
	audios    = map[string]string{"copy": "copy", "aac": "aac", "eac3": "eac3", "ac3": "ac3", "flac": "flac", "opus": "libopus"}
)

// toConfig validates the form and produces a Config.
func (s *settings) toConfig() (*Config, error) {
	cfg := &Config{Input: s.Input, Output: s.Output, CRF: s.CRF, Preset: s.Preset, Codec: s.Codec,
		DV: s.DV, CopyVideo: s.Mode == "copy" || s.Mode == "meta", MetaOnly: s.Mode == "meta", MasterDisplay: s.MasterDisplay, MaxCLL: s.MaxCLL, Tmp: s.Tmp}
	if cfg.Codec == "" {
		cfg.Codec = "x265"
	}
	if cfg.Codec != "x265" && cfg.Codec != "nvenc" && cfg.Codec != "qsv" {
		return nil, fmt.Errorf("unknown encoder")
	}
	if cfg.DV == "" {
		cfg.DV = "auto"
	}
	if cfg.DV != "auto" && cfg.DV != "drop" {
		return nil, fmt.Errorf("bad Dolby Vision option")
	}
	if cfg.Preset == "" {
		cfg.Preset = "medium"
	}
	if !presets[cfg.Preset] {
		return nil, fmt.Errorf("unknown preset")
	}
	if !validDeinterlace(s.Deinterlace) {
		return nil, fmt.Errorf("unknown deinterlace setting %q", s.Deinterlace)
	}
	if !validDenoise(s.Denoise) {
		return nil, fmt.Errorf("unknown noise reduction option")
	}
	if !cfg.CopyVideo {
		cfg.Denoise, cfg.Deinterlace, cfg.Animation = s.Denoise, s.Deinterlace, s.Animation
	}
	if s.TestSeconds > 0 {
		if cfg.CopyVideo {
			return nil, fmt.Errorf("a test is only useful when the video is re-encoded")
		}
		st, err := parseTimeArg(s.TestStart)
		if err != nil {
			return nil, err
		}
		cfg.SampleSecs, cfg.SampleStart = min(600, s.TestSeconds), st
		if cfg.Output != "" {
			cfg.Output = testOutputName(cfg.Output, cfg.SampleSecs) // "Film_KTL (30 s test).mkv", next to where the film would go
		}
	}
	sc, ok := normScale(s.Scale)
	if !ok {
		return nil, fmt.Errorf("unknown resolution")
	}
	if !cfg.CopyVideo {
		cfg.Scale = sc
		cfg.Crop = s.Crop && cropAllowed(sc) // hidden, and off, for the other sizes
	}
	if cfg.CRF < 0 || cfg.CRF > 51 {
		return nil, fmt.Errorf("quality (CRF) must be between 0 and 51")
	}
	if s.Quality == "size" && !cfg.CopyVideo && !s.Advice {
		n, err := parseTargetSize(s.TargetSize)
		if err != nil {
			return nil, err
		}
		cfg.TargetBytes = n
		cfg.Retries = max(0, min(5, s.Retries))
	}
	if s.Quality == "vmaf" && !cfg.CopyVideo && !s.Advice {
		if s.QualityTarget < 70 || s.QualityTarget > 99 {
			return nil, fmt.Errorf("the quality to aim for must be between 70 and 99")
		}
		cfg.QualityTarget = s.QualityTarget
	}
	if s.Advice {
		if cfg.CopyVideo {
			return nil, fmt.Errorf("the right setting can only be found when the video is re-encoded")
		}
		if cfg.MetaOnly {
			return nil, fmt.Errorf("the right setting can only be found when the video is re-encoded")
		}
		cfg.QualityAdvice, cfg.ReplaceOriginal = true, false
		if cfg.Output != "" { // no file is made; the name only keeps it apart from a conversion of the same file
			ext := filepath.Ext(cfg.Output)
			cfg.Output = strings.TrimSuffix(cfg.Output, ext) + " (advice)" + ext
		}
	}
	if s.Quality == "bitrate" && !s.Advice {
		if !reBitrate.MatchString(s.Bitrate) {
			return nil, fmt.Errorf("bitrate must look like 20M or 8000k")
		}
		cfg.Bitrate = s.Bitrate
	}
	a, ok := audios[s.Audio]
	if s.Audio == "" {
		a, ok = "copy", true
	}
	if !ok {
		return nil, fmt.Errorf("unknown audio option")
	}
	cfg.Audio = a
	cfg.AudioDefault, cfg.SubDefault = max(0, s.AudioDefault), max(-1, s.SubDefault)
	if err := s.Meta.validate(); err != nil {
		return nil, err
	}
	if !s.Meta.empty() {
		cfg.Meta = s.Meta
	}
	if !s.NFO.empty() && !cfg.QualityAdvice {
		cfg.nfo = s.NFO
	}
	for _, e := range s.ExtSubs {
		if strings.TrimSpace(e.Path) != "" {
			cfg.ExtSubs = append(cfg.ExtSubs, e)
		}
	}
	if cfg.MetaOnly {
		cfg.Audio, cfg.AudioBitrate, cfg.Bitrate = "copy", "", ""
	}
	if s.ReplaceOriginal {
		if !cfg.MetaOnly {
			return nil, fmt.Errorf("replacing the original is only possible with \"Metadata only\"")
		}
		cfg.ReplaceOriginal = true
		cfg.Output = replacedName(cfg.Input, strings.ToLower(filepath.Ext(s.Output)))
	}
	cfg.AudioLangs, cfg.SubLangs, cfg.DropCommentary = parseLangs(s.AudioLang), parseLangs(s.SubLang), s.DropCommentary
	cfg.AddCompatAudio = s.AddCompatAudio
	cfg.ConvertCompatible = s.CopyCompatible != nil && !*s.CopyCompatible
	switch s.SubToSRT {
	case "", "replace", "add":
		cfg.SubsToSRT = s.SubToSRT
	default:
		return nil, fmt.Errorf("unknown subtitle conversion option")
	}
	switch s.AudioOnePerLang {
	case "", "best", "compatible":
		cfg.AudioOnePerLang = s.AudioOnePerLang
	default:
		return nil, fmt.Errorf("unknown audio rule")
	}
	switch s.SubNameMode {
	case "", "keep", "drop":
		cfg.SubNameMode, cfg.SubNameWords = s.SubNameMode, parseWords(s.SubNameWords)
		if cfg.SubNameMode == "" || len(cfg.SubNameWords) == 0 {
			cfg.SubNameMode, cfg.SubNameWords = "", nil
		}
	default:
		return nil, fmt.Errorf("unknown subtitle name rule")
	}
	cfg.NameTracks = s.NameTracks
	cfg.FillFromNames = s.FillFromNames
	if !validChannels(s.AudioChannels, false) {
		return nil, fmt.Errorf("unknown channels option")
	}
	cfg.AudioChannels = s.AudioChannels
	switch s.SubMode {
	case "", "all":
	case "forced", "none":
		cfg.SubMode = s.SubMode
	default:
		return nil, fmt.Errorf("unknown subtitle option")
	}
	if s.AudioTracks != nil {
		cfg.AudioSel = []trackSel{}
		for _, t := range s.AudioTracks {
			c, ok := audios[t.Codec]
			if t.Codec == "" {
				c, ok = "", true
			}
			if !ok || t.N < 1 || (t.Bitrate != "" && !reBitrate.MatchString(t.Bitrate)) || !validChannels(t.Channels, true) {
				return nil, fmt.Errorf("bad audio track choice")
			}
			cfg.AudioSel = append(cfg.AudioSel, trackSel{N: t.N, Codec: c, Bitrate: t.Bitrate, Channels: t.Channels})
		}
	}
	if s.SubTracks != nil {
		cfg.SubSel = []trackSel{}
		for _, t := range s.SubTracks {
			if t.N < 1 {
				return nil, fmt.Errorf("bad subtitle track choice")
			}
			if t.SRT != "" && t.SRT != "replace" && t.SRT != "add" {
				return nil, fmt.Errorf("bad subtitle conversion choice")
			}
			cfg.SubSel = append(cfg.SubSel, trackSel{N: t.N, Forced: t.Forced, SRT: t.SRT})
		}
	}
	if a != "copy" && s.AudioBitrate != "" {
		if !reBitrate.MatchString(s.AudioBitrate) {
			return nil, fmt.Errorf("audio bitrate must look like 640k")
		}
		cfg.AudioBitrate = s.AudioBitrate
	}
	if cfg.MasterDisplay != "" && !reMaster.MatchString(cfg.MasterDisplay) {
		return nil, fmt.Errorf("master-display has invalid characters")
	}
	if cfg.MaxCLL != "" && !reCLL.MatchString(cfg.MaxCLL) {
		return nil, fmt.Errorf("max-cll must look like 1000,400")
	}
	return cfg, nil
}

func (cfg *Config) cliArgs() []string {
	a := []string{"-crf", strconv.Itoa(cfg.CRF), "-preset", cfg.Preset, "-codec", cfg.Codec, "-audio", cfg.Audio, "-dv", cfg.DV}
	if cfg.Bitrate != "" {
		a = append(a, "-bitrate", cfg.Bitrate)
	}
	if cfg.LowPriority {
		a = append(a, "-low-priority")
	}
	if cfg.MetaOnly {
		a = append(a, "-metadata-only") // replacing the original is done by the window, after the job
	}
	if !cfg.Meta.empty() {
		b, _ := json.Marshal(cfg.Meta)
		a = append(a, "-meta-json", string(b))
	}
	if len(cfg.ExtSubs) > 0 {
		b, _ := json.Marshal(cfg.ExtSubs)
		a = append(a, "-ext-subs", string(b))
	}
	if cfg.AllowSleep {
		a = append(a, "-allow-sleep")
	}
	if cfg.HWDecode {
		a = append(a, "-hw-decode")
	}
	if cfg.WorkLocal != "" {
		a = append(a, "-work-local", cfg.WorkLocal)
	}
	if cfg.Crop {
		a = append(a, "-crop")
	}
	if cfg.Animation {
		a = append(a, "-animation")
	}
	if cfg.Scale != "" {
		a = append(a, "-scale", cfg.Scale)
	}
	if cfg.Deinterlace != "" && cfg.Deinterlace != "smooth" {
		a = append(a, "-deinterlace", cfg.Deinterlace)
	}
	if cfg.Denoise != "" {
		a = append(a, "-denoise", cfg.Denoise)
	}
	if cfg.QualityAdvice {
		a = append(a, "-quality-advice")
	} else if cfg.QualityTarget > 0 {
		a = append(a, "-quality-target", strconv.FormatFloat(cfg.QualityTarget, 'f', -1, 64))
	}
	if cfg.DeepCheck {
		a = append(a, "-thorough-check")
	}
	if cfg.SampleSecs > 0 {
		a = append(a, "-sample", strconv.Itoa(cfg.SampleSecs))
		if cfg.SampleStart >= 0 {
			a = append(a, "-sample-start", strconv.FormatFloat(cfg.SampleStart, 'f', 0, 64))
		}
		a = append(a, "-sample-original", originalClipName(cfg.Output, cfg.SampleSecs))
	}
	if cfg.AudioBitrate != "" {
		a = append(a, "-audio-bitrate", cfg.AudioBitrate)
	}
	if cfg.AudioSel != nil {
		a = append(a, "-audio-tracks", audioSelString(cfg.AudioSel))
	}
	if cfg.SubSel != nil {
		a = append(a, "-sub-tracks", subSelString(cfg.SubSel))
	}
	if cfg.AudioDefault > 0 {
		a = append(a, "-audio-default", strconv.Itoa(cfg.AudioDefault))
	}
	switch {
	case cfg.SubDefault > 0:
		a = append(a, "-sub-default", strconv.Itoa(cfg.SubDefault))
	case cfg.SubDefault < 0:
		a = append(a, "-sub-default", "none")
	}
	if len(cfg.AudioLangs) > 0 {
		a = append(a, "-audio-lang", strings.Join(cfg.AudioLangs, ","))
	}
	if len(cfg.SubLangs) > 0 {
		a = append(a, "-sub-lang", strings.Join(cfg.SubLangs, ","))
	}
	if cfg.DropCommentary {
		a = append(a, "-drop-commentary")
	}
	if cfg.AddCompatAudio {
		a = append(a, "-add-compatible-audio")
	}
	if cfg.ConvertCompatible {
		a = append(a, "-convert-compatible")
	}
	if cfg.AudioChannels != "" {
		a = append(a, "-audio-channels", cfg.AudioChannels)
	}
	if cfg.SubMode != "" {
		a = append(a, "-subs", cfg.SubMode)
	}
	if cfg.SubsToSRT != "" {
		a = append(a, "-subs-to-srt", cfg.SubsToSRT)
	}
	if cfg.AudioOnePerLang != "" {
		a = append(a, "-audio-one-per-language", cfg.AudioOnePerLang)
	}
	if cfg.SubNameMode != "" {
		a = append(a, "-sub-"+cfg.SubNameMode+"-names", strings.Join(cfg.SubNameWords, ","))
	}
	if cfg.NameTracks {
		a = append(a, "-name-tracks")
	}
	if cfg.FillFromNames {
		a = append(a, "-fill-from-names")
	}
	if cfg.CopyVideo {
		a = append(a, "-copy-video")
	}
	if cfg.TargetBytes > 0 {
		a = append(a, "-target-size", strconv.FormatInt(cfg.TargetBytes/1024, 10)+"k", "-size-retries", strconv.Itoa(cfg.Retries))
		if cfg.SizeFactor > 0 {
			a = append(a, "-size-episodes", strconv.FormatFloat(cfg.SizeFactor, 'f', -1, 64))
		}
	}
	if cfg.MasterDisplay != "" {
		a = append(a, "-master-display", cfg.MasterDisplay)
	}
	if cfg.MaxCLL != "" {
		a = append(a, "-max-cll", cfg.MaxCLL)
	}
	if cfg.Tmp != "" {
		a = append(a, "-tmp", cfg.Tmp)
	}
	return append(a, cfg.Input, cfg.Output)
}

func newGUIServer(initialFiles ...string) *guiServer {
	tok := make([]byte, 16)
	_, _ = rand.Read(tok)
	g := &guiServer{token: hex.EncodeToString(tok), lastPing: time.Now()}
	for _, f := range initialFiles {
		if f != "" {
			g.initial = append(g.initial, f)
		}
	}
	return g
}

// runGUI opens the window. It uses the built-in WebView2 window when the
// runtime is available; otherwise (or with -server) it falls back to the 0.8
// behaviour: a local web server shown in an Edge/Chrome app window.
func runGUI(initialFiles []string, forceServer bool) (code int) {
	defer func() {
		if r := recover(); r != nil {
			report(fmt.Sprint("Keep the Light crashed: ", r))
			code = 1
		}
	}()
	g := newGUIServer(initialFiles...)
	g.scanLoad() // the last Library scan's results, until the next scan
	if claimInstance(g) {
		return 0 // the window that is already open took the files
	}
	defer releaseInstance()
	g.restoreQueue()
	go g.scheduler(context.Background())
	if !forceServer {
		if hasConsole() {
			fmt.Printf("Keep the Light %s - opening the window (closing it quits)...\n", version)
		}
		go g.startMenuAtStart() // the Start menu shortcut: added on the first start, kept pointing at this copy
		err := runWindow(g)
		if err == nil {
			return 0
		}
		if hasConsole() {
			fmt.Println("The built-in window is not available (" + err.Error() + "); using a browser window instead.")
		}
	}
	return runServer(g)
}

// report shows a message the user must see: in the console if there is one,
// otherwise in a message box.
func report(msg string) {
	if hasConsole() {
		fmt.Fprintln(os.Stderr, "\n"+msg)
		waitEnter()
		return
	}
	messageBox(0, msg, true)
}

// runServer is the browser-based fallback (the only GUI before 0.9).
func runServer(g *guiServer) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		report("Cannot start the local GUI server: " + err.Error())
		return 1
	}
	g.addr = ln.Addr().String()

	mux := http.NewServeMux()
	mux.HandleFunc("/", g.handleIndex)
	mux.HandleFunc("/api/", g.auth(g.handleAPI))
	go func() {
		if err := http.Serve(ln, mux); err != nil {
			fmt.Fprintln(os.Stderr, "GUI server stopped:", err)
		}
	}()
	go g.watchdog()

	url := "http://" + g.addr + "/?t=" + g.token
	console := hasConsole()
	if console {
		fmt.Printf("Keep the Light %s\n\n", version)
	}
	if err := openWindow(url); err != nil {
		if console {
			fmt.Println("Could not open a window automatically:", err)
		} else {
			messageBox(0, "Could not open a browser window ("+err.Error()+").\n\n"+
				"Open this address in any web browser (Ctrl+C copies this message):\n\n"+url, false)
		}
	} else if console {
		fmt.Println("Opening the Keep the Light window...")
	}
	if console {
		fmt.Println("\nIf no window appeared, open this address in any web browser:")
		fmt.Println(" ", url)
		fmt.Println("\nKeep this black window open while you work; closing it quits Keep the Light.")
	}
	select {} // exits via watchdog / bye
}

func waitEnter() {
	if !hasConsole() {
		return
	}
	fmt.Print("\nPress Enter to close...")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func (g *guiServer) touch() {
	g.mu.Lock()
	g.lastPing = time.Now()
	g.mu.Unlock()
}

func (g *guiServer) running() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.job != nil && g.job.running
}

var windowTitle = appName + " " + version

// titleText is the window title: while a job runs it starts with the progress,
// e.g. "42% · about 55 min left - Keep the Light 1.1.0", so it shows on the taskbar.
func titleText(running bool, pct float64, eta string) string {
	if !running {
		return windowTitle
	}
	t := fmt.Sprintf("%.0f%%", math.Floor(pct))
	if eta != "" {
		t += " · " + eta
	}
	return t + " - " + windowTitle
}

// clock is time.Now, replaceable in tests.
func (g *guiServer) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

func (g *guiServer) watchdog() {
	for range time.Tick(10 * time.Second) {
		g.mu.Lock()
		idle := time.Since(g.lastPing) > 3*time.Minute
		busy := g.job != nil && g.job.running
		g.mu.Unlock()
		if idle && !busy {
			os.Exit(0)
		}
	}
}

func (g *guiServer) bye() {
	at := time.Now()
	go func() {
		time.Sleep(4 * time.Second)
		g.mu.Lock()
		stale := g.lastPing.Before(at)
		busy := g.job != nil && g.job.running
		g.mu.Unlock()
		if stale && !busy {
			os.Exit(0)
		}
	}()
}

func (g *guiServer) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host != g.addr || (r.Header.Get("X-Token") != g.token && r.URL.Query().Get("t") != g.token) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// page is index.html with the About box, version and dragged-on file filled in.
func (g *guiServer) page() []byte {
	page := bytes.Replace(indexHTML, []byte("__ABOUT__"), aboutHTML, 1)
	page = bytes.Replace(page, []byte("__NOTICES__"), []byte(html.EscapeString(noticesText)), 1)
	page = bytes.ReplaceAll(page, []byte("__ICON__"), []byte("data:image/png;base64,"+base64.StdEncoding.EncodeToString(aboutIcon))) // header and About box
	page = bytes.ReplaceAll(page, []byte("__VERSION__"), []byte(version))
	files := g.initial
	if files == nil {
		files = []string{}
	}
	init, _ := json.Marshal(files)
	return bytes.Replace(page, []byte("const INITIAL = __INITIAL_FILE__;"), []byte("const INITIAL = "+string(init)+";"), 1)
}

func (g *guiServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" || r.Host != g.addr || r.URL.Query().Get("t") != g.token {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(g.page())
	g.touch()
}

func (g *guiServer) handleAPI(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 2*maxPrefBytes)) // a large preference (profiles) plus its wrapping
	writeJSON(w, g.call(r.Context(), strings.TrimPrefix(r.URL.Path, "/api/"), r.URL.Query(), body))
}

func okResult() map[string]any { return map[string]any{"ok": true} }

func failResult(msg string) map[string]any { return map[string]any{"ok": false, "error": msg} }

// call runs one request from the page. Both front ends use it: the HTTP
// server (server mode) and the WebView2 bridge (window mode).
func (g *guiServer) call(ctx context.Context, name string, q url.Values, body []byte) any {
	g.touch()
	switch name {
	case "tools":
		return g.tools()
	case "probe":
		var s settings
		if err := json.Unmarshal(body, &s); err != nil {
			return failResult("bad request")
		}
		return g.probe(ctx, s)
	case "browse":
		var b struct{ Kind, Initial, Tag, Remember string }
		_ = json.Unmarshal(body, &b)
		group := browseGroup(b.Kind, b.Remember)
		folderTitle = folderTitles[group]
		switch b.Kind {
		case "openMulti": // several files at once
			paths, err := browseFiles(g.startAt(group, b.Initial, false))
			if err != nil {
				return failResult(err.Error())
			}
			if len(paths) > 0 {
				g.rememberFolder(group, filepath.Dir(paths[0]))
			}
			return map[string]any{"ok": true, "paths": paths}
		case "folderFiles": // every video in a folder
			dir, err := browseDialog("folder", g.startAt(group, b.Initial, true))
			if err != nil || dir == "" {
				if err != nil {
					return failResult(err.Error())
				}
				return map[string]any{"ok": true, "paths": []string{}}
			}
			g.rememberFolder(group, dir)
			paths, err := videosIn(dir, b.Tag)
			if err != nil {
				return failResult(err.Error())
			}
			return map[string]any{"ok": true, "paths": paths, "folder": dir}
		}
		folder := b.Kind == "folder"
		p, err := browseDialog(b.Kind, g.startAt(group, b.Initial, folder))
		if err != nil {
			return failResult(err.Error())
		}
		if p != "" {
			if folder {
				g.rememberFolder(group, p)
			} else {
				g.rememberFolder(group, filepath.Dir(p))
			}
		}
		return map[string]any{"ok": true, "path": p}
	case "start":
		return g.start(ctx, body)
	case "test":
		return g.startTest(body)
	case "advice": // "Find the right setting" for the file in the form
		return g.startAdvice(body)
	case "queueEditStart", "queueEditCancel":
		var b struct{ ID int }
		_ = json.Unmarshal(body, &b)
		if name == "queueEditStart" {
			return g.queueEditStart(b.ID)
		}
		return g.queueEditCancel(b.ID)
	case "queueEditSave":
		var b struct {
			ID       int
			Settings json.RawMessage
		}
		if err := json.Unmarshal(body, &b); err != nil {
			return failResult("bad request")
		}
		return g.queueEditSave(b.ID, b.Settings)
	case "profilesExport": // write profiles to a file the user chooses
		var b struct{ Profiles json.RawMessage }
		_ = json.Unmarshal(body, &b)
		p, err := browseDialog("saveJson", g.startAt("profiles", "Keep the Light profiles.json", false))
		if p != "" {
			g.rememberFolder("profiles", filepath.Dir(p))
		}
		if err != nil || p == "" {
			if err != nil {
				return failResult(err.Error())
			}
			return map[string]any{"ok": true}
		}
		if !strings.EqualFold(filepath.Ext(p), ".json") {
			p += ".json"
		}
		out, _ := json.MarshalIndent(map[string]any{"keepTheLightProfiles": 1, "profiles": b.Profiles}, "", "  ")
		if err := os.WriteFile(p, out, 0o644); err != nil {
			return failResult(err.Error())
		}
		return map[string]any{"ok": true, "path": p}
	case "profilesImport":
		p, err := browseDialog("openJson", g.startAt("profiles", "", false))
		if p != "" {
			g.rememberFolder("profiles", filepath.Dir(p))
		}
		if err != nil || p == "" {
			if err != nil {
				return failResult(err.Error())
			}
			return map[string]any{"ok": true}
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return failResult(err.Error())
		}
		var f struct {
			Profiles []json.RawMessage `json:"profiles"`
		}
		if json.Unmarshal(data, &f) != nil || f.Profiles == nil {
			return failResult(filepath.Base(p) + " is not a Keep the Light profiles file.")
		}
		return map[string]any{"ok": true, "profiles": f.Profiles, "path": p}
	case "sounds": // the sounds that can be chosen
		return soundList()
	case "playSound": // the Test button
		var b struct{ ID string }
		_ = json.Unmarshal(body, &b)
		if !playSoundFn(b.ID, false) {
			return failResult("This sound could not be played.")
		}
		return okResult()
	case "spaceCheck": // before metadata-only jobs: a new file is written, is there room?
		var b struct{ Settings json.RawMessage }
		_ = json.Unmarshal(body, &b)
		return g.spaceCheck(b.Settings)
	case "queueAdd":
		var b struct{ Items []json.RawMessage }
		if err := json.Unmarshal(body, &b); err != nil {
			return failResult("bad request")
		}
		ids, errs := g.queueAdd(b.Items)
		return map[string]any{"ok": len(errs) == 0, "added": len(ids), "ids": ids, "errors": errs}
	case "queueApply":
		var b struct{ Settings json.RawMessage }
		if err := json.Unmarshal(body, &b); err != nil {
			return failResult("bad request")
		}
		n, errs := g.queueApply(b.Settings)
		return map[string]any{"ok": len(errs) == 0, "changed": n, "errors": errs}
	case "queueRemove", "queueMove", "queueLog":
		var b struct{ ID, Dir int }
		_ = json.Unmarshal(body, &b)
		var err error
		switch name {
		case "queueRemove":
			err = g.queueRemove(b.ID)
		case "queueMove":
			err = g.queueMove(b.ID, b.Dir)
		case "queueLog":
			return g.queueLog(b.ID)
		}
		if err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "queueCopyTracks":
		var b struct{ ID int }
		_ = json.Unmarshal(body, &b)
		return g.queueCopyTracks(b.ID)
	case "guessSub": // what a subtitle file's name says (language, forced, SDH)
		var b struct{ Path, Video string }
		_ = json.Unmarshal(body, &b)
		stem := strings.TrimSuffix(filepath.Base(b.Video), filepath.Ext(b.Video))
		return map[string]any{"ok": true, "sub": guessSubFile(b.Path, stem)}
	case "renList":
		return g.renList()
	case "renAdd":
		var b struct{ Paths []string }
		_ = json.Unmarshal(body, &b)
		return g.renAddPaths(b.Paths)
	case "renSetName":
		var b struct {
			ID   int
			Name string
		}
		_ = json.Unmarshal(body, &b)
		return g.renSetName(b.ID, b.Name)
	case "renRemove":
		var b struct {
			IDs []int
			All bool
		}
		_ = json.Unmarshal(body, &b)
		return g.renRemove(b.IDs, b.All)
	case "renLookup":
		var b struct{ IDs []int }
		_ = json.Unmarshal(body, &b)
		return g.renLookup(b.IDs, nil)
	case "renApply":
		var b struct{ IDs []int }
		_ = json.Unmarshal(body, &b)
		return g.renApply(b.IDs)
	case "renMark":
		var b struct {
			ID   int
			Kind string
		}
		_ = json.Unmarshal(body, &b)
		return g.renMark(b.ID, b.Kind)
	case "renNumbering":
		var b struct{ Key, Source string }
		_ = json.Unmarshal(body, &b)
		return g.renNumbering(b.Key, b.Source)
	case "renAnswer":
		var b struct {
			Key string
			At  int
			Yes bool
		}
		_ = json.Unmarshal(body, &b)
		return g.renAnswer(b.Key, b.At, b.Yes)
	case "renUndo":
		return g.renUndo()
	case "renLog":
		if !fileExists(renLogPath()) {
			return failResult("Nothing has been renamed yet.")
		}
		if err := openURL(renLogPath()); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "queueSeriesTracks":
		var b struct{ ID int }
		_ = json.Unmarshal(body, &b)
		return g.queueSeriesTracks(b.ID)
	case "queueTMDB":
		var b struct{ IDs []int }
		_ = json.Unmarshal(body, &b)
		return g.queueTMDB(b.IDs)
	case "plexNames": // Plex-style names offered after TMDB matches
		return map[string]any{"ok": true, "names": g.plexProposals()}
	case "plexApply":
		var b struct{ IDs []int }
		_ = json.Unmarshal(body, &b)
		return g.plexApply(b.IDs)
	case "tmdbPending": // the "Which one?" window: titles still needing a match
		return map[string]any{"ok": true, "asks": g.tmdbUnsettled()}
	case "tmdbChoose":
		var b struct {
			Key  string
			Pick tmdbPick
		}
		_ = json.Unmarshal(body, &b)
		return g.tmdbChoose(b.Key, b.Pick)
	case "queueTMDBFollow": // a file was matched by hand: the other episodes of that show follow
		var b struct{ ID int }
		_ = json.Unmarshal(body, &b)
		return g.queueTMDBFollow(b.ID)
	case "clipboardRead":
		t, err := readClipboard()
		if err != nil {
			return failResult(err.Error())
		}
		return map[string]any{"ok": true, "text": t}
	case "clipboardWrite":
		var c struct{ Text string }
		_ = json.Unmarshal(body, &c)
		if err := writeClipboard(c.Text); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "queueClearAll":
		return map[string]any{"ok": true, "removed": g.queueClearAll()}
	case "queueClear":
		g.queueClear()
		return okResult()
	case "queueStart":
		if err := g.startQueue(); err != nil {
			return failResult(capitalize(err.Error()))
		}
		return okResult()
	case "queueStop":
		g.stopQueue()
		return okResult()
	case "after": // what to do when the queue is finished
		var b struct{ Action string }
		_ = json.Unmarshal(body, &b)
		if err := g.setAfter(b.Action); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "powerCancel":
		g.mu.Lock()
		g.cancelPowerLocked()
		g.q.after = ""
		g.mu.Unlock()
		return okResult()
	case "ask": // a yes/no question (window mode; browser mode uses confirm())
		var b struct{ Text string }
		_ = json.Unmarshal(body, &b)
		if g.ask == nil {
			return failResult("not available")
		}
		return map[string]any{"ok": true, "yes": g.ask(b.Text)}
	case "status":
		since, _ := strconv.Atoi(q.Get("since"))
		return g.status(since)
	case "cancel":
		g.cancel()
		return okResult()
	case "pause", "resume":
		err := g.pauseJob(name == "pause")
		g.syncAwake() // paused: the PC may sleep as usual
		if err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "queueStopAfter": // stop the queue once the running file is done (or not, any more)
		var b struct{ On bool }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.q.stopAfter = b.On && g.q.running
		g.mu.Unlock()
		return okResult()
	case "reveal":
		g.reveal()
		return okResult()
	case "plexSet": // the Plex server for refreshing libraries; an empty token leaves the stored one
		var b struct{ URL, Token string }
		_ = json.Unmarshal(body, &b)
		_, old := g.plexServer()
		if b.Token == "" {
			b.Token = old
		}
		if strings.TrimSpace(b.URL) == "" {
			b.Token = "" // no server: forget the token too
		}
		if err := g.setPlexServer(b.URL, b.Token); err != nil {
			return failResult("could not store the Plex settings: " + err.Error())
		}
		return okResult()
	case "plexCheck":
		var b struct{ URL, Token string }
		_ = json.Unmarshal(body, &b)
		base, tok := g.plexServer()
		if b.URL != "" {
			base = normPlexURL(b.URL)
		}
		if b.Token != "" {
			tok = b.Token
		}
		if base == "" || tok == "" {
			return failResult("enter the Plex server's address and token first")
		}
		msg, err := plexCheck(ctx, base, tok)
		if err != nil {
			return failResult(err.Error())
		}
		return map[string]any{"ok": true, "message": msg}
	case "queueSchedule": // start / pause times
		var s schedule
		_ = json.Unmarshal(body, &s)
		if err := g.setSchedule(s); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "watchScan": // the watch folder: videos that have finished arriving
		var b struct{ Dir, Tag string }
		_ = json.Unmarshal(body, &b)
		if b.Dir == "" {
			return map[string]any{"ok": true, "paths": []string{}}
		}
		ffprobe, _ := findTool("ffprobe", "")
		paths, err := g.watchScan(b.Dir, b.Tag, ffprobe)
		if err != nil {
			return failResult("the watch folder cannot be read: " + err.Error())
		}
		return map[string]any{"ok": true, "paths": paths}
	case "openLogs": // the folder of saved failure logs
		_ = os.MkdirAll(logsDir(), 0o755)
		if err := openFolder(logsDir()); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "openLog": // one failed file's log
		var b struct{ ID int }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		it := g.findItemLocked(b.ID)
		p := ""
		if it != nil {
			p = it.LogFile
		}
		g.mu.Unlock()
		if p == "" || !fileExists(p) || !strings.HasPrefix(p, logsDir()) {
			return failResult("that log is no longer there")
		}
		if err := openURL(p); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "ping":
		return okResult()
	case "bye":
		g.bye()
		return okResult()
	case "open": // a link in the page: open it in the normal browser / mail program
		var o struct{ URL string }
		_ = json.Unmarshal(body, &o)
		u, err := url.Parse(o.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "mailto") {
			return failResult("not a web or mail link")
		}
		if err := openURL(u.String()); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "openTools": // the tools folder next to the exe, created if needed
		dir, err := toolsDir()
		if err == nil {
			err = openFolder(dir)
		}
		if err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "priority": // low priority on/off; applies to the file being encoded now, too
		var b struct{ Low bool }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.lowPrio = b.Low
		j := g.job
		g.mu.Unlock()
		if j != nil && j.running && j.cmd != nil && j.cmd.Process != nil {
			_ = setTreePriority(j.cmd.Process.Pid, b.Low)
		}
		raw, _ := json.Marshal(b.Low)
		_ = g.savePref("lowPriority", raw)
		return okResult()
	case "tmdbGuess", "tmdbSearch", "tmdbDetails", "tmdbTestKey", "tmdbKeySet", "tmdbLang", "tmdbRemember", "tmdbForget":
		return g.tmdbCall(ctx, name, body)
	case "tvdbKeySet", "tvdbTestKey":
		return g.tvdbCall(ctx, name, body)
	case "showOrder": // a show's episode order: the one its files use, or the one new files are named in
		var b struct {
			Key, Which, Value string
			Relook            bool
		}
		_ = json.Unmarshal(body, &b)
		return g.setShowOrder(b.Key, b.Which, b.Value, b.Relook)
	case "orderDefaults": // Settings: the order for shows without a choice of their own
		var b struct{ Read, Name string }
		_ = json.Unmarshal(body, &b)
		return g.setOrderDefaults(b.Read, b.Name)
	case "queueAgent": // a queued episode's show: look it up on TMDB or on TVDB
		var b struct {
			ID    int
			Agent string
		}
		_ = json.Unmarshal(body, &b)
		return g.queueAgent(b.ID, b.Agent)
	case "scanStart":
		var b struct {
			Dir, Tag   string
			Recursive  bool
			SkipExtras *bool
		}
		_ = json.Unmarshal(body, &b)
		return g.scanStart(strings.TrimSpace(b.Dir), b.Recursive, b.Tag, b.SkipExtras == nil || *b.SkipExtras)
	case "scanClear":
		g.scanClear()
		return okResult()
	case "scanStop":
		g.scanStop()
		return okResult()
	case "scanFix":
		var b struct{ Path string }
		_ = json.Unmarshal(body, &b)
		return g.scanFix(b.Path)
	case "scanFixStatus":
		return g.scanFixStatus()
	case "scanStatus":
		var b struct{ Since int }
		_ = json.Unmarshal(body, &b)
		return g.scanStatus(b.Since)
	case "worklocal": // working locally on/off; used from the next file that starts
		var b struct{ On bool }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.workLocal = b.On
		g.mu.Unlock()
		raw, _ := json.Marshal(b.On)
		_ = g.savePref("workLocal", raw)
		return okResult()
	case "hwdecode": // GPU decoding on/off; used from the next file that starts
		var b struct{ On bool }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.hwDec = b.On
		g.mu.Unlock()
		raw, _ := json.Marshal(b.On)
		_ = g.savePref("hwDecode", raw)
		return okResult()
	case "startMenu": // the Start menu shortcut, for ⚙ Settings
		return map[string]any{"ok": true, "state": g.startMenuInfo()}
	case "startMenuSet":
		var b struct{ On bool }
		_ = json.Unmarshal(body, &b)
		st := g.startMenuSet(b.On)
		return map[string]any{"ok": st.Error == "", "error": st.Error, "state": st}
	case "keepawake": // keep the PC awake (and the screen on) while the queue runs; takes effect at once
		var b struct{ On, Screen bool }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.keepAwake, g.keepScreen = b.On, b.Screen
		g.mu.Unlock()
		raw, _ := json.Marshal(b.On)
		_ = g.savePref("keepAwake", raw)
		raw, _ = json.Marshal(b.Screen)
		_ = g.savePref("keepScreen", raw)
		g.syncAwake()
		return okResult()
	case "tidyFind":
		var b struct {
			Dir, Tag  string
			Recursive bool
		}
		_ = json.Unmarshal(body, &b)
		return g.tidyFind(strings.TrimSpace(b.Dir), b.Recursive, strings.TrimSpace(b.Tag))
	case "tidyStatus":
		return g.tidyStatus()
	case "tidyApply":
		var b struct{ Originals []string }
		_ = json.Unmarshal(body, &b)
		return g.tidyApply(b.Originals)
	case "tidyUndo":
		return g.tidyUndo()
	case "deepcheck": // the thorough check on/off; used from the next file that starts
		var b struct{ On bool }
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.deepCheck = b.On
		g.mu.Unlock()
		raw, _ := json.Marshal(b.On)
		_ = g.savePref("deepCheck", raw)
		return okResult()
	case "openReport": // the last queue run's report
		g.mu.Lock()
		p := g.q.report
		g.mu.Unlock()
		if p == "" || !fileExists(p) {
			return failResult("There is no report yet: one is written when a queue run ends.")
		}
		if err := openURL(p); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "prefs":
		res := map[string]any{"ok": true, "prefs": g.loadPrefs(), "tmdbKey": g.tmdbKey(), "tvdbKey": g.tvdbAuth().Key, "tvdbPin": g.tvdbAuth().PIN, "tmdbLang": tmdbLanguage(), "tmdbPicks": len(g.tmdbPicks())}
		g.mu.Lock()
		res["keepAwake"], res["keepScreen"], res["modernStandby"] = g.keepAwake, g.keepScreen, g.modernStandby
		g.mu.Unlock()
		if u, tok := g.plexServer(); u != "" {
			res["plexURL"], res["plexToken"] = u, tok != ""
		}
		if missing := g.missingTmpDir(); missing != "" {
			res["tmpDirMissing"] = missing
		}
		if missing := g.missingBatchDir(); missing != "" {
			res["batchOutMissing"] = missing
		}
		return res
	case "titleBar":
		var b struct{ Dark bool }
		_ = json.Unmarshal(body, &b)
		if g.titleBar != nil {
			g.titleBar(b.Dark)
		}
		return okResult()
	case "setPref": // one preference; profiles are one value, so it can be large (see maxPrefBytes)
		var pr struct {
			Name  string
			Value json.RawMessage
		}
		if err := json.Unmarshal(body, &pr); err != nil || pr.Name == "" || len(pr.Name) > 64 || len(pr.Value) > maxPrefBytes {
			return failResult("bad request")
		}
		if err := g.savePref(pr.Name, pr.Value); err != nil {
			return failResult(err.Error())
		}
		return okResult()
	case "message":
		var m struct{ Text string }
		_ = json.Unmarshal(body, &m)
		if g.notify != nil && m.Text != "" {
			g.notify(m.Text)
		}
		return okResult()
	}
	return failResult("unknown request: " + name)
}

// toolsDir is the "tools" folder next to the program, where ffmpeg and the
// bundled helper tools go. It is created if it does not exist yet.
func toolsDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	d := filepath.Join(filepath.Dir(exe), "tools")
	if err := os.MkdirAll(d, 0o755); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", d, err)
	}
	return d, nil
}

// appDataDir is where the window keeps its settings and WebView2 profile:
// %LOCALAPPDATA%\Keep the Light on Windows.
func appDataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if d, err := os.UserConfigDir(); err == nil {
			base = d
		} else {
			base = os.TempDir()
		}
	}
	return filepath.Join(base, appName)
}

// ---------- where the Browse dialogs open ----------

// Each kind of dialog remembers the last folder chosen with it (kept in the
// settings file), so it opens there next time, even after a restart.

// folderTitle is the folder dialog's title (dialogs run one at a time).
var folderTitle string

var folderTitles = map[string]string{
	"videos": "Choose a folder of videos", "outputFolder": "Choose where to save converted files",
	"scan": "Choose a folder to scan", "tmp": "Choose a folder for temporary files",
}

// browseGroup is which remembered folder a dialog uses. remember (sent by the
// page) tells folder dialogs apart: the output folder, the scan folder...
func browseGroup(kind, remember string) string {
	switch kind {
	case "open", "openMulti", "folderFiles":
		return "videos"
	case "save":
		return "output"
	case "image":
		return "images"
	case "wav":
		return "sounds"
	case "openJson", "saveJson":
		return "profiles"
	case "subtitle":
		return "subtitles"
	}
	if remember != "" && len(remember) <= 20 {
		return remember
	}
	return "folders"
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// startAt is where a dialog opens. What is already typed in the box wins when
// its folder exists; otherwise the folder last chosen with this kind of dialog,
// if it is still there (a drive may be unplugged). For file dialogs the result
// is a path whose folder is the starting point.
func (g *guiServer) startAt(group, initial string, folder bool) string {
	if initial != "" {
		if folder && isDir(initial) {
			return initial
		}
		if d := filepath.Dir(initial); d != "." && isDir(d) {
			if folder {
				return d
			}
			return initial
		}
	}
	dir := g.lastFolder(group)
	if dir == "" {
		return initial
	}
	if folder {
		return dir
	}
	name := ""
	if initial != "" {
		name = filepath.Base(initial) // a save dialog keeps its file name
	}
	return filepath.Join(dir, name) + map[bool]string{true: string(os.PathSeparator)}[name == ""]
}

func (g *guiServer) lastFolder(group string) string {
	var m map[string]string
	if raw, ok := g.loadPrefs()["lastFolders"]; ok && json.Unmarshal(raw, &m) == nil {
		if d := m[group]; d != "" && isDir(d) {
			return d
		}
	}
	return ""
}

func (g *guiServer) rememberFolder(group, dir string) {
	if dir == "" || dir == "." {
		return
	}
	m := map[string]string{}
	if raw, ok := g.loadPrefs()["lastFolders"]; ok {
		_ = json.Unmarshal(raw, &m)
	}
	if m[group] == dir {
		return
	}
	m[group] = dir
	if b, err := json.Marshal(m); err == nil {
		_ = g.savePref("lastFolders", b)
	}
}

func (g *guiServer) prefsFile() string {
	if g.prefsPath != "" {
		return g.prefsPath
	}
	return filepath.Join(appDataDir(), "settings.json")
}

// loadPrefs returns the page's saved preferences (which sections are open).
func (g *guiServer) loadPrefs() map[string]json.RawMessage {
	g.prefsMu.Lock()
	defer g.prefsMu.Unlock()
	return g.readPrefs()
}

func (g *guiServer) readPrefs() map[string]json.RawMessage { // caller holds prefsMu
	prefs := map[string]json.RawMessage{}
	if b, err := os.ReadFile(g.prefsFile()); err == nil {
		_ = json.Unmarshal(b, &prefs)
	}
	return prefs
}

// missingTmpDir returns the saved temp folder if it no longer exists (deleted,
// or on a drive that is not connected), so the page can fall back to the default.
func (g *guiServer) missingTmpDir() string {
	var dir string
	if raw, ok := g.loadPrefs()["tmpDir"]; !ok || json.Unmarshal(raw, &dir) != nil || dir == "" {
		return ""
	}
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return ""
	}
	return dir
}

// missingBatchDir returns the saved output folder for batches if it no longer
// exists, so the page can fall back to saving next to each original.
func (g *guiServer) missingBatchDir() string {
	var b struct{ Mode, Dir string }
	if raw, ok := g.loadPrefs()["batchOut"]; !ok || json.Unmarshal(raw, &b) != nil || b.Mode != "dir" || b.Dir == "" {
		return ""
	}
	if st, err := os.Stat(b.Dir); err == nil && st.IsDir() {
		return ""
	}
	return b.Dir
}

// maxPrefBytes is the most one preference may hold. Every profile is in one
// value (about 700 bytes each), so this leaves room for well over a thousand.
// (It was 8 KB, which silently lost every profile save from about the 12th.)
const maxPrefBytes = 1 << 20

func (g *guiServer) savePref(name string, value json.RawMessage) error {
	g.prefsMu.Lock() // read, change and write as one step, so two saves cannot undo each other
	defer g.prefsMu.Unlock()
	prefs := g.readPrefs()
	if len(prefs) >= 80 {
		if _, exists := prefs[name]; !exists {
			return fmt.Errorf("too many settings")
		}
	}
	prefs[name] = value
	b, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	f := g.prefsFile()
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	tmp := f + ".tmp" // write then rename, so a crash never leaves half a file
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, f)
}

func (g *guiServer) tools() map[string]any {
	startChecks.Clear() // "Check again" after installing GPAC or the runtime: test the tools afresh
	res, problems := map[string]any{}, map[string]string{}
	for _, t := range []struct{ key, exe string }{
		{"ffmpeg", "ffmpeg"}, {"ffprobe", "ffprobe"}, {"dovi_tool", "dovi_tool"}, {"mp4box", "MP4Box"}, {"hdr10plus_tool", "hdr10plus_tool"}, {"tesseract", "tesseract"},
	} {
		_, err := findTool(t.exe, "")
		res[t.key] = err == nil
		if err != nil && !strings.HasSuffix(err.Error(), "not found") {
			problems[t.key] = err.Error() // found, but it cannot start
		}
	}
	res["problems"] = problems
	res["vcruntime"] = hasVCRuntime()
	return res
}

func (g *guiServer) probe(ctx context.Context, s settings) map[string]any {
	if s.Input == "" {
		return failResult("")
	}
	if _, err := os.Stat(s.Input); err != nil {
		return failResult("File not found: " + s.Input)
	}
	ffprobe, err := findTool("ffprobe", "")
	if err != nil {
		return failResult("ffprobe was not found. Put ffmpeg.exe and ffprobe.exe next to Keep the Light.exe (or in a \"tools\" folder).")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	p, err := probeFile(ctx, ffprobe, s.Input)
	if err != nil {
		var no *unreadableVideo
		if errors.As(err, &no) {
			return failResult(no.Error())
		}
		return failResult("Could not read this file as video: " + err.Error())
	}
	p.fixFrameRate(ctx, ffprobe, s.Input)
	resp := map[string]any{
		"ok": true, "summary": p.Summary(), "kind": p.Kind(), "codec": p.Codec, "width": p.Width, "height": p.Height,
		"pixFmt": p.PixFmt, "duration": p.Duration, "hdr10plus": p.HDR10Plus, "hasMastering": p.Mastering != nil,
	}
	if p.CLL != nil {
		resp["cll"] = fmt.Sprintf("%d,%d", p.CLL.MaxCLL, p.CLL.MaxFALL)
	}
	if p.DV != nil {
		resp["dv"] = fmt.Sprintf("%d.%d", p.DV.Profile, p.DV.Compat)
		resp["dvProfile"] = p.DV.Profile
	}
	cfg, err := s.toConfig()
	if err != nil {
		resp["blocker"] = err.Error()
		return resp
	}
	if cfg.Output == "" {
		cfg.Output = "out.mkv"
	}
	plan, err := makePlan(cfg, p)
	if err != nil {
		resp["blocker"] = err.Error()
		return resp
	}
	if (cfg.Codec == "nvenc" || cfg.Codec == "qsv") && !cfg.CopyVideo { // a GPU encoder this PC does not have
		if ffmpeg, err := findTool("ffmpeg", ""); err == nil {
			if problem := encoderProblem(ctx, ffmpeg, cfg.Codec); problem != "" {
				resp["blocker"] = problem
				return resp
			}
		}
	}
	if ffmpeg, err := findTool("ffmpeg", ""); err == nil { // old TV material: check the picture for interlacing
		d := detectInterlace(ctx, ffmpeg, s.Input, p.Height, p.FieldOrder, p.Duration)
		applyDeinterlace(cfg, plan, d)
		if d.Interlaced {
			resp["interlaced"] = d.orderName()
		}
		if cfg.Crop && !cfg.CopyVideo { // 576p / 480p: are there black bars to cut?
			c := detectCrop(ctx, ffmpeg, s.Input, p.Width, p.Height, p.Duration)
			applyCrop(cfg, p, plan, c)
			if plan.CropW > 0 {
				resp["crop"] = fmt.Sprintf("%d×%d", plan.CropW, plan.CropH)
			} else if c == nil {
				resp["crop"] = ""
			}
		}
	}
	if t, err := probeTracks(ctx, ffprobe, s.Input); err != nil {
		resp["blocker"] = "Could not read the audio and subtitle tracks: " + err.Error()
		return resp
	} else {
		audio, subs, warns, err := selectTracks(cfg, t, isMP4(cfg.Output))
		if err != nil {
			resp["blocker"] = capitalize(err.Error())
			return resp
		}
		plan.Audio, plan.Subs = audio, subs
		w, notes := splitNotes(warns)
		plan.Warnings = append(plan.Warnings, w...)
		resp["notesInfo"] = notes
		resp["audioTracks"], resp["subTracks"] = trackList(t.Audio, true), trackList(t.Subs, false)
		resp["audioChoice"], resp["subChoice"] = audioChoice(audio), subChoice(subs)
		resp["meta"] = metaInfo(t)
		var size int64
		if st, err := os.Stat(s.Input); err == nil {
			size = st.Size()
			resp["fileSize"] = size
		}
		// subtitle files: the ones named after this video (offered once), and a check of each added one
		resp["foundSubs"] = findSubFiles(s.Input)
		var checks []map[string]any
		for _, e := range cfg.ExtSubs {
			_, cues, note, err := checkSubFile(e.Path)
			c := map[string]any{"path": e.Path, "cues": cues, "note": note}
			if err != nil {
				c["error"] = capitalize(err.Error())
				if resp["blocker"] == nil {
					resp["blocker"] = capitalize(err.Error()) + ". Remove it under Subtitles, or choose another file."
				}
			}
			checks = append(checks, c)
		}
		resp["extChecks"] = checks
		// the file's bitrate, shown all the time; and the target bitrate against it
		vb, exact := videoRate(p, t.Audio)
		resp["rates"] = map[string]any{"size": size, "total": p.TotalBps, "video": vb, "videoExact": exact}
		if cfg.Bitrate != "" && !cfg.CopyVideo {
			if tb, ok := parseBitrateBps(cfg.Bitrate); ok {
				if txt, warn := rateCompare(tb, vb, exact); txt != "" {
					resp["rateCompare"], resp["rateWarn"] = txt, warn
				}
			}
		}
		if p.Converted != "" { // Keep the Light's "already converted" tag
			resp["converted"] = p.Converted
		}
		// the new file's details for Plex-style names ("2160p.HEVC.DV.HDR10")
		ow, oh := plan.outSize(p)
		resp["plexDetails"] = plexDetails(ow, oh, plexHDR(p, plan, cfg.CopyVideo))
		// the Plex check: what would make Plex convert this file, and what the settings do about it
		src := plexSrcFromProbe(p, t, size)
		src.Interlaced = plan.Interlace != nil && plan.Interlace.Interlaced
		resp["plex"] = plexOutcome(src, plexAfter(src, cfg, plan), cfg)
	}
	if plan.UseDV { // a Dolby Vision job needs both tools to actually start; find out now, not halfway through
		for _, tool := range []string{"dovi_tool", "MP4Box"} {
			if _, err := findTool(tool, ""); err != nil {
				msg := "Keeping Dolby Vision needs " + tool + ", which is not installed. "
				if !strings.HasSuffix(err.Error(), "not found") {
					msg = "Keeping Dolby Vision needs " + tool + ", but " + err.Error() + ". "
				}
				resp["blocker"] = msg + `Set Dolby Vision to "Drop (plain HDR10)" to transcode without it.`
				return resp
			}
		}
	}
	if plan.needsOCR() { // PGS to SRT: Tesseract reads the pictures
		if tess, err := findTool("tesseract", ""); err == nil {
			seen := map[int]bool{}
			for _, sub := range plan.Subs {
				if sub.needsOCR() && !seen[sub.Src.N] {
					seen[sub.Src.N] = true
					if _, w := ocrLang(ctx, tess, sub.Src.Lang); w != "" {
						plan.Warnings = append(plan.Warnings, fmt.Sprintf("subtitle track %d (%s): %s", sub.Src.N, langName(sub.Src.Lang), w))
					}
				}
			}
		}
		if _, err := findTool("tesseract", ""); err != nil {
			resp["blocker"] = "Converting picture subtitles (PGS, VobSub) to SRT needs Tesseract OCR, which is not installed on this PC. " +
				"Install it (free, with its normal installer) and Keep the Light will find it, or set those subtitles to \"as is\"."
			resp["needTesseract"] = true
			return resp
		}
	}
	resp["mode"] = describeMode(cfg, plan)
	resp["modeText"] = friendlyMode(cfg, plan)
	if plan.Quality != nil {
		resp["quality"] = plan.Quality
	}
	if plan.ScaleW > 0 {
		resp["scaledTo"] = fmt.Sprintf("%d×%d", plan.ScaleW, plan.ScaleH)
	}
	warnings := append([]string{}, plan.Warnings...)
	if cfg.TargetBytes > 0 {
		// preview only: no slow audio measuring (DryRun), subtitles from a quick probe
		pcfg := *cfg
		pcfg.DryRun, pcfg.Ffprobe, pcfg.Input = true, ffprobe, s.Input
		pcfg.SizeFactor = g.renSizeFactor(s.Input)
		if note := scaleTarget(&pcfg); note != "" {
			resp["sizeFactorNote"] = note
		}
		var srcBytes int64
		if st, err := os.Stat(s.Input); err == nil {
			srcBytes = st.Size()
		}
		if sp, err := planSize(ctx, &pcfg, p, plan, srcBytes); err != nil {
			resp["blocker"] = err.Error()
		} else {
			resp["sizeText"] = sp.Describe()
			resp["sizeKbps"] = sp.VideoKbps
			resp["sizeExact"] = sp.AudioExact
			warnings = append(warnings, sp.Warnings...)
		}
	}
	resp["warnings"] = warnings
	return resp
}

func splitCRLF(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (g *guiServer) readOutput(j *job, r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	sc.Split(splitCRLF)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t")
		if line == "" {
			continue
		}
		now := g.clock()
		g.mu.Lock()
		if m := reTime.FindStringSubmatch(line); m != nil && strings.Contains(line, "frame=") {
			h, _ := strconv.ParseFloat(m[1], 64)
			mi, _ := strconv.ParseFloat(m[2], 64)
			s, _ := strconv.ParseFloat(m[3], 64)
			j.prog.frameLine(h*3600+mi*60+s, now)
			j.progress = line
		} else {
			if m := reStage.FindStringSubmatch(line); m != nil {
				j.stage = "Step " + m[1] + " of " + m[2] + ": " + m[3]
				j.prog.stageLine(line, now)
			} else if strings.HasPrefix(line, "Encoding") || strings.HasPrefix(line, "Copying") || strings.HasPrefix(line, "Reading subtitles") {
				j.stage = line
				j.prog.stageLine(line, now)
			}
			j.lines = append(j.lines, line)
			if len(j.lines) > 4000 {
				drop := len(j.lines) - 3000
				j.lines = j.lines[drop:]
				j.base += drop
			}
		}
		g.mu.Unlock()
	}
}

func (g *guiServer) status(since int) map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	j := g.job
	if j == nil {
		return map[string]any{"active": false, "queue": g.queueStatusLocked(), "open": g.takeInboxLocked()}
	}
	if since < j.base {
		since = j.base
	}
	var lines []string
	if since-j.base < len(j.lines) {
		lines = append(lines, j.lines[since-j.base:]...)
	}
	return map[string]any{
		"active": true, "running": j.running, "lines": lines, "next": j.base + len(j.lines),
		"progress": j.progress, "percent": j.prog.percent(), "eta": g.remainingLocked(g.clock()), "stage": j.stage, "exitCode": j.exitCode,
		"jobId": j.id, "queue": g.queueStatusLocked(), "title": g.titleLocked(g.clock()), "open": g.takeInboxLocked(),
		"canceled": j.canceled, "output": j.output, "paused": j.paused,
	}
}

func (g *guiServer) cancel() {
	g.mu.Lock()
	j := g.job
	if j != nil && j.running {
		j.canceled = true
		cmd, paused := j.cmd, j.paused
		g.mu.Unlock()
		if paused && cmd != nil && cmd.Process != nil {
			_ = suspendTree(cmd.Process.Pid, false) // let it run, so it can be stopped and tidy up
		}
		killTree(cmd)
		return
	}
	g.mu.Unlock()
}

// pauseJob freezes the running job where it is (pause) or lets it carry on
// (resume). The time spent paused does not count toward its speed and time left.
func (g *guiServer) pauseJob(pause bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	j := g.job
	if j == nil || !j.running || j.cmd == nil || j.cmd.Process == nil {
		return fmt.Errorf("nothing is running")
	}
	if j.paused == pause {
		return nil
	}
	if err := suspendTree(j.cmd.Process.Pid, pause); err != nil {
		return fmt.Errorf("could not %s: %v", map[bool]string{true: "pause", false: "resume"}[pause], err)
	}
	now := g.clock()
	if pause {
		j.paused, j.pausedAt = true, now
		return nil
	}
	away := now.Sub(j.pausedAt)
	j.paused = false
	j.prog.shift(away)
	for _, it := range g.q.items {
		if it.job == j && !it.started.IsZero() {
			it.started = it.started.Add(away)
		}
	}
	return nil
}

// cancelAndWait stops a running job and waits (up to timeout) until it has
// exited and its partial output is removed.
//
// It is used when the window closes: the queue is stopped too (otherwise the
// next file would start as the program exits), and the interrupted file goes
// back to waiting so it is remembered for next time.
func (g *guiServer) cancelAndWait(timeout time.Duration) {
	g.mu.Lock()
	g.q.stop, g.closing = true, true
	g.mu.Unlock()
	g.cancel()
	busy := func() bool { g.mu.Lock(); defer g.mu.Unlock(); return (g.job != nil && g.job.running) || g.q.running }
	for end := time.Now().Add(timeout); time.Now().Before(end) && busy(); {
		time.Sleep(100 * time.Millisecond)
	}
}

func (g *guiServer) reveal() {
	g.mu.Lock()
	var out string
	if g.job != nil {
		out = g.job.output
	}
	g.mu.Unlock()
	if out != "" {
		if _, err := os.Stat(out); err == nil {
			revealFile(out)
		}
	}
}

// friendlyMode says in plain words what the job will keep (for the window).
func friendlyMode(cfg *Config, plan *Plan) string {
	var s string
	switch {
	case cfg.MetaOnly:
		s = "Will copy every kept track unchanged and write the new metadata"
	case cfg.CopyVideo:
		s = "Will copy the video unchanged (its HDR stays as it is)"
	case plan.UseDV:
		s = "Will keep: Dolby Vision (profile " + plan.DVProfile + ") and the HDR10 information"
	case plan.UseHDR10Plus:
		s = "Will keep: HDR10+ (scene-by-scene) and the HDR10 information"
	case plan.Kind == "hdr10":
		s = "Will keep: the HDR10 information"
	case plan.Kind == "hlg":
		s = "Will keep: HLG"
	default:
		s = "Plain SDR video: no HDR to keep"
	}
	if plan.Deint != "" {
		s += "; " + deintText(plan, 0)
	}
	if plan.CropW > 0 {
		s += fmt.Sprintf("; black bars cropped (%d×%d picture)", plan.CropW, plan.CropH)
	}
	if plan.ScaleW > 0 && !cfg.CopyVideo {
		s += fmt.Sprintf("; resized to %dx%d", plan.ScaleW, plan.ScaleH)
	}
	return s
}
