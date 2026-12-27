# Changelog

All notable changes to Keep the Light. Newest first.

## Versioning

Keep the Light uses [semantic versioning](https://semver.org): **MAJOR.MINOR.PATCH**.

- **PATCH** (1.0.0 → 1.0.1): bug fixes only; same options, same behaviour otherwise.
- **MINOR** (1.0.1 → 1.1.0): new features or options; existing command lines and settings keep working.
- **MAJOR** (1.1.0 → 2.0.0): changes that break existing use (removed or renamed options, different defaults
  that change the output).

The version lives in one place, the `VERSION` file. To release:

1. Change `VERSION`.
2. Add a `## X.Y.Z - date` entry at the top of this list (the tests fail if it is missing).
3. Run `go generate` (stamps the version into the exe's file properties).
4. Run `build.cmd`.

## 1.51.0 - 2026-12-27

- **New: choose a show's episode order.** Until now, the season and episode in a file's name were always taken as
  the aired order. Many files are numbered another way: anime straight through with no seasons (absolute order,
  S01E153), or a series as on its DVDs. Each show now has two choices:
  - **Files use**: the order your files are numbered in now.
  - **Name as**: the order the new names should use. Set this to the order Plex uses for the show.

  Keep the Light finds the episode by the first order and gives it the second order's number. The title, date,
  description, file name and NFO all follow.
- **Where to choose.** Beside the **TMDB | TVDB** switch on every episode in the queue, in the "Which one?" window,
  and at the top of the Plex names tab. It is one choice per show, remembered, and every waiting episode of the show
  is looked up again when you change it. ⚙ Settings has a default (Aired, DVD or Absolute) for shows you have not set.
- **The orders offered are the ones the show has.** On TVDB: its DVD, absolute and alternate orders. On TMDB: its
  episode groups, by name. Absolute is always offered: when a show has no absolute order of its own, the aired
  episodes are counted straight through. When a show has no such order, the aired order is used and the row says so.
- **Files with only an episode number are now recognised.** "Show - 153", "Show E153" and "Show Episode 153" are read
  as episodes in absolute order, and "Show S2 - 05" as season 2, episode 5. Episode numbers over 999 are read too.
  A film named this way ("Title - 12", with no year after the number) is now taken for an episode: add its year.
- Double and split episode marks, and the per-season TVDB / TVmaze numbering, apply only to shows in aired order.
- Fix: the Plex-style name of a double episode from TVDB or TVmaze no longer repeats "(Parts 1 & 2)".

## 1.50.2 - 2026-12-26

- **Subtitles no longer vanish when some older ASS files are converted to SRT.** Some old files (a Bleach set, for
  one) store each subtitle line in a shortened way that FFmpeg misreads, so the new subtitle track came out empty or
  nearly empty. Keep the Light now spots this and puts the lines right first. The same goes for MP4 files and for ASS
  files you add yourself. **Convert affected files again from the originals to get their subtitles back.**
- **A warning when converted subtitles come out empty,** or with less than half of the original's lines.
- **The thorough check no longer says "sound stops at …" when it does not.** If it cannot find the sound near the end
  of the file, it now reads the whole track instead of guessing. Sound that ends early in the original too is not
  reported.
- **The thorough check no longer reports "non monotonically increasing dts".** This harmless message appeared for files
  labelled with a slightly wrong frame rate.

## 1.50.1 - 2026-12-24

- **Broadcast recordings hit their target size.** Some are labelled with twice their real frame rate ("50 fps" for 25
  frames a second), so the encoder planned for twice the frames and the file came out at about half the size asked
  for. Keep the Light now looks at the frames and tells the encoder the real rate.
- **The thorough check no longer says "the picture stops early" about those files.** It now goes by the time of the
  last frame.
- **Copy-protected video is spotted first.** A file whose picture is encrypted is marked as a problem when the queue
  checks it, with a plain message, instead of being copied and then failing.
- **An encode that has nearly stopped is ended.** After four minutes at a tiny fraction of normal speed it is stopped
  and tried again with GPU decoding off. If it crawls again, the file fails and the queue goes on. Pauses do not count.
- **Old XviD and DivX files are always decoded by the processor,** which reads them quickly. One had crawled with GPU
  decoding on.
- **The log says what the interlace check found,** also when nothing had to be done.
- **The graphics driver is only blamed for real crashes.** When FFmpeg refuses a file, the message now gives FFmpeg's
  own reason.

## 1.50.0 - 2026-12-09

- **Look a show up on TVDB instead of TMDB.** With a TVDB key in ⚙ Settings, every episode in the queue has a
  **Look up on TMDB | TVDB** switch, and so does the "Which one?" window. Press **TVDB** and the whole show is looked
  up there from then on: its name, year and poster, and each episode's title, number (TVDB's aired order), date,
  description and NFO details. Every waiting episode of the show is looked up again at once, the choice is
  remembered, and the Plex names tab follows it. **TMDB** switches it back; nothing of the other source is left on a
  file. When several shows on TVDB share a name, "Which one?" asks once and lists TVDB's shows. In 1.49.0 TVDB could
  only be chosen for a season's numbering, and only where the sources disagreed, which was easy to miss.
- TVDB's aired order is now asked for by name (it was the series' default order, which is nearly always the same); a
  show's episode list is read from TVDB once, not once per season.
- **Look up metadata on TMDB** (Queue tab) is now **Look up metadata**, and **Look up on TMDB** (Plex names tab) is
  **Look up**, as shows on TVDB are looked up there.

## 1.49.0 - 2026-12-09

