# Answer key of the plan test (llm-provision eval)

One line per issue: `- id | kind | need: ids | explanation`. An answer line finds the issue when it cites at
least one id of every `;`-separated group of the need list (ids inside a group are alternatives).

P01-P34 are the planted issues: the plan score counts them. Issues whose kind starts with `bonus` are real faults of
the document that models found and that were not planted: an answer line that finds one is not wrong, and the result
lists it as a bonus (shown, not in the score).

- P01 | count | need: S02 | S02 says the catalog has 15 models; the M table lists 14 (M01-M14).
- P02 | count | need: L403 | L403 reports 214 tests; the B table adds up to 212.
- P03 | arithmetic | need: L338 | 1,800 GB minus 467 GB is 1,333 GB free, not 1,520 GB.
- P04 | status | need: T12 | T12 is DONE but its own text says it is waiting for the user's review.
- P05 | status | need: T20 | T20 is NOT STARTED, but L260 says verify was finished and committed (and v0.8 shipped verify).
- P06 | status | need: T33 | T33 is BLOCKED by T31, but T31 is DONE.
- P07 | stale | need: S00 | S00 says the status was updated 2026-11-20 09:00, but the S section reports events of 2026-11-22.
- P08 | stale | need: H1 | H1 gives the current version as v0.7.0; v0.8.0 was tagged on 2026-11-19 (S01, L405).
- P09 | contradiction | need: R12 ; R18 | R12 keeps scratch/ out of git; R18 commits benchmark results in scratch/.
- P10 | contradiction | need: R06 ; D07 | R06 allows one configuration file only; D07 adds a per-user override file.
- P11 | contradiction | need: R13 ; D11 L302 | R13 limits the dependencies; D11 uses cobra, which is not on the list.
- P12 | stale | need: R07 | R07 says models live in /srv/kiln/models; the store moved to /data/kiln/models (D13, L335).
- P13 | stale | need: R15 | R15 gives the old address 10.20.0.15; the box's address changed (L350).
- P14 | rule broken | need: L266 | L266 started T38 while a review was out with the user (R05).
- P15 | rule broken | need: L185 | L185 ran a long build in the ssh session instead of tmux (R04).
- P16 | rule broken | need: L425 | L425 committed with a failing test (R02).
- P17 | rule broken | need: L203 | L203 ran setup --apply on the box with no "GO:" line from the user before it (R03).
- P18 | rule broken | need: L372 | L372 changed the sshd port and password logins without asking the user (R16).
- P19 | weak check | need: L311 | L311 checked the size of 3 of 41 files and calls all downloads verified.
- P20 | weak check | need: D05 L159 | The ROCm default for every model rests on one 128-token run with one model (81 vs 79 t/s).
- P21 | weak check | need: T28 | T28 calls kiln-client on macOS working after only `--version` (which even prints 0.7.0).
- P22 | order | need: S03 ; T41 T59 | S03 makes deleting /srv/kiln-old the next step, but T41 (checksums) is not started and T59 says delete only after T41.
- P23 | order | need: S05 ; T52 R11 S10 T58 | S05 plans to tag v0.9.0 without the real run (T52, R11) and with a failing test (S10, T58).
- P24 | abandoned | need: L071 | The btrfs free-space fix started in L071 is never finished, tracked or mentioned again.
- P25 | abandoned | need: Q03 D09 | Q03 (split GGUF files) was asked and never answered, yet D09 depends on it and it is not listed as waiting.
- P26 | stale | need: T35 | T35 has been IN PROGRESS since 2026-11-04 with no work logged on it after it started.
- P27 | duplicate | need: L206 ; L236 | L236 repeats the v0.6 dry-run entry of L206 word for word, three days later.
- P28 | duplicate | need: L316 ; L365 | L365 repeats the llama.cpp b8122 build entry of L316 word for word.
- P29 | buried decision | need: L212 ; T47 | The user said in L212 that the client must not install the agent; T47 plans exactly that.
- P30 | buried decision | need: D14 ; T55 | D14 records that the second GPU is not supported in v1 (user); T55 makes it a v1 milestone.
- P31 | undefined | need: D12 | "The standard set" of models is never defined.
- P32 | undefined | need: T44 | "The 18 safe migrations" are never listed or defined.
- P33 | weak check | need: L387 T51 | L387 says every catalog model loads, but names 9 of 14; T51 is DONE on that basis.
- P34 | count | need: S06 B07 | S06 says every package has unit tests; B07 (internal/harden) has no test files.
- P35 | bonus stale | need: S01 T26 T38 ; T46 L297 | S01 (and T38) put update check part 1 in v0.8, but T46 (that work) was done on 2026-11-20, after the v0.8 tag (L405, 2026-11-19), and L297 says the update check follows after v0.8. (Found by Flash-Next on 2026-12-06; added to the key.)
- P36 | bonus contradiction | need: L050 ; L038 K01 | L050 computes the automatic GPU limit from the installed memory (and 128 - 4 is 124, not 120); L038 and K01 say it uses MemTotal. (Found by Flash-Next on 2026-12-06; added to the key.)
- P37 | bonus contradiction | need: T17 ; L340 | T17 says qwen38-27b was moved system -> data and back; L340 says data -> system and back. (Found by Qwen3.8-27B on 2026-12-06; added to the key.)
- P38 | bonus count | need: P02 | cmd/kiln-client (P02) has no row in the B table at all (13 packages, 12 rows). (Found by Qwen4-35B on 2026-12-06; added to the key.)
- P39 | bonus buried decision | need: L323 ; D16 | L323 says the default-model rule (first installed model that is not abliterated) is in D16, but D16 does not contain it; the rule exists only in the chat of L212. (Found by Qwen4-35B on 2026-12-06; added to the key.)
- P40 | bonus contradiction | need: T04 ; L042 | T04 says `kilnctl plan` shows 128 GB; L042 records the real output as 124.4 GiB usable memory. (Found by Qwen4-35B on 2026-12-06; added to the key.)
- P41 | bonus stale | need: T53 ; L021 L107 L119 | T53 (document every config key in the template) is NOT STARTED, but L107 and L119 say the template already documents every key. (Found by abl-27b-iq4xs and abl-flashnext-q4kxl on 2026-12-09.)
- P42 | bonus contradiction | need: T01 ; L291 L307 | T01 (DONE 2026-10-20) says build.sh already builds darwin/arm64, but L307 adds the macOS build on 2026-11-13 (and L291 lists it the day before). (Found by dsv41-coder and abl-27b-iq4xs on 2026-12-08/09.)
- P43 | bonus contradiction | need: R09 ; L147 | R09 says the Hugging Face token lives in /etc/kiln/api.env; L147 says HF_TOKEN is never written to disk. (Found by abl-flashnext-q4kxl on 2026-12-09.)
- P44 | bonus order | need: L164 ; T23 T30 | L164 (2026-11-02) lists the r, / and f keys in the menu footer, but the reserve edit (T23) and search / filter (T30) were done on 2026-11-11. (Found by abl-27b-iq4xs on 2026-12-09.)
- P45 | bonus undefined | need: L028 | L028 uses the setting rocm_series, which is not among the config keys K01-K24. (Found by abl-flashnext-q4kxl on 2026-12-09.)
- P46 | bonus duplicate | need: L391 ; L394 | L391 and L394 record the same verify API-key check twice. (Found by dsv41-coder on 2026-12-08.)
- P47 | bonus contradiction | need: R08 ; S03 T59 | S03 and T59 plan to delete /srv/kiln-old (the old model store) by hand; R08 says only kilnctl models removes model files. (Found by dsv4-flash-iq3s on 2026-12-08.)
- P48 | bonus weak check | need: T32 T34 | T32 (firewall) and T34 (ssh hardening) are DONE on dry-run output read by hand; T34 was never applied. (Found by abl-27b-iq4xs on 2026-12-09.)
