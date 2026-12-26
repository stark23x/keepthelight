package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Audio and subtitle track selection.
//
// Either the user picked tracks for this file (Config.AudioSel / SubSel, from
// the window or -audio-tracks / -sub-tracks), or rules decide: languages to
// keep, dropping commentary tracks, forced subtitles only. Rules are what the
// queue uses, because every file has different tracks. Tracks are numbered
// from 1 within their kind (audio 1, 2, ...; subtitle 1, 2, ...), as the window
// shows them.

type srcTrack struct {
	N                   int // 1-based within its kind
	Codec, Profile      string
	Layout, Lang, Title string
	Channels            int
	BitRate             float64 // bits/s, 0 if unknown
	Bytes               int64   // from container statistics, 0 if unknown
	Frames              int64   // packets (subtitles shown, audio frames), from container statistics
	Empty               bool    // the container's statistics say the track holds nothing
	Disp                map[string]bool
}

func (t srcTrack) Default() bool { return t.Disp["default"] }
func (t srcTrack) Forced() bool  { return t.Disp["forced"] }

type Tracks struct {
	Audio, Subs []srcTrack
	Tags        map[string]string // the file's own tags (title, date, ...), keys in lower case
	Chapters    []chapter
	Covers      []cover // cover images (FFmpeg reads an MKV's cover as a picture stream)
	Attachments int     // other attachments (fonts...), mapped as "t"
}

type chapter struct {
	N          int
	Start, End float64 // seconds
	Title      string
}

type cover struct {
	VIndex         int // index among the file's video streams ("0:v:N")
	Filename, Mime string
	Codec          string
}

// trackSel is one chosen track: for audio, how to write it (Codec "copy" or
// an encoder, "" = the general audio setting); for subtitles, its forced flag.
type trackSel struct {
	N        int    `json:"n"`
	Codec    string `json:"codec,omitempty"`
	Bitrate  string `json:"bitrate,omitempty"`
	Channels string `json:"channels,omitempty"` // converted audio: "orig", "5.1" or "stereo"; "" = the general setting
	Forced   bool   `json:"forced,omitempty"`
	SRT      string `json:"srt,omitempty"` // subtitles: "replace" (convert to SRT) or "add" (an SRT copy next to it)
}

type outAudio struct {
	Src      srcTrack
	Why      string // why the rules chose this ("already compatible")
	Codec    string // "copy" or an ffmpeg encoder
	Bitrate  string // for converted tracks
	Channels int    // >0: mixed down to this many channels
	Filter   string // the downmix, when the source layout is a known one
	Default  bool
	Title    string // replaces the source title when it describes the old format
	Meta     *TrackMeta
}

type outSub struct {
	Src             srcTrack
	Default, Forced bool
	Codec           string // ffmpeg subtitle codec for the output container ("copy", "srt", "mov_text")
	Meta            *TrackMeta
	ToSRT           bool    // converted to text (ASS/SSA by FFmpeg, PGS by OCR)
	Added           bool    // an SRT copy next to the original track
	Title           string  // replaces the source title (the copy's "… (SRT)")
	SRTFile         string  // PGS read by OCR, or an added file: the subtitle file (set when the job runs)
	Rebuilt         bool    // an ASS track whose lines were put right first (asstext.go): SRTFile is that file
	input           int     // ... and its input number in the final command
	External        bool    // a subtitle file of the user's own, added (extsubs.go)
	ExtPath         string  // ... the file
	Offset          float64 // ... moved by this many seconds
	seek            float64 // ... a test: read from here (its start), so the test's clock and the file's agree
}

// ---------- probing ----------

func probeTracks(ctx context.Context, ffprobe, path string) (*Tracks, error) {
	out, err := toolCommand(ctx, ffprobe, "-v", "error", "-show_entries",
		"stream=codec_type,codec_name,profile,channels,channel_layout,bit_rate:stream_tags:stream_disposition:format_tags:chapter=start_time,end_time:chapter_tags",
		"-of", "json", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe (tracks) failed: %w", err)
	}
	return parseTracks(out)
}

