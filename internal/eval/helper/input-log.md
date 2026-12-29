# RESUME HERE — music library cleanup
Originally written 2026-11-05 at the first pause. Updated 2026-11-07 (maps finished, sync check, task tracking).
Full history is in RUNBOOK.md (entries 1-181). Commands run: logs/session-logs/commands_<date>.md. This file is the short version to restart cleanly.

## CURRENT STATE (2026-11-19 ~09:00, RUNBOOK 181) - READ FIRST
- DONE 2026-11-20 10:08: Shazam merged into jsonl_db (625 Persian records, commit ccc724d, ~2 min). Was: RUNNING (~07:50): tmux mergeshazam -> logs/merge_shazam_persian_rb181.log (merge Shazam into jsonl_db + validate + commit itself; ~3 min). Then the Persian review page.
- DONE 11:57: Shazam on the 40 'audiobooks' - all Persian music (AcoustID wrong on all 40); page regenerated. Was: RUNNING (~10:45): tmux shazamspeech -> logs/shazam_speech_rb181.log (Shazam on the 40 audiobook candidates, ~20 min, read-only); then regenerate data/reports/review_persian_rb181_20261120.html and commit.
- Last thing that happened (2026-11-20 11:57, RUNBOOK 181): the 40 AcoustID 'audiobooks' are Persian music (Hayedeh 26, Hengameh 6, Homayra 4, Nahid 4).
- Previous (2026-11-20 ~10:45, RUNBOOK 181): audiobook section (40) added to the Persian page; Shazam check of them started.
- Previous (2026-11-20 ~10:30, RUNBOOK 181): Persian review page ready - data/reports/review_persian_rb181_20261120.html (Western 61 proposed to main, 42 to listen; Turkish/Indian/Arabic 33 stay; Persian 489). WAITING: user answers both review pages.
- Previous (2026-11-20 10:08, RUNBOOK 181): Shazam merge done (ccc724d). NEXT: Persian classification + review page.
- Previous (2026-11-20 ~07:50): one-pass rule RETIRED (user); Shazam merge started.
- Previous (2026-11-20 07:41, RUNBOOK 181): Persian Shazam finished (602 match / 20 no match / 3 error), committed.
- Previous (2026-11-19 13:15): Shazam over the 625 flagged Persian records started (option A).
- Previous (2026-11-19 ~09:15): Persian Shazam explained; time estimate corrected (32 s / track).
- DONE 2026-11-19 18:08: Persian Shazam 625 -> match 602, no_match 20, error 3 (committed). NEXT (user go): classify + Persian review page from the jsonl (read-only); the shazam-block merge rides with the ONE combined map pass. Was: RUNNING (2026-11-19 13:15): tmux shazampersian = nas/run_shazam_persian_rb181.sh -> logs/shazam_persian_rb181.log, 625 flagged live Persian records, ~5.5 h, read-only, no commit (commit data/identify/shazam_rb181.jsonl + log when it ends with EXIT=0). Then merge (shazam block) + classify + review page.
- (was: NOTHING IS RUNNING on the NAS.) Everything is committed. Next RUNBOOK entry: 182 (all of this session is RUNBOOK 181 + its "(cont.)" lines).
- MAPS / DATABASE (MAP_DESIGN 13): the working database is jsonl_db/{main,persian,bahai,entities}/*.jsonl + jsonl_db/track_registry.jsonl;
  yaml_db/ (same layout, YAML) is FROZEN at 2026-11-18 - never write to it. All scripts use nas/maps_lib2.py (reads / writes .jsonl).
  Validator: python3 nas/validate_maps_v3.py --registry jsonl_db/track_registry.jsonl --disk /media jsonl_db/main/[!i]*.jsonl
  jsonl_db/persian/map.jsonl jsonl_db/persian/dedupe.jsonl jsonl_db/bahai/map.jsonl jsonl_db/bahai/dedupe.jsonl (33 s; a full map pass ~75 s).
  Show a track: python3 nas/show_track.py <track_id | text> [--only tags,shazam] [--json].
- DONE this session: tags written into 21,930 main files (verified); Shazam (shazamio) chosen as 2nd identification - 826 skips scanned,
  merged as the `shazam` block; maps moved to yaml_db + converted to jsonl_db (0 differences) + scripts switched; census (original snapshot
  28,222 audio; disk now 41,403 distinct audio = 39,954 in the db, 0 missing + 1,003 held out + 446 file links; Navidrome's 52,435 =
  double counting through 866 album-folder symlinks).
- WAITING ON THE USER:
  1 REV1 review page data/reports/review_rb181_20261118.html (349 listen cards, 126 split albums, 477 automatic Shazam agreements) ->
    Save answers -> data/reports/review_answers_rb181_20261118.json
  2 Shazam over the Persian tree (C11) to find the Western tracks / audiobooks: CORRECTED estimate ~32 s per track (skips run: 810 in 7 h 18 min)
    -> all 5,992 live ~53 h; targeted = the 625 flagged live records (mixed 553 + not_persian 72) ~5.5 h. USER CHOSE the targeted run (A) - RUNNING since 13:15.
  3 Niyaz (9 tracks, folk) - Persian tree or stay in main?
  4 Persian review page data/reports/review_persian_rb181_20261120.html (61 Western -> main unless unticked, 42 listen cards) -> Save -> data/reports/review_persian_answers_rb181_20261120.json
- THEN (the one-pass rule is RETIRED - steps may run separately): apply the review answers + the 477 automatic classes (retag / move) + put the split
  albums back together + the 15 M4A-named-.mp3 files (T116b: writer by content, rename .m4a) + whatever the Persian Shazam review decides.
- HELD SNAPSHOTS (do NOT release - C4): pre-retag-t116-20261117-045557, pre-retag-full-20261116-211638, pre-retag-canary-20261116-083315,
  pre-user-selected-p061-20261115-235429, pre-user-selected-20261115-174001, pre-useridentified-20261115-145757, pre-identity-20261114-200748,
  pre-correction-20261113-150622, pre-placement-20261109-234512, + the older ones (pre-music-work-20261104-095547 = the ORIGINAL library).

### RUNBOOK 181 status lines (history, as they were written; newest near the top)
- (block heading) STATUS 2026-11-16 06:12 (RUNBOOK 181) - BOTH NAS JOBS FINISHED OK (p061move EXIT=0/0/0, tagspipe EXIT=0, SAMPLE_EXIT=0; 20 sample copies all ok). Nothing running.
- Last thing that happened (2026-11-16 ~06:30, RUNBOOK 181): Kiro reviewed nas/c1_tags_write_rb180.py (read-only, not edited) - findings in RUNBOOK 181 (cont.): thin sample coverage, read-back misses grouping/ARTISTS/ids/art, track/disc totals, art overwrite, no symlink guard, no canary/--limit. User is reviewing the v4 page.
- FULL TAGS RUN DONE 2026-11-17 03:50 (RUNBOOK 181): 21,829 files retagged + verified (problems 0), committed by hand; 116 mp3 failed SAFE (originals untouched) -> task T116. Snapshot centauri/Media@pre-retag-full-20261116-211638 held (do NOT release - C4).
- NEXT after it: ID1 second identification service (user: songfinder.gg found the obscure jazz; AcoustID untrustworthy); then the 16 skip answers + false-skip fix (artist id / aliases) + split-album count in C1-6i.
- ALSO RUNNING (21:19): tmux shazam = nas/shazam_identify_rb181.py over the 810 remaining skips -> data/identify/shazam_rb181.jsonl, log logs/shazam_skips_rb181.log (read-only, no commit; commit the jsonl + log when it ends EXIT=0). Shazam test: 16/16 equal to the user's answers.
- RUNNING (04:44): tmux tagst116 = nas/run_tags_t116_rb181.sh -> logs/tags_t116_rb181.log (the 116 refused mp3, temp-name fix; commits itself on success - do not commit while it runs; ~1-1.5 h, mostly map rewrite).
- QUEUED (05:08): tmux shazammerge = nas/run_after_t116_shazam_rb181.sh -> logs/shazam_merge_rb181.log (waits for tagst116, commits its result if needed, merges Shazam into the maps, validates, commits on success; must end EXIT=0/0). Do not commit while tagst116 / shazammerge run.
- DONE 2026-11-17 12:24 (RUNBOOK 181): t116shazam EXIT=0/0/0 - T116 101 files verified + committed, Shazam merged into the maps (shazam block), validate none, commit 90709ef. Retagged in total: 21,930 files; 15 refused (T116b).
- DONE 2026-11-18 06:52 (RUNBOOK 181): maps in yaml_db/ (frozen, ebf87e4) + jsonl_db/ (68 files, 531,764 units, 0 differences, bb2a31a). NEXT: switch the scripts to jsonl_db (maps_lib2, validator, tags writer, verify, review).
- SWITCHED 2026-11-18 07:52 (RUNBOOK 181): the scripts use jsonl_db (maps_lib2); full map pass 75 s instead of ~45 min, validator 33 s; yaml_db frozen. VALIDATOR: python3 nas/validate_maps_v3.py --registry jsonl_db/track_registry.jsonl --disk /media jsonl_db/main/[!i]*.jsonl jsonl_db/persian/map.jsonl jsonl_db/persian/dedupe.jsonl jsonl_db/bahai/map.jsonl jsonl_db/bahai/dedupe.jsonl. Show a track: python3 nas/show_track.py <track_id | text> [--only tags,shazam].
- Last thing that happened (2026-11-19 ~08:40, RUNBOOK 181): Persian in MAIN = only 9 (Niyaz, folk); C11a was already moved (RUNBOOK 159). Waiting: user's go for Shazam over the Persian tree. Earlier (~08:20): non-Persian tracks in the Persian tree measured - AcoustID matched only 4,824 of 10,611; clear Western hits ~200+ (Modern Talking 75, audiobooks, Scooter, Britney ...); MB country useless (diaspora = US). Proposal: Shazam the Persian tree. Waiting for the user. Earlier (2026-11-18 ~13:00): Persian census - 10,611 = 5,992 live (5,817 from the 2016 xps15 backup = Mories collection, almost all genuinely Persian) + 4,619 duplicates in Persian/_Dedupe_Review; original library had only Music/Iranian (169). Waiting for the user's view. Earlier (~12:45): Navidrome dedupe question - no feature; ND_SCANNER_FOLLOWSYMLINKS=false ignores linked folders (NAV1). Earlier (~12:30): long version of the census given in the chat. Earlier (12:15): census - original snapshot 28,222 audio; disk now 41,403 distinct audio = 39,954 in the db (0 missing) + 1,003 held out (_NonMusic_Review 518, _ToReconcile 485) + 446 file links; Navidrome 52,435 = double counting through 866 album-folder symlinks (find -L 52,483); Navidrome backup 2026-11-04: 35,758 songs.
- Previous (2026-11-18 07:52, RUNBOOK 181): switch-over to jsonl_db done + tested. NEXT: user answers the review page -> ONE combined pass on jsonl_db.
- Previous (2026-11-18 07:07, RUNBOOK 181): yaml_db + jsonl_db complete and committed.
- Previous (2026-11-18 ~05:20, RUNBOOK 181): user decided yaml_db (frozen) + jsonl_db layout; conversion started.
- Previous (2026-11-18 05:02, RUNBOOK 181): review page READY with Tags now + album / genre fields (data/reports/review_rb181_20261118.html). WAITING for the user's answers (review_answers_rb181_20261118.json in data/reports), then ONE combined map pass.
- Previous (2026-11-18 ~03:00, RUNBOOK 181): review page regenerating again with album + genre answer fields (user). Commit page + log when tmux review ends.
- Previous (2026-11-18 ~02:50, RUNBOOK 181): review page regenerating with a Tags now row (user: L003 showed no tags); same file name, answers kept. Commit the page + log when tmux review ends.
- Previous (2026-11-18 02:41, RUNBOOK 181): review page ready - data/reports/review_rb181_20261118.html (listen 349, split albums 126); waiting for the user's answers.
- Previous (2026-11-17 ~18:20, RUNBOOK 181): T116b cause = 15 M4A files named .mp3; review page built (data/reports/review_rb181_20261117.html, regenerating with the title_matches_untagged rule). NEXT: user answers the page -> ONE map pass applies: his answers + the automatic Shazam classes (retag / move) + the 126 split albums put back + the 15 M4A retag (writer by content) + rename .m4a.
- Previous (2026-11-17 14:57, RUNBOOK 181): status check - t116shazam finished OK (90709ef). NEXT: T116b (15 mp3, read-only look on copies), then use the shazam block to sort the 826 skips.
- Previous (2026-11-17 ~08:50, RUNBOOK 181): JSON Lines put ON HOLD by the user (F1); verify fixed; t116shazam started.
- Previous (2026-11-17 ~05:25, RUNBOOK 181): map-format benchmark (YAML 61 s parse / 31 s write vs JSONL 1.3 / 1.8 s on hip-hop.yaml); proposal JSONL waiting for the user's decision (task F1).
- Previous (2026-11-17 05:10, RUNBOOK 181): T116 re-run wrote 101 of 116 (15 other-cause failures again -> T116b); Shazam merge queued behind it.
- Previous (2026-11-17 05:03, RUNBOOK 181): status check - tagst116 in apply (snapshot pre-retag-t116-20261117-045557 held - do NOT release), expected end ~06:00.
- Previous (2026-11-17 ~05:10, RUNBOOK 181): measured why only 116 - the .tmp name only broke mp3 that ffmpeg cannot recognise by content (probe score < 26: 101 of the refused, 1 of 300 written OK); the other 15 refused have a different cause (open, see the re-run).
- Previous (2026-11-17 04:50, RUNBOOK 181): T116 cause found (temp named .tmp -> ffmpeg could not recognise headerless mp3), fixed, re-run started; shazam finished 668 match / 108 no match / 50 error, committed.
- Previous (2026-11-17 04:25, RUNBOOK 181): full tags run done (21,829 ok, 116 failed safe), committed; shazam 800/810.
- Previous (2026-11-16 21:20): full tags run in apply step (snapshot pre-retag-full-20261116-211638 held); shazam test 16/16 correct; shazam on the 810 skips started. songfinder API rejected by the user (price / rate limit).
- Previous (2026-11-16 ~21:00, RUNBOOK 181): user's 16 skip answers read from data/reports/tags_skips_answers_rb181_20261116.json (Great Ladies of Jazz [Classics] = Nina Simone 1-6 + Pearl Bailey 7-12, one album; S001 The Edge & Sinead O'Connor - Heroine, as is; S013 Elizabeth Cotten - Going Down the Road Feeling Bad; S014/S015 tags right). False skips found (artist names compared as text, not artist id). Nothing applied - WAITING for the user's direction. Earlier 19:44 line below.
- Previous (2026-11-16 19:44, RUNBOOK 181): skips page confirmed complete (826 cards, 12 with mp3 listening copies, EXIT=0); nothing running. Earlier 13:40 line below.
- Previous (2026-11-16 13:40, RUNBOOK 181): status check - the 12 listening copies are in listen/tags-skips/ (user asked). Earlier 13:30 line below.
- Previous (2026-11-16 13:30, RUNBOOK 181): user asked if any browser plays wma - none does; the skips page uses mp3 listening copies (page regenerated). Earlier 13:15 line below.
- Previous (2026-11-16 13:15, RUNBOOK 181): user's S002-S012 (Great Ladies of Jazz [Classics]) investigated - files fine, wma just not browser-playable (mp3 listening copies made), Dinah Washington came from a LOW number-match to an MB release (RUNBOOK 181 cont.); skips page regenerating.
- Previous (2026-11-16 09:50, RUNBOOK 181): canary finished OK (10 files, e6462a3); skips page gets YouTube + Spotify search links, regenerating.
- Previous (2026-11-16 ~07:40, RUNBOOK 181): canary attempt 1 failed safe at the sample (damaged mp3), fixed + restarted; skips page generator written + started. (Earlier ~07:50 line below is the previous state)
- Previous (2026-11-16 ~07:50, RUNBOOK 181): art_suspect flag added, verify + canary run script written, local test EXIT=0, tagscanary STARTED on the NAS.
- Earlier (2026-11-16 ~07:15, RUNBOOK 181): writer nas/c1_tags_write_rb180.py HARDENED per the review (MAP_DESIGN 11.9.8a step 2 note) + local test nas/test_tags_write_rb181.py on copies in work/ -> logs/test_tags_write_rb181.log EXIT=0 (all 5 formats ok, totals kept, existing art kept, art embedded on ogg/opus, re-run safe, symlink/hard link skipped, wrong audio hash -> FAILED no temp). NOT run on the NAS yet.
- CANARY DONE 2026-11-16 09:42 (RUNBOOK 181): 10 real files retagged + verified, commit e6462a3, snapshot centauri/Media@pre-retag-canary-20261116-083315 held (do NOT release - C4). tmux skipspage regenerating data/reports/tags_skips_rb181_20261116.html (YouTube + Spotify links added; log logs/tags_skips_page_rb181.log, commit the outputs when EXIT=0).
- NEXT: (00) USER DECISION WAITING: keep the 12 'Great Ladies of Jazz [Classics]' wma as ONE album (Various Artists, compilation) - not split; then (a) record it as user identification, (b) MEASURE other tracks whose title / artist came from a LOW / doubtful number match inside a collection folder (same failure, MAP_DESIGN 11.9.8a), (c) C1-6i placement fix. (0) discuss the canary 10 files + art_suspect 4,695 with the user, then on his go write the FULL-run script (copy of run_tags_canary_rb181.sh without --canary, sample step dropped, fresh snapshot). (1) give the user the skips page path (data/reports/tags_skips_rb181_<D>.html) when the generator is done; his answers file tags_skips_answers_rb181_<D>.json -> a merge step into the maps (not written yet) -> C1-6i. (2) after the canary: show the user the sample + the 10 canary files (paths, before/after tags, art_suspect); on his go write the full-run script (same steps, --apply without --canary). C1-6i (clean-up) gets the 826 skipped tracks (artist folder mismatch etc.) and the art_suspect list.

## SESSION HANDOVER of RUNBOOK 180 (HISTORY - superseded by CURRENT STATE above; written 2026-11-15 ~23:58)
- State: everything is committed (last Mac commit = the one carrying this block). RUNBOOK entry 180 is the full story of this session
  (move review, git case fix, reference repair, placement correction, identity re-placement, user listening identifications, Persian moves,
  tags step 1 + step 2 writer). Command log: logs/session-logs/commands_20261110.md (all of RUNBOOK 180).
- TWO JOBS WERE RUNNING ON THE NAS when the session ended - check them FIRST (do not start anything until both have finished):
  1 tmux p061move  (P061 Udit Narayan - O Re Gori -> Music/Persian/_Unsorted/_from_main/; held snapshot pre-user-selected-p061-20261115-235429
    taken; it was in its APPLY step) - log logs/move_user_selected_p061_rb180.log, must end EXIT=0/0/0 + COMMIT_EXIT=0 (it commits itself)
  2 tmux tagspipe  (waits for p061move) - tags step 1 v4 into the maps (commits itself only on success), then the step 2 writer in --check
    and --sample 24 mode (tags written into COPIES under work/tags_write/sample - the library is NOT touched) - log logs/tags_pipeline_rb180.log,
    must end SAMPLE_EXIT=0 / EXIT=0; sample results data/checks/retag_sample_rb180_<D>.jsonl; review page data/reports/tags_review_v4_rb180_<D>.html
  Check with: bash /opt/nas/neutron-opt/kiro/nas/job_status.sh  (Mac) - a job is done when its tmux session is gone and its log ends EXIT=...
  After they finish: commit any log files they left uncommitted (git status), update RUNBOOK (entry 181) + this file.
- If p061move did NOT end EXIT=0/0/0: read its log; nothing after the failing step happened; tagspipe then stops itself ("did not end
  EXIT=0/0/0 - nothing done"). If tagspipe step 1 failed: the maps are unchanged (merge_run check) or changed but NOT committed - read
  logs/tags_target_rb180.log, fix, or git checkout the map files.
- WAITING ON THE USER after the jobs: (a) look at the v4 tags review page + the sample, (b) his go for the real write (step 2 --apply; a run
  script with snapshot -> apply -> validate -> checks -> commit-only-on-success still has to be written, like nas/run_move_user_selected_rb180.sh).
- Held ZFS snapshots (do NOT release - C4): pre-user-selected-p061-20261115-235429, pre-user-selected-20261115-174001,
  pre-useridentified-20261115-145757, pre-identity-20261114-200748, pre-correction-20261113-150622, pre-placement-20261109-234512 (+ older ones).
- Untracked on purpose: transcripts/music-move-transcript-10-11-26-yaml-db-fix.md (the user's transcript - leave it to him).
- Kiro hook .kiro/hooks/records-every-step.json (records every step) is active from the next session.

## ONE PROJECT DIRECTORY (user, 2026-11-08, RUNBOOK 107) - READ FIRST
- The project lives ONLY at /mnt/Neutron/Opt/kiro on the NAS = /opt/nas/neutron-opt/kiro on the Mac (NFS). Start Kiro from there.
- The former NAS work dir is now kiro/work/ (it replaced the old Mac mirror output/nas-music-work/). /mnt/Neutron/Opt/music-work is a
  SYMLINK to kiro/work so old scripts still run. Containers: -v /mnt/Neutron/Opt/kiro/work:/work (same /work inside).
- No copying and no NAS sync check any more (rule 5 retired): one place. Git works from both sides (Mac: safe.directory added by the
  user; NAS: git 2.39.5 as root). Never commit from both at the same time.
- SSH: `ssh nas` (or `ssh mulk`) - key and user come from the user's ssh config.
- The old copy /Users/vam/kiro is a frozen leftover (state at commit 264c390); do not work there. Deleting it is the user's call.
- LAYOUT (RUNBOOK 112): work/ is SCRATCH ONLY (git-ignored, empty; never store data there). Data lives in:
  data/baseline/ (baseline_hashes*, track_registry, track_status*, decode_measure) | data/inventory/ (inventories, hashes,
  fingerprint TSVs, spectral, clusters, genre lookups, worklists, scan/, persian_src/) | data/plans/ (plans, apply/move results,
  audits, copy_log) | data/caches/ (genre caches, acoustid cache + proposals) | data/identify/ (C1-6 outputs incl. mb_cache.json)
  | data/checks/ (verify/check/census reports) | logs/ (all .log, logs/identify/) | containers/ (Dockerfiles, lib/mutagen) |
  backups/ (navidrome backup) | nas/ (ALL scripts) | catalogues + entities/ fingerprints/ service-raw/ requery/ at the top.
  Keys: .acoustid_key, .lastfm_key at the top. The music-work symlink is REMOVED (old scripts' /work paths are history).
- Container convention for NEW scripts: -v /mnt/Neutron/Opt/kiro:/kiro:rw (project) -v /mnt/Neutron/Opt/kiro/work:/work:rw (scratch)
  -v /mnt/centauri/Media/Music:/music:ro [-v /mnt/centauri/Media/Bahai:/bahai:ro]; scripts read/write /kiro/data/..., /kiro/<catalogue>/...
- Paths in older entries below (music-work, output/nas-music-work, /Users/vam/kiro) are history.

## TASK TRACKING AND WORK RECORD (mandatory, user 2026-11-07)
The goal is a complete record of what was done and of everything still to do. At EVERY step:
1. The MASTER TASK LIST below is the single list of work. Every task gets a row: things the user asks for, AND things found
   along the way (bugs, anomalies, follow-ups). Add the row AS SOON AS the task appears, before or while doing it - never
   only at the end. If something was done that has no row, add the row and mark it.
2. Mark a row `[x] COMPLETED <date> (RUNBOOK <n>)` with a one-line result the moment it is done. Never delete rows; if a task
   is dropped or superseded, mark it `[-] DROPPED/SUPERSEDED` with the reason. Open rows say `[ ] NOT STARTED` or
   `[~] IN PROGRESS`, and whether they wait on the user.
3. Every step also gets a RUNBOOK entry (what, why, result) and its commands appended to the COMMAND LOG (rule 6 below).
4. Keep "Last thing that happened" and "Next actions" true at all times.

## MASTER TASK LIST
### A. Done this session (2026-11-07)
| # | Task | Key files | Status |
|---|---|---|---|
| A1 | Read RESUME_HERE + both runbooks; compare RUNBOOK.md with output/RUNBOOK.md | | [x] COMPLETED: output/RUNBOOK.md is a stale copy - first 576 lines identical, ends at entry 53b; live copy has 54-69 more |
| A2 | Check MAP_DESIGN.md against the Bahai YAML maps | | [x] COMPLETED: mostly agreed; gaps documented (optional fields, .flv count, Music vs Media root) |
| A3 | Bahai live verification (map -> disk) | nas/verify_bahai_map.py, verify_bahai_snapshots*.sh | [x] COMPLETED (RUNBOOK 70) |
| A4 | Update MAP_DESIGN.md + RESUME_HERE.md after A3 | | [x] COMPLETED (RUNBOOK 71) |
| A5 | Persian builder reviewed, fixed, run, full schema (nulls / [] / full blocks per user) | nas/build_persian_map.py | [x] COMPLETED (RUNBOOK 72): 5,963 + 3,772 |
| A6 | Persian reverse check (disk -> map) | nas/verify_map_reverse.py | [x] COMPLETED (RUNBOOK 73) |
| A7 | Main map, one file per genre (user choice) + dedupe map | nas/build_main_map.py, nas/validate_maps.py, library_maps/ | [x] COMPLETED (RUNBOOK 74): 24 genre files + index |
| A8 | YAML writer bugs found by a real parser (control chars, bare `=`, numeric strings) | build_*_map.py | [x] COMPLETED (RUNBOOK 74) |
| A9 | Path field definitions corrected by the user (origin = true origin; pre_migration = path while _PreMigration existed) | build_*_map.py, nas/verify_history_paths.py | [x] COMPLETED (RUNBOOK 75) |
| A10 | Found + fixed 94 files under nested absolute paths in Persian | nas/fix_nested_paths.py, check_nested_plan_targets.sh | [x] COMPLETED (RUNBOOK 76, 77) |
| A11 | Bahai maps rebuilt to the common schema + definitions | nas/build_bahai_map.py (v1 kept) | [x] COMPLETED (RUNBOOK 78) |
| A12 | .3gp checked (audio-only AAC, NOT from Bahai-Prayers) and added to the Bahai map | | [x] COMPLETED (RUNBOOK 79): 336 tracks |
| A13 | Ava .3gp copies moved from Music/_NonMusic_Review to Bahai/_Dedupe_Review | nas/move_ava_to_bahai_review.py | [x] COMPLETED (RUNBOOK 80): 18 moved |
| A14 | Scan _NonMusic_Review for audio-only files | nas/probe_nonmusic_review.py | [x] COMPLETED (RUNBOOK 80): 57 .webm playable, 352 .m4p DRM |
| A15 | Persian dedupe record on the common core | build_persian_map.py | [x] COMPLETED (RUNBOOK 80) |
| A16 | origin_backup bug (held copy category, not backup) fixed in all builders | | [x] COMPLETED (RUNBOOK 80) |
| A17 | Cafe Mambo Ibiza traced (05-08 never existed) and track 09 returned under Reggae (user) | nas/return_cafe_mambo_09.py | [x] COMPLETED (RUNBOOK 81, 82) |
| A18 | Every NAS work file verified present locally by sha256; missing/different copied | nas/manifest_workdir.py, nas/sync_check_local.py | [x] COMPLETED (RUNBOOK 83): 878 files |
| A19 | /root checked; root .zsh-histfile copied; snapshot + docker provenance recorded | nas/capture_image_versions.sh | [x] COMPLETED (RUNBOOK 84, 85) |
| A21 | Delete the stale output/RUNBOOK.md after verifying it is fully contained in RUNBOOK.md | | [x] COMPLETED (RUNBOOK 87) |
| A20 | Command log for this session written; this tracking section added to RESUME_HERE | output/session-logs/commands_20261107.md | [x] COMPLETED (RUNBOOK 86) |

### B. Open - waiting on the user's decision
| # | Task | Status |
|---|---|---|
| B1 | DECIDED 2026-11-08 (RUNBOOK 119): the .webm DO come into the library, as a separate step at the END after the fixes; DRM .m4p -> C13. 57 playable audio-only .webm (Miss Monique / Siona) in Music/_NonMusic_Review/Electronic/MissMonique: bring into the library? 352 DRM .m4p: leave? | [ ] NOT STARTED |
| B2 | (optional) `docker save` the 3 images (music-tools 724 MB, flacdet 820 MB, arctools 123 MB) | [ ] NOT STARTED |
| B3 | Persian genre key: keep `api`, or map it to a named service? (MAP_DESIGN 9) | [ ] NOT STARTED |
| B4 | Align `_meta` fields across all maps (generated, catalogue, scope, track_count, field_notes) | [ ] NOT STARTED |
| B5 | (optional) re-hash map files to verify content values (only size + first-MB sha1 checked) | [ ] NOT STARTED |
| B6 | output/RUNBOOK.md was a stale copy (ends at 53b) | [x] COMPLETED 2026-11-07 (RUNBOOK 87): verified an exact byte prefix of the live RUNBOOK (sha256), then DELETED at the user's request |
| B7 | NAS key file /mnt/Neutron/Opt/music-work/.lastfm_key (and its mirror copy) holds `LASTFM_API_KEY=<key>` instead of just the key (RUNBOOK 96). The lookup script now copes with both; rewrite the file to the bare key? (credentials file - user's call) | [x] CLOSED 2026-11-08 (RUNBOOK 115): keys are throwaway (user); every script reads a bare key or NAME=value |

### C. Open - next work (backlog)
| # | Task | Status |
|---|---|---|
| C1 | Problem 3 / main-library remediation - design AGREED (MAP_DESIGN section 11, RUNBOOK 88). Steps C1-1 .. C1-G24 below | [~] IN PROGRESS (design done) |
| C1-1 | Design: history map, track_id, audio_md5, identification ladder, album-level genre, relative symlinks, tags written per genre, per-genre cycle | [x] COMPLETED 2026-11-07 (RUNBOOK 88) |
| C1-2 | BASELINE: sha256 + sha1_first_1mb + audio_md5 + audio_packet_md5 of every main-library file before any change | [x] COMPLETED 2026-11-07 (RUNBOOK 89, 90): 30,374 files / 495 GB, 0 read errors; matches the maps exactly; 5,237 earlier sha256 all equal; 40 random host re-hashes OK. File: output/nas-music-work/baseline_hashes.jsonl |
| C1-2b | `status` / `status_message` / `status_checked` per track (user proposal; values + 10% threshold agreed, MAP_DESIGN 11.6) | [x] COMPLETED 2026-11-07 (RUNBOOK 91) for the check: output/nas-music-work/track_status.jsonl - ok 27,436 / partial 2,195 / broken 188 / warning 24. The fields are added to the maps in C1-5 |
| C1-3 | Global READ-ONLY audit (original folders: album/compilation/large_collection/dump/...; scatter; dedupe holes; cross-genre; catch-all destinations; tag coverage; per genre) | [x] COMPLETED 2026-11-07 (RUNBOOK 92): output/c1-audit/audit_summary.md + 4 CSVs. 418 of 1,291 album folders not whole; Reggae/Unknown_Artist/_Singles-MP3 = 1,075 tracks from 120 folders |
| C1-4 | Final placement rules (MAP_DESIGN 11.7) | [x] COMPLETED 2026-11-07 (RUNBOOK 93): album = main artist on (nearly) every track; compilation = VA + real release (kept whole); collection = VA non-release -> tracks placed by artist/album + .m3u in Music/<Genre>/Playlist/ (or Music/Playlist/ if mixed); artist album = real file, compilation = symlink; dump folders searched for hidden albums (tags, file names, origin_path) then per-track; uncertain re-checked after C1-6. Proposed thresholds (80% main artist, 80% one genre) to be confirmed on the C1-6 dry run |
| C1-5 | Maps v2 (track_id, audio hashes, status/status_message/status_checked incl. new `drm` status, identification, links, playlists, history.baseline) for all three catalogues | [x] COMPLETED 2026-11-07 (RUNBOOK 94): validator 0 problems, 39,954 unique ids; v1 fields unchanged except 61 wrong Persian sha256 corrected; v1 archived output/maps-v1-20261107/ |
| C1-5b | Maps schema v3 (user request 2026-11-07): match-score fields for musicbrainz / lastfm / acoustid; clarify/fix the Persian `api` key; `status` percentage capture + a "how much is playable" field (partials); other health/info fields for a complete music-health database. Proposal given in RUNBOOK 98; decisions pending | [x] COMPLETED 2026-11-07 (RUNBOOK 98, 99): proposal given; user accepted all of it (rename pct -> percent) and widened it - continued as C1-5c / C1-5d / C1-5e / C1-7 |
| C1-5c | [x] COMPLETED 2026-11-07 (RUNBOOK 99-104, user approved; entities 12.3, moves 12.6) Maps v3 schema WRITTEN DOWN for approval (MAP_DESIGN 12, RUNBOOK 99): per-service blocks (no `api`), every service field, match scores, matched_by, ids, `health` block (`playable_percent` etc.), audio detail, quality verdicts, twins / better_copy_available, album completeness, tag health, verification | [~] IN PROGRESS - waiting on the user to approve MAP_DESIGN 12 + the 4 questions in RUNBOOK 99 |
| C1-5d | Build maps v3 from what is ALREADY stored (health, audio detail, quality flags, existing scores); empty-but-present for the rest | [~] IN PROGRESS (RUNBOOK 104): movement rules MAP_DESIGN 12.6; builder being written; sample records to the user before the full write |
| C1-5e | Missing-data worklists: per track and per service, what is missing and why (`output/requery/`) | [ ] NOT STARTED - after C1-5d |
| C1-7 | [~] IN PROGRESS (RUNBOOK 114): AcoustID v2 running in tmux `acoustid` (log logs/c17_acoustid_v2.log; v1 lost detail, RUNBOOK 115); merge script nas/c1_merge_acoustid.py ready; nas/c1_mb_scan.py ready for the mirror; AcoustID merged (RUNBOOK 125); MusicBrainz scan running against the mirror (tmux `mbscan`, RUNBOOK 128); Last.fm v2 DONE + merged (RUNBOOK 130); second pass DROPPED for now (RUNBOOK 134) - was: Last.fm v2 running for the 23,836 good-tag main tracks (tmux `lastfm`, log logs/c17_lastfm_v2.log, RUNBOOK 118); after identification re-query only tracks whose names differ + the held-back rest. FULL service scan of every mapped audio file (39,954): AcoustID (fingerprint) -> MusicBrainz (recording/release/release-group/artist, all fields + tag/genre counts) -> Last.fm (track/album/artist info + top tags WITH weights). Raw responses kept verbatim; results written into the maps; re-scans add history, never overwrite. Replaces the per-artist genre caches and the `api` merge (RUNBOOK 41) that lost data | [ ] NOT STARTED - after C1-5d; supersedes C1-6b2/C1-6c (see RUNBOOK 99) |
| C1-7a | APPROVED by the user (RUNBOOK 105): local MusicBrainz mirror on the NAS (metabrainz/musicbrainz-docker, ~350 GB on Neutron with search) so C1-7 is not limited to 1 req/s and re-queries are free (RUNBOOK 105) | [x] DATABASE READY 2026-11-08 08:47 (RUNBOOK 124, 128; replica dump 20261104-002222, http://127.0.0.1:5000 on the NAS; Solr reindex running) - was: setup running in tmux `mbmirror`, log logs/mb_mirror_setup.log; compose project /mnt/Neutron/Opt/musicbrainz-docker, data /mnt/Neutron/Opt/musicbrainz-data, override containers/musicbrainz/kiro-local.yml |
| C1-8 | Decode pass for every file: decoded_sec (-> playable_percent) + gap_count | [x] COMPLETED (found 2026-11-09, RUNBOOK 163): data/baseline/decode_measure.jsonl has all 39,954 files; health.measured is in the maps (dated 2026-11-08). Row was left IN PROGRESS by mistake |
| V3 | (RUNBOOK 163) Validator for the v3 maps: nas/validate_maps.py is the v2 version - on genre / Persian map files it crashes (KeyError 'api', the merged block v3 removed) and flags status_checked_keys on every dedupe record. Write nas/validate_maps_v3.py (common v3 schema, history, registry agreement) and re-check the maps changed in RUNBOOK 159-162 | [x] COMPLETED 2026-11-09 (RUNBOOK 165): nas/validate_maps_v3.py - all 30 catalogue files, 39,954 records, 39,954 unique ids, registry + disk checks clean; only finding = the Bahai-only field leaked_from_music (41), now allowed -> problems none |
| Q1 | [x] DONE 2026-11-09 (RUNBOOK 169: merged into the maps). (RUNBOOK 163) Spectral cutoff for EVERY audio file (39,577 under Music: main 24,646, Persian 10,599, main dedupe 4,332; Bahai not included) with nas/spectral_check.py (RUNBOOK 31 detector) - only ~22% had quality.cutoff_hz; needed for the duplicate quality choice (C1-6d, C11a). tmux `spectral`, log logs/spectral_all_20261109.log, output data/checks/spectral_all_20261109.tsv (resumable); merge into the maps afterwards | [~] MERGING (RUNBOOK 169): scan DONE (39,577); merge into quality.cutoff_hz + quality.checked with history running (tmux mergespec, logs/merge_spectral_20261109.log); suspect flags NOT re-derived yet (rule to agree with the user) |
| Q2 | (RUNBOOK 164, user) Music/_ToReconcile = the user's REPLACEMENT files (separate category; 485 mp3 + broken_tracks.csv + required_tracks.csv + 1 webp; was 264 mp3 in RUNBOOK 124). Step 1 SCAN (running): nas/c1_toreconcile_scan.py - sha256, ffprobe tags, fpcalc, AcoustID, MusicBrainz (mirror), Last.fm -> data/checks/toreconcile_scan_20261109.jsonl + raw answers; tmux `toreconcile`, log logs/toreconcile_scan_20261109.log (~15 min). Step 2 MATCH (next session): per file - replaces a damaged track (status broken/partial, C12 list) / an encrypted track (DRM .m4p in _NonMusic_Review, Bahai WMA DRM) / duplicates an existing good track (better quality?) / completely NEW / not music (e.g. "F-0672 F-102A Automatic Flight Control" is a film soundtrack); tags missing -> to be added from the identification. Report for the user before anything moves | [~] IN PROGRESS (RUNBOOK 164) |
| R1 | Script/output preservation audit: list every script that was edited AFTER it had been run (e.g. status_recheck.py DRM change, baseline_hashes.py --prefix/--only, c1_mb_lookup.py fixes, builders patched for v2), recover earlier versions where they still exist (initial-capture keep-both copies, NAS), and apply the new rule (no in-place edits of a run script; versioned outputs) | [ ] NOT STARTED - found 2026-11-07 (RUNBOOK 99) |
| C1-6 | Identification pipeline (dry run only) in four steps C1-6a..d | [~] IN PROGRESS |
| C1-6a | OFFLINE evidence pass | [x] COMPLETED 2026-11-07 (RUNBOOK 95): output/c1-identify/ - album 1,021 / album_untagged 31 / various 269 / uncertain 52 / dump 79 (82 hidden albums) / small 514 folders; tracks high 21,623, medium 2,002, low 337, none 702; needs: 1,354 folder release checks, 337 track lists, 702 AcoustID |
| C1-6b | MusicBrainz (Last.fm fallback) by album | [x] COMPLETED 2026-11-07 (RUNBOOK 96, 97): 1,392 targets - album confirmed 949 / not found 143; various -> compilation 161, collection 77, album 31; genres for 1,020; 13,320 track matches (9,549 high). CAVEAT: 314 targets matched the wrong edition/release (task C1-6b2) |
| C1-6b2 | [x] REVIEWED 2026-11-08 (RUNBOOK 138): chooser ignored the original folder and picked the biggest release holding the recordings (box sets/deluxe); output kept as evidence only, superseded by C1-6b3. Was: DRY RUN DONE 2026-11-08 (RUNBOOK 136-137) (TO BE REDONE AFTER C1-7, RUNBOOK 99) Fix the release choice for the 314 targets whose track durations do not fit (RUNBOOK 97): (a) pick the release among the search candidates by track count + duration fit (extra detail lookups, cached), (b) treat 'discography' folders (one artist, several album tags, e.g. Michael Jackson Discography) as several albums split by album tag, (c) a release only counts as confirmed when >= ~70% of its numbered tracks match by duration; otherwise its track titles are not used | [x] REVIEWED |
| C1-4b | Placement design REVISED with the user (MAP_DESIGN 11.9): original folder first, two-level layout, compilations/collections/Spotify/singles/_unsorted rules, lowercase names, open genre list, symlinks only; Kiro's layout + block-clone errors recorded | [x] COMPLETED 2026-11-08 (RUNBOOK 138) |
| C1-4c | Layout CONFIRMED (MAP_DESIGN 11.9.3b + 11.9.4): artist folder = tracks/ + album-folder links; compilations real unless another copy; single-release folders only when complete; main unsorted = existing Music/_Unsorted/ (RUNBOOK 140) | [x] COMPLETED 2026-11-08 (RUNBOOK 139) |
| C1-6b3 | [~] IN PROGRESS (RUNBOOK 141-146): v4 full dry run done (data/identify/c16b3v4_*_20261108.csv); DJ sets + podcasts split out (data/identify/dj_sets_v2_20261108.csv, MAP_DESIGN 11.9.9); next: v5 that leaves DJ-set files out of the folder targets, then review lists with the user. Was: PATH-FIRST release choice (MAP_DESIGN 11.9.2-11.9.3): candidate = original folder (parent above cd/disc folders), confirmed against MusicBrainz/Last.fm/AcoustID (title+artist, track count, durations, >= 70%); classify artist album / compilation / collection / dump; never prefer a bigger release over the one the folder names. New script (not an edit of c16b2_release_choice.py), new dated outputs; dry run; sample review with the user | [~] IN PROGRESS (RUNBOOK 141): nas/c1_track_cache.py (tmux `trackcache`, log logs/c1_track_cache_20261108.log) then nas/c16b3_path_release.py - test with --only, then full dry run |
| C1-6c | AcoustID for tracks still unidentified, using the stored fingerprints | [-] SUPERSEDED by C1-7 (AcoustID for EVERY file, RUNBOOK 99) |
| C1-6d | Placement plan DRY RUN (nas/c1_placement_plan.py, maps + entities only) | [x] COMPLETED 2026-11-09 (RUNBOOK 174-178): v1-v9; FINAL = v9 (commit e17ac7e, plan data/plans/placement_plan_20261109-v9.csv, analysis data/checks/placement_analysis_20261109-v9.txt): 28,978 in = out, 47 genres, _Unsorted 411, 344 doubled album slots left (194 = lossless copies kept by the user rule) |
| C1-6e | User review of the dry run | [x] COMPLETED 2026-11-09 (RUNBOOK 175-178): done in the chat round by round; user: run it in after v9 |
| C1-6f | APPLY (nas/c1_apply_placement.py via nas/run_apply_rb179.sh) | [x] COMPLETED 2026-11-10 00:10 (RUNBOOK 179): snapshot centauri/Media@pre-placement-20261109-234512 (HELD, music-project); moved 28,978 / failed 0; links 1,351, playlists 126, side files 1,680, 531 non-audio leftovers -> Music/_Dedupe_Review/placement-20261109/_leftover/, 11,671 empty folders removed; journal data/plans/apply_journal_20261109.jsonl (32,666 lines, all ok); maps + registry rewritten (commit ba9400c); 6 Bahai dedupe records got leaked_from_music (fixval); verify (nas/verify_placement_rb179.py): audio files snapshot 29,355 = now 29,355, 456 full sha256 identical |
| C1-6g | R2 reconciliation (nas/reconcile_snapshots.py) | [x] RUN 2026-11-10 02:19 (RUNBOOK 179): NOT_FOUND 0 - all 28,123 original-library audio files found now; Backups 43,946 rows: 24,209 found now + 19,730 still in Backups + 7 unreadable (deleted from live Backups in RUNBOOK 26 and never hashed: 6 x shoghi/Persian/Mansoor/Mansur - Crazy *.wma + 1 Mahasti mp3 of 0 bytes) -> follow-up C1-6j. Output data/checks/reconcile_20261110.csv + _summary.txt |
| C1-6h | TAGS - separate task + separate script AFTER the moves are applied and verified (user, RUNBOOK 175): full tags (artist, album artist, album, title, track, disc, year, genre) where the identity is confirmed (release match or MusicBrainz recording, incl. AcoustID-identified PARTIAL tracks); genre only for default-placed tracks; broken / drm: nothing (C12). Old tags into history; audio_md5 re-checked against the baseline after every write | [~] IN PROGRESS (RUNBOOK 180): step 1 v4 + STEP 2 writer written (nas/c1_tags_write_rb180.py; MAP_DESIGN 11.9.8a). Queued in tmux tagspipe behind p061move: step 1 v4 (maps) -> step 2 check -> sample of 24 written into COPIES (library untouched); log logs/tags_pipeline_rb180.log. Then the user reviews data/reports/tags_review_v4_rb180_<D>.html + the sample -> his go -> step 2 --apply (held snapshot first) |
| C1-6i | CLEAN-UP after the placement (user: later): 411 in _Unsorted (list in the chat RUNBOOK 179: no artist 174, artist without genre 131 incl. Siona Records -> house and Sonbol Taefi -> Bahai, album without genre 88, DJ 18), ~150 true duplicate album slots, 27 loose tracks with an empty artist folder (non-Latin artist names -> <genre>/tracks/), 7 artist links to image-only single folders, playlist names, questionable YAML data/plans/questionable_20261109-v9.yaml | [ ] NOT STARTED - also gets (RUNBOOK 181): the 826 tracks tags_target skipped (artist folder mismatch, swapped title, slot mismatch) and the retag art_suspect list (existing picture kept while album / artist corrected) |
| ID1 | [~] IN PROGRESS 2026-11-16 (RUNBOOK 181): Shazam via shazamio chosen - 16/16 on the user's answers; running on the 810 other skips. NEXT: merge into the maps (own shazam block), use it to place / tag the skips, then the split-albums + doubtful identifications. (RUNBOOK 181, user) SECOND audio identification service: AcoustID has too many wrong identifications; songfinder.gg identified every track of Great Ladies of Jazz [Classics]. Find a usable service (Shazam-type: shazamio, ACRCloud, AudD ...), test it on the user-checked tracks, then on the doubtful identifications | [~] IN PROGRESS (RUNBOOK 181): Shazam (shazamio) 16/16 on the user's answers; skips run DONE 668 match / 108 no match / 50 error (data/identify/shazam_rb181.jsonl). NEXT: merge into the maps (own shazam block), compare with tags / file name / folder, place + tag the skips |
| F1 | [x] COMPLETED 2026-11-18 (RUNBOOK 181): yaml_db frozen (ebf87e4), jsonl_db built with proof (bb2a31a), scripts switched (fbf924e) - full pass 75 s, validator 33 s. Optional left: git textconv for readable jsonl diffs (repo config change - user). (RUNBOOK 181, user) faster map format: YAML parse/write is the 1-hour bottleneck; benchmark says JSON Lines ~45x faster parse / ~17x faster write, SQLite fast but binary in git. Decide format, then convert once + adapt maps_lib2 / validator / readers (MAP_DESIGN change) | [ ] WAITING ON THE USER |
| T116b | (RUNBOOK 181) the 15 mp3 refused twice | [~] CAUSE FOUND 2026-11-17: they are M4A (AAC, ftypM4A) named .mp3; writer must choose the format by content; retag + rename to .m4a in the next combined map pass |
| NAV1 | (RUNBOOK 181) Navidrome double-counts every track reached through the 866 album-folder symlinks (52,435 songs vs 41,403 files) - decide for the Navidrome rebuild: no folder links (only file links / playlists), or a Navidrome setting that ignores symlinks. FOUND (RUNBOOK 181): ND_SCANNER_FOLLOWSYMLINKS=false (Scanner.FollowSymlinks, default true) ignores symlinked directories; Navidrome has no dedupe feature / plugin | [ ] NOT STARTED - with the Navidrome rebuild / AUDIO1 |
| AUDIO1 | (user, RUNBOOK 181, final clean-up stage, he may do it himself) rename Music -> Audio (or a synonym for listening material) with Main-Music, World-Music, Persian-Music, Bahai-Music, Bahai-Prayers, AudioBooks, PodCasts, Sound-Samples / Audio-Samples; one Navidrome library per category | [ ] NOT STARTED - at the end |
| REV1 | (RUNBOOK 181) review page data/reports/review_rb181_<D>.html: listen cards (Shazam conflict / no match / error), 126 split albums, automatic Shazam agreements -> user answers -> apply in ONE combined map pass | [~] WAITING ON THE USER |
| T116 | (RUNBOOK 181) 116 mp3 the full tags run refused (101: ffmpeg cannot read the packets of the retagged temp, 15: packet hash differs) - originals untouched, tags not written; find why (ID3v2.3 -> 2.4 save on these files?) and retag them | [~] IN PROGRESS 2026-11-17 (RUNBOOK 181): CAUSE = temp named .tmp, ffmpeg cannot recognise headerless mp3 without the extension; writer fixed (297054e); re-run tmux tagst116 |
| C1-6j | R2 follow-up: hash the 7 'unreadable' Backups files from the snapshot Backups@pre-music-move (reconcile read the live Backups path) and look them up (shoghi was copied whole in RUNBOOK 24, so they are most likely in Persian) | [ ] NOT STARTED |
| C1-6k | Bahai content check for the whole library (rule found RUNBOOK 178: a folder is Baha'i by CONTENT - audio in the Bahai map, Baha'i writing in a title, a confirmed artist) - list candidate folders in the chat | [ ] NOT STARTED |
| C1-6l | Git case problem (RUNBOOK 180): core.ignorecase=true hid 16 lowercase genre maps from git | [x] COMPLETED 2026-11-10 (RUNBOOK 180): core.ignorecase=false, 16 empty capitalised husks removed, 16 lowercase maps committed (3402254); 55 tracked = 55 on disk. RULE: never set core.ignorecase=true here; the project is on a case-sensitive file system |
| C1-6m | Review follow-ups (RUNBOOK 180): (a) 33 playlist entries in 13 playlists point at <genre>/<artist>/tracks/ names but the track sits in an album folder - regenerate from the final paths; (b) reconcile: 24,257 original-library matches are on size + first-MB sha1 only - upgrade to sha256; (c) FINAL full sha256 re-hash of the whole library against the baseline BEFORE C4 releases the snapshots (~1.7 h, tmux); (d) script hygiene (NOW URGENT, RUNBOOK 180: the run scripts commit even when validate fails - 71a48e7; the apply does not update dedupe references of moved live files): write maps tmp+rename, apply resume, journal the rmdirs, no commit after a failed validate, fix the pre-commit hook awk `\.` warning; (e) folder ownership 1000:1000 vs files root:root | [~] IN PROGRESS: (d) hook awk warning FIXED + case guard added (RUNBOOK 180, 2070611); (a) playlists DONE in C1-6n; validator reference checks DONE (C1-6n); rest (b) reconcile sha256, (c) full re-hash before C4, (d) script hygiene (NOW URGENT, RUNBOOK 180: the run scripts commit even when validate fails - 71a48e7; the apply does not update dedupe references of moved live files), (e) ownership NOT STARTED |
| C1-6n | MAP REFERENCE REPAIR (RUNBOOK 180, user: the YAML is the source of truth): duplicate_of of 4,968 main dedupe records (379 ok, 346 folder, 4,073 stale path, 170 null) + 6 truncated Bahai; 33 playlist entries missing from the maps and the .m3u files; wrong musicbrainz.recording_id on some dedupe records (extent to measure); validator to check that every reference resolves (duplicate_of = an existing file, links, playlists, every .m3u line <-> the maps). Proposal to the user first (reference by track_id?) | [x] COMPLETED 2026-11-14 00:37 (RUNBOOK 180, commit b86a923): duplicate_of + duplicate_of_track_id on every dedupe record (main 4,753 resolve to a file, 32 null with a note), playlists from the .m3u files, 33 dangling lines fixed; validator with reference checks clean. Follow-ups: 176 no-live-copy -> C12; 19 suspects -> C1-6i / C11; 3 unresolved -> C11 |
| C1-6o | PLACEMENT CORRECTION (RUNBOOK 180, user "fix it"): strict same-song test (nas/c1_strict_same_song_check.py v2: 419 wrong demotions, 242 songs missing from the library, 129 misnamed live slots); correction plan nas/c1_correction_plan_rb180.py (restore / rename / renumber_disc / link_aside / link_repoint / playlist_line; rules MAP_DESIGN 11.9.7c: no edition folders, second release = next disc, version marker, track id only as tie-breaker); review web page nas/c1_correction_report_rb180.py -> data/reports/correction_review_rb180_<D>.{html,yaml,csv,md}; user reviews in the .yaml, THEN the apply script (not written) | [x] COMPLETED 2026-11-13 15:42 (RUNBOOK 180, commit 88319cf): 609 files moved (restore 183 - songs back in the library, rename 366, renumber_disc 60), 0 failures; link_aside 31, link_repoint 6, 10 playlist lines; validate clean; inode proof OK (audio 40,532 = 40,532, nothing lost / changed); snapshot centauri/Media@pre-correction-20261113-150622 HELD. Review files kept for later corrections (data/reports/correction_review_rb180_20261110.*) |
| C1-6p | Hospitality-type root cause for the future: placement same_rec() trusted musicbrainz.recording_id from album position matching (no length / AcoustID / original-name veto); title_of() ignored the original file name; original CD n / Disc n folders not used for the disc number. Any future placement run must use same_song_lib.py | [ ] NOT STARTED - note for the next placement |
| C1-6q | (RUNBOOK 180) WRONG-IDENTITY PLACEMENTS found by the identity scan (data/checks/identity_scan_split_rb180_20261114.csv): 238 live loose tracks whose tags + original file name (+ sound for 213) name one song but the placement named / placed them as another (Kaiser Chiefs Ruby = simone-young verdi requiem ...); 64 files to LISTEN (sound vs good names: A_listen 29 + B_other 35). Proposal: re-place the 238 from the agreeing evidence (plan + review page first), the 64 listen cases: web page with players (user, no files pulled) data/reports/identity_listen_rb180_20261114.html, answers in data/reports/identity_listen_verdicts_rb180_20261114.yaml | [~] IN PROGRESS (RUNBOOK 180): re-placements + user identifications done (71a48e7, 20185ea); user-selected moves DONE (0faa459: 11 into the Persian tree, DJ Bahar -> house/dj-bahar); P061 Udit Narayan RUNNING in tmux p061move (log logs/move_user_selected_p061_rb180.log) |
| C1-G00 | Re-plan the genre cycles on the NEW genre list | [-] SUPERSEDED 2026-11-09 (RUNBOOK 170): user - ONE snapshot + ONE batch for the whole main library; rows C1-G01..G24 superseded too |
| C1-G01 | Genre cycle: Techno (27 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G02 | Genre cycle: Dubstep (36 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G03 | Genre cycle: Metal (100 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G04 | Genre cycle: Spoken_Other (106 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G05 | Genre cycle: _Recovered (113 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G06 | Genre cycle: Trance (140 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G07 | Genre cycle: House (172 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G08 | Genre cycle: New_Age (176 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G09 | Genre cycle: Blues (319 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G10 | Genre cycle: _Unsorted (351 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G11 | Genre cycle: Soundtrack (407 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G12 | Genre cycle: Folk_Country (438 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G13 | Genre cycle: Classical (590 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G14 | Genre cycle: Punk (591 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G15 | Genre cycle: World (671 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G16 | Genre cycle: Drum_n_Bass (673 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G17 | Genre cycle: Jazz (793 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G18 | Genre cycle: Electronic (1598 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G19 | Genre cycle: RnB_Soul (1769 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G20 | Genre cycle: Pop (2280 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G21 | Genre cycle: Compilations (2419 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G22 | Genre cycle: Hip-Hop (2994 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G23 | Genre cycle: Reggae (2997 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| C1-G24 | Genre cycle: Rock (4904 tracks) - plan, user review, snapshot, apply, verify, rebuild maps, sync | [-] SUPERSEDED (RUNBOOK 170: one snapshot + one batch for the whole library, applied RUNBOOK 179) |
| R2 | (RUNBOOK 173, user) RECONCILIATION after the final migration, BEFORE any snapshot release / clean-up (C4): nas/reconcile_snapshots.py (written, NOT run; host, read-only) - every audio file in Media@pre-music-work (Music + Bahai-Prayers) and every Backups inventory row (Backups@pre-music-move) must be found now (main, _Dedupe_Review, review areas, Recordings) or still in Backups; reuses all earlier sha1_first_1mb scans (music, music2, premig, pcomb, baselines) + sha256 files; reads only uncovered files | [ ] NOT STARTED - after the apply (user) |
| C2 | Clean the ~3,497 non-audio leftovers in _PreMigration, then retire _PreMigration (RUNBOOK 57/58) | [ ] NOT STARTED |
| C3 | Decide the fate of Music/_Dedupe_Review, Music/_NonMusic_Review, Persian/_Dedupe_Review, Bahai/_Dedupe_Review | [ ] NOT STARTED |
| C4 | (RUNBOOK 123: a scheduled scrub of centauri started 2026-11-08 00:00 - when it completes with 0 errors, the scrub part is done) `zpool scrub centauri`, then release/destroy the 6 held snapshots (frees ~308 GB on Backups, clears block-clone usage) | [ ] NOT STARTED - irreversible, needs the user's go |
| C5 | Review the 1,224 short/unreadable files left in Backups (RUNBOOK 25-27) | [ ] NOT STARTED |
| C6 | Write corrected tags into the audio files (nothing written to any audio file as of RUNBOOK 27) | [x] COMPLETED 2026-11-17 (RUNBOOK 181): 21,829 main files retagged from tags_target (+ T116 re-run) |
| C7 | Old Android phones: back up and recover the father's prayer/chant recordings | [ ] NOT STARTED |
| C8 | Failed L2ARC cache device sdn1 | [ ] NOT STARTED |
| C9 | Network project (network-spec.md) | [ ] NOT STARTED |
| C10 | Empty folders left by moves (e.g. the two Ava source folders in _NonMusic_Review) - tidy with C2/C3 | [ ] NOT STARTED |
| C11a | (RUNBOOK 156, user) Persian copies stranded in the MAIN dedupe area: 805 records in main_catalogue/dedupe.yaml (files in Music/_Dedupe_Review/..., mostly From-Backups/.../Mories/...) are byte-identical twins of tracks that are now in Persian - the dedupe often kept the junk-named copy (e.g. ShiRazDownLoad numeric names) and dropped the well-named one. Re-run the Persian dedupe over Persian + these 805 using the better copy (name, tags, original path as evidence); move the main-area copies out of the main catalogue (to Persian, Persian/_Dedupe_Review or Persian/_Unsorted) | [~] MOVED (RUNBOOK 159): the 805 went to Music/Persian/_Dedupe_Review; OPEN: re-run the Persian dedupe so the better-named copy is kept (row was stale, found RUNBOOK 181) |
| C11 | (RUNBOOK 180, user: widen the Persian catalogue to Middle Eastern / Asian music - an Arabic section, Turkish / Kurdish, Indian - see MAP_DESIGN; the files moved in from main sit in Persian/_Unsorted/_from_main) (RUNBOOK 180 finding: the Persian catalogue also holds WESTERN tracks from the Mories collection - Michael Jackson, Britney Spears, Nelly Furtado ... - to sort out of Persian) After the main library: revisit Persian + Persian/_Unsorted with the new history format and update their maps (user). Known case (RUNBOOK 154): Music/Persian/Pop/Mohsen_Chavoshi/Greedy/ is really "Haris" (2011, in MusicBrainz) - album name taken from a ShiRazDownLoad watermark tag; the well-named copy sits in Music/_Dedupe_Review | [ ] NOT STARTED |
| C12 | (RUNBOOK 120: 603 damaged live tracks checked; better copy in the library for 51 - data/checks/c12_better_copies_20261108.csv; 552 need the Backups snapshot / re-sourcing) Damaged audio (pre-existing, not caused by this work; RUNBOOK 90, 91): 18 BROKEN tracks in the live library (< 10% decodes, e.g. Metallica The Day That Never Comes 5.2 s of 476 s; Steal My Kisses + Beatles Hello Goodbye zero-started) and 500 truncated partials (244 decode < half). Find better copies (dedupe twins in _Dedupe_Review, Backups, AcoustID-identified re-source) or move to review; decide per genre cycle. Optional: reconsider the 10% threshold for the badly truncated ones | [ ] NOT STARTED |
| C14 | PARKED by the user 2026-11-08 (RUNBOOK 124): not on TrueNAS, later. ARM failed (unprivileged app); whipper image containers/cdrip/ kept. CD ripping to FLAC with ARM on the NAS (2 USB Blu-ray drives; rips -> Media/ARM-CD-Rips staging, then baseline/maps/placement like any source; MusicBrainz disc ID = exact release). ARM app stuck Deploying - diagnosed RUNBOOK 123 (scrub + apps on HDD pool) | [~] IN PROGRESS - user decisions pending (RUNBOOK 123) |
| C15 | END STEP (user): bring in the user's replacements in Music/_ToReconcile (264 mp3; 256 match DRM .m4p tracks, data/checks/toreconcile_matches_20261108.csv) together with B1 (.webm) | [ ] NOT STARTED - at the end |
| C12a | Identify the damaged tracks for replacement (RUNBOOK 126): AcoustID (206 of 603 already identified) -> twins' tags -> file name / pre_migration_path / origin_path -> album context + MB track list (local mirror) + length fit; output identity + source + confidence per track; rebuild the required list | [ ] NOT STARTED - after the MB mirror is up |
| C12b | (user, RUNBOOK 175; part of C12) REPLACEMENT WORKLIST YAML for every broken / partial / drm track (main first, Persian + Bahai after): cut-down record per track - track_id, status + status_message + playable_percent, current_path, pre_migration_path, origin_path, origin_backup, tags on the file now, MusicBrainz (recording / release / artist / title / length), AcoustID best (score, artist, title), Last.fm (artist / track / album), folder decision + release, better copy in the library if any - so the user can tell what each track really is and find a good replacement | [ ] NOT STARTED - with C12 |
| C13 | (RUNBOOK 119: 352 .m4p = iTunes purchases from 4 Apple IDs; options re-download from purchase history / authorise a Mac / iTunes Match; per-Apple-ID list after the fixes) DRM-protected files (status `drm`, RUNBOOK 94): 15 Bahai Amri WMA (Windows Media DRM PersonalV2: Dordaneeh 01-07, selecton bahi m/Shefa + 7 prayers) - unplayable without the licence; plus 352 iTunes FairPlay .m4p in Music/_NonMusic_Review (not mapped). Find unprotected copies (backups, other folders) or re-source; decide | [ ] NOT STARTED - found 2026-11-07 |

### D. Earlier map-work rows (kept for history)
| Step | Catalogue | Map | Dedupe map | Status |
|---|---|---|---|---|
| 1 | Bahai | bahai_map.yaml | bahai_dedupe_map.yaml | [x] COMPLETED -> now 336 tracks / 41 entries (A11-A13) |
| 2 | Persian | persian_map.yaml | persian_dedupe_map.yaml | [x] COMPLETED -> 5,963 / 3,771 (A5, A15, A17) |
| 3 | Main | library_maps/ (24 files + index) | library_dedupe_map.yaml | [x] COMPLETED -> 24,664 / 5,179 (A7, A17) |

Last thing that happened (2026-11-15 ~23:58, RUNBOOK 180, END OF SESSION): see SESSION HANDOVER at the top - tmux p061move (P061 to Persian, in its apply step) and tmux tagspipe (tags step 1 v4 + step 2 check + sample on copies) were running; everything else committed. Snapshots HELD: pre-user-selected-p061-20261115-235429, pre-user-selected-20261115-174001, pre-useridentified-20261115-145757, pre-identity-20261114-200748, pre-correction-20261113-150622, pre-placement-20261109-234512.
11.9.9 DJ sets / radio shows / podcasts). C1-6b3 path-first release choice: final dry run v5 (nas/c16b3_path_release_v5.py) ->
data/identify/c16b3v6_{folders,tracks}_20261108.csv (v6, RUNBOOK 152; v5 numbers: 24,114 live tracks in folders: artist_album 11,002, compilation 4,308, collection
4,069, dump 1,326, album_unconfirmed 1,247, uncertain 1,131, single_release 507, loose 437; 689 folders on the review list).
DJ sets + podcasts: data/identify/dj_sets_v3_20261108.csv (550 live; station rules data/identify/dj_station_overrides.csv).
User confirmations: data/identify/user_confirmed_releases.csv (100 Best of Bach). Fast caches: data/caches/*_20261108.*.
Mirror kept at /mnt/Neutron/Opt/musicbrainz-docker (http://127.0.0.1:5000 on the NAS).

### Next actions
OLD (RUNBOOK 179, superseded by the line below): 1. (done: fixpaths EXIT=0, commit 3730338). 2. C1-6h TAGS ... (see RUNBOOK 179).
CURRENT (RUNBOOK 181, 2026-11-19): see CURRENT STATE at the top (waiting on the user: review page answers, Persian Shazam go, Niyaz; then ONE combined map pass on jsonl_db).
OLD (RUNBOOK 180, done / superseded): 1. tmux p061move then tmux tagspipe RUNNING - check logs/move_user_selected_p061_rb180.log (EXIT=0/0/0) and logs/tags_pipeline_rb180.log (step 1 v4 committed, step 2 check counts, SAMPLE_EXIT=0); show the user data/reports/tags_review_v4_rb180_<D>.html + data/checks/retag_sample_rb180_<D>.jsonl; discuss. 2. On his go: step 2 --apply in tmux (held snapshot first; run script still to write: snapshot -> apply -> validate -> audio-file count + after-sha256 sample -> commit only on success). 3. C1-6i clean-up (22 held duplicates, genre-unverified re-placed files), C1-6j, C1-6k, C1-6m. 4. C11 (incl. widening Persian to Middle Eastern / Asian, Western tracks in Persian), C12 (+176 no-live-copy), C13, C15. Do NOT release the held snapshots (C4). Rules: commit before every run; one check per long job, no sleeps; show the data in the chat; records every step; no new run while something is out for the user to check; commit only on success; waiters use exact tmux names.
DECIDED by the user (RUNBOOK 170) - finish fast, no more side trips:
- REVIEW LIST: DEFAULTS for the 216 open folders (data/identify/c16b4v2_review_evidence_20261109.csv): name_confirmed 9 -> confirmed;
  default_album 16 -> album from folder name + tags; default_individual 191 -> tracks placed one by one by their identity. All flagged.
- QUESTIONABLE FILES -> one SEPARATE YAML (data/plans/questionable_<D>.yaml): every file placed by a default / unconfirmed / uncertain /
  unverified rule, with track_id, ORIGINAL path (pre_migration_path + origin_path), current path, PLANNED path, reason. Clean-up
  passes come AFTER the reorganisation.
- APPLY: ONE ZFS snapshot + ONE batch for the whole main library (no per-genre cycles, no pilot, no Navidrome check - the user checks
  locally). The C1-G01..G24 rows are SUPERSEDED.
0. DONE: decisions merge applied + validated + committed (RUNBOOK 173, 0f7a174). NEXT: C1-6d placement dry run (genre rule MAP_DESIGN 11.9.6b), then ONE snapshot + apply, then R2 reconciliation before C4. (old:) spectral merge applied (RUNBOOK 169). FIRST: check logs/merge_decisions_stats_20261109.log (--stats-only), fix if needed, then RUN nas/c1_merge_decisions.py (RUNBOOK 172) in tmux: docker run --rm --network none -v /mnt/Neutron/Opt/kiro:/kiro:rw -v /mnt/Neutron/Opt/kiro/work:/work:rw music-tools:1 python3 /kiro/nas/c1_merge_decisions.py /kiro --out /work/merge_decisions --apply ; then validate_maps_v3.py; commit (big files: commit in tmux on the NAS).
1. DECISIONS MERGE FIRST (user, RUNBOOK 171 - the maps are the database; everything since C1-6b2 is only in CSVs, Kiro's error):
   ONE merge script (maps_lib.merge_run, scratch -> check -> apply, history) that writes into the maps: identification (source,
   confidence, run), musicbrainz.release_id / release_group_id / medium / track (c16b3v6_tracks), album (class, whole, present /
   expected), notes (questionable flags + reason), playlists (collections / Spotify / DJ); completes the chosen releases in
   entities/musicbrainz_releases.yaml from service-raw (no new lookups); new entity store entities/decisions.yaml (user confirmed
   releases, user collections, station rules, DJ series, defaults). Inputs: data/identify/c16b3v6_*, c16b4v2_review_evidence_*,
   dj_sets_v3_*, user_confirmed_releases.csv, user_collections.csv, dj_station_overrides.csv, dj_series_aliases.csv, podcast_folders.csv.
   Run in tmux, validate with nas/validate_maps_v3.py. AFTER THIS no script reads those CSVs again.
2. C1-6d placement plan (dry run) per MAP_DESIGN 11.9 - reads ONLY the maps + entities/: every main file -> new path + name + genre (album genre from MusicBrainz /
   Last.fm tags of its release, else the artist's top tag), artist folders + tracks/, compilation symlinks, album links, playlists
   (collections, Spotify, per-DJ), DJ sets + podcasts (dj_sets_v3), side files (.cue / art), dedupe choices (spectral cutoff), tag
   values to write; user confirmations (user_confirmed_releases.csv, user_collections.csv); output the plan + the questionable YAML.
   Show the user: the new genre list + one sample page. Then ONE snapshot + ONE apply (moves + tags, history in the maps), validate.
3. After that: _ToReconcile matching (Q2), Persian (C11/C11a), DRM (C13), damaged (C12).
3. Optional later: slim the catalogue files (AcoustID candidate release lists live in the recording entities; RUNBOOK 135).
4. Credits (user, RUNBOOK 137): start a NEW session per task from this file; batch steps; long jobs start-check-stop; the user
   checks logs with `ssh nas tail -3 <log>`.

## LINKS: documents and where outputs are stored (all under /Users/vam/kiro/)
- UPDATE 2026-11-18 (RUNBOOK 181, MAP_DESIGN 13): the maps are NO LONGER in main_catalogue/ persian_catalogue/ bahai_catalogue/ entities/ data/baseline/track_registry.jsonl - they are in jsonl_db/ (working) and yaml_db/ (frozen). The paths below are history.
- CATALOGUE FOLDERS (user, RUNBOOK 101-102) - the maps live ONLY here; the folder names the catalogue, so file names do not repeat it:
  - main_catalogue/ (was library_maps/): <Genre>.yaml x24 (e.g. Rock.yaml, _Unsorted.yaml), index.yaml, dedupe.yaml
  - persian_catalogue/: map.yaml, dedupe.yaml
  - bahai_catalogue/ (was bahai_artifacts/): map.yaml, dedupe.yaml, data/, scripts/
  Old names: library_map_<Genre>.yaml, library_map_index.yaml, library_dedupe_map.yaml, persian_map.yaml, persian_dedupe_map.yaml,
  bahai_map.yaml, bahai_dedupe_map.yaml (git history keeps the moves). index.yaml still lists the OLD file names inside it until the
  v3 rebuild regenerates it. Scripts that already ran still use the old paths and are not edited (rule) - new versions use these.
  Older lines below that name library_maps/, bahai_artifacts/ or the old file names are history.
- Design document (structure, ordering, what was agreed and why): MAP_DESIGN.md (also copied into bahai_artifacts/)
- Work state after compaction: MAPS_WORK_STATE.md
- Command logs: logs/session-logs/commands_<date>.md (every command run, per session).
- Runbook: RUNBOOK.md at the top level (the only copy; the stale output/RUNBOOK.md was deleted, RUNBOOK 87). Map work is entries 68, 69, 70 (Bahai live verification), 71 (doc updates) 72 (Persian maps) 73 (Persian reverse check), 74 (main per-genre maps), 75 (path definitions corrected), 76-77 (nested-path fix) and 78 (Bahai rebuild). Problems 1 and 2 are entries 64-67.
- Bahai artifacts: bahai_artifacts/ (maps/, scripts/, data/, MAP_DESIGN.md). Maps also at bahai_map.yaml and bahai_dedupe_map.yaml
- Main builder: nas/build_main_map.py. Main maps: library_maps/ (24 per-genre files + library_map_index.yaml) and library_dedupe_map.yaml. Validator: nas/validate_maps.py.
- Persian builder: nas/build_persian_map.py (run and verified). Persian maps: persian_map.yaml, persian_dedupe_map.yaml. Bahai builder: nas/build_bahai_map.py. Older combined builder (superseded): nas/build_library_maps.py
- Scripts in nas/, mirrored CSV/script outputs in output/nas-music-work/ (same files also on the NAS work dir)
- Other docs: CONVERSATION_SUMMARY.md, CHAIN_VERIFICATION.md, PERSIAN_REMEDIATION_PLAN.md

## ACCESS AND CREDENTIALS
- credentials.sh (Mac): /Users/vam/kiro/credentials.sh, permissions 600. Source it: `source /Users/vam/kiro/credentials.sh`.
  It defines NAS_SSH, LASTFM_API_KEY and ACOUSTID_API_KEY. Key values are NOT repeated here; read the file. Treat it as plaintext secrets: do not commit or paste it.
  The NAS key files are also mirrored locally (user, RUNBOOK 83): output/nas-music-work/.acoustid_key and .lastfm_key, mode 600.
  Note: an earlier AcoustID key was rejected as a user-level key; the one in credentials.sh is the working application key.
- NAS host: mulk.local.ev9.io (10.9.9.10), TrueNAS SCALE, pool `centauri`, fast pool `Neutron`.
- SSH: ssh -i ~/.ssh/mulk/mulk -o BatchMode=yes root@mulk.local.ev9.io
- NAS credentials file: RUNBOOK notes an `.acoustid_key` stored with permissions 600 on the NAS, believed to be in the work dir
  below. I have NOT re-verified its exact path. Check with `ls -la /mnt/Neutron/Opt/music-work/.acoustid_key` before relying on it.
- Working path on the NAS: /mnt/Neutron/Opt/music-work (scripts, CSVs, caches). Local mirror: /Users/vam/kiro/output/nas-music-work/
- NFS mount of the NAS work dir on the Mac (user, 2026-11-08): /opt/nas/neutron-opt/music-work == /mnt/Neutron/Opt/music-work
  (/opt/nas/neutron-opt = /mnt/Neutron/Opt). Use it for copying to/from the NAS (cp/rsync) instead of scp/tar over ssh; ssh is still
  needed to RUN anything on the NAS (docker, tmux, zfs).
- Library on the NAS: /mnt/centauri/Media/Music (Mac mount /opt/nas/media/Music). Bahai: /mnt/centauri/Media/Bahai.
  Music and Bahai are the same ZFS dataset, centauri/Media.
- Snapshot pattern (from zpool history, RUNBOOK 85): zfs snapshot <ds>@<name>-<YYYYMMDD-HHMMSS> && zfs hold music-project <ds>@<name>-<...>.
- Run pattern: scp the script to the work dir, then docker run --rm -v /mnt/centauri/Media/Music:/music:ro|rw
  -v /mnt/centauri/Media/Bahai:/bahai:ro -v /mnt/Neutron/Opt/music-work:/work:rw music-tools:1 python3 /work/<script> ...

## RECORD-KEEPING RULES (mandatory, at EVERY step)
Everything must be updated locally on this Mac at every step, so there is a full record of all changes to refer back to.
1. ARTIFACTS: every artifact generated (scripts, CSVs, YAML maps, logs, plans, outputs) must be stored back on this local
   machine under /Users/vam/kiro/. Scripts go in nas/ and are mirrored with their outputs to output/nas-music-work/.
   Final maps are saved at the top level of /Users/vam/kiro/. Nothing is left only on the NAS.
2. RUNBOOK: update RUNBOOK.md (the live copy at the top level) with a new numbered entry for each step (next entry is 182).
3. RESUME_HERE: when a task is completed, mark it [x] COMPLETED here (never delete it). Add any new task as soon as it appears.
   Keep the "CURRENT TASK" table and "Next actions" in step with reality.
5. RETIRED 2026-11-08 (RUNBOOK 107: one project directory on the NAS, nothing to sync). Was: NAS SYNC CHECK (user, RUNBOOK 83; rule clarified RUNBOOK 94): after every step, run
   ssh -i ~/.ssh/mulk/mulk -o BatchMode=yes root@mulk.local.ev9.io "python3 - /mnt/Neutron/Opt/music-work" < nas/manifest_workdir.py > output/nas-sync-<date>/nas_manifest.jsonl
   .venv/bin/python nas/sync_check_local.py output/nas-sync-<date>/nas_manifest.jsonl output/nas-music-work output/nas-sync-<date>/copy_plan.tsv output/nas-sync-<date>/sync_report.csv
   and copy what it lists, then re-run the check. ONGOING (user, RUNBOOK 94): missing -> same path; different -> the mirror is UPDATED
   to the NAS version (overwritten) - updating maps/data only adds information or corrects mistakes, so it is not data loss. The
   `<name>_nas_<created>.<ext>` keep-both naming was ONLY for the initial capture (RUNBOOK 83; `sync_check_local.py --keep-both`).
   Only __pycache__/*.pyc are skipped.
6. COMMAND LOG (user, RUNBOOK 86): append every command run (Mac and NAS) to logs/session-logs/commands_<date>.md as it is run,
   in order, under the RUNBOOK entry it belongs to, marked READ-ONLY or CHANGES, with secrets redacted. Rejected commands are
   logged as "REJECTED - not run". One file per session date.
8. GIT (user, RUNBOOK 99, 102): /Users/vam/kiro is a git repo (to be pushed to Gitea/Forgejo later). EVERY CHANGE IS COMMITTED -
   every file created, edited, moved or deleted, every script version, every output pulled from the NAS - no change is left
   uncommitted at the end of a step. Every step ends with a commit
   (`git add` of the specific files, message `RUNBOOK <n>: <what>`), author `git -c user.name=Kiro -c user.email=kiro@n3mesis commit ...` (no git config change), after the RUNBOOK, task list and command log are updated.
7. TASK LIST: follow "TASK TRACKING AND WORK RECORD" at the top of this file.
4. Do this as each step finishes, not in a batch at the end. Before telling the user a step is done, confirm the files are
   saved locally, the RUNBOOK entry is written, and this file is updated.

## STANDING RULES FROM THE USER
- RETIRED 2026-11-20 (user, RUNBOOK 181: "this no longer applies" - since jsonl_db a full map pass takes ~75 s, validation ~33 s). Was: ONE MAP PASS (user, RUNBOOK 181): a map update takes ~1 h, so every map change that is due is COMBINED into one pass (one script / one merge_run with all blocks) - never two passes where one would do.
- NO /tmp OR OTHER OUTSIDE PLACES (user, RUNBOOK 181): tests, scratch copies and their output live in the project - test scripts in nas/, scratch copies in work/, results in logs/ or data/ - and are committed, so everything is recorded.
- WAITERS: a script that waits for another tmux job must use the EXACT name (tmux has-session -t =<name>) - tmux matches by prefix; userselected61 waited for itself for 6 h (RUNBOOK 180).
- COMMIT ONLY ON SUCCESS (RUNBOOK 180, after 71a48e7 committed maps that failed validation): run scripts commit only when apply, validate and the inode proof all exit 0; otherwise stop, read the problems, fix, then commit.
- WHEN A FILE IS OUT FOR THE USER TO CHECK (listen/ copies, review pages) do NOT start the next run - report, discuss the discrepancies, wait for his answer (user, RUNBOOK 180, after v2 of the tags was started right after pulling the 50 Cent file).
- RECORDS EVERY STEP, UNASKED (user, RUNBOOK 180, after repeated reminders): in the SAME turn as any run / decision / finding / change - RUNBOOK entry, command log, RESUME_HERE (task rows + "Last thing that happened" with date/time + CURRENT next actions), MAP_DESIGN when a rule changes, git diff --numstat, commit. A status check also updates "Last thing" + the command log. Enforced by the hook .kiro/hooks/records-every-step.json (UserPromptSubmit reminder, active from the next session).
- NEVER RE-RUN A SCAN THAT EXISTS (user, RUNBOOK 169): before any scan (spectral, fingerprint, hashes, service lookups), look for
  earlier runs in the RUNBOOK and data/ and REUSE them, joined by content (sha256 / sha1_first_1mb) when paths changed; measure only
  what was never covered. Every scan result is merged INTO THE MAPS (with history) so it is never needed again.
- REJECTED / DENIED TOOL CALL (user, RUNBOOK 158): stop and ASK the user why before retrying in another way - the user may have
  denied it only to ask a question. Log it as "REJECTED - not run".
- REVIEW CHECKS USE LIVE MUSICBRAINZ (user, RUNBOOK 155): when verifying a release for the user, search musicbrainz.org itself
  (1 request per >= 1.1 s, User-Agent set), not only the local mirror (snapshot 2026-11-04). Bulk scans may keep using the mirror.
- POINT OUT CONFLICTS FIRST (user, RUNBOOK 139): when something the user says conflicts with what Kiro can see (files, folders,
  earlier decisions), say so and wait for the user's answer BEFORE editing anything.
- NO STRUCTURAL DECISION WITHOUT RECORDED CONFIRMATION (RUNBOOK 138): layout, genre basis, placement rules, naming and filesystem
  features are applied only after the user's explicit confirmation is written in the RUNBOOK. "Recommendation pending" is NOT agreed.
  (The Genre/Artist/Album layout and block clones were applied without it - Kiro's error.)
- ORIGINAL FOLDER FIRST (RUNBOOK 138, MAP_DESIGN 11.9): the original path proposes the album/compilation, the services confirm it.
- TrueNAS is a managed appliance: no design may depend on features TrueNAS does not expose (no block clones/reflinks). Existing
  containers, tmux jobs, docker compose and snapshots are fine and are NOT revisited (user).
- Navidrome is a separate problem, handled after the library is organised (user). 2026-11-17 (RUNBOOK 181): the user will REBUILD Navidrome from scratch later (current one is a mess, scans only on request) - do not worry about it now; the original copy (held snapshots) is the check that nothing was lost (R2).
- KEEP the MusicBrainz mirror (/mnt/Neutron/Opt/musicbrainz-docker + /mnt/Neutron/Opt/musicbrainz-data) after the project; never remove it as clean-up (user, RUNBOOK 113).
- LONG JOBS (user, 2026-11-08, RUNBOOK 153 - tightens the two rules below): anything that takes more than ~1 minute runs in tmux on the
  NAS (incl. --only test runs, which spend ~40 s loading caches), never in the foreground and never followed by sleep. Start it, check
  ONCE that it got past start-up (one tail, no sleep), tell the user the session name + log + expected time, END THE TURN. Check the
  result when the user next speaks. Waiting in the foreground costs MORE credits than tmux. Short sleeps only for a start-up check.
- SLEEPS (user, 2026-11-08, RUNBOOK 141 - relaxes the rule below): short sleeps are allowed, max 5 minutes each, used sparingly -
  when watching a job start up or when more time is needed before a check. No long polling loops.
- NO WAITING / NO SLEEP (user, 2026-11-08, repeated after it happened twice): never use `sleep` or polling loops to wait for a job. Start long jobs in tmux on the NAS, say they started, END THE TURN; check once (one `tail`) only when the user asks or next speaks. Never chain anything slow onto a quick command. Credits are paid per use.
- Genre is decided per ALBUM, not per artist (user, 2026-11-07). Artist album = source of truth (real file); compilations get relative symlinks; collections become .m3u playlists in <Genre>/Playlist/ (MAP_DESIGN 11.7). Albums that were valid stay whole; cross-album duplicates are relative symlinks.
- THE YAML MAPS ARE THE DATABASE / SINGLE SOURCE OF TRUTH (user, 2026-11-07, RUNBOOK 99). They are kept up to date as new information is gathered - every scan, lookup, check or change is written into them, with a history entry; nothing is only in a side CSV.
- WITHDRAWN (RUNBOOK 99): the old "map building uses only stored data, no new lookups" rule was a MISREADING. The user's actual intent: when syncing NAS -> local nothing may be lost, scripts are preserved, outputs stay unique. Lookups are allowed and wanted.
- EVERY field a service returns is captured (scores, ids, tag/genre COUNTS/weights, ...). Anything that was dropped is re-queried. Each service has its OWN block (musicbrainz, lastfm, acoustid); no merged `api`/`combined` block.
- SHOW THE DATA (user, RUNBOOK 178): when Kiro says it will show the user data (a list, file contents, rows), the data itself goes INTO THE CHAT in full (a table), in the same turn - never only a summary, a count or a file path. A long list goes in the chat AND into a file.
- CHECK THE DIFF BEFORE EVERY COMMIT (user, RUNBOOK 175, after 3a1dfc5 deleted the task list): after every edit run `git diff --stat` (and `git diff --numstat` for files with large deletions; `git diff <file>` to read the change) and compare the insertions / deletions with what the edit was meant to do. Unexpected deletions = stop, `git checkout -- <file>` or restore from the last commit, redo the edit. Edit documents by exact whole-line anchors, never by slicing between two search hits.
- COMMIT BEFORE EVERY RUN (user, RUNBOOK 175): every revision of a script is committed BEFORE it is run (one commit per revision, never batched), and the RUNBOOK names the commit each run used, so every output can be traced to the exact script version in git history.
- GIT IS THE HISTORY (user, RUNBOOK 173, REPLACES the old "never edit a run script / write _v2" rule): scripts MAY be edited in place, provided every change is committed so the previous version stays in git history. Outputs still get unique dated names. Do not create _v2 copies just to preserve a script.
- Do things properly and confirm understanding before acting; the repeats so far came from miscommunication, not speed (user).
- Never delete; move to review areas.
- Do not conflate the separate problems; do not over-scope. Stay on what is asked.
- Tell the user before irreversible actions. Small applies do not need a snapshot ("just run it in").
- Write scripts as files (heredocs with nested quotes break); no `.crap` junk files. Save everything to /Users/vam/kiro/.
- Transliteration applies to Persian only, not main. The user has rejected tool calls that felt premature, so ask first.

## GOTCHAS
- FIELD MEANINGS (user-defined, do not reinterpret): origin_path = TRUE origin (Backups dataset path OR original library path); pre_migration_path = path while _PreMigration existed. See MAP_DESIGN section 6.
- Plans store UN-suffixed dest paths; on-disk collision files carry __<8hex> suffixes. Any path lookup MUST glob for __* siblings.
  (A __<hash> suffix means both variants were KEPT.)
- .@__thumb junk dirs break os.path.getsize; guard with isfile and skip them.
- grep -c exits 1 on zero matches. Containers cannot see .zfs snapshots (read those from the host).
- Some CSVs exist only in the local mirror (e.g. bahai_move_plan.csv was missing on the NAS); push them if a builder needs them.
- Persian files were renamed many times, so Persian metadata is joined by content (sha1_first_1mb), not path.

---------------------------------------------------------------------------------------------------
# ORIGINAL STATE (2026-11-05), kept for history. Items marked with their final status.

## Where the library stands (on NAS: /mnt/centauri/Media/Music, mounted at /opt/nas/media/Music)
- Main collection: genre folders (Rock, Pop, Electronic, Hip-Hop, Blues, Compilations, World, _Unsorted, _Recovered...) — all Latin-named, deduped, organised.
- `Persian/` — separate tree: Classical/Pop/Rap/Folk/Islamic/Compilation/_Unsorted, transliterated to Latin, deduped, AcoustID-enriched.
- `Persian/_Dedupe_Review/` — dropped dupes + broken + mis-filed (NOT deleted).
- `_PreMigration/` — now only ~3,497 NON-audio leftovers (art/nfo/logs); all audio moved out.
- Nothing is ever deleted — everything moves to a review area. ZFS snapshots held as rollback (zfs hold music-project):
  pre-music-work-20261104-095547, pre-premigration-20261105-011254, pre-persian-remediation-20261105-143359,
  pre-acoustid-rename-20261105-171053, and (added later) pre-reroute248-20261106-231520.

## The 3 SEPARATE problems — do NOT conflate
1. [x] COMPLETED — **Mories collision-suffix leak.** (RUNBOOK 64, 65, 67)
   The Persian remediation's removal step matched library files by the organise plan's UN-suffixed
   path, but collision files on disk have __<8hex> suffixes -> ~248 Mories Iranian tracks were
   silently left in main (Reggae 163, _Unsorted 52, Compilations 14, Pop 9, Blues 2, ...), confirmed
   by content hash. The 264 "err_src_missing" at apply time were these (I wrongly dismissed them).
   Original fix script: nas/fix_mories_leftover.py (wrong intent; superseded).
   OUTCOME: the __hash files are KEPT variants, so they were re-routed INTO Persian/ (not review) by
   nas/reroute_248.py --go: 248 moved (219 _Unsorted/Unknown_Artist, 18 Compilation, 11 Pop). Verified 0 Mories left in main.
2. [x] COMPLETED — **Bahai/Amri leak.** (RUNBOOK 66)
   Bahai move was path-based (/shoghi/Amri/ only). Duplicate Amri copies under other paths/junk tags
   leaked into main, e.g. Blues/03/_Singles/03.mp3 == shoghi/Amri/selecton bahi m/03.mp3.
   OUTCOME: nas/bahai_hunt.py (main collection only) found 23 byte-identical leaks (1 Blues, 22 Reggae);
   nas/move_bahai_leak.py --go moved them to Media/Bahai/_Dedupe_Review/. Re-hunt shows 0 left.
3. [ ] NOT STARTED — **Genre-map pollution.**
   premig_artist_genre_final2.csv maps junk artist keys (01/02/03/T/Originals/Unknown Artist/mojibake/
   AND real Persian artists) all -> Blues. Blues is a garbage-magnet (136 mapped artists). NOT fixed.

## DECISIONS THAT WERE WAITING (original list)
- [x] COMPLETED — Apply fix_mories_leftover (the 248)? Resolved: re-routed into Persian/ via reroute_248.py (RUNBOOK 65).
- [x] COMPLETED — Investigate the 89 "unverified" on-disk collision-siblings. Resolved as a side effect of the reroute (RUNBOOK 67).
- [x] COMPLETED — Bahai/Amri hash hunt (problem 2). (RUNBOOK 66)
- [ ] NOT STARTED — genre-map pollution cleanup (problem 3). Do this after the maps unless the user says otherwise.

## HOW TO RUN THINGS (original reminders, still valid)
- SSH: ssh -i ~/.ssh/mulk/mulk -o BatchMode=yes root@mulk.local.ev9.io
- Container: docker run --rm [--network none] -v /mnt/centauri/Media/Music:/music:ro|rw \
    -v /mnt/Neutron/Opt/music-work:/work:rw music-tools:1 python3 /work/<script> ...
- Scripts + CSV outputs live on NAS /mnt/Neutron/Opt/music-work/ AND mirrored to
  /Users/vam/kiro/output/nas-music-work/. RUNBOOK.md = full log. .acoustid_key stored 600 on NAS.
- Container CANNOT see .zfs snapshots; snapshot reads must run from the host.
- GOTCHA that caused problem 1: organise/persian plans store UN-suffixed dest paths; on-disk
  collision files have __<8hex> suffixes. Any path-based lookup MUST glob for __* siblings.
