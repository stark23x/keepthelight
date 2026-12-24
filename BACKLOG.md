# Keep the Light: feature backlog

The working list of feature ideas. Claude reads it before every build and builds what is under "Requested for the
next build". Shipped features move to "Done" with their version number. Nothing is built until the owner says
"build".

## Requested for the next build

- **Old XviD/DivX files decode on the processor** (requested 14 December 2026). An XviD AVI with "packed B-frames"
  (`Forensic Files - S06E30 - Shopping Spree.avi`, mpeg4 ASP 528×396, NVENC on the laptop) crawled at about 1% of
  normal speed with GPU decoding on and light noise reduction, so the time left showed thousands of minutes; the other
  files in the queue ran normally, so the card was fine. Fix: for MPEG-4 Part 2 (XviD/DivX) sources, decode on the
  processor automatically (and unpack packed B-frames with `mpeg4_unpack_bframes`), with a plain log line saying why.
  The owner re-ran the file with GPU decoding off and it worked (24 December 2026). Why is not certain: D3D11 has no
  XviD decoder as far as we know, so FFmpeg may have been falling back to the processor anyway. Check that when building.
- **Catch an encode that has nearly stopped** (same request). If a file runs at a tiny fraction of normal speed for a
  few minutes, stop it and try again with GPU decoding off, instead of leaving it running for days; say so in the log
  and the queue.
- **Broadcast recordings labelled at their field rate** (requested 19 December 2026). A 1080i UK broadcast recording
  (`Unacceptable.S02E01.1080p.H265.mkv`, really H.264, field-coded, "50 fps, 1k tbn", top field first; NVENC target
  1 GB on the laptop) holds 25 frames a second but is labelled 50. Two effects:
  - the thorough check said "the picture stops early: 0:22:12 of frames in a file 0:44:24 long" (frames ÷ 50); the
    owner checked the file plays in step to the end, so it was a false alarm. Fix: measure by the last frame's time,
    not frames ÷ the labelled rate (`deepcheck.go`, `outFPS`);
  - NVENC planned its bitrate for 50 frames a second and got 25, so the video came out at about 1.5 Mbps instead of
    2.8 (598 MB for a 1 GB target, "41.6% under"). Fix: spot a frame rate that is twice the real one (packets vs
    frames, or avg vs r_frame_rate) and give the encoder the real rate, so size targets are met.
- **Say what the interlace check found** (same request). The log said nothing about interlacing for that file,
  though it is labelled interlaced: the check ran and judged it not interlaced (or could not tell), silently. Log
  one line either way ("checked: looks progressive (N of M frames combed)" / "could not check").
- **Spot video that cannot be read, before starting** (requested 22 December 2026). `The Mick.S01E05.1080p.H265.mkv`
  has an encrypted (copy-protected) picture: the video track is `encv` ("Video: none (encv / 0x76636E65), none"), so
  FFmpeg has no decoder for it. Keep the Light copied all 741 MB to the PC and started the encode before failing. Fix:
  when a file is checked (added to the queue) and again before any copy, a video track with no known codec is marked as
  a problem. For `encv` say "The picture in this file is encrypted (copy-protected), so it can't be converted"; for
  others, that FFmpeg does not know the format. Never offer to unlock it.
- **Do not blame the graphics driver when FFmpeg refuses a file** (same request). Exit status 0xffffffea is -22
  ("Invalid argument"), an ordinary FFmpeg error, but the log said "FFmpeg crashed while encoding with NVENC ... usually
  the graphics driver". Fix: `crashed()` / `hwCrashError` (`gpustuck.go`) only for real crash codes (such as
  0xC0000005), not small negative FFmpeg codes; otherwise show FFmpeg's own reason.

## Ideas raised, not yet requested

None at the moment.

## Done