func parseTracks(data []byte) (*Tracks, error) {
	var j struct {
		Streams []struct {
			Type     string            `json:"codec_type"`
			Codec    string            `json:"codec_name"`
			Profile  string            `json:"profile"`
			Channels int               `json:"channels"`
			Layout   string            `json:"channel_layout"`
			BitRate  string            `json:"bit_rate"`
			Tags     map[string]string `json:"tags"`
			Disp     map[string]int    `json:"disposition"`
		} `json:"streams"`
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
		Chapters []struct {
			Start string            `json:"start_time"`
			End   string            `json:"end_time"`
			Tags  map[string]string `json:"tags"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, err
	}
	t := &Tracks{Tags: map[string]string{}}
	for k, v := range j.Format.Tags {
		t.Tags[strings.ToLower(k)] = v
	}
	for i, c := range j.Chapters {
		ch := chapter{N: i + 1}
		ch.Start, _ = strconv.ParseFloat(c.Start, 64)
		ch.End, _ = strconv.ParseFloat(c.End, 64)
		for k, v := range c.Tags {
			if strings.EqualFold(k, "title") {
				ch.Title = v
			}
		}
		t.Chapters = append(t.Chapters, ch)
	}
	vIndex := 0
	for _, s := range j.Streams {
		tag := func(name string) string {
			for k, v := range s.Tags {
				if strings.EqualFold(k, name) {
					return v
				}
			}
			return ""
		}
		switch s.Type {
		case "video":
			if s.Disp["attached_pic"] == 1 {
				t.Covers = append(t.Covers, cover{VIndex: vIndex, Filename: tag("filename"), Mime: tag("mimetype"), Codec: s.Codec})
			}
			vIndex++
			continue
		case "attachment":
			t.Attachments++
			continue
		case "audio", "subtitle":
		default:
			continue
		}
		tr := srcTrack{Codec: s.Codec, Profile: s.Profile, Channels: s.Channels, Layout: s.Layout, Disp: map[string]bool{}}
		hasStats := false
		tr.BitRate, _ = strconv.ParseFloat(s.BitRate, 64)
		for k, v := range s.Tags {
			uk := strings.ToUpper(k)
			switch {
			case uk == "LANGUAGE":
				tr.Lang = v
			case uk == "TITLE":
				tr.Title = v
			case strings.HasPrefix(uk, "NUMBER_OF_BYTES"):
				tr.Bytes, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				hasStats = true
			case strings.HasPrefix(uk, "NUMBER_OF_FRAMES"):
				tr.Frames, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				hasStats = true
			case strings.HasPrefix(uk, "BPS") && tr.BitRate == 0:
				tr.BitRate, _ = strconv.ParseFloat(strings.TrimSpace(v), 64)
			}
		}
		for k, v := range s.Disp {
			if v == 1 {
				tr.Disp[k] = true
			}
		}
		// MKV files made by mkvmerge (and most tools) record each track's size: a track with no
		// data at all can make FFmpeg fail partway through the encode, so it is left out
		tr.Empty = hasStats && tr.Frames == 0 && tr.Bytes == 0
		if s.Type == "audio" {
			tr.N = len(t.Audio) + 1
			t.Audio = append(t.Audio, tr)
		} else {
			tr.N = len(t.Subs) + 1
			t.Subs = append(t.Subs, tr)
		}
	}
	return t, nil
}

// ---------- describing ----------

var codecNames = map[string]string{
	"truehd": "TrueHD", "eac3": "E-AC-3", "ac3": "AC-3", "dts": "DTS", "aac": "AAC", "flac": "FLAC", "opus": "Opus",
	"libopus": "Opus", "mp3": "MP3", "vorbis": "Vorbis", "alac": "ALAC", "mlp": "MLP",
	"hdmv_pgs_subtitle": "PGS", "subrip": "SRT", "srt": "SRT", "ass": "ASS", "ssa": "SSA", "dvd_subtitle": "VobSub",
	"dvb_subtitle": "DVB", "mov_text": "MP4 text", "webvtt": "WebVTT", "text": "text",
}

func codecName(t srcTrack) string {
	n := codecNames[t.Codec]
	switch {
	case strings.HasPrefix(t.Codec, "pcm_"):
		n = "PCM"
	case t.Codec == "dts" && t.Profile != "" && t.Profile != "DTS":
		n = t.Profile // DTS-HD MA, DTS:X ...
	case n == "":
		n = t.Codec
	}
	if strings.Contains(strings.ToLower(t.Profile), "atmos") {
		n += " Atmos"
	}
	return n
}

func layoutName(t srcTrack) string {
	l := t.Layout
	if i := strings.Index(l, "("); i > 0 {
		l = l[:i] // 5.1(side) -> 5.1
	}
	switch {
	case l == "mono" || (l == "" && t.Channels == 1):
		return "mono"
	case l == "stereo" || (l == "" && t.Channels == 2):
		return "stereo"
	case l != "":
		return l
	case t.Channels > 0:
		return fmt.Sprintf("%d ch", t.Channels)
	}
	return ""
}

// describe is the one-line description the window shows for a track.
func describe(t srcTrack, audio bool) string {
	parts := []string{langName(t.Lang)}
	if audio {
		parts = append(parts, strings.TrimSpace(codecName(t)+" "+layoutName(t)))
	} else {
		parts = append(parts, codecName(t))
	}
	if t.Title != "" {
		parts = append(parts, "“"+t.Title+"”")
	}
	var flags []string
	// default and forced are not listed: the window shows them as controls
	for _, f := range []struct{ key, text string }{{"hearing_impaired", "SDH"}, {"comment", "commentary"}} {
		if t.Disp[f.key] {
			flags = append(flags, f.text)
		}
	}
	if len(flags) > 0 {
		parts = append(parts, strings.Join(flags, ", "))
	}
	if t.Empty {
		parts = append(parts, "EMPTY (no content)")
	}
	return strings.Join(parts, " · ")
}

// isCommentary: flagged as a commentary, or called one in its title.
func isCommentary(t srcTrack) bool {
	if t.Disp["comment"] {
		return true
	}
	low := strings.ToLower(t.Title)
	for _, w := range []string{"comment", "kommentar", "commento", "comentario", "commentaire"} {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// ---------- languages ----------

// languages maps the ways a language is written (ISO 639-1, both ISO 639-2
// forms, the English name) to one key.
var languages = map[string][]string{
	"eng": {"en", "english"}, "jpn": {"ja", "japanese"}, "fre": {"fr", "fra", "french"}, "ger": {"de", "deu", "german"},
	"spa": {"es", "spanish", "castilian"}, "ita": {"it", "italian"}, "por": {"pt", "portuguese"}, "rus": {"ru", "russian"},
	"chi": {"zh", "zho", "chinese", "mandarin", "cantonese"}, "kor": {"ko", "korean"}, "dut": {"nl", "nld", "dutch"},
	"swe": {"sv", "swedish"}, "dan": {"da", "danish"}, "nor": {"no", "nob", "nno", "nb", "nn", "norwegian"},
	"fin": {"fi", "finnish"}, "pol": {"pl", "polish"}, "cze": {"cs", "ces", "czech"}, "hun": {"hu", "hungarian"},
	"tur": {"tr", "turkish"}, "ara": {"ar", "arabic"}, "heb": {"he", "hebrew"}, "hin": {"hi", "hindi"},
	"tha": {"th", "thai"}, "gre": {"el", "ell", "greek"}, "ukr": {"uk", "ukrainian"}, "rum": {"ro", "ron", "romanian"},
	"bul": {"bg", "bulgarian"}, "hrv": {"hr", "croatian"}, "srp": {"sr", "serbian"}, "slv": {"sl", "slovenian"},
	"slo": {"sk", "slk", "slovak"}, "ice": {"is", "isl", "icelandic"}, "ind": {"id", "indonesian"}, "may": {"ms", "msa", "malay"},
	"vie": {"vi", "vietnamese"}, "tam": {"ta", "tamil"}, "tel": {"te", "telugu"}, "per": {"fa", "fas", "persian", "farsi"},
	"cat": {"ca", "catalan"}, "baq": {"eu", "eus", "basque"}, "glg": {"gl", "galician"}, "est": {"et", "estonian"},
	"lav": {"lv", "latvian"}, "lit": {"lt", "lithuanian"}, "fil": {"tl", "tgl", "filipino", "tagalog"},
	"afr": {"af", "afrikaans"}, "alb": {"sq", "sqi", "albanian"}, "amh": {"am", "amharic"}, "arm": {"hy", "hye", "armenian"},
	"aze": {"az", "azerbaijani"}, "bel": {"be", "belarusian"}, "ben": {"bn", "bengali", "bangla"}, "bos": {"bs", "bosnian"},
	"bur": {"my", "mya", "burmese"}, "geo": {"ka", "kat", "georgian"}, "guj": {"gu", "gujarati"}, "kan": {"kn", "kannada"},
	"kaz": {"kk", "kazakh"}, "khm": {"km", "khmer"}, "kur": {"ku", "kurdish"}, "lao": {"lo", "lao"}, "lat": {"la", "latin"},
	"mac": {"mk", "mkd", "macedonian"}, "mal": {"ml", "malayalam"}, "mar": {"mr", "marathi"}, "mon": {"mn", "mongolian"},
	"nep": {"ne", "nepali"}, "pan": {"pa", "punjabi"}, "pus": {"ps", "pashto"}, "sin": {"si", "sinhala"},
	"som": {"so", "somali"}, "swa": {"sw", "swahili"}, "tib": {"bo", "bod", "tibetan"}, "urd": {"ur", "urdu"},
	"uzb": {"uz", "uzbek"}, "wel": {"cy", "cym", "welsh"}, "gle": {"ga", "irish"}, "gla": {"gd", "gaelic", "scottish gaelic"},
	"epo": {"eo", "esperanto"}, "yid": {"yi", "yiddish"}, "zul": {"zu", "zulu"}, "xho": {"xh", "xhosa"},
	"ltz": {"lb", "luxembourgish"}, "mlt": {"mt", "maltese"}, "fao": {"fo", "faroese"}, "tat": {"tt", "tatar"},
	"kir": {"ky", "kyrgyz"}, "tgk": {"tg", "tajik"}, "tuk": {"tk", "turkmen"}, "hat": {"ht", "haitian creole"},
	"haw": {"hawaiian"}, "mao": {"mi", "mri", "maori"}, "nav": {"nv", "navajo"},
}

// dialectNames are names for codes that are kept apart from their main
// language (Cantonese and Mandarin are both Chinese, but "one track per
// language" must not treat them as the same), and for the special codes.
var dialectNames = map[string]string{
	"yue": "Cantonese", "cmn": "Mandarin", "nan": "Min Nan", "hak": "Hakka", "wuu": "Wu", "hsn": "Xiang",
	"zxx": "No language", "mul": "Several languages", "mis": "Other language", "sgn": "Sign language",
	"ase": "American Sign Language", "bfi": "British Sign Language",
}

var langKeys = func() map[string]string {
	m := map[string]string{}
	for k, alts := range languages {
		m[k] = k
		for _, a := range alts {
			m[a] = k
		}
	}
	return m
}()

// langKey normalises a language ("en", "eng", "en-US", "English") for comparing.
func langKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexAny(s, "-_"); i > 0 {
		s = s[:i]
	}
	if k, ok := langKeys[s]; ok {
		return k
	}
	return s
}

func langName(code string) string {
	k := langKey(code)
	if k == "" || k == "und" {
		return "Unknown language"
	}
	if n, ok := dialectNames[k]; ok {
		return n
	}
	if alts, ok := languages[k]; ok {
		n := alts[len(alts)-1]
		for _, a := range alts {
			if len(a) > 3 { // the English name
				n = a
				break
			}
		}
		return strings.ToUpper(n[:1]) + n[1:]
	}
	return code
}

// parseLangs reads a list like "eng, jpn" or "English Japanese". Empty = all.
func parseLangs(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '/' }) {
		if k := langKey(f); k != "" && k != "all" {
			out = append(out, k)
		}
	}
	return out
}

// langMatch: no list keeps every language; a track without a language is
// kept too (there is no telling what it is, and losing it would be worse).
func langMatch(langs []string, lang string) bool {
	k := langKey(lang)
	if len(langs) == 0 || k == "" || k == "und" {
		return true
	}
	for _, l := range langs {
		if l == k {
			return true
		}
	}
	return false
}

// ---------- choosing ----------

// mp4Audio reports whether MP4 can hold a copy of this audio codec.
func mp4Audio(codec string) bool {
	switch codec {
	case "aac", "ac3", "eac3", "mp3", "alac", "flac", "opus":
		return true
	}
	return false
}

// autoBitrate is used for a converted track when no bitrate was chosen.
func autoBitrate(codec string, channels int) string {
	surround := channels > 2
	switch codec {
	case "eac3":
		if surround {
			return "640k"
		}
		return "224k"
	case "ac3":
		if surround {
			return "640k"
		}
		return "192k"
	case "aac":
		if channels > 6 {
			return "512k"
		} else if surround {
			return "384k"
		}
		return "192k"
	case "libopus":
		if channels > 6 {
			return "384k"
		} else if surround {
			return "256k"
		}
		return "128k"
	}
	return "" // flac: lossless, no bitrate
}

// outChannels is how many channels a converted track gets: the source's,
// unless mixed down to 5.1 or stereo (only ever down). AC-3 and E-AC-3 hold at
// most 5.1, so 7.1 is always mixed down for them.
func outChannels(codec, want string, src int) int {
	ch := src
	switch want {
	case "5.1":
		ch = min(ch, 6)
	case "stereo":
		ch = min(ch, 2)
	}
	if (codec == "ac3" || codec == "eac3") && ch > 6 {
		ch = 6
	}
	return ch
}

func outLayout(a outAudio) string {
	switch {
	case a.Channels == 6:
		return "5.1"
	case a.Channels == 2:
		return "stereo"
	}
	return layoutName(a.Src)
}

// downmix returns the ffmpeg filter that mixes a known layout down to 5.1 or
// stereo the conventional way:
//
//	7.1 -> 5.1:    fronts, centre and LFE unchanged; each surround = side + rear at -3 dB
//	-> stereo:     left = FL + centre at -3 dB + surround(s) at -3 dB (7.1: side and rear at -6 dB each); LFE left out
//
// The mix is done in floating point and a transparent limiter catches the
// rare peak that would clip when channels add up. "" = no known recipe (ffmpeg's
// own downmix is used).
//
// The 5.1 surround pair is labelled the way the target format expects:
// "side" for AC-3, E-AC-3 and FLAC, "back" for AAC and Opus (the same
// speakers; the encoders only accept their own label).
func downmix(src srcTrack, out int, codec string) string {
	l := src.Layout
	var pan string
	switch {
	case out == 6 && l == "7.1" && (codec == "aac" || codec == "libopus"):
		pan = "pan=5.1|FL=FL|FR=FR|FC=FC|LFE=LFE|BL=0.707*SL+0.707*BL|BR=0.707*SR+0.707*BR"
	case out == 6 && l == "7.1":
		pan = "pan=5.1(side)|FL=FL|FR=FR|FC=FC|LFE=LFE|SL=0.707*SL+0.707*BL|SR=0.707*SR+0.707*BR"
	case out == 2 && l == "7.1":
		pan = "pan=stereo|FL=FL+0.707*FC+0.5*SL+0.5*BL|FR=FR+0.707*FC+0.5*SR+0.5*BR"
	case out == 2 && l == "5.1(side)":
		pan = "pan=stereo|FL=FL+0.707*FC+0.707*SL|FR=FR+0.707*FC+0.707*SR"
	case out == 2 && l == "5.1":
		pan = "pan=stereo|FL=FL+0.707*FC+0.707*BL|FR=FR+0.707*FC+0.707*BR"
	default:
		return ""
	}
	return "aformat=sample_fmts=fltp," + pan + ",alimiter=limit=0.97:level=false:latency=true"
}

// retitle: a converted track whose title names the old format ("TrueHD 7.1
// Atmos") gets a title naming the new one, so players do not mislabel it.
func retitle(a outAudio) string {
	low := strings.ToLower(a.Src.Title)
	for _, w := range []string{"truehd", "dts", "atmos", "flac", "pcm", "lpcm", "dolby digital", "e-ac-3", "eac3", "ac-3", "ac3", "aac", "7.1", "5.1", "stereo", "2.0"} {
		if strings.Contains(low, w) {
			return strings.TrimSpace(codecNames[a.Codec] + " " + outLayout(a))
		}
	}
	return ""
}

// selectTracks decides which tracks go into the output and how.
func selectTracks(cfg *Config, t *Tracks, mp4 bool) (audio []outAudio, subs []outSub, warns []string, err error) {
	if t == nil {
		t = &Tracks{}
	}
	warn := func(f string, a ...any) { warns = append(warns, fmt.Sprintf(f, a...)) }
	general := cfg.Audio
	if general == "" {
		general = "copy"
	}

	// audio
	want := map[int]string{} // channels chosen per kept track ("" = the general setting)
	if cfg.AudioSel != nil {
		seen := map[int]bool{}
		for _, s := range cfg.AudioSel {
			if s.N < 1 || s.N > len(t.Audio) {
				return nil, nil, nil, fmt.Errorf("audio track %d does not exist in this file (it has %d)", s.N, len(t.Audio))
			}
			if seen[s.N] {
				continue
			}
			seen[s.N] = true
			if t.Audio[s.N-1].Empty {
				warn("audio track %d is empty; keeping it can make FFmpeg fail partway through (drop it if that happens)", s.N)
			}
			codec := s.Codec
			if codec == "" {
				codec = general
			}
			audio = append(audio, outAudio{Src: t.Audio[s.N-1], Codec: codec, Bitrate: s.Bitrate})
			want[len(audio)-1] = s.Channels
		}
		if len(audio) == 0 && len(t.Audio) > 0 {
			warn("no audio track is kept: the output will be silent")
		}
	} else {
		for _, a := range t.Audio {
			if a.Empty {
				warns = append(warns, fmt.Sprintf("note: audio track %d is empty (it holds no sound), so it is left out", a.N))
				continue
			}
			if langMatch(cfg.AudioLangs, a.Lang) && !(cfg.DropCommentary && isCommentary(a)) {
				audio = append(audio, outAudio{Src: a, Codec: general})
			}
		}
		if cfg.AudioOnePerLang != "" {
			audio = onePerLanguage(audio, cfg.AudioOnePerLang, cfg.AddCompatAudio)
		}
		if general != "copy" && !cfg.ConvertCompatible && !cfg.MetaOnly {
			for i := range audio {
				if fitsAlready(cfg, audio[i].Src, general) {
					audio[i].Codec, audio[i].Why = "copy", "already compatible"
				}
			}
		}
		if len(audio) == 0 && len(t.Audio) > 0 { // never leave a file silent by accident
			keep := t.Audio[0]
			for _, a := range t.Audio {
				if a.Default() {
					keep = a
					break
				}
			}
			audio = append(audio, outAudio{Src: keep, Codec: general})
			warn("no audio track matches the chosen languages, so audio track %d (%s) is kept", keep.N, langName(keep.Lang))
		}
	}
	for i := range audio {
		a := &audio[i]
		if cfg.MetaOnly {
			a.Codec = "copy" // nothing is re-encoded
			if mp4 && !mp4Audio(a.Src.Codec) {
				return nil, nil, nil, fmt.Errorf("audio track %d (%s) cannot be stored in MP4, and metadata only does not convert audio. Choose MKV, or drop the track", a.Src.N, codecName(a.Src))
			}
		}
		if mp4 && a.Codec == "copy" && !mp4Audio(a.Src.Codec) {
			a.Codec, a.Bitrate = "eac3", ""
			warn("audio track %d (%s) cannot be stored in MP4, so it is converted to E-AC-3 (choose MKV to keep it as it is)", a.Src.N, codecName(a.Src))
		}
		if a.Codec != "copy" {
			w := want[i]
			if w == "" {
				w = cfg.AudioChannels
			}
			if ch := outChannels(a.Codec, w, a.Src.Channels); a.Src.Channels > 0 && ch < a.Src.Channels {
				a.Channels, a.Filter = ch, downmix(a.Src, ch, a.Codec)
			}
			if a.Bitrate == "" {
				a.Bitrate = cfg.AudioBitrate
			}
			if a.Bitrate == "" {
				ch := a.Src.Channels
				if a.Channels > 0 {
					ch = a.Channels
				}
				a.Bitrate = autoBitrate(a.Codec, ch)
			}
			if a.Codec == "flac" {
				a.Bitrate = ""
			}
			a.Title = retitle(*a)
		}
	}
	if len(audio) > 0 {
		def := -1
		if cfg.AudioDefault > 0 {
			for i, a := range audio {
				if a.Src.N == cfg.AudioDefault {
					def = i
				}
			}
			if def < 0 {
				warn("audio track %d was chosen as the default but is not kept", cfg.AudioDefault)
			}
		}
		if def < 0 {
			for i, a := range audio {
				if a.Src.Default() {
					def = i
					break
				}
			}
		}
		if def < 0 {
			def = 0
		}
		audio[def].Default = true
		if cfg.AddCompatAudio {
			audio, warns = addCompatibleAudio(cfg, audio, def, warns)
		}
	}

	// subtitles
	var srtMode []string // per chosen track: "", "replace" or "add"
	if cfg.SubSel != nil {
		seen := map[int]bool{}
		for _, s := range cfg.SubSel {
			if s.N < 1 || s.N > len(t.Subs) {
				return nil, nil, nil, fmt.Errorf("subtitle track %d does not exist in this file (it has %d)", s.N, len(t.Subs))
			}
			if !seen[s.N] {
				seen[s.N] = true
				if t.Subs[s.N-1].Empty {
					warn("subtitle track %d is empty; keeping it can make FFmpeg fail partway through (drop it if that happens)", s.N)
				}
				subs = append(subs, outSub{Src: t.Subs[s.N-1], Forced: s.Forced})
				srtMode = append(srtMode, s.SRT)
			}
		}
	} else if cfg.SubMode != "none" {
		for _, s := range t.Subs {
			if s.Empty {
				warns = append(warns, fmt.Sprintf("note: subtitle track %d is empty (it holds no subtitles), so it is left out", s.N))
				continue
			}
			if cfg.SubNameMode != "" && len(cfg.SubNameWords) > 0 && nameMatches(s, cfg.SubNameWords) != (cfg.SubNameMode == "keep") {
				continue
			}
			if langMatch(cfg.SubLangs, s.Lang) && (cfg.SubMode != "forced" || s.Forced()) {
				subs = append(subs, outSub{Src: s, Forced: s.Forced()})
				srtMode = append(srtMode, cfg.SubsToSRT)
			}
		}
	}
	subs, warns = convertSubs(cfg, subs, srtMode, mp4, cfg.SubSel != nil, warns)
	kept := subs[:0]
	for _, s := range subs {
		if s.ToSRT {
			s.Codec = map[bool]string{true: "mov_text", false: "srt"}[mp4]
			kept = append(kept, s)
			continue
		}
		codec, ok, w := subCodec(s.Src, mp4)
		if w != "" {
			warns = append(warns, w)
		}
		if ok {
			s.Codec = codec
			kept = append(kept, s)
		}
	}
	subs = kept
	switch {
	case cfg.SubDefault > 0:
		found := false
		for i := range subs {
			if subs[i].Src.N == cfg.SubDefault && !subs[i].Added {
				subs[i].Default, found = true, true
			}
		}
		if !found {
			warn("subtitle track %d was chosen as the default but is not kept", cfg.SubDefault)
		}
	case cfg.SubDefault == 0:
		for i := range subs {
			if subs[i].Src.Default() && !subs[i].Added {
				subs[i].Default = true
				break
			}
		}
	} // -1: no default subtitle
	for i := range audio {
		if audio[i].Meta = cfg.Meta.track("a", audio[i].Src.N); audio[i].Meta != nil && audio[i].Meta.Title != nil {
			audio[i].Title = "" // the user's name wins over the automatic one
		}
	}
	for i := range subs {
		subs[i].Meta = cfg.Meta.track("s", subs[i].Src.N)
	}
	subs, w := addExtSubs(cfg, subs, mp4) // the user's own subtitle files, after the file's own
	warns = append(warns, w...)
	if cfg.FillFromNames { // before naming, so the names use what was filled in
		warns = append(warns, fillFromNames(audio, subs, cfg.SubSel == nil)...)
	}
	if cfg.NameTracks {
		nameUntitled(audio, subs)
	}
	return audio, subs, warns, nil
}

// srtKind says how a subtitle track can become SRT: "text" (ASS/SSA, by
// FFmpeg), "ocr" (PGS or VobSub, read by Tesseract) or "" (not needed or not possible).
func srtKind(codec string) string {
	switch strings.ToLower(codec) {
	case "ass", "ssa":
		return "text"
	case "hdmv_pgs_subtitle", "dvd_subtitle":
		return "ocr"
	}
	return ""
}

// convertSubs applies "convert to SRT": the track itself becomes SRT
// ("replace"), or an SRT copy follows it ("add"). In MP4, where ASS turns into
// plain text anyway and PGS cannot be kept, a copy would only repeat it, so
// "add" converts the track itself there.
func convertSubs(cfg *Config, subs []outSub, modes []string, mp4, explicit bool, warns []string) ([]outSub, []string) {
	out := make([]outSub, 0, len(subs))
	for i, s := range subs {
		m := ""
		if i < len(modes) {
			m = modes[i]
		}
		kind := srtKind(s.Src.Codec)
		switch {
		case m == "":
		case cfg.MetaOnly:
			if explicit {
				warns = append(warns, fmt.Sprintf("subtitle track %d: metadata only copies every track as it is, so it is not converted to SRT", s.Src.N))
			}
			m = ""
		case kind == "":
			if explicit && !textSubs[strings.ToLower(s.Src.Codec)] {
				warns = append(warns, fmt.Sprintf("subtitle track %d (%s) cannot be converted to SRT (only ASS/SSA, PGS and VobSub can); it is kept as it is", s.Src.N, codecName(s.Src)))
			}
			m = ""
		case mp4:
			m = "replace"
		}
		switch m {
		case "replace":
			s.ToSRT = true
			out = append(out, s)
		case "add":
			out = append(out, s)
			c := s
			c.ToSRT, c.Added, c.Default = true, true, false
			c.Title = "SRT"
			if s.Src.Title != "" {
				c.Title = s.Src.Title + " (SRT)"
			}
			out = append(out, c)
		default:
			out = append(out, s)
		}
		if m != "" && kind == "ocr" {
			warns = append(warns, fmt.Sprintf("note: subtitle track %d (%s pictures) is read as text with Tesseract OCR", s.Src.N, codecName(s.Src)))
		}
	}
	return out, warns
}

// subCodec picks how a subtitle track is written to the output container.
//
//	MKV: text tracks are copied, except mov_text (MP4's format) which MKV cannot
//	     store, so it is converted to SubRip. Bitmap tracks (PGS, VobSub) are copied.
//	MP4: text tracks become mov_text (styling is lost for ASS); bitmap tracks
//	     cannot be stored and are dropped.
func subCodec(s srcTrack, mp4 bool) (codec string, ok bool, warn string) {
	c := strings.ToLower(s.Codec)
	switch {
	case mp4 && textSubs[c]:
		if c == "ass" || c == "ssa" {
			warn = fmt.Sprintf("subtitle track %d (%s) is converted to plain MP4 text; styling is lost (use MKV to keep it)", s.N, c)
		}
		return "mov_text", true, warn
	case mp4:
		return "", false, fmt.Sprintf("subtitle track %d (%s) cannot be stored in MP4 and is dropped (use MKV to keep it)", s.N, codecName(s))
	case c == "mov_text" || c == "text":
		return "srt", true, ""
	}
	return "copy", true, "" // unknown but non-MP4 target: let MKV try; a bad track is reported by ffmpeg
}

// ---------- ffmpeg arguments ----------

// disposition writes a track's flags as an absolute value, so it works with
// every FFmpeg version: the source's other flags (SDH, commentary...) are
// kept, default and forced are set as chosen.
func disposition(src map[string]bool, def, forced, setForced bool) string {
	var flags []string
	for k, v := range src {
		if v && k != "default" && !(setForced && k == "forced") {
			flags = append(flags, k)
		}
	}
	if def {
		flags = append(flags, "default")
	}
	if setForced && forced {
		flags = append(flags, "forced")
	}
	if len(flags) == 0 {
		return "0"
	}
	sort.Strings(flags)
	return strings.Join(flags, "+")
}

// audioArgs maps and encodes the chosen audio tracks of input number `in`.
func audioArgs(audio []outAudio, in int) []string {
	var a []string
	for n, t := range audio {
		a = append(a, "-map", fmt.Sprintf("%d:a:%d", in, t.Src.N-1), fmt.Sprintf("-c:a:%d", n), t.Codec)
		if t.Codec != "copy" && t.Bitrate != "" {
			a = append(a, fmt.Sprintf("-b:a:%d", n), t.Bitrate)
		}
		switch {
		case t.Filter != "":
			a = append(a, fmt.Sprintf("-filter:a:%d", n), t.Filter)
		case t.Channels > 0:
			a = append(a, fmt.Sprintf("-ac:a:%d", n), strconv.Itoa(t.Channels)) // unusual layout: ffmpeg's own downmix
		}
		if t.Title != "" {
			a = append(a, fmt.Sprintf("-metadata:s:a:%d", n), "title="+t.Title)
		}
		a = append(a, trackMetaArgs(t.Meta, fmt.Sprintf("a:%d", n))...)
		a = append(a, fmt.Sprintf("-disposition:a:%d", n), disposition(withFlags(t.Src.Disp, t.Meta), t.Default, false, false))
	}
	return a
}

// subtitleArgs maps the chosen subtitle tracks of input number `in`.
func subtitleArgs(subs []outSub, in int) []string {
	var a []string
	for n, s := range subs {
		from := fmt.Sprintf("%d:s:%d", in, s.Src.N-1)
		if s.needsOCR() || s.External || s.Rebuilt {
			from = fmt.Sprintf("%d:s:0", s.input) // the SRT read from the pictures, the added file, or the lines put right
		}
		a = append(a, "-map", from, fmt.Sprintf("-c:s:%d", n), s.Codec,
			fmt.Sprintf("-disposition:s:%d", n), disposition(withFlags(s.Src.Disp, s.Meta), s.Default, s.Forced, true))
		if s.needsOCR() || s.External || s.Rebuilt { // a separate file has no language or name: the original's (or the chosen ones)
			a = append(a, fmt.Sprintf("-metadata:s:s:%d", n), "language="+orUnd(s.Src.Lang))
			if s.Src.Title != "" && s.Title == "" {
				a = append(a, fmt.Sprintf("-metadata:s:s:%d", n), "title="+s.Src.Title)
			}
		}
		if s.Title != "" {
			a = append(a, fmt.Sprintf("-metadata:s:s:%d", n), "title="+s.Title)
		}
		a = append(a, trackMetaArgs(s.Meta, fmt.Sprintf("s:%d", n))...)
	}
	return a
}

// ---------- command line ----------

// parseAudioSel reads -audio-tracks: "all" (nil), "none" (empty), or a list
// like "1,2:eac3,3:aac:192k".
func parseAudioSel(s string) ([]trackSel, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "all":
		return nil, nil
	case "none":
		return []trackSel{}, nil
	}
	sel := []trackSel{}
	for _, item := range strings.Split(s, ",") {
		f := strings.Split(strings.TrimSpace(item), ":")
		n, err := strconv.Atoi(f[0])
		if err != nil || n < 1 {
			return nil, fmt.Errorf("bad audio track %q (use numbers like 1,2:eac3,3:aac:192k)", item)
		}
		t := trackSel{N: n}
		if len(f) > 1 {
			c, ok := audios[f[1]]
			if !ok {
				return nil, fmt.Errorf("unknown audio format %q for track %d (copy, aac, eac3, ac3, flac, opus)", f[1], n)
			}
			t.Codec = c
		}
		for _, x := range f[min(2, len(f)):] { // a bitrate and/or channels, in either order
			switch {
			case x == "5.1" || x == "stereo" || x == "orig":
				t.Channels = x
			case reBitrate.MatchString(x) && t.Bitrate == "":
				t.Bitrate = x
			default:
				return nil, fmt.Errorf("bad setting %q for audio track %d (a bitrate like 640k, or 5.1 / stereo)", x, n)
			}
		}
		if len(f) > 4 || (t.Codec == "copy" && len(f) > 2) {
			return nil, fmt.Errorf("bad audio track %q", item)
		}
		sel = append(sel, t)
	}
	return sel, nil
}

// parseSubSel reads -sub-tracks: "all" (nil), "none" (empty), or "1,3:forced".
func parseSubSel(s string) ([]trackSel, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "all":
		return nil, nil
	case "none":
		return []trackSel{}, nil
	}
	sel := []trackSel{}
	for _, item := range strings.Split(s, ",") {
		f := strings.Split(strings.TrimSpace(item), ":")
		n, err := strconv.Atoi(f[0])
		if err != nil || n < 1 || len(f) > 3 {
			return nil, fmt.Errorf("bad subtitle track %q (use numbers like 1,3:forced,4:srt)", item)
		}
		t := trackSel{N: n}
		for _, x := range f[1:] {
			switch {
			case x == "forced" && !t.Forced:
				t.Forced = true
			case x == "srt" && t.SRT == "":
				t.SRT = "replace"
			case x == "srt+" && t.SRT == "":
				t.SRT = "add"
			default:
				return nil, fmt.Errorf("bad subtitle track %q (after the number: forced, srt or srt+)", item)
			}
		}
		sel = append(sel, t)
	}
	return sel, nil
}

func audioSelString(sel []trackSel) string {
	if sel == nil {
		return "all"
	}
	if len(sel) == 0 {
		return "none"
	}
	var p []string
	for _, t := range sel {
		s := strconv.Itoa(t.N)
		if t.Codec != "" {
			c := t.Codec
			if c == "libopus" {
				c = "opus"
			}
			s += ":" + c
			if t.Bitrate != "" {
				s += ":" + t.Bitrate
			}
			if t.Channels != "" {
				s += ":" + t.Channels
			}
		}
		p = append(p, s)
	}
	return strings.Join(p, ",")
}

func subSelString(sel []trackSel) string {
	if sel == nil {
		return "all"
	}
	if len(sel) == 0 {
		return "none"
	}
	var p []string
	for _, t := range sel {
		s := strconv.Itoa(t.N)
		if t.Forced {
			s += ":forced"
		}
		switch t.SRT {
		case "replace":
			s += ":srt"
		case "add":
			s += ":srt+"
		}
		p = append(p, s)
	}
	return strings.Join(p, ",")
}

// chooseTracks reads the file's tracks and fills in plan.Audio and plan.Subs.
func chooseTracks(ctx context.Context, ffprobe string, cfg *Config, plan *Plan) error {
	t, err := probeTracks(ctx, ffprobe, cfg.Input)
	if err != nil {
		return fmt.Errorf("could not read the audio and subtitle tracks: %w", err)
	}
	audio, subs, warns, err := selectTracks(cfg, t, isMP4(cfg.Output))
	if err != nil {
		return err
	}
	plan.Audio, plan.Subs, plan.Src = audio, subs, t
	w, notes := splitNotes(warns)
	plan.Warnings = append(plan.Warnings, w...)
	plan.Notes = append(plan.Notes, notes...)
	if cfg.Meta != nil && cfg.Meta.Cover != "" && isMP4(cfg.Output) {
		plan.Warnings = append(plan.Warnings, "a cover image can only be stored in MKV; it is left out of the MP4")
	}
	return nil
}

// ---------- for the window ----------

func trackList(ts []srcTrack, audio bool) []map[string]any {
	out := []map[string]any{}
	for _, t := range ts {
		m := map[string]any{"n": t.N, "desc": describe(t, audio), "codec": t.Codec, "lang": t.Lang, "title": t.Title,
			"default": t.Default(), "forced": t.Forced(), "commentary": isCommentary(t), "channels": t.Channels,
			"sdhFlag": t.Disp["hearing_impaired"], "commentFlag": t.Disp["comment"], "empty": t.Empty}
		if t.Title != "" && nativeOnly(t.Title, t.Lang) {
			m["nativeName"] = true // named only in its own language: it gets the English name
		}
		if l, comm, sdh, forced := nameDetails(t.Title); t.Title != "" { // what "fill in from names" would add
			if l != "" && missingLang(t.Lang) {
				m["nameLang"], m["nameLangName"] = l, langName(l)
			}
			m["nameFlags"] = map[string]bool{"commentary": comm && audio && !t.Disp["comment"], "sdh": sdh && !audio && !t.Disp["hearing_impaired"],
				"forced": forced && !audio && !t.Forced()}
		}
		if audio {
			m["mp4ok"] = mp4Audio(t.Codec)
		} else {
			m["mp4ok"] = textSubs[strings.ToLower(t.Codec)]
			m["srtKind"] = srtKind(t.Codec)
		}
		out = append(out, m)
	}
	return out
}

// audioChoice / subChoice are what was decided, for the window to show.
func audioChoice(audio []outAudio) map[string]any {
	sel, def := []map[string]any{}, 0
	for _, a := range audio {
		c := a.Codec
		if c == "libopus" {
			c = "opus"
		}
		ch := "orig"
		if a.Channels == 6 {
			ch = "5.1"
		} else if a.Channels == 2 {
			ch = "stereo"
		}
		sel = append(sel, map[string]any{"n": a.Src.N, "codec": c, "bitrate": a.Bitrate, "channels": ch, "name": a.Title, "why": a.Why})
		if a.Default {
			def = a.Src.N
		}
	}
	return map[string]any{"tracks": sel, "default": def}
}

func subChoice(subs []outSub) map[string]any {
	sel, def := []map[string]any{}, -1
	for i, s := range subs {
		if s.Added {
			continue
		}
		m := map[string]any{"n": s.Src.N, "forced": s.Forced, "name": s.Title}
		if s.ToSRT {
			m["srt"] = "replace"
		} else if i+1 < len(subs) && subs[i+1].Added && subs[i+1].Src.N == s.Src.N {
			m["srt"] = "add"
		}
		sel = append(sel, m)
		if s.Default {
			def = s.Src.N
		}
	}
	return map[string]any{"tracks": sel, "default": def}
}

// validChannels: "" (the general setting), "5.1", "stereo", and for one track also "orig".
func validChannels(s string, perTrack bool) bool {
	return s == "" || s == "5.1" || s == "stereo" || (perTrack && s == "orig")
}

// compatibleCodecs play on practically every TV, streamer and phone.
var compatibleCodecs = map[string]bool{"ac3": true, "eac3": true, "aac": true}

// addCompatibleAudio: when none of the kept tracks is in a format every player
// can play (only TrueHD or DTS, say), an E-AC-3 copy of the main track is added
// right after it. The original stays, for players that can play it.
func addCompatibleAudio(cfg *Config, audio []outAudio, main int, warns []string) ([]outAudio, []string) {
	for _, a := range audio {
		c := a.Codec
		if c == "copy" {
			c = a.Src.Codec
		}
		if compatibleCodecs[c] {
			return audio, warns // there is one already
		}
	}
	src := audio[main].Src
	if cfg.MetaOnly {
		return audio, append(warns, "no compatible audio track is added: metadata only does not convert audio")
	}
	add := outAudio{Src: src, Codec: "eac3"}
	if ch := outChannels("eac3", "", src.Channels); src.Channels > 0 && ch < src.Channels {
		add.Channels, add.Filter = ch, downmix(src, ch, "eac3")
	}
	ch := src.Channels
	if add.Channels > 0 {
		ch = add.Channels
	}
	add.Bitrate = autoBitrate("eac3", ch)
	add.Title = strings.TrimSpace("E-AC-3 " + outLayout(add) + " (compatible copy)")
	out := append(append(append([]outAudio{}, audio[:main+1]...), add), audio[main+1:]...)
	return out, append(warns, fmt.Sprintf("note: adds an %s copy of audio track %d (%s), for TVs and streamers that cannot play it", add.Title[:len(add.Title)-len(" (compatible copy)")], src.N, codecName(src)))
}

// fitsAlready: a track the rules would convert that already plays everywhere
// (AC-3, E-AC-3, AAC), has no more channels than the rules allow, and is no
// bigger than the rules' bitrate: it is copied instead (nothing to gain).
func fitsAlready(cfg *Config, src srcTrack, codec string) bool {
	if !compatibleCodecs[src.Codec] {
		return false
	}
	switch cfg.AudioChannels {
	case "5.1":
		if src.Channels > 6 {
			return false
		}
	case "stereo":
		if src.Channels > 2 {
			return false
		}
	}
	if src.BitRate <= 0 {
		return true // unknown: AC-3, E-AC-3 and AAC are small anyway
	}
	ch := src.Channels
	if want := outChannels(codec, cfg.AudioChannels, src.Channels); want > 0 && want < ch {
		ch = want
	}
	target := cfg.AudioBitrate
	if target == "" {
		target = autoBitrate(codec, ch)
	}
	bps, ok := parseBitrateBps(target)
	return !ok || src.BitRate <= bps*1.05
}

// splitNotes separates information ("note: ...") from warnings.
func splitNotes(warns []string) (w, notes []string) {
	for _, s := range warns {
		if strings.HasPrefix(s, "note: ") {
			notes = append(notes, strings.TrimPrefix(s, "note: "))
		} else {
			w = append(w, s)
		}
	}
	return w, notes
}

func orUnd(lang string) string {
	if lang == "" {
		return "und"
	}
	return lang
}