- **TVDB, with your own key.** ⚙ Settings has boxes for a TVDB API key and subscriber PIN, with **Check**; both are
  kept in Windows' Credential Manager. With them, the Plex names tab compares each season's numbering on TMDB, TVDB
  (its aired order, as Plex's TVDB ordering uses) and TVmaze, shows the three side by side where they disagree, and
  lets you choose per show and season; **Use TVDB's numbering** gives the files TVDB's episode titles (and NFO
  details) by their own numbers. When TMDB has the show but not an episode, TVDB is asked before TVmaze. Films stay
  on TMDB. TVDB is credited in About.
- **Fixed:** when TMDB had a show but not the season at all, TVmaze could not fill the episode in either (it stopped
  at TMDB's missing season poster); the show's own poster is used instead.

## 1.48.0 - 2026-12-06

- **Sound sync is checked.** Every new file is checked that each sound track starts at the same moment, against the
  picture, as in the original; a move of more than about one frame is a warning naming the track ("sound track 2
  starts 250 ms later"). An added compatible track is also compared with the track it was made from, by its sound
  waves at three points in the film. This runs with the other quick checks, on this PC before any copy back. It cannot
  tell whether the original itself was out of sync.
- **Same tracks for this show.** On a queued episode, **Same tracks for this show** gives its track choices and names
  only to the other waiting episodes of the same show; **Same tracks for all** still gives them to every waiting file.
  Films keep the one **Same tracks for others** button.

## 1.47.1 - 2026-11-28

- **Browse can no longer crash Keep the Light.** Windows loads File Explorer's add-ons into any program that opens an
  Open or Save window, and a faulty one crashed Keep the Light now and then when choosing a file (here it was
  ExplorerPatcher's "Register as shell extension"). Each Browse window now opens in a small helper of its own: if an
  add-on crashes it, only the Browse window closes, with a message saying how to find the add-on in Event Viewer, and
  Keep the Light and its queue carry on. Only one Browse window opens at a time.

## 1.47.0 - 2026-11-27

- **Start menu shortcut.** Keep the Light stays portable (no installer), but the first time its window opens it puts a
  "Keep the Light" shortcut in your Start menu. **⚙ Settings → Start menu** adds or removes it; once removed, it is
  not put back. If you unzip a new version somewhere else, the shortcut follows the copy you open.
- **Working locally: checks before the copy back, and the copy is proved.** The thorough check and the Plex check now
  read the new file on this PC, before it is copied back, instead of reading the copy over the network. The copy on
  the network drive is then read back once and its fingerprint (SHA-256) compared with the file made here; a copy
  that does not match is made once more, and if it still does not, the file made here is kept and the log says so.

## 1.46.0 - 2026-11-22

- **NFO file for Plex** (new, under Files: **NFO file for Plex after a TMDB match**, remembered). Each new file with a
  TMDB or TVmaze match gets an NFO beside it with the same name, which Plex reads (Plex Media Server 1.43.1 on, with
  the "Plex NFO Movie" or "Plex NFO Series" agent). Films: title, plot, tagline, date, US rating, TMDB rating, genres,
  studios, countries, collection, director, writers, TMDB and IMDb numbers. Episodes: title, season, episode, plot, air
  date, director, writers; a double episode gets one block per episode. No cast (Plex fills in its own, with photos),
  no `tvshow.nfo`, and an NFO already there is never replaced.
- **QuickSync no longer crashes on some picture sizes.** Intel's encoder works in blocks of 16 pixels and could crash
  (exit status 0xc0000005) on a width such as 626 (crop + 480p of a 720p film). With QuickSync the width is now a
  multiple of 16: resized pictures take the nearest (626×480 becomes 624×480, a change nobody sees), cropped ones keep
  a sliver more of the frame. Other encoders are unchanged.
- **When a graphics-card encode crashes**, the message now says so in plain words and suggests x265 or another size,
  instead of only "ffmpeg.exe failed: exit status 0xc0000005".
- **Pop-up notices have a × to close them** (top right). They still fade by themselves, and clicking one still closes
  it too.

## 1.45.0 - 2026-11-21

- **Plex-style names show every kind of HDR** a file has, not just one. In this order: `DV` (Dolby Vision), then
  `HDR10Plus` (HDR10+), `HDR10`, or `HDR` (HLG, the broadcast kind: easier to recognise than "HLG"). For example
  `Movie (2020).2160p.HEVC.DV.HDR10.mkv` and `TV Show (2021).S01E01.Episode Name.1080p.HEVC.DV.HDR.mkv`. Dolby Vision
  profile 5, which has no HDR picture of its own, is just `DV`. This applies to new files (Convert tab and queue) and
  to the Plex names tab; files named before with a single tag (or `HDR10+`, `HLG`) now show up there as "would be
  renamed". With "Copy video untouched" the name follows the source's HDR.

## 1.44.2 - 2026-11-20

- **Profiles are no longer lost.** All profiles are saved together, and that save was limited to 8 KB, so from about
  the 12th profile on every new profile, update, rename or delete was silently thrown away when Keep the Light closed.
  The limit is now about 1 MB (hundreds of profiles), and if a profile change ever cannot be saved, the window says so
  and suggests exporting them.
- **When the graphics card stops responding,** the queue pauses instead of failing every file left. If NVENC or
  QuickSync suddenly refuses to start an encode ("no encode device"), although it worked a moment before, Keep the
  Light waits 30 seconds and tries once more. If the card still does not answer, the file goes back to waiting with a
  plain message (restarting Windows usually fixes the card), the "something failed" sound plays, and the queue stops
  there; press Start to carry on. The same applies to the start-up check of the encoder and to Aim for quality.
- README: after updating, File Explorer can keep showing the old icon for a while; `ie4uinit.exe -show` refreshes it.

## 1.44.1 - 2026-11-19

- **New logo.** Two strips of film with a point of light held between them: the light kept while the video
  changes around it. It replaces the bulb in the program's icon (taskbar, Start menu, File Explorer), in the
  window's header and in the About box. At the smallest sizes the film strips are drawn without their sprocket
  holes, so the icon stays clean in the title bar and taskbar.

## 1.44.0 - 2026-11-19

- **This is animation** (under Video, and in profiles, so an "Anime" profile can switch it on). For anime and
  cartoons, which are flat colour and clean lines, with each drawing often held for a few frames:
  - **x265** uses its animation tune (fewer bits for fine texture, more for clean edges and flat colour) and up to
    8 B-frames (frames that reuse the ones around them). In a test on a cartoon-like clip the file came out about a
    quarter smaller at the same quality setting.
  - **NVENC** uses B-frames (also as references), a longer look ahead and AQ that follows motion; **QuickSync** uses
    more B-frames, placed where they help. Not every graphics card can do all of this (NVENC on a GTX 10-series
    has no B-frames in HEVC), so Keep the Light tries the options first and uses all that the card takes. The log
    says what was used.
  - After **TMDB** (or TVmaze) fills in a title it lists as animation, Keep the Light offers to tick the box. It
    never ticks it by itself.
  - Command line: `-animation`.

## 1.43.1 - 2026-11-17

- Fixed: **Tidy up originals** found nothing when the converted copy had a different name from the original (a
  Plex-style name such as "The Mandela Effect (2019).1080p.HEVC.{tmdb-491037}.mkv" next to
  "The.Mandela.Effect.2019.1080p.AMZN.WEB-DL…mkv"), which is most of a Plex library. Pairs are now also found by
  what is in the files: a video Keep the Light converted (it marks every file it makes) is paired with the one
  other video in its folder that has the same length, whatever the names. In a season folder, where episodes can
  be the same length, the episode number decides. When two files could be the original, the copy is listed as
  "not sure" and left alone.
- When nothing is found, the message now says how many folders were looked through, and to tick "Include
  subfolders" when only one was.

## 1.43.0 - 2026-11-17

- **Keep this PC awake while converting** (⚙ Settings → While converting, on to begin with). The PC stays awake
  from Start until the whole queue is done. Before, it was only kept awake while each file was actually being
  converted, so it could go to sleep while a file was copied over the network, during the quality search,
  between files, or while the result was copied back and Plex was told. Pausing the queue lets the PC sleep
  again. Turned off, nothing keeps the PC awake (not even during a conversion).
- **…and keep the screen on.** Most newer laptops use "Modern Standby": when the screen goes dark, Windows stops
  programs, so a conversion stopped even though the PC looked awake. Keeping the screen on is the only way to
  prevent that. Keep the Light finds out whether the PC works this way and turns this on to begin with there (and
  off elsewhere). The brightness can be turned right down. Closing the lid or pressing the power button still puts
  the PC to sleep: Windows does not let a program stop that.

## 1.42.0 - 2026-11-16

- **Aim for quality (VMAF).** A fourth way to choose quality, next to Constant quality, Target bitrate and Target
  file size: say how good the picture should look, and Keep the Light finds the setting for each film.
  - **VMAF** is a 0–100 score of how close a converted picture looks to the original, made to match what viewers
    see. The choices are **Excellent** (97: hard to tell from the original), **Very good** (95: looks the same in
    normal viewing), **Good** (93: small losses if you look closely), or your own number.
  - **How it works:** before a film is converted, three 10-second stretches (at 20%, 50% and 80% of the film) are
    converted at a few different settings with your encoder, and each is scored against the original. The film is
    judged by its hardest stretch. The lowest setting that reaches your score is used, usually after 3 or 4 tries,
    which adds a few minutes. An easy film comes out small; a grainy one gets the space it needs.
  - **It never makes the file bigger than the original:** if the setting would, a smaller one is used and the log
    says so.
  - **Films that cannot reach the score:** grain and noise limit how high a film can score. Then the setting that
    comes within a point of the best possible is used, instead of a huge file for no visible gain.
  - Works with x265, NVENC and QuickSync, with resizing, cropping, deinterlacing, noise reduction and Dolby Vision
    profile 5. Saved in profiles; on the command line it is `-quality-target 95`.
  - It needs an FFmpeg with VMAF (libvmaf; the "full" builds have it). Without it, Keep the Light says so.
  - For HDR, VMAF is a guide rather than an exact measure: it was made for ordinary (SDR) video.
- **Find the right setting (advice).** A button under the quality setting on the Convert tab. It runs the same
  search without converting anything and shows a small table: Excellent, Very good (the suggestion) and Good, each
  with its setting, the measured score, the estimated size of the new file and the space saved. **Use** sets
  Constant quality to that row's setting. In the Library scan, **Find the right setting for selected** does it for
  several files in the queue; each file's table is in its queue row, with **Add to queue** per row. Sizes are
  estimates from the short stretches. (`-quality-advice` on the command line.)
- **Tidy up originals.** A new part of the Library scan tab. After converting, the original still sits next to its
  new copy and the space is not yet saved. **Find originals with a converted copy** lists those pairs in the folder
  and checks each copy: it has a picture, it has sound if the original has, and it is as long as the original.
  The originals you select then go to the **Recycle Bin**. A network drive has no Recycle Bin, so there the original
  is renamed "… (original)" for you to delete yourself, and **Undo renames** puts those back. Nothing is deleted
  outright; a copy that fails its check is left alone, and so are files in the queue. Subtitle files beside the
  original take the copy's name.
- **Thorough check of every new file (a setting, off to begin with).** In ⚙ Settings → While converting. The whole
  new file is read through once: every frame must decode, picture and sound must run to the end, the length must
  match the original, Dolby Vision data must be there for every frame, and HDR10+ data must be present. It adds a
  few minutes per film. The result is in the log and the report; a problem is a warning and the file is kept.
  (`-thorough-check` on the command line.)
- **A report after every queue run.** A page listing each file: its size before and after, the space saved, the
  time taken, the settings, its warnings, and anything that had to be done another way than planned (for example
  decoding on the processor after the graphics card could not). Totals are at the top. **Open the last run's
  report** on the Queue tab shows it; the newest 20 are kept in the logs folder.
- **Plex is told about renames.** After **Rename now** and **Undo last rename** on the Plex names tab, Plex is
  asked to look at those folders again, as it already is after every queue run (which includes a single file
  converted from the Convert tab). Needs your Plex server set up in Settings; a failure is only a note.
- Fixed: a 30-second test's row in the queue did not show its settings.

## 1.41.0 - 2026-11-16

- **Appearance: Light, Dark or System, and an accent colour.** In ⚙ Settings → Window:
  - **System** (the start) follows Windows' own light or dark setting, and changes when Windows does; **Dark** is
    Keep the Light's usual look; **Light** is a light grey background with white cards.
  - **Accent colour:** Blue (as before), Teal, Purple, Pink or Red, for buttons, the chosen tab, links and
    highlights. Each is a shade that stays easy to read on both backgrounds.
  - Warnings, errors and the "all good" ticks keep their own colours whatever the accent, so they always mean the
    same thing. The window's title bar turns light or dark with the rest.
  - Changes show at once and are remembered for this PC (they are not part of profiles).

## 1.40.1 - 2026-11-15

- **Fixed: "unsupported Dolby Vision profile 8 compatibility id 6".** Profile 8.6 files have an ordinary HDR10 picture
  underneath, labelled the way UHD Blu-ray discs do it; they usually come from a disc's profile 7.6 converted by a
  tool that kept the disc's label. Keep the Light now converts them like a disc's profile 7: the HDR10 picture is
  encoded as usual and the Dolby Vision data becomes the standard profile 8.1, which every Dolby Vision player knows
  (some do not know 8.6). The same goes for any other profile 8 label on an HDR10 picture; one Keep the Light cannot
  make sense of now says so plainly and suggests "Dolby Vision: Drop" or "Copy video untouched".

## 1.40.0 - 2026-11-14

- **Library scan: "Sort by".** The list could only be read biggest saving first (it still is, to begin with); now
  it can also be sorted by **biggest file**, **highest bitrate**, **name**, **folder** or **Plex trouble spots
  first**. The choice is remembered, and "Add selected to queue" adds the files in the order shown. Files that
  could not be read, or are no longer there, go last.
- **Fixed: your own subtitle files did not show in a 30-second test.** A test is cut from the middle of the film
  and its clock starts at 0, but the added SRT or ASS file kept the film's times, so its lines fell long after the
  test ended. The file is now cut to the test's stretch as well, so the test shows the same lines as the film at
  that point. Full conversions were not affected.
- **Fixed: MP4 files lost their Dolby Vision label.** FFmpeg leaves the Dolby Vision box out of an MP4 unless it is
  told otherwise, so players were not told the Dolby Vision data was there. Keep the Light now keeps it for Dolby
  Vision conversions, "Copy video untouched", "Metadata only" and the picture-and-sound remux. MKV was not affected.
- **Copied video is checked too.** After "Copy video untouched" or "Metadata only", the new file is compared with the
  original: "HDR kept: HDR10 (mastering display, MaxCLL) + Dolby Vision 8.1", or a warning naming what was lost.

## 1.39.0 - 2026-11-13

- **TVmaze now helps when TMDB has nothing,** on the Convert, Queue and Plex names tabs (it used to be only a second
  opinion for shows TMDB already had, so it often seemed to do nothing).
  - **A show TMDB does not have** is looked up on TVmaze: the show's name and year, the episode's title, date and
    description, and its poster come from there. The note says "from TVmaze".
  - **An episode TMDB does not have** (a show it has, but not that season or episode) gets its title from TVmaze.
  - **The searches** (Edit on the Convert tab, and "Which one?") list TVmaze's shows after TMDB's, marked
    **TVmaze**, so a show can be chosen there. The choice is remembered like a TMDB one.
  - **You can see what TVmaze said:** a "TVmaze second opinion" line on the Plex names tab gives each season's
    answer: agrees with TMDB, numbers it differently, show not found, or could not be reached. This is now shown for
    every season, not only seasons of three or more files.
  - Turning TVmaze off in ⚙ Settings turns all of this off.
- **Audio: tracks that are already compatible are copied.** When your rules convert audio (say "Convert to
  E-AC-3"), a track that is already AC-3, E-AC-3 or AAC, and fits your channels and bitrate, is now copied as it is
  instead of being converted again (no loss, nothing to gain by converting). The Convert tab marks it **already
  compatible**, and you can still choose a conversion for it. A new rule, **Copy tracks that are already
  compatible**, is on to begin with; turn it off for the old way.
- **Audio: the best track and a compatible one.** With "Add a compatible audio track when needed", the file's own
  AC-3, E-AC-3 or AAC track is kept beside the main one (TrueHD 7.1 Atmos and E-AC-3 5.1, say), also with "One track
  per language"; only when there is none is an E-AC-3 copy made from the main track, as before.

## 1.38.0 - 2026-11-13

- **A second opinion on TV episode numbers, from TVmaze.** TMDB stays the main source. On the Plex names tab,
  Keep the Light also asks TVmaze (free, no key needed) how it numbers each season.
  - When the two disagree (a different number of episodes, or different titles at the same numbers, as with a
    double episode), a note says so: **Use TVmaze's numbering** or **Keep TMDB's numbering**, with **Compare the two,
    episode by episode** to see both lists side by side (the numbers you have files for in bold, the differences
    marked).
  - Plex can number a show either TMDB's way or TVDB's way (Edit the show in Plex → Advanced → Episode ordering);
    TVmaze's numbering is often the same as TVDB's, so this helps when your Plex uses TVDB's.
  - With TVmaze's numbering, the files keep their own numbers and get TVmaze's episode titles, dates and
    descriptions (the show's name, year and poster still come from TMDB). No double episode is suggested for that
    season, but a TVmaze episode about twice the usual length still gets twice the size with Target file size.
  - The choice is remembered for each show and season; **Use TMDB's instead** undoes it. As always, nothing is
    renamed until you press Rename now.
  - Without TVmaze (offline, busy, show not found), TMDB alone is used, as before. It can be turned off in
    ⚙ Settings (under TMDB). TVmaze is credited in the About box, as its free licence asks.

## 1.37.1 - 2026-11-13

- **Queue tab: "Clear the queue" is red,** like Cancel, so it is clear that it removes everything.
- **Dolby Vision jobs use MP4Box's new option name** (`:dvp=`) when the installed GPAC knows it. Newer GPAC builds
  called the old name deprecated, and a future one could have dropped it and stopped Dolby Vision jobs working; older
  GPAC builds still get the old name.
- **A tidier log:** dovi_tool's "Reordering metadata... Done." lines are left out.
- The Queue tab no longer calls a Dolby Vision profile 5 file "SDR" (it is shown as "Dolby Vision 5.0").

## 1.37.0 - 2026-11-12

- **The Library scan's results are kept until the next scan.** They used to be lost when Keep the Light was closed.
  Now they are saved when a scan finishes and shown again the next time, with "Scanned on …" above the list. A new
  scan replaces them; **Clear results** forgets them (the files themselves are not touched).
  - When they come back, each file is looked at again (only its size and date, so it is quick even on a network
    drive). A file that has been moved, renamed or deleted is greyed out as "no longer there" and cannot be selected;
    one that has changed (converted or replaced) is marked "changed since the scan". A file on a drive that is not
    connected right now is left as it was.
  - Adding to the queue and **Fix (remux)** work as before, and a fix is saved into the results.

## 1.36.1 - 2026-11-12

- **Faster Dolby Vision profile 5 conversion, without risking the colours.**
  - The colour conversion now runs on the graphics card that matches the encoder: the NVIDIA card for NVENC, Intel
    graphics for QuickSync (on a laptop with both, FFmpeg could pick the slower one). If that card cannot do it,
    FFmpeg's own choice is used, as before.
  - With **GPU decoding** on (⚙ Settings), Keep the Light also tries decoding on the graphics card, first keeping the
    frames there for the conversion, then the usual way (copied back to memory). A faster way is used only after a
    check on the file being converted: 48 frames are converted both that way and the way that is known to be right,
    and every frame must come out the same. A way that lost the Dolby Vision data of even one frame would show
    different colours and is not used. The log says which way was chosen, or why the faster ones were not.
  - If the faster way still fails during the job, the job starts again at once with the processor decoding.
  - "High quality" noise reduction runs on the same graphics card as the conversion, or else on the processor.

## 1.36.0 - 2026-11-11

- **Dolby Vision profile 5 can now be converted** (it used to be refused). Profile 5, found mostly in streaming
  downloads, has no ordinary picture underneath: its colours are stored in Dolby's own format, so anything but a
  Dolby Vision player shows them green and purple (Plex too, when it converts the file while you watch).
  - Keep the Light first applies the Dolby Vision data, on the graphics card (FFmpeg's libplacebo filter), which
    turns the picture into normal HDR10. That is encoded like any HDR10 file, with the HDR10 information (mastering
    display, MaxCLL/MaxFALL) read from the Dolby Vision data.
  - With **Keep Dolby Vision** (the default), the Dolby Vision data becomes profile 8.1 and is put back, so the new
    file plays as HDR10 everywhere and as Dolby Vision on Dolby Vision players. **Drop (plain HDR10)** makes plain HDR10.
  - The conversion is tried on one frame before the job starts; if this FFmpeg lacks libplacebo or the graphics card
    cannot run it, the job stops at once and says why. It needs the "full" FFmpeg build from gyan.dev (the smaller
    "essentials" build does not have libplacebo); the setup instructions now recommend the full build.
  - The 30-second test measures its quality against the original after the same colour conversion.
  - With NVENC or QuickSync, the HDR10 mastering-display information cannot be written for these files (x265 writes
    it); most TVs do not need it.
- **Fixed:** with "Drop (plain HDR10)", an older FFmpeg could copy the original's Dolby Vision label into the new file
  without any Dolby Vision data. Newer FFmpeg builds now remove it, and the check of the finished file warns if it is
  still there.

## 1.35.1 - 2026-11-11

- **Fixed: Dolby Vision files could play with a black picture on streaming players** (an Android TV box with Plex,
  for example: the TV shows "Dolby Vision", the sound and subtitles play, the picture stays black). The video was
  fine, but the last step stored the picture far behind the sound in the file, so a player reading it over the
  network never reached the picture. Picture and sound are now stored together.
  - Every new file is checked for this, and fixed on the spot if needed with a remux (the file copied again with
    picture and sound in order; nothing is re-encoded, so nothing is lost).
  - **Files made by earlier versions:** the Library scan now finds them (Keep the Light's own files are checked too,
    and listed only if they have this problem), with a **Fix (remux)** button. The old copy goes to the Recycle Bin
    (or is renamed "(original)" on a drive without one) only after the new one is checked. From the command line:
    `keepthelight_cli -fix-interleave "file.mkv"`.
- **Fixed: files labelled Dolby Vision that hold no Dolby Vision data.** Some re-encodes keep the original disc's
  Dolby Vision label although the video has none (often plain SDR). Keep the Light believed the label and the job
  failed. Now a Dolby Vision label counts only when the video really carries Dolby Vision data; otherwise the file is
  converted as what it is, with a note saying so. If Dolby Vision data still cannot be read, the message says why
  (it no longer calls it a glitch), and the job is not pointlessly tried a second time.
- **Fixed: a false "Interlaced video" warning after deinterlacing with smooth motion.** The file was deinterlaced
  correctly, but the check of the finished file was fooled by the doubled frame rate. When Keep the Light has
  deinterlaced a file, that check no longer reports it as interlaced.

## 1.35.0 - 2026-11-10

- **Double episodes no longer throw the rest of a season off.** When TMDB counts one file as two episodes (Laverne
  & Shirley S05E09 is TMDB's episodes 9 and 10), every later file used to be looked up as the episode before it.
  - The Plex names tab spots such a file (about twice as long as the others, where TMDB's two episodes share a
    title or together match its length) and asks whether to treat it as a double episode. Any episode's row can
    also be set to **Double episode** or, for the reverse case, **First half of a split episode**.
  - The later files of the season are then looked up one number on (or back), and each row says what it is on
    TMDB. **Rename now** renumbers the season in one go without ever overwriting a file (each waits until its new
    name is free), and **Undo last rename** puts it all back.
  - The double file is named `…S05E09-E10.Title…` so Plex shows both episodes; its title is "… (Parts 1 & 2)" with
    both descriptions. Names like `S05E09-E10`, `S05E09E10` and `S05E09-10` are now read as both episodes.
  - Queue files follow: their lookups are redone with the new numbers.
- **Target file size follows double episodes.** A file that is two episodes (by its name, or marked on the Plex
  names tab) gets twice the target size; half of a split episode gets half. The plan line and the log say so.

## 1.34.0 - 2026-11-09

- **Add your own subtitle files.** Under Subtitles, **Add subtitle file…** adds an SRT, ASS or SSA file as an extra
  track. Language, name, default / forced / SDH and a timing offset can be set for each; the language and marks are
  read from the file name ("Film.en.srt", "Film.eng.forced.srt"). Subtitle files beside the video named after it are
  found and ticked by themselves, on the Convert tab and for files added to the queue (⚙ Settings, on by default).
  Each file is checked first, and older text encodings (Windows-1252, UTF-16) are converted to UTF-8 so accents
  show correctly. Command line: `-add-sub`.
- **DVD subtitles (VobSub) to SRT.** Like Blu-ray (PGS) subtitles, DVD picture subtitles can now be read as text with
  Tesseract: each picture is drawn from the track's own colours and enlarged first, as DVD subtitles are small. The
  Plex check's "forced picture subtitles" problem now has a **Fix** button for VobSub too.
- **The file's bitrate is always shown** in its card: size, bitrate, and the video's own bitrate (from the file, or
  worked out from the total less the audio). With **Target bitrate**, a line says how your target compares, and
  warns when it is not lower than the video's own (nothing would be saved).

## 1.33.2 - 2026-11-09

- **Fixed: pop-ups could open partly outside the window** (reported for the profile bar's **More ▾** menu in a
  maximised 4K window). Every pop-up (the **?** help, the **More ▾** menu and the others) is now measured when it
  opens and kept inside the window: moved sideways if it would run past an edge, opened upwards when there is no
  room below (above the Start bar), or given a scroll bar when the window is too short. It is fitted again when
  the window is resized.
- **Fixed:** the right-click menu (Copy, Paste…) opened in the wrong place when **Text size** was not 100%.

## 1.33.1 - 2026-11-08

- **Fixed: NVIDIA and Intel conversions failing at once on some files** with "Cannot convert from bt709 tv range to
  bt709 pc range". These files are marked "full range" (common on web releases, often wrongly). The graphics card's
  resizer cannot keep that, but the quick check before the job did not use the job's colour settings, so it passed.
  - Full-range files now skip the all-on-the-graphics-card path: the frames go through the CPU, and the graphics
    card still does the encoding.
  - The quick check now uses the same colour settings as the real job.
  - If the all-on-the-graphics-card path still fails on a file, the file is tried again straight away the normal
    way, instead of failing. The log says so.

## 1.33.0 - 2026-11-08

- **Uses the whole window.** The page used to stop at about 924 points wide. It now grows with the window, and in a
  wide window the Convert tab shows its settings in two columns (Files, the profile bar, Video and Advanced on the
  left; Audio, Subtitles and Metadata on the right), so most of them fit without scrolling. The Queue, Library scan
  and Plex names lists use the full width. Narrow windows show one column, as before.
- **Text size** (⚙ Settings → Window): 90% to 150%, on top of Windows' display scaling, so the window looks right
  on 1080p and 4K screens. Ctrl +, Ctrl −, Ctrl + mouse wheel and Ctrl 0 work too. Remembered.
- **The window remembers its size and place** (and whether it was maximised). The first time, it opens bigger than
  before, sized to the screen.

## 1.32.0 - 2026-11-06

- **Plex names tab: a file renamer.** A new tab lists the queue's waiting files and any you add there with **Add
  files…** or **Add folder…** (without putting them in the queue). Each row shows the file's name, its Plex-style
  name (editable), whether it is ready (or why not: no match yet, a name that is taken, or a name Plex may not
  recognise) and the file's Plex check. **Rename now** renames the files themselves straight away, with the subtitle
  files beside them, after showing the list of changes; a file in the queue follows its new name. **Undo last
  rename** puts the last batch back, and **Rename log** keeps a record of every rename. **Use for the converted
  files** gives queued files' converted files their Plex names instead, as before. For Rename now, the name
  describes the file as it is (`Heat (1995).1080p.H264.{tmdb-949}.mkv`). Folders are never renamed or created.
- **Which one?** also asks about the files on the Plex names tab.

## 1.31.0 - 2026-11-06

- **Track names in English.** With **Name untitled tracks** on, a track named only in its own language ("日本語",
  "한국어", "Русский", "Deutsch") is given the English name instead ("Japanese AC-3 5.1"), because Plex shows the name
  as it is. Names that say more ("日本語 コメンタリー") are kept, and so is a name whose language the track does not
  have. Metadata shows the planned name, and you can type another.
- **More language names.** About 100 languages now show their English name, including Cantonese (`yue`) and
  Mandarin (`cmn`), which used to show only as their codes.
- **Track names for a whole season.** After you Edit an episode in the queue and rename its tracks, saving asks
  whether the other waiting episodes of that show should get the same track names (with the tracks' languages,
  commentary / SDH marks and track choices). Only episodes whose tracks are laid out the same way are changed; each
  keeps its own title, description and picture. **Same tracks for others** now copies track names too.
- **Fixed:** the planned track names in Metadata did not update after turning on **Name untitled tracks**.
- README: a "New since version 1.27" section, and the reference sections now cover every newer feature.

## 1.30.0 - 2026-11-05

- **Plex-style names in a new format, with the file's details.** Parts are joined by dots, and the resolution, HEVC and
  the kind of HDR of the new file are added: films `Heat (1995).2160p.HEVC.DV.{tmdb-949}.mkv`, episodes
  `The Office (2005).S01E02.Diversity Day.1080p.HEVC.mkv`. The resolution is that of the new file (a 4K film made
  1080p says 1080p; a 1920×800 film counts as 1080p), and the HDR kind is DV, HDR10+, HDR10 or HLG (left out for
  SDR). As before, nothing is renamed until you have seen the names.

## 1.29.0 - 2026-11-05

- **Already-converted mark.** Every file whose video Keep the Light encodes gets a small tag ("Keep the Light 1.29.0 ·
  x265 CRF 18 · 1920×1080"). The library scan shows such files as "✓ Already converted" (with no saving counted, and
  a filter to list them); on the Convert tab and in the queue they get an "Already converted" badge and a warning,
  because converting again costs quality and saves little.
- **Tell Plex when files are ready.** In ⚙ Settings → Plex, enter your Plex server's address and token (kept in
  Windows' Credential Manager) and press Check. When a queue finishes, Plex is asked to scan the folders of the new
  files, so they show up straight away. It works out which library holds them even when this PC and the server use
  different paths (W:\Movies here, D:\PlexRaid01\Movies on the server).
- **Schedule.** Queue → Schedule: start the queue at a set time (01:00, say), and optionally pause at another (07:00)
  and carry on at the start time. Keep the Light must be open and the PC awake.
- **Watch folder.** ⚙ Settings → Watch folder: videos placed there join the queue by themselves (with a chosen
  profile) once they have finished copying, each only once. Optionally the queue starts at once.
- **Failure logs.** The full log of every failed file is saved automatically (the 50 newest are kept). **Open logs
  folder** is in ⚙ Settings, and a failed row has **Saved log**.

## 1.28.0 - 2026-11-05

- **Plex-style names (optional).** Turn on **Plex-style names after a TMDB match** (under Files) and matched files can
  be named the way Plex expects: films `Title (Year) {tmdb-ID}.mkv`, episodes `Show (Year) - S01E02 - Episode
  title.mkv` (no "_KTL" ending). Nothing is renamed until you have seen it: on the Convert tab the name goes into the
  Output box, where you can change it; in the queue each row shows its proposed name, and **Review names** lists every
  change with a tick box and **Apply**. A name that already exists, or that two files would share, is not used. Only
  the new files are named so; originals keep their names.
- **Fill in track details from their names** (a rule, on by default): a missing language, or a missing commentary,
  SDH or forced flag, is filled in from words in the track's name ("English", "Director's Commentary", "SDH"…). What
  the file already has is kept. Suggestions show in Metadata as "(name)", and the log lists what was filled in.
- **TMDB logo** in About and in ⚙ Settings → TMDB.
- **Fixed:** a job that failed before anything was finished (for example at the first Dolby Vision step) kept its work
  folders, including a full local copy of the film. They are now deleted, and kept only once the video has been
  encoded.
- **Fixed:** some Dolby Vision files with a glitch near the start (FFmpeg "non monotonically increasing dts",
  dovi_tool "Invalid PPS index") stopped at the first step. Keep the Light now tries a second, more careful way; if
  that also fails, the message says to use **Drop (plain HDR10)** or re-mux the file with MKVToolNix.

## 1.27.0 - 2026-11-03

- **TMDB "Which one?" window.** After **Look up metadata on TMDB**, any show or film with several possible matches (or
  none) gets one small window, asked once per title however many files have it ("Which *The Office*? 22 files").
  It shows the top 3 results with posters (**Show more** for the rest), and the title, year and show/film can be
  changed with **Search again**. **This one** fills in every waiting file with that title, each episode with its own
  details, and remembers the choice. **Skip** leaves it (not asked again this session); rows that still need a match
  have a **Choose…** button. No more opening each file with Edit.
- **Crop black bars** (576p and 480p only). A tick box under Resolution, shown only for the two standard-definition
  sizes: black bars (for example a 4:3 show stored in a 1080p frame) are found by looking at the picture at five
  points, cut, and the picture is then shrunk to fit, so a 4:3 show in 1920×1080 becomes about 640×480 with no
  bars. It never cuts into the picture: if any part of the film fills more of the frame, that is kept. Not for
  Dolby Vision. Command line: `-crop` with `-scale 576p` or `-scale 480p`.

## 1.26.0 - 2026-11-02

- **Pause / Resume** (next to Cancel while a file is converting). Pause freezes the conversion where it is; Resume
  carries on from the same spot, with nothing lost. While paused, the progress bar turns amber, the time left and
  the window title say "Paused", and the PC can go to sleep as usual. A pause lasts while Keep the Light is open:
  closing it still stops that file.
- **Stop after this file** (in the queue): the running file finishes, then the queue stops; the other files stay
  waiting. Press it again to undo. **Stop queue** still stops at once.
- **Move to the top / bottom:** ⤒ and ⤓ next to ↑ and ↓ move a waiting file straight to the front (the next to
  start) or to the end.

## 1.25.1 - 2026-11-01

- **Fixed:** the 30-second test failed on MP4 files with subtitles ("Subtitle codec mov_text is not supported"). The
  test first cuts the stretch into an MKV, which cannot hold MP4's text subtitles as they are; they now become SRT in
  that cut (the same text). Full conversions were not affected.

## 1.25.0 - 2026-11-01

- **TMDB: match one episode, the rest of the show follows.** When the queue's lookup finds several shows of the same
  name, match one file by hand (Edit → TMDB → Use → Save changes) and every other waiting file with that title is
  filled in from the same show, each with its own season and episode, with no further questions. The choice is
  remembered, so the next season matches straight away (⚙ Settings can forget remembered matches). Works the same
  for several copies of one film. A lookup now searches each title once instead of once per file.

## 1.24.1 - 2026-11-01

- **Fixed:** on an empty queue, the "Add several files…" line no longer flashes in and out (part of UI-7).
- **Changed:** Start no longer also adds the file on the Convert tab. With files waiting it is always "Start queue
  (N files)"; **Add to queue** is its own button (part of UI-4).
- **UI-12 Tighter spacing:** about half the empty space at the edges of each section and between sections, so more
  fits on screen. Text size is unchanged. Like the other UI changes, it can be undone on its own.

## 1.24.0 - 2026-10-31

- **Deinterlace** (under Video; `-deinterlace`). Interlaced video (old TV shows, DVDs, recordings) has striped edges
  on anything that moves. Keep the Light now finds it by looking at the picture, not the file's label, which is often
  wrong (a Carol Burnett episode said "progressive" while every frame was interlaced), and works out the field order
  the same way. **Smooth motion** (default: a frame per half-picture, 50/60 fps), **Standard frame rate** (25/30 fps)
  or **Off**. Checked in SD files, files marked interlaced and HD files with no marking, so films are not slowed
  down. Safe for HDR (10-bit). Not for Dolby Vision; HDR10+ uses the standard frame rate. The Plex check, the
  library scan and the check of finished files flag interlaced video; the 30-second test's score compares like with
  like.
- **Time estimates for short files.** Files that finish within half a minute never gave a speed, so the queue stayed
  on "estimate after the first minutes". Now how long a finished short file really took is used, and each finished
  file refines the guess.
- **Browse remembers the last folder**, for each kind of dialog (videos, output file and folder, scan folder, temp
  folder, cover images, sounds, profiles), also after a restart. A path already typed in the box wins. Folder
  dialogs now open in their folder and have their own titles.
- **Layout and UI (UI-1 to UI-11).** Each is a separate change that can be undone on its own.
  - **UI-1** One-click fixes: a Plex problem that a setting fixes has a **Fix** button on the Convert tab.
  - **UI-2** The notes under the file are a compact **Checks** list (⚠ problems first, then ✓), with the rest
    folded into "N more checks passed". The mastering-display warning is in plain words.
  - **UI-3** Missing optional tools are a single line (**Details** opens the full text).
  - **UI-4** The main button says what it does: "Convert this file", "Start queue (3 files)" or "Add to queue and
    start (4 files)". "When finished" moved to the Queue tab.
  - **UI-5** The file's name is shown large with its folder below; "HEVC 10-bit" instead of "hevc yuv420p10le".
  - **UI-6** Hints that only explain a setting open from a **?** next to its label.
  - **UI-7** Empty screens say how to start: "No video chosen yet" on Convert, "The queue is empty" with its buttons.
  - **UI-8** Queue rows are two lines with chips; click a row for its full details.
  - **UI-9** Results that need no answer are small messages that fade by themselves.
  - **UI-10** A track with no language gets a **Set language…** picker in its row.
  - **UI-11** A clear outline on whatever has keyboard focus; the Re-encode / Copy / Metadata only choices work with
    the keyboard; slightly brighter grey text.

## 1.23.0 - 2026-10-31

- **Plex check when files are added.** Files added to Convert or the Queue get the same Plex checks as the
  library scan (no AC-3, E-AC-3 or AAC audio; forced picture subtitles; styled subtitles shown by default; Dolby
  Vision profile 7 or 5; H.264 10-bit; VC-1 / MPEG-2; very high bitrates), so problems show up without scanning
  the library. The check knows the settings: each problem is marked as fixed by them, still there (with the setting
  that would fix it), or not fixable. The Queue tab adds a line such as "1 of 10 waiting files will still have Plex
  problems", and each row lists its own. Every finished file is checked again ("Plex check:" lines in the log, and a
  ✓ or ⚠ in its row). Advice only: nothing is stopped.
- **Two smaller resolutions: 576p and 480p.** The picture fits within 1024×576 or 854×480, keeping its shape (a
  2.40:1 film becomes 854×356 at 480p), with HDR10, HLG, HDR10+ and Dolby Vision kept as for the other sizes. Also
  for `-scale 576p` / `-scale 480p`. Tested with NVENC and QuickSync.

## 1.22.0 - 2026-10-31

- **Empty subtitle and audio tracks are left out automatically.** A track with nothing in it (for example a
  subtitle track holding no subtitles) can make FFmpeg fail partway through an encode, with an error that looks
  like the video encoder's ("hevc_nvenc … Invalid argument"). Keep the Light now spots such tracks from the file's
  own statistics, marks them "EMPTY", and leaves them out, also for queued files, with a note in the log. Ticking
  one keeps it anyway (with a warning).
- **Skip Plex extras in the library scan** (on by default): trailers, featurettes, deleted scenes and the other
  extras Plex recognises by folder or file name, and Plex Versions folders. The summary says how many were skipped.
- **Right-click menu:** Cut, Copy, Paste and Select all in text boxes; Copy and Select all elsewhere. Paste reads
  the Windows clipboard directly.
- **Fix: a queued file's log could not be scrolled** (it jumped back every half-second). It also has a **Copy
  log** button now.

## 1.21.0 - 2026-10-29

- **Progress for the whole batch and for each file** (Queue tab).
  - A bar at the top shows how far the batch has got, for example "File 2 of 5 · 38% of the batch done", and the
    time left for all of it. A long film counts for more than a short episode, so the percentage reflects the real
    work. Before the queue starts, it shows how many files are waiting and, once known, how long they will take.
  - The running file shows its percentage and time left; each waiting file an estimate ("about 40 min"), based on
    the speed measured for similar files (same encoder, preset and resolution) or scaled from the current one;
    finished files show how long they took. Until a speed has been measured, waiting files say "estimate after the
    first minutes".
- A test in the test suite that could fail when the PC was busy waits properly now (no change to the program).

## 1.20.1 - 2026-10-28

- **Built with the current Go version.** Releases are now built on GitHub with the latest Go, which includes fixes
  for security problems found in Go's own web and certificate code (`net/http`, `crypto/x509`) in the older Go
  version 1.20.0 was built with. The check of Go's vulnerability database passes. No change to how Keep the Light
  works.
- The tools folder's README mentions Tesseract OCR (for PGS subtitles to SRT).

## 1.20.0 - 2026-10-28

- **Same tracks for others.** A queued file with its own track choices has a **Same tracks for others** button: the
  other waiting files get the same audio and subtitle choices (by track position, including SRT conversion and the
  default and forced flags). Only files with the same track layout are changed; the rest are listed. Set up one
  episode with Edit, then apply it to the season.
- **Smarter rules:** **one audio track per language** (the best quality, or the most compatible), and subtitles
  **by name** (keep only, or drop, tracks whose name contains given words). Saved in profiles.
  `-audio-one-per-language best|compatible`, `-sub-keep-names`, `-sub-drop-names`.
- **Name untitled tracks** from what they are ("English AC-3 5.1", "English SRT Forced"); names already set are
  kept. In the Metadata section, remembered, used for the queue, saved in profiles. `-name-tracks`.
- **Clear the queue** button (asks first; a file being transcoded goes on).
- **Back to the Queue tab** after Save changes or Cancel when changing a queued file, at that file.
- **TMDB for the queue and the library scan:** **Look up metadata on TMDB** (Queue tab) and a check box next to
  **Add selected to queue** (library scan). A clear match fills in the title, date, description and cover; anything
  else is marked "needs a match", to be chosen with Edit.
- **TMDB language** for titles and descriptions (⚙ Settings): 21 languages.
- **The TMDB key is kept in Windows' Credential Manager**, not in the settings file (moved there automatically).
- **Profiles keep the format** (MKV or MP4), also when applied to waiting files or used for the library scan.
- **`-profile <name>`** for the command-line program: uses a profile saved in the window; other options override it.
- **Tesseract language hint:** when a PGS track's language is not installed in Tesseract, the window says so before
  starting, with how to add it.
- Security: every release now comes with SHA-256 checksums (`SHA256SUMS.txt`), and the source repository checks the
  Go code and libraries against Go's vulnerability database on every change (GitHub Actions).

## 1.19.2 - 2026-10-28

- **Files in use by another program no longer fail a job.** Backup programs (Backblaze, OneDrive), antivirus
  scanners and indexers briefly open new files, and while they do Windows refuses to delete, rename or move them
  ("The process cannot access the file because it is being used by another process").
  - Keep the Light now retries those operations for up to 30 seconds, which is usually more than enough.
  - Deleting a temporary file never fails a job any more: if a file is still in use, the job finishes normally,
    the log says so, and the next job removes it. Only Keep the Light's own temporary files are removed this way.
  - Fixed: with the temp folder on another drive than the output, a target-size job failed at the very end when
    the temporary attempt could not be deleted, although the result had already been copied into place.
  - Tip: exclude the temp folder from backup programs; its files are large and gone minutes later.
- Fixed a test in the test suite that could fail when the PC was busy (no change to the program).

## 1.19.1 - 2026-10-27

- **Clearer warnings when Tesseract OCR is missing.** Before, the only warning was under the input file, out of view
  while choosing subtitles. Now:
  - the tools notice at the top says it is needed for converting PGS subtitles, with a **Get Tesseract** button
    (everything else works without it);
  - the Subtitles section warns right under the tracks as soon as a PGS track is set to SRT, and under the rule
    when **Convert ASS and PGS to SRT** is on, each with **Get Tesseract** and **Check again**.

## 1.19.0 - 2026-10-27

- **Subtitles to SRT.** ASS/SSA and PGS subtitle tracks can be converted to plain SRT, which every Plex player can
  show without Plex burning them into the picture (and converting the video). Each such track has **as is**,
  **→ SRT** (replace) or **as is + SRT** (an SRT copy next to it); the Subtitles rules have **Convert ASS and PGS to
  SRT** for new files and the queue (saved in profiles); **Set all tracks to…** can convert them all. Timings,
  language, default and forced flags carry over.
  - ASS/SSA is converted by FFmpeg (styling is lost).
  - PGS (picture) subtitles are read with **Tesseract OCR**, installed separately (free). Keep the Light copies the
    track out, reads the pictures and their timings itself, and has Tesseract read the text, in the track's
    language when installed. The window says if Tesseract is missing, with a link to get it. The log reports how
    many lines were read.
  - In MP4, PGS tracks can now be kept, as text.
- Library scan: forced PGS subtitles and ASS subtitles shown by default point to the SRT conversion.
- `keepthelight_cli.exe`: `-sub-tracks 1:srt,2:srt+`, `-subs-to-srt replace|add`, `-tesseract <path>`.

## 1.18.1 - 2026-10-27

- Start, Test 30 s and the progress bar now stay at the bottom of the window at every width. On wide windows they
  were in a column on the right, which covered part of the "Save changes to the queue" banner while changing a queued
  file.

## 1.18.0 - 2026-10-27

- **New layout.** Tabs for **Convert**, **Queue** and **Library scan**, so the settings for a file start right below
  it. Start, Add to queue, **Test 30 s** and the progress bar stay in view at the bottom (on a window 1400 pixels or
  wider, in a column on the right, with the log open). The Queue tab's count pulses when files are added; "Queue: 2
  waiting →" next to Start goes there.
- **⚙ Settings** (top right) holds the settings for this PC: temp folder, low priority, GPU decoding, working
  locally, the TMDB key and the sounds. Advanced now has only the HDR10 overrides.
- **The source under the input:** the Source section is now a box under the input file, with a plain line on what
  will be kept ("Will keep: Dolby Vision (profile 8.1) and the HDR10 information").
- **Profile** is the heading of the settings, with Rename, Delete, Export and Import under **More ▾**.
- **Rules apart from tracks:** each Audio and Subtitles section shows the file's tracks, then a closed box "For new
  files and the queue" with the rules and a one-line summary of them.
- **Less text up front:** longer explanations are behind **More** or **?**.
- Subtitles have a "Set all tracks to…" menu (Keep all / Drop all) like Audio; the tools notice can be hidden when
  it is only about optional tools; Video lists the quality before noise reduction; lighter hint text.

## 1.17.0 - 2026-10-27

- **Look up metadata on TMDB.** The Metadata section can search The Movie Database for a film or a TV episode and
  fill in the title, date, description and cover (poster) with one click; the fields stay editable for corrections.
  The search is guessed from the file's name (or its folder's, for names like "movie.mkv"), including SxxEyy for
  episodes. English, single files for now. Needs a free TMDB API key, entered under Advanced (with a Check button).
  Posters are saved in `%LOCALAPPDATA%\Keep the Light\covers` and removed after 60 days.

## 1.16.0 - 2026-10-26

- **Library scan: what's worth converting?** A new section reads every video in a folder (and its subfolders, if
  you like), without changing anything, and lists each file's video, bitrate, audio and size, with an estimate of
  the space converting it to HEVC would save. It points out Plex trouble spots: no AC-3, E-AC-3 or AAC audio, Dolby
  Vision profile 7, forced picture subtitles, H.264 10-bit, VC-1 / MPEG-2 and very high bitrates. Pick files (or
  **Select worth converting**) and add them to the queue with the current settings or a profile. Reading runs a
  few files at a time and can be stopped; results appear as they come in.
- **"Add a compatible audio track when needed"** (Audio rules, saved in profiles; `-add-compatible-audio`): files
  with only TrueHD, DTS or FLAC audio get an E-AC-3 5.1 copy of the main track next to the original.
- **Work locally with network files** (Advanced; `-work-local`): network files are copied to this PC, converted
  there and the result copied back, with progress shown as "Copying". Falls back to working over the network when
  there is not enough free space.

## 1.15.0 - 2026-10-26

- **Full-GPU path for NVENC and QuickSync.** With NVENC (NVIDIA) or QuickSync (Intel), each file is now decoded,
  resized and encoded entirely on the graphics card, without frames going back and forth to the CPU: faster,
  especially for 4K, and the CPU stays free (on the Plex server, for Plex). It is automatic: KTL tries it on a few
  frames of each file and uses the normal way if it does not work (an old driver, an unusual source format). The
  log says which ("Full-GPU path: on, NVIDIA (CUDA)"). Files with noise reduction go the normal way, because
  noise reduction runs on the CPU so that it looks the same with every encoder. x265 is unchanged.
- **"Not available on this PC" warning.** If NVENC or QuickSync cannot work on this PC (NVENC without an NVIDIA card,
  QuickSync without Intel graphics, or a missing driver), the window says so as soon as it is chosen, with the
  reason, instead of the job failing when it starts. Useful when profiles move between PCs.
- **Space saved.** Each finished file shows its size before and after, for example "18.7 GB → 9.2 GB · saved 9.5 GB
  (51%)" (or how much bigger it got). The Queue heading adds up the run, and keeps a single running total for this
  PC ("4.2 TB saved in total"). No history is kept. The command-line program prints the same "Size:" line.

## 1.14.0 - 2026-10-26

- **Quality guide** under the quality setting, for Constant quality and Target bitrate (Target file size shows it in
  its plan line). It judges the bits per pixel of the resulting picture, adjusted for the encoder and preset, noise
  reduction and HDR, and compares with the source in HEVC terms: 10 Mbps is "good" for 4K HDR but "excellent" for
  1080p from an H.264 Blu-ray. Very low settings get a warning (also in the log), and so does a bitrate higher
  than the source needs. It is a rule of thumb, not a measurement.
- **The 30-second test is measured**: after a test, Keep the Light compares it with the same 30 seconds of the
  original and reports a score, for example "Test quality: VMAF 94.2 of 100 (very good: differences are hard to
  see)". VMAF judges like a viewer and is used when the FFmpeg build includes it (gyan.dev "full" and BtbN builds
  do); otherwise SSIM. The score appears in the queue list and the log. Noise reduction lowers the score, because
  removed grain counts as a difference; the message says so.

## 1.13.1 - 2026-10-26

- **Test 30 seconds also keeps the same 30 seconds of the original**, unchanged, as "... (30 s original)" next to
  "... (30 s test)", so the two short files can be played one after the other or side by side. A new test replaces
  both.
- The Video section explains what the test does: only 30 seconds are converted, which two files it saves, and that
  the whole film is converted only with Start.

## 1.13.0 - 2026-10-26

- **Noise reduction** (Video section): Off, Light, Medium, Strong, or High quality.
  - Light / Medium / Strong use FFmpeg's hqdn3d filter: fast, on the CPU.
  - High quality uses nlmeans on the GPU (through Vulkan or OpenCL, whichever the FFmpeg build and graphics driver
    support; it is tested on the file first). Without a usable GPU filter it uses fftdnoiz on the CPU, which is
    slower. The log says which was used.
  - Only filters that work in 10-bit are used (FFmpeg's CPU nlmeans converts to 8-bit and would cause banding in
    HDR, so it is not used). Every frame is kept, so Dolby Vision data still lines up.
  - Applied after resizing (fewer pixels to clean). Saved in profiles; profiles saved earlier mean Off.
- **Test 30 seconds** (Video section): encodes 30 seconds with the current settings, starting at a chosen time
  (or 40% into the film), and saves it next to the result as "... (30 s test)". It runs on its own: files
  waiting in the queue are not started. With a target file size, the test uses the bitrate the size works out to
  for the whole film. The test begins on the keyframe before the chosen time, so it can be a few seconds longer.
- `keepthelight_cli.exe`: `-denoise light|medium|strong|hq`, `-sample <seconds>`, `-sample-start <time>`.

## 1.12.1 - 2026-10-26

- **"Add to the name" can be typed in while a profile names the files.** The box shows the profile's ending; typing
  another one uses it for now (for the file in the form and files added to the queue), without changing the
  profile or your own remembered ending. **↺** next to the box, or choosing the profile again, brings the
  profile's ending back.

## 1.12.0 - 2026-10-26

- **Keep all / drop all subtitles** with one checkbox above the subtitle list. It is ticked when every track is kept,
  empty when none is, and shows a dash when only some are. Ticking keeps every track (each with the forced flag it
  has in the file); unticking drops them all and clears the default subtitle. Picture subtitles that MP4 cannot
  hold are left out of "all".
- **Set all audio tracks at once** with the **Set all tracks to…** menu above the audio list: Copy, Convert to
  E-AC-3 / AC-3 / AAC / Opus / FLAC, or Drop (which asks first, since the file would have no sound). In
  "Metadata only" mode it offers Copy and Drop.
- Both work when changing a queued file, too.

## 1.11.1 - 2026-10-25

- **Fix: the "Add to the name" box could not be typed in** (since 1.11.0). Each keystroke put the saved ending
  back. It now only shows a profile's ending while that profile names the files, and gives yours back afterwards.

## 1.11.0 - 2026-10-25

- **Profiles.** Save the settings below the Files section under a name of your own and pick them again later from
  the **Profile** dropdown (above Video), with **Save as new…**, **Update**, **Rename…** and **Delete**.
  - A profile holds the Video settings (mode, encoder, preset, resolution, Dolby Vision, quality), the Audio and
    Subtitles rules (languages, convert/copy, channels, bitrate, commentary, which subtitles) and the Advanced
    overrides. Not included: files and folders, one file's own tracks and metadata, PC settings (temp folder,
    priority, GPU decoding, sounds) and "Replace the original".
  - **Converted files can be named after the profile**: `Film_Plex 4K.mkv` instead of `Film_KTL.mkv` (a choice when
    saving; renaming the profile renames the ending too).
  - "changed" next to the dropdown shows when the form no longer matches the profile.
  - **Export…** / **Import…** save profiles to a .json file and read them back. Imported profiles with a name you
    already use can replace yours or be added with a number.
  - **Apply a profile to waiting files** in the Queue section.
- **Change one queued file.** **Edit** on a waiting file opens it in the window with its real tracks, chapters,
  cover and metadata. Change anything (tracks, track names, title, resolution...) and **Save changes to the
  queue**, or **Cancel**. The changes apply to that file only and are kept with the queue when Keep the Light is
  closed. While it is being changed the file waits; the queue goes on with the others.
  - Files with their own changes are marked in the list ("own choice", "own metadata").
  - **Use current settings for waiting files** and **Apply a profile** ask whether those files keep their own
    changes or have them replaced too.

## 1.10.0 - 2026-10-25

- **A sound when the work is done.** When a transcode, or the whole queue, has finished, Keep the Light plays a
  sound: **Notify** when every file worked, **Critical stop** when a file failed. For a queue it plays once,
  after the last file; stopping the queue or closing the window plays nothing.
  - Choose the sounds under Advanced (remembered), each with a **Test** button: any Windows sound event (these
    follow your Windows sound scheme), any sound in Windows' Media folder (Alarm 1-10, Ring 1-10, Tada, Chimes...),
    your own .wav file, or none.
  - The taskbar button also flashes until the window is used, so you can tell even with the sound muted (can be
    turned off).
  - The sound plays before a sleep or shut-down countdown starts.
- `keepthelight_cli.exe -sound` plays the same sounds at the end.

## 1.9.0 - 2026-10-25

- **Edit metadata.** A new **Metadata** section shows and changes the file's title, year or date and description;
  each kept track's name, language and SDH / commentary flags; chapter names (or leave all chapters out); and the
  cover image (MKV: choose a .jpg/.png, or leave the cover out). Only the changes are written. It works with
  every mode, including re-encoding.
- **Metadata only** (a third choice under Video, next to Re-encode and Copy video): every kept stream is copied
  unchanged into a new file with the new metadata. Nothing is re-encoded, so the quality is identical, and it
  takes about as long as copying the file. Tracks can be kept or dropped, not converted.
  - Before it starts, Keep the Light explains that **a new file has to be created** (FFmpeg cannot change a file in
    place), with the new file's size and the free space on its drive. If there is not enough space it says so
    and does not start. For the queue, one message covers all metadata-only files.
- **Replace the original when finished** (optional, metadata only): the new file takes the original's name and
  place and the original goes to the **Recycle Bin**. On drives without a Recycle Bin (network drives, USB
  sticks), which would delete it for good, the original is renamed "... (original)" instead. The new file is
  checked first (it must read as video, with the original's length); if anything is wrong, the original is not
  touched.
- **Fix: MKV cover images are kept.** FFmpeg reads an MKV's cover as a picture stream, which was left out; covers
  are now carried over (and can be replaced or removed).
- **Fix: Dolby Vision files keep the file's title and tags** (they came from an intermediate file before).
- `keepthelight_cli.exe`: `-metadata-only`, `-replace-original`, `-title`, `-no-chapters`, `-cover`, `-no-cover`, and
  `-meta-json` for everything at once.

## 1.8.0 - 2026-10-25

- **Mix 7.1 down to 5.1, or to stereo.** Converted audio tracks have a channels choice: as the source, mix down to
  5.1 (for 7.1 tracks) or mix down to stereo. It is set per track, or for all converted tracks under the rules
  (remembered, used by the queue).
  - The conventional downmix: 7.1 to 5.1 keeps the fronts, centre and LFE and combines each side and rear
    surround at -3 dB; stereo adds the centre and surrounds at -3 dB and leaves out the LFE. Mixed in floating
    point with a transparent limiter, so loud passages cannot clip.
  - 7.1 converted to AC-3 or E-AC-3 (which hold at most 5.1) now uses the same downmix (before: FFmpeg's automatic one).
  - Bitrates and track titles follow the new channel count ("AAC 5.1").
  - `keepthelight_cli.exe`: `-audio-channels 5.1|stereo`, or per track, e.g. `-audio-tracks 1,1:eac3:5.1`.
- **MKV files have their seek index at the front**, like MP4's "fast start", so Plex and other players can seek and
  resume without first reading the end of the file. Space is reserved for it, so no extra time is needed; if it is
  ever not enough, FFmpeg makes room. Needs FFmpeg 5.1 or newer (older builds work as before).
- **The ending added to file names is your choice** (Files section, **Add to the name**, remembered). The default is
  now **`_KTL`** (was `_hdr`), and it can be anything, or nothing. With nothing added, save in another folder or as
  MP4, since a file cannot replace its original. `keepthelight_cli.exe`: `-tag`.
- **Add folder** skips files that already end in the current ending, `_KTL` or `_hdr` (results of earlier runs).

## 1.7.0 - 2026-10-25

- **Choose audio and subtitle tracks.** The Audio and new Subtitles sections list every track of the file
  (language, format, channels, title, SDH/commentary).
  - Each audio track: **Copy**, **Convert** (E-AC-3, AC-3, AAC, Opus or FLAC) or **Drop**. For example, keep the
    TrueHD track as it is and add an E-AC-3 copy for devices that cannot play TrueHD.
  - Each subtitle track: keep or drop, and set or clear its **forced** flag.
  - Choose the **default** audio track and the default subtitle (or none).
  - MP4 limits are shown per track: TrueHD/DTS cannot be copied into MP4 (they are converted to E-AC-3), and
    picture subtitles (PGS, VobSub) cannot be kept.
  - A target file size counts only the kept tracks.
- **Rules for the queue** (remembered): languages to keep for audio and subtitles, leave out commentary tracks,
  and all / forced only / no subtitles. They give the starting choice for each file in the form and decide the
  tracks for files added to the queue with Add files, Add folder or by dropping several. Tracks with no
  language set are kept, and if no audio track matches, the file's default track is kept, so nothing ends up
  silent. A file added with **Add to queue** keeps exactly the tracks ticked for it.
- Converted tracks get a bitrate that suits the format and channels unless one is set. 7.1 converted to AC-3 or
  E-AC-3 (which hold at most 5.1) is mixed down, and a track title naming the old format is updated.
- `keepthelight_cli.exe`: `-audio-tracks`, `-audio-default`, `-sub-tracks`, `-sub-default`, and the rules
  `-audio-lang`, `-drop-commentary`, `-sub-lang`, `-subs`. Without them every track is kept, as before.

## 1.6.1 - 2026-10-25

- The **Queue** section now sits right under **Files**, so both ways of choosing videos are together, followed
  by the settings that apply to both (Source, Video, Audio, Advanced).
- The queue starts closed and opens by itself when files are added, or when files were left from last time.
- A long queue scrolls inside its section (about six files show), so the settings stay close. When the next file
  starts, the list scrolls to it.

## 1.6.0 - 2026-10-25

- **One remembered place for converted files.** **Save converted files** (next to the original, or in a chosen
  folder) moved from the Queue section to the Files section and now applies to single files as well as the
  queue. The output file is filled in from it, and the choice is remembered.
  - Choosing another place with **Save as…** (or typing a path) makes that folder the remembered one. Saving
    next to the original sets it back to "next to the original".
  - Changing the folder moves the output file there and keeps its name.
  - A new input file always gets a fresh output name in the remembered folder (before, a name typed for an
    earlier file was kept).
  - The folder chosen for batches in 1.3.1-1.5.0 carries over.

## 1.5.0 - 2026-10-24

- **Resolution** (under Video): shrink the video to fit 4K (2160p), 1440p, 1080p or 720p. The shape is kept
  (a 3840x1600 film becomes 1920x800 at 1080p), and so is the HDR:
  - HDR10, HLG and HDR10+ metadata carry over unchanged (they describe brightness and colour, not pixels).
  - Dolby Vision: the black-bar sizes it records (the "active area") are scaled with the picture, scene by
    scene, so films that change aspect ratio stay correct. All other Dolby Vision data is kept unchanged.
  - A smaller picture encodes much faster: 1080p is about a quarter of the work of 4K.
  - Videos are never enlarged; one that already fits is left as it is, with a note.
  - The plan line shows the result (for example "resized 3840x1600 → 1920x800"), and the queue list shows each
    file's choice. A target file size's quality guide is judged against the new size.
- **Decode on the GPU** (under Advanced): the graphics chip reads the source video, so the CPU only encodes,
  which speeds up x265, most with 4K sources. Before each file a few frames are test-decoded; if the GPU cannot
  decode that file, it is decoded on the CPU as before. The log says which was used. The setting is remembered
  and used from the next file that starts.
- `keepthelight_cli.exe` has the same options: `-scale 1080p` and `-hw-decode`.

## 1.4.3 - 2026-10-24

- **One window at a time.** Starting Keep the Light while it is already open brings the open window to the front
  instead of opening a second one (two windows would share, and fight over, the same remembered queue and
  settings). Videos dropped on `Keep the Light.exe` while it is open go to that window: one file into the form,
  several into the queue. If the open window does not respond, a new one opens after a few seconds.

## 1.4.2 - 2026-10-24

- The Keep the Light logo now appears at the top of the window, to the left of the name.

## 1.4.1 - 2026-10-24

- **Fix: Dolby Vision files failing with "MP4Box.exe failed; exit status 0xc0000135".** That code means Windows
  could not start MP4Box because a DLL it needs is missing, typically when `mp4box.exe` was copied somewhere on
  its own without GPAC's other files, or when the Microsoft Visual C++ Runtime is missing.
  - Keep the Light now checks that MP4Box, dovi_tool and the other tools actually start. A copy that cannot
    start is skipped in favour of the next one (for example GPAC's own install folder).
  - If none works, the window says which file is broken and why, instead of failing in the middle of a batch.
  - Dolby Vision files are checked for this when they are added, so the problem shows before a batch starts
    (setting Dolby Vision to "Drop (plain HDR10)" still lets them be transcoded).
  - **Check again** re-tests the tools, so installing GPAC or the runtime is picked up without restarting.
  - The log shows which dovi_tool and MP4Box are used.

## 1.4.0 - 2026-10-23

- **Low priority** (under Advanced): transcodes run at Windows' "below normal" priority, so other programs come
  first and the PC stays responsive. When nothing else needs the CPU the encode still runs at full speed. The
  setting is remembered, applies to every file in a batch, and takes effect immediately, also on a transcode
  that is already running.
- `keepthelight_cli.exe` has the same option: `-low-priority`.

## 1.3.1 - 2026-10-23

- **Output folder for batches:** the Queue section has "Save converted files: next to each original / in this
  folder", and the choice is remembered. If the saved folder is not available (deleted, or its drive is not
  connected), the window says so and files are saved next to the originals. **Use current settings for waiting
  files** also moves waiting files to the chosen location.
- Files are now refused when they are added if their output folder does not exist, instead of failing later.

## 1.3.0 - 2026-10-23

- **Batch transcoding.** A new **Queue** section holds files to transcode one after another.
  - Add files with **Add files…** / **Add folder…**, by choosing several files in **Browse…**, by dragging several
    videos onto `Keep the Light.exe`, or with **Add to queue** for the file in the form.
  - Each file keeps the settings that were set when it was added; **Use current settings for waiting files**
    changes them all at once.
  - Every file is checked when it is added, so problems (for example a Dolby Vision profile that cannot be
    re-encoded) show before the queue starts.
  - Outputs go next to each input as `name_hdr.mkv` (or `.mp4`). A file whose output already exists is skipped.
  - Files run one at a time. A failed file does not stop the rest; its reason and log stay in the list.
    Files can be added, removed and reordered while the queue runs. **Stop queue** cancels the current file and
    starts no more.
  - The title bar shows "File 2 of 5", and the time left covers the whole queue.
  - Files that were still waiting are remembered when Keep the Light is closed, and come back (not started)
    the next time.
- **When finished:** do nothing, sleep or shut down, with 60 seconds to cancel. It applies to one run only.
- **The PC no longer goes to sleep during a transcode** (the screen can still turn off). This also applies to
  `keepthelight_cli.exe`.
- A transcode is written to `name_hdr.partial.mkv` and renamed when it is complete, so an interrupted run never
  leaves a half-written file under the real name.
- **Start transcode** now asks before replacing an output file that already exists.

## 1.2.1 - 2026-10-23

- The **temp folder** (under Advanced) is remembered between runs. If the saved folder is no longer available
  (deleted, or on a drive that is not connected), the window says so and temporary files go next to the output
  file as usual. Clearing the field goes back to that default.

## 1.2.0 - 2026-10-23

- **The command-line program is now `keepthelight_cli.exe`** (was `keepthelight.exe`). Scripts that call it need
  the new name. (Strictly a breaking change; kept as a minor release because 1.0 and 1.1 came out the same day.)
- **Helper tools included:** dovi_tool 2.3.4 and hdr10plus_tool 1.7.2 now come in the `tools` folder, with their
  licences and source references in `tools\licenses`.
- **Setup help:** FFmpeg and GPAC (MP4Box) are not included because of their licence terms (see README). When one is
  missing, the window explains where to get it, with **Get FFmpeg** / **Get GPAC**, **Open tools folder** and
  **Check again** buttons. It also warns if the Visual C++ Runtime the bundled tools need is missing.
- MP4Box is now also found in GPAC's normal install folder (`Program Files\GPAC`), so installing GPAC is enough.

## 1.1.0 - 2026-10-23

- **Time remaining:** while a job runs, the title bar and the progress line show an estimate of the time left
  (for example "42% · about 55 min left"). It appears once the encode has run for about 30 seconds and
  updates as it goes; a hardware-encoder retry to hit a target size restarts it.
- **Whole-job percentage:** the percentage now covers the entire job instead of starting again at 0 for each
  step (two-pass encodes, Dolby Vision packaging).
- **Collapsible sections:** Files, Source, Video, Audio and Advanced can each be closed. A closed section shows a
  one-line summary of its settings, and the open/closed layout is remembered. If the file has a problem that
  stops the job, the Source section opens by itself; warnings show as a marker in its summary.
- **About:** an About button at the top right shows information about Keep the Light, the version, a note that
  it was written with the help of Claude, and the open-source licences of the components included in the
  program. Links open in the normal browser or mail program.
- Settings are stored in `%LOCALAPPDATA%\Keep the Light\settings.json`.

## 1.0.0 - 2026-10-23

First release under the name **Keep the Light** (previously "hdrtranscode", versions 0.1-0.9 below).

- New name and icon. The programs are now `Keep the Light.exe` (window) and `keepthelight.exe` (command line).
- Version numbers follow semantic versioning from here on (see above).
- The exe's file properties (Explorer > Properties > Details) show the product name and version.
- Temporary folders are now named `.keepthelight-...`. Window settings and cache moved to
  `%LOCALAPPDATA%\Keep the Light` (the old `%LOCALAPPDATA%\hdrtranscode` folder can be deleted).
- The debug switch is now `KTL_DEBUG=1` (was `HDRT_DEBUG`).

Note: hdrtranscode builds 0.1-0.7 reported "1.0.0" internally. They are unrelated to Keep the Light 1.0.0;
Keep the Light shows its name next to the version (`keepthelight -version` prints "Keep the Light 1.0.0").

### Earlier versions (as hdrtranscode)

| Version | Changes |
|---|---|
| 0.9 | Own window (WebView2) instead of a browser app window, with the old web-server mode kept as a fallback (`-server`); separate `hdrtranscode.exe` (window) and `hdrtranscode-cli.exe` (console); confirm before closing during a transcode; progress in the title bar; app icon; sharp on high-DPI screens; no console windows flashing for ffmpeg/ffprobe |
| 0.8 | Version numbers (`-version`, shown in the window and file name) |
| 0.7 | Target file size |
| 0.6 | Subtitle fix; temp files kept on failure |
| 0.5 | Intel QuickSync encoder |
| 0.4 | Native Windows Browse / Save As dialogs |
| 0.3 | Console stays open and prints the address |
| 0.2 | Added the window (browser-based GUI) |
| 0.1 | Command-line transcoder: HDR10, HLG, HDR10+, Dolby Vision |

Builds 0.1-0.7 were delivered before numbers existed and report "1.0.0" internally.