- 1.50.0: TVDB as the lookup agent, chosen per show: a TMDB | TVDB switch on every queued episode and in the "Which one?" window, remembered per show (`tvAgents`); a show on TVDB gets its name, year, poster, episode titles and numbers (aired order), dates, descriptions and NFO from TVDB (`tvdbDetails`, `fileTVDB`); the Plex names tab follows. Episode file names never carried an ID tag (only films have `{tmdb-…}`), so there was none to swap.
- 1.49.0: TVDB with the owner's own key and subscriber PIN (Credential Manager, Check in ⚙ Settings): TMDB, TVDB (aired order) and TVmaze numberings compared side by side on the Plex names tab and chosen per show and season (`tvdb.go`, `compareAll`, `altFill`); TVDB asked before TVmaze when TMDB lacks an episode; credited in About. Fix: a season TMDB lacks no longer stops the TVmaze / TVDB fill.
- 1.48.0: sound sync check (`avsync.go`: each kept track's start against the picture compared with the original, more than 45 ms reported; an added compatible track cross-correlated with its kept source at three points, more than 10 ms reported); "Same tracks for this show" / "Same tracks for all" on queued episodes (items carry `showKey` / `show`).
- 1.47.1: Browse windows in a helper process (`-dialog-helper`), so a crashing File Explorer add-on (ExplorerPatcher) only closes the Browse window, with a message; the owner window is re-enabled; one at a time; in-process fallback on one dedicated STA thread, and a failed COM set-up is no longer ignored.
- 1.47.0: Start menu shortcut made by Keep the Light (first start; ⚙ Settings Add/Remove; follows the copy last opened; removal remembered); working locally, the thorough and Plex checks read the local file before the copy back, and the copy back is proved by SHA-256 (once more if it differs, then the local file is kept).
- 1.46.0: NFO file for Plex beside each new file with a TMDB / TVmaze match (films and episodes, doubles one block each; no cast, no tvshow.nfo; never overwrites; setting `nfoFiles`); QuickSync widths a multiple of 16 (`alignForQSV`); a plain message when a hardware encode crashes; a × on every pop-up notice.
- 1.45.0: every kind of HDR in Plex-style names (`DV`, then `HDR10Plus` / `HDR10` / `HDR` for HLG; profile 5 only `DV`), for new files and the Plex names tab; copied video follows the source.
- 1.44.2: profiles no longer lost (preference limit 8 KB → 1 MB; a failed profile save is shown); when the graphics card stops responding ("no encode device", MFX session errors) the job waits 30 s and tries once more, then the queue pauses on that file with a plain message (encode, start-up encoder check, Aim for quality); CLI icon checked (both exes carry the new icon; Windows' icon cache) and `ie4uinit.exe -show` added to the README.
- 1.44.1: new logo ("B2 · Kept light, film strip"): icon, header and About box; `res/mkicon.py` draws every size from `res/keepthelight.svg`; GitHub header at the top of the README.
- 1.44.0: "This is animation" (under Video, kept in profiles): x265 animation tune and 8 B-frames; NVENC B-frames as references, longer look ahead and temporal AQ, QuickSync more B-frames (each tried first, fullest set the card takes); offer to tick it when TMDB or TVmaze lists a title as animation; `-animation`.
- 1.43.1: Tidy up originals pairs files by Keep the Light's mark and length when the names differ (Plex-style names); episode number decides in season folders; "not sure" pairs left alone; clearer "nothing found" message.
- 1.43.0: Keep this PC awake for the whole queue run (network copies, gaps, Plex), released while paused; "and keep the screen on", on to begin with on Modern Standby PCs such as the laptop.
- 1.42.0: Aim for quality (VMAF search per film) and "Find the right setting" advice (Convert tab and Library scan); Tidy up originals (Recycle Bin, or "(original)" with undo); optional thorough check of new files (a PC setting); a report after every queue run; Plex told after Rename now and Undo.
- 1.41.0: Appearance: System / Dark / Light and accent colours (Blue, Teal, Purple, Pink, Red); every page colour a variable; title bar follows (DWM).
- 1.40.1: Dolby Vision profile 8.6 (and other profile 8 labels on an HDR10 picture) converted to 8.1 with dovi_tool mode 2; a clear message for labels that cannot be handled.
- 1.40.0: Library scan "Sort by"; added subtitle files cut to a 30-second test's stretch; Dolby Vision box kept in MP4 (`-strict unofficial`, `dvh1`); copied video checked ("HDR kept" / what was lost).
- 1.39.0: TVmaze as a fallback when TMDB has nothing (show or episode), TVmaze results in the searches, a visible per-season TVmaze status; audio rule "Copy tracks that are already compatible" (on); best + the file's own compatible track kept together.
- 1.38.0: TVmaze as a second opinion for TV episode numbers (compare, choose per show and season, titles from TVmaze, remembered; setting to turn off; credited in About).
- 1.37.1: red "Clear the queue" button; MP4Box `:dvp=` when GPAC knows it (else `:dv-profile=`); dovi_tool's "Reordering metadata" lines hidden.
- 1.37.0: Library scan results kept until the next scan (saved, shown with their date, gone/changed files marked, Clear results).
- 1.36.1: faster Dolby Vision profile 5 conversion: Vulkan device matched to the encoder; GPU decoding (on the graphics card, or copied back) used only after a 48-frame check against processor decoding on the file itself, with fallback during the job.
- 1.36.0: Dolby Vision profile 5 converted (colours to HDR10 with libplacebo on the graphics card; Dolby Vision 8.1 kept, or dropped); HDR10 information read from the Dolby Vision data; stale Dolby Vision labels removed when Dolby Vision is dropped.
- 1.35.1: Dolby Vision picture and sound stored together (no more black picture on streaming players); every new file checked and remuxed if needed; Library scan finds and fixes (remux) older files, plus `-fix-interleave`; a Dolby Vision label without Dolby Vision data no longer fails the job; no false "Interlaced video" warning after smooth-motion deinterlacing.
- 1.35.0: double episodes (read S05E09-E10; mark or spot doubles/splits on the Plex names tab; season renumbered without overwriting, undoable); target file size follows double episodes.
- 1.34.0: your own subtitle files (added as tracks, found by name, encoding fixed, timing offset); VobSub to SRT; the file's bitrate always shown with a target comparison.
- 1.33.2: pop-ups always kept inside the window; right-click menu placed correctly at any text size.
- 1.33.1: fixed the full-GPU path failing on full-range files (skips them, checks with the job's colour options, retries the normal way on failure).
- 1.33.0: uses the whole window (two-column Convert tab when wide, full-width lists), Text size setting with Ctrl +/−/0, window remembers its size and place.
- 1.32.0: Plex names tab (a file renamer for the queue and added folders: Rename now with subtitle files, Undo last rename, Rename log, Use for the converted files; folders never renamed).
- 1.31.0: track names in English instead of the language's own script, more language names (yue, cmn and others); track names follow through a series in the queue; new README "New since version 1.27" section.
- 1.30.0: Plex-style names in the dotted format with resolution, HEVC and HDR kind (Plex matching to be confirmed by the owner on real files).
- 1.29.0: already-converted tag; Plex refresh; schedule and watch folder; failure logs.
- 1.28.0: optional Plex-style names with Review names; fill in track details from names; TMDB logo; no work folders kept when nothing was finished; a second try for unreadable Dolby Vision data.
- 1.27.0: TMDB "Which one?" window; crop black bars (576p and 480p only).
- 1.26.0: Pause / Resume; Stop after this file; move a queued file to the top or bottom.
- 1.25.1: fixed the 30-second test of MP4 files with text subtitles.
- 1.25.0: TMDB: match one file by hand, the rest of that title follows (remembered; Settings can forget).
- 1.24.1: the queue hint no longer flickers (UI-7); Start no longer also adds (UI-4); UI-12 tighter spacing. To undo
  UI-4 or UI-7, revert both commits with that number.
- 1.24.0: deinterlace (automatic, from the picture); queue estimates for short files; Browse remembers the last
  folder; layout and UI changes UI-1 to UI-11, each its own commit so any one can be reverted alone (`git revert`
  the commit titled "UI-n: …", then a patch release).
- 1.23.0: Plex check when files are added (settings-aware, a summary on the Queue tab, and a check of each finished
  file); 576p and 480p resolutions.
- 1.22.0: empty subtitle/audio tracks left out automatically; Skip Plex extras in the library scan; right-click
  Cut/Copy/Paste/Select all; queued file logs scroll again, with a Copy log button.
- 1.21.0: batch and per-file progress on the Queue tab (time left for the batch and the running file, estimates for
  waiting files, time taken for finished ones).
- 1.20.1: releases built on GitHub with the current Go; `govulncheck` passes.
- 1.20.0:
  - **Queue:** Clear the queue; back to the Queue tab after Edit; "Same tracks for others".
  - **Track rules:** one audio track per language; subtitles kept or dropped by name.
  - **Track naming:** untitled tracks named from what they are.
  - **TMDB:** lookup for the queue and the library scan; a language setting; the key in Credential Manager.
  - **Profiles:** `-profile` on the command line; MKV/MP4 saved in profiles.
  - **Other:** Tesseract language hint; SHA-256 checksums; govulncheck on GitHub.
- 1.19.x: ASS and PGS subtitles to SRT (PGS by Tesseract OCR); clearer Tesseract warnings; retry when another
  program has a file open.
- 1.18.x: new layout (tabs, Start bar always visible, ⚙ Settings).
- 1.17.0: metadata lookup on TMDB.
- 1.16.0: library scan, compatible audio track rule, work locally.
- 1.15.0: full-GPU path for NVENC and QuickSync, space saved.
- Earlier versions are in `CHANGELOG.md`.
