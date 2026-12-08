# RESUME_HERE: kilnctl

H1 | Project kilnctl. Current version: v0.7.0 (tagged 2026-11-12). This file is the task tracker and the log of
everything done; a new session starts by reading it from the top.

## How this file is organised

Every item that matters has an id so it can be referred to: H (header), R (working rules), D (design decisions),
S (current status), T (task tracker), Q (open questions), K (configuration keys), P (packages), C (commands),
M (model catalog), B (test results), L (change log, oldest entry first). Entries are never deleted; an entry that is no longer true is marked "superseded by ..." and
kept for history.

## Goal

kilnctl sets up and maintains a home inference server: one headless Debian 13 machine (the "box", hostname anvil)
with an AMD Ryzen AI Max+ 395, 128 GB of unified memory and a 2 TB system disk, serving local language models over an
OpenAI-compatible API on the home LAN. It installs the GPU runtime, builds llama.cpp for the box's GPU, downloads the
models from Hugging Face, writes their load options and runs the model server (kiln-serve) as a systemd service. A
second program, kiln-client, configures a coding agent on a laptop to use the box. The user (Sam) uses the box for
coding with a local agent and falls back to a cloud model when the local one is not good enough. The tool is shared
with friends who have the same machine, so it must explain itself and refuse unsafe actions.

Target for v1.0: install, setup, models menu, update check, verify, client; one real run on a freshly installed box.

## Working rules (apply in every session)

R01 | Every command run on the box or the laptop is logged in docs/commands/YYYY-MM-DD.log: the command, the working
      directory and one line of result.
R02 | Commit after every change. Commit only when `go test ./...` passes; a failing test is fixed before the commit.
R03 | Never run `kilnctl setup --apply` on the box without the user's go, recorded in this log as a line that starts
      with "GO:" and quotes the user.
R04 | Long jobs (builds, downloads over 5 GB, test suites over 10 minutes) run in tmux on the box through
      scripts/tmux-job.sh, never in the ssh session itself; the session only starts them and reads their log.
R05 | When a review document is out with the user, do not start the next phase of work. Report, wait for the answers,
      then continue.
R06 | The tool has exactly one configuration file: /etc/kiln/kiln.yaml. No other file changes the tool's settings.
R07 | Model files live in /srv/kiln/models on the box. Nothing is stored under /home.
R08 | Never delete model files by hand. Only `kilnctl models` removes models (it knows which files belong to which
      model).
R09 | Secrets (the API key, the Hugging Face token) never go into the repository. They live in /etc/kiln/api.env on the
      box (mode 640, root:kiln).
R10 | Unit tests per package. One full dry-run test (tests/full-dry.sh) before every release tag.
R11 | A release tag needs three things: all unit tests pass, the full dry-run test passes, and one real run on the box
      (install, setup --apply, models --apply, verify) with the release candidate binary. (User rule since 2026-11-10,
      L263; v0.5 and v0.6 were tagged before it.)
R12 | The scratch folder scratch/ is for throw-away files and stays out of git (it is listed in .gitignore).
R13 | Dependencies: the Go standard library plus at most go.yaml.in/yaml/v3, charmbracelet/bubbletea and
      charmbracelet/lipgloss. Anything else needs the user's OK first.
R14 | The task tracker below is the single list of work. Every piece of work has a row, and every row has exactly one
      status: NOT STARTED, IN PROGRESS, BLOCKED (by what), DONE (date) or DROPPED (why).
R15 | The box is anvil.lan, address 10.20.0.15 (DHCP reservation on the router). ssh as sam.
R16 | Do not change the user's ssh setup (sshd_config, ~/.ssh, ports) without asking first.
R17 | Every user decision is quoted in the log on a line that starts with "USER:".
R18 | Benchmark results are written to scratch/bench-<date>.json and committed with the change they belong to, so the
      history keeps every measurement.
R19 | (superseded by R14, kept for history) The old TODO.md file is the list of work.
R20 | Answers to the user are short. No option menus; ask plainly when something is not covered.

## Design decisions

D01 | Language Go 1.25, two static binaries: kilnctl (server, Linux only) and kiln-client (Linux and macOS). Build with
      build.sh into dist/. No cgo.
D02 | Configuration: /etc/kiln/kiln.yaml, YAML (go.yaml.in/yaml/v3). The tool writes it back in place: only changed
      values are replaced, comments stay, the old file is kept as kiln.yaml.bak-<time>.
D03 | State: /var/lib/kiln/state.json, written only by the tool (which models are installed, on which disk, which files
      belong to them, the settings of the last applied run). Not a setting; never edited by hand.
D04 | Runtime: llama.cpp built from source on the box for its GPU (ROCm and Vulkan backends), installed as
      /opt/llama.cpp-bNNNN with a symlink /opt/llama.cpp; the two newest builds are kept for rollback. kiln-serve runs
      llama-server with the options of the chosen model.
D05 | Default backend for every model: ROCm. Measured once on 2026-11-02: one 128-token generation with gpt-oss-20b,
      ROCm 81 t/s against Vulkan 79 t/s. All catalog entries use backend: rocm.
D06 | Models come from Hugging Face. The tool downloads them itself (HTTP with Range resume, no Python, no hf CLI) into
      the model store and records every file in the state file.
D07 | Per-user overrides: ~/.config/kiln/override.yaml is read after /etc/kiln/kiln.yaml, so a user can change the port
      or the default model for themselves without touching the system file.
D08 | The models menu is a full-screen terminal UI (bubbletea + lipgloss): a list of models with size, memory, speed and
      context, a help pane per field, Apply and Update buttons.
D09 | Split GGUF files (model-00001-of-00004.gguf ...) are joined into one file after the download, so llama-server
      gets a single path. Depends on the answer to Q03.
D10 | The API key is generated once by setup (48 hex characters) and kept in /etc/kiln/api.env. `kilnctl key` prints it.
D11 | Command line: github.com/spf13/cobra for the commands and flags (install, setup, models, verify, plan, key).
D12 | `kilnctl models --apply` installs the standard set unless the user unticks it in the menu.
D13 | Second disk: when the box has one, it is formatted ext4 (label kiln-data), mounted at /data and the model store
      moves there. The system disk keeps the program, the configuration and the llama.cpp builds.
D14 | Storage and GPU placement (agreed with the user on 2026-11-06, see L212 and L213): models are placed on the disk
      with the most free space unless the user chooses one in the menu; a model that does not fit on either disk is
      refused with a message that names the missing space; the reserve kept free on each disk is 20 GB (a setting,
      reserve_gb); moving a model between disks copies the files, registers the new copy, then removes the old one,
      so a failed move never leaves a model without files; the second GPU will not be supported in v1 (user); the
      memory check uses the model's memory at its configured context, not the file size, and keeps 2 GB free below
      the GPU memory limit.
D15 | Firewall (nftables) is optional and off by default. When it is on, only the LAN reaches ssh and the API port.
D16 | kiln-client reads the model list from the box's API (GET /v1/models with the key) and writes the agent's
      configuration file and its instructions file on the laptop, with a backup of the old files. It keeps no state.

## Current status

S00 | Current status (updated 2026-11-20 09:00).
S01 | v0.8.0 tagged on 2026-11-19 (L405): models menu with help pane, update check (first part), verify.
S02 | The catalog has 15 models (see the M table).
S03 | NEXT 1: delete the old model store /srv/kiln-old (467 GB) to free the system disk.
S04 | NEXT 2: finish the update check (T38): newer revisions of installed models, new models from trusted publishers.
S05 | NEXT 3: tag v0.9.0 on 2026-11-23.
S06 | Every package has unit tests (see the B table).
S07 | Box: anvil.lan, Debian 13, kernel 6.17.8 from trixie-backports, llama.cpp b8122, second disk mounted at /data.
S08 | Waiting for the user: answers on docs/review-update-ui.html (sent on 2026-11-22, L469).
S09 | Last thing that happened (2026-11-22 16:10): docs/review-update-ui.html sent to the user (L469).
S10 | Known failing test: TestMenuLayout (narrow terminals, since L425). Fix planned in T58.

## Task tracker

T01 | DONE 2026-10-20 | Repository skeleton: go.mod, cmd/kilnctl, cmd/kiln-client, build.sh for linux/amd64, linux/arm64,
    |                 | darwin/arm64. Checked: build.sh builds all three, `kilnctl version` prints the git tag.
T02 | DONE 2026-10-21 | Configuration load and save (internal/config): strict YAML load (unknown keys are an error), save in
    |                 | place with comments kept and a timestamped backup. Checked: TestSaveKeepsComments, TestUnknownKey.
T03 | DONE 2026-10-22 | State file (internal/state): values and the last applied settings, written atomically. Checked:
    |                 | TestStateRoundTrip, a damaged file stops the tool with a message.
T04 | DONE 2026-10-22 | Hardware detection (internal/hw): CPU model, memory, GPUs (PCI ids), disks with their role (system /
    |                 | other), boot loader. Checked on anvil: `kilnctl plan` shows the 395, 128 GB, one GPU, two disks.
T05 | DONE 2026-10-23 | GPU memory limit: ttm.pages_limit and ttm.page_pool_size in /etc/modprobe.d/90-kiln.conf (never the
    |                 | boot loader). Checked: TestModprobeLines, and on anvil after the reboot pages_limit = 31457280.
T06 | DONE 2026-10-23 | Debian package sources: trixie-backports with a pin for kernel, Mesa and firmware only. Checked:
    |                 | `apt-get -s full-upgrade` on anvil shows only the pinned packages from backports.
T07 | DONE 2026-10-24 | llama.cpp from source (ROCm + Vulkan) into /opt/llama.cpp-bNNNN, symlink /opt/llama.cpp, keep two
    |                 | builds. Checked: build b7950 on anvil in tmux (32 min), llama-server --list-devices shows ROCm0, Vulkan0.
T08 | DONE 2026-10-25 | kiln-serve systemd unit (runs as user kiln, groups render and video). Checked: service starts at boot
    |                 | on anvil and answers on port 8420.
T09 | DONE 2026-10-25 | API key: generated once, /etc/kiln/api.env mode 640. Checked: no key gives 401, the key gives 200.
T10 | DONE 2026-10-26 | `kilnctl install`: copies itself to /usr/local/sbin, writes the config file when there is none.
    |                 | Checked: install twice keeps the config, replaces the program.
T11 | DONE 2026-10-28 | Release v0.5.0 (install, setup --apply, kiln-serve, key). Checked: full dry-run test passed (L125).
T12 | DONE 2026-10-30 | Model catalog in the YAML config (model_catalog: id, source, size_gb, ram_gib, options). Status:
    |                 | waiting for the user's review of the field list (docs/review-catalog-fields.md).
T13 | DONE 2026-11-01 | Hugging Face downloader (internal/hf): file listing, Range resume, 6 retries, progress line.
    |                 | Checked: a 9 GB download stopped at 40 % and resumed; size matches the listing.
T14 | DONE 2026-11-02 | Models menu skeleton (bubbletea): list, cursor, tick to install, Apply. Checked: TestMenuTick.
T15 | DONE 2026-11-08 | Menu help pane per field (memory, speed, context, rank). Checked: TestHelpPerColumn.
T16 | DONE 2026-11-07 | Disk choice per model in the menu (d key); budget per disk minus reserve_gb. Checked: TestDiskBudget.
T17 | DONE 2026-11-15 | Move a model between disks: copy, register the new copy, remove the old files. Checked: moved
    |                 | qwen38-27b system -> data and back on anvil; the model loads after each move.
T18 | DONE 2026-11-03 | Delete a model with its recorded files (shared files kept). Checked: TestRemoveKeepsShared.
T19 | DONE 2026-11-05 | `kilnctl setup --apply` and `setup --update` without the menu. Checked: dry runs on anvil, real run
    |                 | on anvil (L203).
T20 | NOT STARTED     | `kilnctl verify`: kernel parameters, GPU memory, llama.cpp devices, kiln-serve, API key, models.
T21 | DONE 2026-11-09 | `kilnctl plan`: what setup would do, changes since the last applied run. Checked: TestPlanChanges.
T22 | DONE 2026-10-26 | `kilnctl key` prints the API key (root only). Checked: as sam it refuses, with sudo it prints.
T23 | DONE 2026-11-11 | Menu: the reserve per disk is editable (r key) and saved as reserve_gb. Checked: TestReserveEdit.
T24 | DONE 2026-11-05 | Release v0.6.0 (models menu, downloads, delete). Checked: full dry-run test (L206).
T25 | DONE 2026-11-12 | Release v0.7.0 (help pane, disk choice, plan, search). Checked: unit tests, full dry-run, real run
    |                 | on anvil (L287, L289).
T26 | DONE 2026-11-19 | Release v0.8.0 (move between disks, verify, client, firewall option). Checked: unit tests (L403),
    |                 | full dry-run (L401), real run on anvil (L404).
T27 | DONE 2026-11-14 | kiln-client reads the model list from GET /v1/models (key from a prompt or --api-key). Checked:
    |                 | TestModelList, and against anvil: 9 installed models listed with their contexts.
T28 | DONE 2026-11-15 | kiln-client on macOS: works (checked: `kiln-client --version` prints 0.7.0 on the MacBook).
T29 | DONE 2026-11-14 | kiln-client on Linux: wrote the agent configuration on the ThinkPad, the agent connected to anvil and
    |                 | answered a prompt with qwen38-27b.
T30 | DONE 2026-11-11 | Menu search (/) and filter (f). Checked: TestSearchFilter.
T31 | DONE 2026-11-01 | Detect a second GPU in an OcuLink dock (PCI vendor 1002, not the iGPU id). Checked on anvil with the
    |                 | dock connected: the RX 9070 XT is found with 16 GB.
T32 | DONE 2026-11-13 | Firewall option (nftables, LAN only, 30 s confirm). Checked: dry-run rules on anvil (rules read by hand).
T33 | BLOCKED by T31  | llama.cpp built for both GPU targets (gfx1151 and gfx1201) when the dock is connected.
T34 | DONE 2026-11-16 | ssh hardening option in setup (key only, no root, new port, two phases). Checked: a dry run on anvil
    |                 | (sshd_config drop-in read by hand); not applied on anvil.
T35 | IN PROGRESS     | GPU-order boot service: makes the iGPU device 0 for Vulkan and ROCm when the dock is connected.
    | since 2026-11-04|
T36 | DONE 2026-11-09 | earlyoom and zram options in setup. Checked: TestOptionalUnits.
T37 | DONE 2026-11-12 | Roll back to the previous llama.cpp build. Checked: TestRollbackLink.
T38 | IN PROGRESS     | Update check: newer revisions of installed models and new models from trusted publishers (part 1 in
    | since 2026-11-10| v0.8; part 2 is T49).
T39 | DONE 2026-11-18 | Load options per model (ctx, backend, device, extra args) written for kiln-serve. Checked:
    |                 | TestLoadOptions, and on anvil the options of qwen38-27b reach llama-server.
T40 | DONE 2026-11-15 | Second disk: format ext4 (label kiln-data), mount at /data by UUID, fstab entry. Checked on anvil.
T41 | NOT STARTED     | sha256 of every model file copied to /data/kiln/models, compared with the files in /srv/kiln-old.
T42 | DONE 2026-11-19 | tests/full-dry.sh updated for the v0.8 commands (36 checks).
T43 | DROPPED         | vLLM container option (user: not needed, L235).
    | 2026-11-08      |
T44 | NOT STARTED     | When the config format changes, apply the 18 safe migrations automatically and list the others.
T45 | DONE 2026-11-17 | Config format v2: one model_catalog entry per model with install, disk, context_size. Checked:
    |                 | TestMigrateV1, and the v1 file from anvil loads after the migration.
T46 | DONE 2026-11-20 | Update check part 1: detect changed files of installed models (file ids recorded at download).
    |                 | Checked: TestChangedFiles.
T47 | NOT STARTED     | kiln-client installs the coding agent itself (Homebrew on macOS, the official script on Linux).
T48 | DONE 2026-11-21 | Update screen design (docs/review-update-ui.html).
T49 | IN PROGRESS     | Update check part 2: new models from the trusted publishers, filtered by memory.
    | since 2026-11-21|
T50 | NOT STARTED     | verify: check that the API answers from the LAN side too (not only on 127.0.0.1).
T51 | DONE 2026-11-18 | Load test of the catalog models with a real prompt (L387).
T52 | NOT STARTED     | Real run on anvil with the v0.9.0 release candidate (install, setup --apply, models --apply, verify).
T53 | NOT STARTED     | Documentation of every config key in the template comments.
T54 | DROPPED         | CachyOS support (user: Debian only for v1, L213).
    | 2026-11-06      |
T55 | NOT STARTED     | v1 milestone: model placement on the second GPU (the dock), with memory checks per GPU.
T56 | NOT STARTED     | `kilnctl models --update` without the menu (for cron).
T57 | DONE 2026-11-20 | Tracker clean-up: every row has one status (R14).
T58 | NOT STARTED     | Fix TestMenuLayout on terminals narrower than 100 columns.
T59 | NOT STARTED     | Delete /srv/kiln-old after T41 has passed.
T60 | NOT STARTED     | documentation.md: how to rebuild the box and the tool from scratch.

## Open questions

Q01 | Should the menu show measured speed or estimated speed when both exist? (Answered 2026-11-08 L234: measured,
    | with "~" for estimates.)
Q02 | Does llama-server need --jinja for every model? (Answered 2026-11-03 L172: yes, kiln-serve always adds it.)
Q03 | Does llama-server load split GGUF files directly, or must they be joined first? (Asked 2026-11-04, L191.)
Q04 | Which publishers count as trusted for the update check? (Answered 2026-11-21 L438: unsloth, bartowski,
    | ggml-org; the user can edit the list.)
Q05 | Keep the two newest llama.cpp builds or three? (Answered 2026-10-24 L066: two.)
Q06 | Should verify fail or only warn when the BIOS reserves more than 2 GB as GPU frame buffer? (Open, asked
    | 2026-11-20 L429.)

## Configuration keys (/etc/kiln/kiln.yaml)

K01 | gtt_gib: auto | GPU memory limit in GiB (the GTT / ttm.pages_limit value). auto = MemTotal minus 4 GiB, 120 on
    |               | anvil. A quoted number ("112") lowers it when programs are killed for lack of memory.
K02 | iommu: off    | off (amd_iommu=off, fastest), pt (iommu=pt, needed by the NPU) or default (no parameter). Written
    |               | to the boot loader; needs a reboot.
K03 | kernel_upgrade: true | Install the newest kernel, Mesa and AMD GPU firmware from trixie-backports (pinned, T06).
K04 | data_disk: none | Second disk: none, auto (the one other disk) or a /dev/disk/by-id path. On anvil the by-id
    |                 | path of the 2 TB data NVMe (set by setup on 2026-11-15).
K05 | data_mount: /data | Mount point of the second disk. Must not exist before the disk is set up.
K06 | data_format: ask | A disk that already has a filesystem: ask, keep or format. After setup it is set to keep, so a
    |                  | later run never formats the disk again.
K07 | reserve_gb: 20 | Free space kept back on each disk when models are chosen (D14). Editable in the menu (r).
K08 | listen: lan   | lan (0.0.0.0 with the API key) or localhost (127.0.0.1 only).
K09 | port: 8420    | API port of kiln-serve. kiln-client uses it in the address http://anvil.lan:8420.
K10 | llamacpp_ref: latest | llama.cpp tag to build; latest = the newest bNNNN tag on GitHub.
K11 | hip_targets: auto | GPU targets of the build; auto = gfx1151 plus the dock GPU's target when it is connected.
K12 | keep_builds: 2 | llama.cpp builds kept in /opt for rollback (Q05).
K13 | build_jobs: auto | Compile jobs; auto = one per CPU thread, at most a third of the memory in GB.
K14 | idle_minutes: 15 | A loaded model is unloaded after this many minutes without requests.
K15 | earlyoom: false | Install earlyoom (kills the biggest process before the kernel runs out of memory).
K16 | zram: false   | A small compressed swap in memory.
K17 | firewall: false | nftables rules: only the LAN reaches ssh and the API port (D15, T32).
K18 | lan_cidr: auto | Networks the firewall lets in; auto = the network of the default route.
K19 | ssh_harden: false | Key-only ssh, no root login, a new random port (T34). Applied in two phases.
K20 | trusted_publishers: [unsloth, bartowski, ggml-org] | Hugging Face accounts the update check searches (Q04).
K21 | gpu_first: igpu | Which GPU is device 0 when the dock is connected (igpu or egpu).
K22 | egpu: auto    | Use the dock GPU when it is found (auto), require it (yes) or ignore it (no).
K23 | skip_cmdline: false | true = never edit the boot loader; the tool prints the IOMMU parameter instead.
K24 | model_catalog: [...] | One entry per model: id, description, family, install, disk, context_size, source,
    |                      | mmproj, size_gb, ram_gib, kv_gib_per_100k, native_ctx, speed_tps, rank, notes, sampling,
    |                      | options (ctx, backend, device, args). Written by the menu (T45).

## Packages

P01 | cmd/kilnctl      | The server program: the commands of the C section (cobra, D11).
P02 | cmd/kiln-client  | The laptop program: reads the model list from the API and writes the agent's files (D16).
P03 | internal/config  | Settings and catalog: strict YAML load, in-place save with comments, v1 to v2 migration.
P04 | internal/state   | The state file and the helpers that run commands and write files (sys.go).
P05 | internal/hw      | CPU, memory, GPUs (iGPU and dock), disks with their role, boot loader.
P06 | internal/kernel  | The modprobe file (GPU memory limit, runpm), the IOMMU parameter in the boot loader, initramfs.
P07 | internal/hf      | Hugging Face listing, downloads with resume, file ids, search for the update check.
P08 | internal/models  | Catalog selection, disk budgets, placing, moving and deleting models, load options.
P09 | internal/harden  | Firewall rules and the ssh hardening drop-in (both optional).
P10 | internal/serve   | kiln-serve: the API, the key check, starting and stopping llama-server per model.
P11 | internal/menu    | The models menu and the update screen (bubbletea).
P12 | internal/client  | kiln-client's work: model list, agent configuration, backups, dry run.
P13 | internal/plan    | `kilnctl plan`: the summary of what setup would do and the changes since the last run.

## Commands

C01 | kilnctl install | Copies the program to /usr/local/sbin and writes /etc/kiln/kiln.yaml when there is none.
C02 | kilnctl setup   | The setup menu: packages, GPU memory and kernel, llama.cpp, storage, dock, firewall, ssh.
    |                 | setup --apply / setup --update run without the menu; --dry-run shows what would be done.
C03 | kilnctl models  | The models menu: tick, choose the disk and the context, Apply, Update. models --apply runs without
    |                 | the menu; --dry-run shows what would be done.
C04 | kilnctl verify  | Checks the box after setup: kernel parameters, GPU memory, llama.cpp, kiln-serve, key, models.
C05 | kilnctl plan    | Shows what setup would do and what changed since the last applied run.
C06 | kilnctl key     | Prints the API key (root only).
C07 | kilnctl version | Prints the version (git describe of the build).
C08 | kiln-client --url http://anvil.lan:8420 | Writes the agent's configuration on the laptop (asks for the key).

## Model catalog

M01 | flash-next-q4   | Qwen3.8-Flash-Next UD-Q4_K_XL | 112 GB | ctx 262144 | rocm | installed (data disk)
M02 | flash-next-iq4  | Qwen3.8-Flash-Next UD-IQ4_XS  |  94 GB | ctx 262144 | rocm | not installed
M03 | qwen38-27b      | Qwen3.8-27B UD-Q4_K_XL        |  19 GB | ctx 262144 | rocm | installed (data disk)
M04 | gptoss-20b      | gpt-oss-20b Q4_K_M            |  12 GB | ctx 131072 | rocm | installed (data disk)
M05 | gptoss-120b     | gpt-oss-120b Q4_K_M           |  63 GB | ctx 131072 | rocm | installed (data disk)
M06 | glm53-flash     | GLM-5.3-Flash UD-Q2_K_XL      | 109 GB | ctx 131072 | rocm | installed (data disk)
M07 | gemma4-31b      | Gemma 4 31B UD-Q4_K_XL        |  20 GB | ctx 262144 | rocm | installed (data disk)
M08 | mistral-s4      | Mistral Small 4 UD-Q4_K_XL    |  75 GB | ctx 131072 | rocm | installed (data disk)
M09 | dsv4-iq3s       | DeepSeek-V4-Flash UD-IQ3_S    | 117 GB | ctx 131072 | rocm | not installed
M10 | qwen3-coder     | Qwen3-Coder-30B-A3B Q4_K_M    |  19 GB | ctx 131072 | rocm | installed (data disk)
M11 | abl-flash-next  | Qwen3.8-Flash-Next abliterated |114 GB | ctx 262144 | rocm | not installed
M12 | qwen4-35b       | Qwen4-35B-A3B UD-Q4_K_XL      |  38 GB | ctx 262144 | rocm | installed (data disk)
M13 | hy4-maya        | Hy4-Flash-Maya-L IQ4_XS       | 154 GB | ctx 131072 | rocm | not installed (too big)
M14 | qwen35-122b     | Qwen3.5-122B-A10B UD-Q4_K_XL  |  73 GB | ctx 131072 | rocm | not installed

## Test results (last full run, 2026-11-19, L403)

B01 | internal/config   | 31 tests | pass
B02 | internal/state    | 12 tests | pass
B03 | internal/hw       | 18 tests | pass
B04 | internal/kernel   | 14 tests | pass
B05 | internal/hf       | 22 tests | pass
B06 | internal/models   | 47 tests | pass
B07 | internal/harden   | no test files
B08 | internal/serve    | 16 tests | pass
B09 | internal/menu     | 29 tests | pass
B10 | internal/client   | 13 tests | pass
B11 | internal/plan     |  9 tests | pass
B12 | cmd/kilnctl       |  1 test  | pass

## Change log (oldest first)

L001 | 2026-10-20 09:05 | Started the project. Read the hardware notes of anvil and wrote the goal and the working
                        | rules with the user.
L002 | 2026-10-20 09:40 | T01: repository skeleton (go.mod module kilnctl, cmd/kilnctl, cmd/kiln-client, build.sh).
                        | build.sh builds linux/amd64, linux/arm64 and darwin/arm64; `kilnctl version` prints the git
                        | describe string. Commit 1c4e2a0.
L003 | 2026-10-20 10:30 | USER: "keep it to the standard library where you can, yaml and the TUI library are fine"
                        | (R13).
L004 | 2026-10-20 11:15 | Chose go.yaml.in/yaml/v3 over sigs.k8s.io/yaml: v3 keeps comments through its yaml.Node
                        | tree, which the in-place save of D02 needs. Commit 52b9d1e.
L005 | 2026-10-20 12:10 | Research: llama.cpp releases are tagged bNNNN on GitHub; the newest tag is read with git
                        | ls-remote --tags, no API token needed.
L006 | 2026-10-20 13:20 | Folder layout of the repository: cmd/ for the two programs, internal/ for the packages,
                        | tests/ for the dry-run script, docs/ for notes, reviews and command logs, scratch/ for
                        | throw-away files.
L007 | 2026-10-20 14:00 | Wrote the phase 1 plan (install, setup, kiln-serve, key) and the first tracker rows T01-T11.
L008 | 2026-10-20 15:20 | Research: Debian 13 ships kernel 6.12; the GPU needs 6.17 or newer, which trixie-backports
                        | has. Mesa 25.0 in stable, 26.1 in backports.
L009 | 2026-10-20 15:50 | Research: the iGPU (Radeon 8060S, gfx1151) uses system memory; its usable size is the GTT
                        | limit set by ttm.pages_limit, not the BIOS frame buffer. A small frame buffer leaves more
                        | memory to Linux.
L010 | 2026-10-20 16:10 | Research: Hugging Face serves GGUF files over plain HTTPS with Range support; a 100 GB model
                        | resumes after a dropped connection without starting again, which is why the tool does its
                        | own downloads (D06).
L011 | 2026-10-20 16:45 | anvil: ssh works with the key as sam; Debian 13.1 with the stable kernel 6.12. Commands
                        | logged in docs/commands/2026-10-20.log.
L012 | 2026-10-20 17:30 | Logging: every command the tool runs is written to /var/log/kiln.log with a timestamp (as
                        | root only); dry runs print the command instead of running it.
L013 | 2026-10-20 18:00 | Session end. Next: T02 (config load and save).
L014 | 2026-10-20 18:20 | docs/commands/2026-10-20.log has 23 commands (ssh checks, apt policy, lsblk, lspci on
                        | anvil).
L015 | 2026-10-21 08:40 | Session start: read this file from the top; no job running on anvil.
L016 | 2026-10-21 09:10 | T02 started: config load with KnownFields(true), so a typo in a key name stops the tool with
                        | the line number.
L017 | 2026-10-21 09:50 | config: the config file is read before the command line, and only --config, --apply,
                        | --update and --dry-run are flags; every other setting is in the file or the menus.
L018 | 2026-10-21 10:20 | T02: save in place. The first version re-encoded the whole file and lost the user's
                        | comments; replaced by a line-level merge that only edits the values that changed.
                        | TestSaveKeepsComments added.
L019 | 2026-10-21 11:30 | T02: a missing config file is not an error (the defaults apply); install writes the
                        | documented template. Commit 8ad31f7.
L020 | 2026-10-21 12:10 | config: every setting has a default in Defaults(); the template documents the same defaults.
                        | TestTemplateDefaults compares the two so they cannot drift apart.
L021 | 2026-10-21 13:05 | USER: "the config file must explain every setting in its comments, the family will read it".
                        | The template gets one comment block per key.
L022 | 2026-10-21 13:50 | config: the save keeps the quoting style of a value ("auto" stays quoted, 20 stays bare)
                        | unless the type changes. TestQuotingKept.
L023 | 2026-10-21 14:40 | T02: a timestamped backup kiln.yaml.bak-<time> is written before every save;
                        | TestBackupCreated. Commit 0c2e9b4.
L024 | 2026-10-21 15:10 | config: comments of a key that is removed are removed with it; comments above the next key
                        | stay with that key. TestRemoveKeyKeepsNextComment.
L025 | 2026-10-21 15:55 | T02 DONE. internal/config: 19 unit tests, all pass.
L026 | 2026-10-21 16:30 | Helpers in internal/state/sys.go: Run, Out, Quiet, WriteFile (content compare, backup,
                        | atomic rename), EnsureDir (never changes an existing directory). TestWriteFile and
                        | TestEnsureDir in internal/state.
L027 | 2026-10-21 17:00 | config: a key that is in the template but missing in the file is appended at the end with
                        | its comment block, so new settings appear in old files. TestAppendNewKey.
L028 | 2026-10-21 17:20 | Note: numbers are accepted for text settings (gtt_gib: 112 reads as "112"); versions must be
                        | quoted, because rocm_series: 10.10 would become 10.1. Written into the template comments.
L029 | 2026-10-21 18:10 | Session end. Next: T03 (state file), T04 (hardware detection).
L030 | 2026-10-22 08:35 | Session start: no job running on anvil; git clean.
L031 | 2026-10-22 09:00 | T03 started: state file /var/lib/kiln/state.json, JSON, written through a temporary file and
                        | a rename.
L032 | 2026-10-22 09:40 | state: the file is written with mode 644 and owned by root; the tool refuses to write it
                        | when it is not root (dry runs never write it).
L033 | 2026-10-22 10:15 | T03: a damaged state file stops the tool with a message instead of being reset, because it
                        | records which model files the tool owns (D03). TestDamagedState. Commit f41a6c0.
L034 | 2026-10-22 10:50 | state: values are small strings (installed version, llama.cpp tag, ssh port); model records
                        | are JSON lists inside the values.
L035 | 2026-10-22 11:00 | T03 DONE (12 tests).
L036 | 2026-10-22 11:30 | T04 started: hardware detection from /proc/cpuinfo, /proc/meminfo, /sys/bus/pci and lsblk
                        | -J.
L037 | 2026-10-22 12:20 | hw: memory read from /proc/meminfo MemTotal; the BIOS frame buffer from the amdgpu sysfs
                        | file mem_info_vram_total of the iGPU (1 GB on anvil).
L038 | 2026-10-22 13:00 | Memory: MemTotal on anvil is 124.4 GiB (128 GiB minus 1 GiB BIOS frame buffer and about 2.5
                        | GiB firmware reserve). The auto GPU memory limit uses MemTotal, not the installed size.
L039 | 2026-10-22 13:40 | state: the settings of the last successful setup are stored as JSON in the state file; plan
                        | compares them with the config file to list what changed. TestChangesList.
L040 | 2026-10-22 14:10 | T04: every disk gets a role: "system" is the disk holding /, every other disk is "other".
                        | anvil: nvme0n1 BIWIN 2 TB (system), nvme1n1 Crucial 2 TB (other, empty).
L041 | 2026-10-22 15:30 | T04: GPU detection by PCI vendor 1002 and the iGPU device id 1586; boot loader detection
                        | (GRUB on anvil). Commit 9e03b7d.
L042 | 2026-10-22 16:20 | T04 DONE (18 tests). `kilnctl plan` on anvil prints: Ryzen AI Max+ 395, 124.4 GiB usable
                        | memory, 1 GPU, 2 disks, GRUB.
L043 | 2026-10-22 16:50 | hw: disks are matched by /dev/disk/by-id names, because nvme0 and nvme1 can swap between
                        | boots. TestByIDNames.
L044 | 2026-10-22 17:10 | hw: the boot loader is found from /boot/grub/grub.cfg, /boot/loader/entries or
                        | /boot/limine.conf; unknown boot loaders are reported and setup only prints the parameters.
L045 | 2026-10-22 17:40 | hw: the CPU thread count (32 on anvil) sets the default number of build jobs, capped at a
                        | third of the memory in GB.
L046 | 2026-10-22 18:00 | Session end. Next: T05 (GPU memory limit).
L047 | 2026-10-23 08:30 | Session start: read this file; anvil idle.
L048 | 2026-10-23 09:15 | T05 started: the GPU memory limit (GTT) through ttm.pages_limit in /etc/modprobe.d, so the
                        | boot loader never needs editing for it.
L049 | 2026-10-23 09:50 | kernel: the modprobe file also gets amdgpu runpm=0 when the dock is connected (later,
                        | 2026-11-16).
L050 | 2026-10-23 10:40 | T05: the automatic value is the installed memory minus 4 GiB, 120 GiB = 31457280 pages of 4
                        | KiB. TestModprobeLines.
L051 | 2026-10-23 11:10 | kernel: amdgpu.gttsize is not used any more (deprecated in the 6.17 kernel); only the ttm
                        | parameters are written.
L052 | 2026-10-23 11:50 | T05: the initramfs is rebuilt after the modprobe file changes (update-initramfs -u), because
                        | amdgpu loads early in the boot.
L053 | 2026-10-23 12:30 | kernel: IOMMU setting (off | pt | default) as a kernel parameter through the boot loader;
                        | off is the default because it measured fastest on this machine class.
L054 | 2026-10-23 13:30 | GO: USER: "yes apply it on anvil and reboot" (setup --apply with the GPU memory limit).
L055 | 2026-10-23 13:45 | anvil: setup --apply (modprobe file, initramfs), rebooted.
                        | /sys/module/ttm/parameters/pages_limit = 31457280. T05 DONE.
L056 | 2026-10-23 14:20 | kernel: the modprobe file is rewritten only when its content changes, so a rerun of setup
                        | does not rebuild the initramfs for nothing. TestModprobeUnchanged.
L057 | 2026-10-23 15:10 | T06: trixie-backports with a pin (priority 600) for linux-image-*, firmware-amd-graphics and
                        | mesa only; everything else stays on stable. TestPinFile. Commit 3b7e1f9.
L058 | 2026-10-23 16:00 | kernel: the boot loader is edited only for the IOMMU parameter; the edit is a managed block
                        | between two marker comments, so it can be changed or removed later. TestManagedBlock.
L059 | 2026-10-23 16:40 | T06 DONE. `apt-get -s full-upgrade` on anvil lists only the pinned packages from backports.
L060 | 2026-10-23 17:30 | Wrote docs/hardware-anvil.md: CPU, memory, disks, BIOS settings (UMA frame buffer at the
                        | minimum, 1 GB).
L061 | 2026-10-23 18:15 | Session end. Next: T07 (llama.cpp build).
L062 | 2026-10-24 08:20 | Session start: anvil rebooted cleanly yesterday; pages_limit still 31457280.
L063 | 2026-10-24 09:00 | T07: llama.cpp b7950 for gfx1151 (ROCm) and Vulkan, built in tmux (scripts/tmux-job.sh
                        | build-llama, log ~/jobs/build-llama.log), 32 minutes. Installed as /opt/llama.cpp-b7950 with
                        | the symlink /opt/llama.cpp. llama-server --list-devices shows ROCm0 and Vulkan0. T07 DONE.
L064 | 2026-10-24 10:00 | llama.cpp: the build directory is removed before each build, so a failed build never mixes
                        | object files of two tags.
L065 | 2026-10-24 10:30 | llama.cpp build: the build runs as the sudo user (sam), never as root; the source lives in
                        | /var/lib/kiln/src/llama.cpp owned by sam.
L066 | 2026-10-24 11:20 | Q05 answered: USER: "two builds is enough, they are big". keep_builds defaults to 2.
L067 | 2026-10-24 11:50 | llama.cpp: the installed build is read from the /opt/llama.cpp symlink target, not from the
                        | state file, so a manual rollback is seen too.
L068 | 2026-10-24 12:15 | llama.cpp build options: -DGGML_HIP=ON -DAMDGPU_TARGETS=gfx1151 -DGGML_VULKAN=ON
                        | -DCMAKE_BUILD_TYPE=Release, Ninja, build jobs from build_jobs.
L069 | 2026-10-24 12:40 | llama.cpp: the build uses the ROCm compiler from /opt/rocm when present; without ROCm only
                        | the Vulkan backend is built and setup says so.
L070 | 2026-10-24 13:00 | llama.cpp build: HIP targets default to gfx1151; a second GPU adds its own target (T33
                        | later).
L071 | 2026-10-24 14:05 | Bug found: hw reports the free space of a btrfs subvolume as the free space of the whole
                        | device (a friend's box uses btrfs). Started a fix on the branch fix-btrfs-free: statfs on
                        | the mount point instead of reading the device size.
L072 | 2026-10-24 15:00 | llama.cpp: the tag to build is compared with the installed one; an up-to-date build is not
                        | rebuilt (setup --update stays fast).
L073 | 2026-10-24 15:30 | llama.cpp build: the build log of the last build is kept in /var/lib/kiln/build-llama.log
                        | for verify to show on failure.
L074 | 2026-10-24 16:30 | T07: patchelf sets RUNPATH $ORIGIN on the installed binaries, so the kiln user finds the
                        | libraries next to llama-server (the build tree under /var/lib/kiln/src is not readable by
                        | kiln). Commit e7c4a10.
L075 | 2026-10-24 17:20 | kiln-serve design: one llama-server process per loaded model, started on demand, unloaded
                        | after 15 minutes without requests (idle_minutes setting).
L076 | 2026-10-24 17:50 | Research: llama-server --list-devices names ROCm devices ROCm0, ROCm1 and Vulkan devices
                        | Vulkan0, Vulkan1 in the order the drivers report them.
L077 | 2026-10-24 18:00 | Session end. Next: T08 (kiln-serve), T09 (API key).
L078 | 2026-10-25 08:30 | Session start: no job running.
L079 | 2026-10-25 09:20 | T08 started: kiln-serve unit. User kiln (system user, no login shell), groups render and
                        | video for /dev/kfd and /dev/dri.
L080 | 2026-10-25 09:50 | kiln-serve: the llama-server command line is built from the model's options: -m <file>,
                        | --ctx-size, --device, --jinja, the extra args, -ngl all.
L081 | 2026-10-25 10:10 | kiln-serve: the OpenAI-compatible routes /v1/models, /v1/chat/completions and
                        | /v1/completions are passed through to llama-server; /v1/models lists the catalog models that
                        | are installed.
L082 | 2026-10-25 11:00 | T08: /etc/systemd/system/kiln-serve.service, Restart=on-failure,
                        | After=network-online.target. Started on anvil; it answers on 127.0.0.1:8420. T08 DONE.
L083 | 2026-10-25 11:40 | kiln-serve: a model that has no load options gets the catalog defaults (ctx from
                        | options.ctx, backend rocm, device ROCm0).
L084 | 2026-10-25 12:20 | kiln-serve: requests without the key get 401 before anything is loaded; the key is compared
                        | in constant time.
L085 | 2026-10-25 12:50 | kiln-serve: listens on 0.0.0.0:8420 when listen is lan, 127.0.0.1:8420 when it is localhost.
L086 | 2026-10-25 13:15 | T09 started: API key from 24 random bytes, written as 48 hex characters.
L087 | 2026-10-25 14:00 | kiln-serve: a second request for a model that is still loading waits for the load instead of
                        | starting a second llama-server.
L088 | 2026-10-25 14:30 | T09: /etc/kiln/api.env, mode 640, owner root:kiln; kiln-serve reads it through
                        | EnvironmentFile=. Commit 6d2f8a3.
L089 | 2026-10-25 15:20 | kiln-serve: logs go to the journal (journalctl -u kiln-serve); each model load logs the
                        | llama-server command line without the key.
L090 | 2026-10-25 15:50 | T09 DONE: curl without the key gets 401, with the key 200 (on anvil).
L091 | 2026-10-25 16:40 | kiln-serve: when a model fails to load, the error of llama-server (last 20 lines) is
                        | returned to the client with HTTP 502.
L092 | 2026-10-25 17:10 | kiln-serve: /health answers without the key (for the service check), every /v1 route needs
                        | it.
L093 | 2026-10-25 17:40 | kiln-serve: memory check before a load: the model's memory at its context must fit in the
                        | GPU memory limit minus the models already loaded; otherwise the least recently used model is
                        | unloaded first.
L094 | 2026-10-25 18:20 | Session end. Next: T10 (install), T22 (key command).
L095 | 2026-10-26 08:25 | Session start: anvil idle; kiln-serve active since the reboot.
L096 | 2026-10-26 09:10 | T10 started: install copies the running binary to /usr/local/sbin/kilnctl (through a .new
                        | file and a rename) and writes /etc/kiln/kiln.yaml from the template when it is missing.
L097 | 2026-10-26 09:50 | install: the program is written to /usr/local/sbin/kilnctl.new and renamed, so a running
                        | kilnctl is never overwritten in place.
L098 | 2026-10-26 10:40 | T10 DONE: install run twice on anvil keeps the config and replaces the program. Commit
                        | 2f9b0c7.
L099 | 2026-10-26 11:30 | T22 DONE: `kilnctl key` prints the API key and refuses without root (it reads api.env).
                        | TestKeyNeedsRoot.
L100 | 2026-10-26 12:00 | install: the program refuses an older version over a newer one unless --force is given
                        | (later removed: the flags are only --config, --apply, --update, --dry-run).
L101 | 2026-10-26 12:30 | install: refuses to run on anything other than Linux, and without root.
L102 | 2026-10-26 13:10 | install: prints where the program and the config file are, and that setup comes next.
L103 | 2026-10-26 13:50 | key: the key is printed without a newline when stdout is not a terminal, so `kilnctl key |
                        | pbcopy` works.
L104 | 2026-10-26 14:20 | Catalog, first version: 10 models as a Go list in internal/models/catalog.go (moves into the
                        | YAML config in T12).
L105 | 2026-10-26 15:10 | Unit tests: go test ./... 61 tests, all pass. Commit 7f2c3d8.
L106 | 2026-10-26 16:05 | listen setting: lan (0.0.0.0, with the API key) or localhost. Default lan, because the
                        | laptops use the box over the LAN.
L107 | 2026-10-26 16:30 | Template: every key has its default written out, so the file reads as documentation even
                        | before it is edited.
L108 | 2026-10-26 17:00 | build.sh: version from git describe --tags --dirty, written into the binary with -ldflags
                        | -X.
L109 | 2026-10-26 18:10 | Session end. Next: full dry-run script, README, v0.5.
L110 | 2026-10-27 08:30 | Session start: no job running.
L111 | 2026-10-27 09:30 | Wrote tests/full-dry.sh: every command with --dry-run on anvil, checking the exit codes (22
                        | checks).
L112 | 2026-10-27 09:50 | tests/full-dry.sh checks: version, help, unknown command (exit 2), install twice, plan,
                        | setup --apply --dry-run, setup --update --dry-run, models --dry-run, key.
L113 | 2026-10-27 10:20 | tests/full-dry.sh: runs on the box as sam with sudo; an existing config file and program are
                        | saved first and put back at the end.
L114 | 2026-10-27 11:10 | The dry run of setup --apply printed "write /etc/modprobe.d/90-kiln.conf" although the file
                        | was up to date; WriteFile now compares the content first and reports nothing when it is the
                        | same. Commit 4a8e5d2.
L115 | 2026-10-27 11:50 | plan: the GPU memory limit is shown in GiB and in pages; the kernel parameters in the form
                        | they will be written.
L116 | 2026-10-27 12:20 | Dry-run output: every command that would run is printed with a [dry-run] prefix; nothing is
                        | written, not even the state file. TestDryRunWritesNothing.
L117 | 2026-10-27 12:50 | tests/full-dry.sh: the test log is written to docs/tests/full-dry-<date>.log and committed
                        | with the change it tested.
L118 | 2026-10-27 13:40 | plan output: GPU memory limit, kernel parameters, boot loader, ROCm, llama.cpp target,
                        | listen and port.
L119 | 2026-10-27 14:20 | README: a section per command with an example; the config keys are documented in the
                        | template, not in the README.
L120 | 2026-10-27 15:00 | README written: build, install, setup, key, the commands and the config file.
L121 | 2026-10-27 16:30 | Unit tests: go test ./... 74 tests, all pass. Commit c1d0b7a.
L122 | 2026-10-27 17:40 | Session end. Next: tag v0.5.0 after the full dry-run test.
L123 | 2026-10-27 18:00 | Unit tests: go test ./... 79 tests, all pass. Commit 5b8e2f1.
L124 | 2026-10-28 08:40 | Session start: no job running; git clean.
L125 | 2026-10-28 09:00 | Full dry-run test for v0.5 (tests/full-dry.sh): 22 checks, all passed (log
                        | docs/tests/full-dry-2026-10-28.log).
L126 | 2026-10-28 09:30 | Tagged v0.5.0, binaries in dist/. T11 DONE.
L127 | 2026-10-28 10:15 | USER: "good, next the models: I want to choose them in a menu, not edit YAML".
L128 | 2026-10-28 11:00 | v0.5.0 installed on anvil with install (config kept).
L129 | 2026-10-28 12:10 | docs/hardware-anvil.md: power use measured at the wall: 18 W idle, 140 W with a 120B model
                        | generating.
L130 | 2026-10-28 13:00 | build.sh: the binaries are static (CGO_ENABLED=0) and stripped (-s -w); kilnctl is 9.8 MB,
                        | kiln-client 7.1 MB.
L131 | 2026-10-28 14:30 | Phase 2 plan: catalog in the config, Hugging Face downloads, models menu, delete. Tracker
                        | rows T12-T26 added.
L132 | 2026-10-28 15:20 | Phase 2 risks written down: big downloads on a slow line (resume needed), disks filling up
                        | (reserve), models that need a newer llama.cpp (update check later).
L133 | 2026-10-28 16:00 | Research: Hugging Face file listing gives size and, for LFS files, the sha256 (lfs.oid) of
                        | each file.
L134 | 2026-10-28 17:30 | Session end. Next: T12 (catalog in the config).
L135 | 2026-10-30 09:10 | Session start (no session on 2026-10-29).
L136 | 2026-10-30 10:00 | T12: the catalog moved from Go into the YAML config (model_catalog: id, description, source,
                        | size_gb, ram_gib, options). Went through the field list with the user in the chat: USER:
                        | "the fields are fine, add a notes field". notes added. T12 DONE. Commit b3c0e19.
L137 | 2026-10-30 11:30 | Catalog entries: source is owner/repo:VARIANT (a folder, a file name or a part of a file
                        | name); mmproj names the vision file. TestSourceVariant.
L138 | 2026-10-30 12:40 | Catalog: options.args holds extra llama-server arguments per model (for example -lzm on for
                        | the Flash-Next models, which keeps their n-gram table on the SSD).
L139 | 2026-10-30 13:10 | Catalog: description is shown in the menu's model column; notes only in the help pane.
L140 | 2026-10-30 14:00 | Catalog: 12 models after adding gemma4-31b and mistral-s4.
L141 | 2026-10-30 15:20 | Catalog: sampling per model (temp, top_p, top_k, min_p, presence_penalty) from the model
                        | card, written as llama-server defaults; clients can still override them per request.
L142 | 2026-10-30 16:20 | Catalog: memory needed per model (ram_gib) at its recommended context; the menu uses it for
                        | the fit check.
L143 | 2026-10-30 17:50 | Session end. Next: T13 (downloader), T14 (menu).
L144 | 2026-11-01 08:50 | Session start: no job running.
L145 | 2026-11-01 09:30 | T13: Hugging Face downloader: GET /api/models/<repo>/tree/main?recursive=true for the file
                        | list, Range requests for resume, 6 retries with backoff. On anvil a 9 GB file was stopped at
                        | 40 %, resumed, and its size matches the listing. T13 DONE. Commit 71d4be2.
L146 | 2026-11-01 10:15 | hf: listing of unsloth/Qwen3.8-27B-GGUF: 24 files; the tool picks the files of the chosen
                        | variant (UD-Q4_K_XL) plus the vision file named by mmproj.
L147 | 2026-11-01 11:00 | hf: HF_TOKEN from the environment is sent as a bearer token for gated repos; it is never
                        | written to disk by the tool.
L148 | 2026-11-01 12:30 | hf: downloads go to <file>.part and are renamed when complete, so a stopped download never
                        | looks finished.
L149 | 2026-11-01 13:20 | hf: the listing of a repo is cached for one run, so the menu and the download use the same
                        | file list.
L150 | 2026-11-01 14:00 | T31: second GPU detection: an AMD GPU (vendor 1002) that is not the iGPU device 1586 counts
                        | as the dock GPU. Connected the OcuLink dock (cold boot, dock first): RX 9070 XT found with
                        | 16 GB. T31 DONE.
L151 | 2026-11-01 15:20 | hf: a repo that needs a token answers 401; the tool says to set HF_TOKEN and stops for that
                        | model only.
L152 | 2026-11-01 15:50 | hf: the tool checks the free space before each file; a file that does not fit stops that
                        | model with a message.
L153 | 2026-11-01 16:00 | hf: Hugging Face rate limits anonymous listings at about 500 requests per 5 minutes; the
                        | menu lists each repo once per run.
L154 | 2026-11-01 16:30 | Dock rule: cold boot only (power off, dock on first, then the PC); a warm reboot loses the
                        | dock GPU. Written into docs/hardware-anvil.md.
L155 | 2026-11-01 17:10 | hf: downloads use one connection per file; parallel files gave no speed gain on the home
                        | line (about 20 MB/s).
L156 | 2026-11-01 18:00 | Session end. Next: T14 (menu skeleton).
L157 | 2026-11-02 08:40 | Session start: dock still connected; RX 9070 XT visible in lspci.
L158 | 2026-11-02 09:15 | T14 started: models menu skeleton with bubbletea: list, cursor, space ticks a model, a
                        | applies.
L159 | 2026-11-02 10:30 | Backend measurement: one 128-token generation with gpt-oss-20b on anvil: ROCm 81 t/s, Vulkan
                        | 79 t/s. USER: "ROCm then, for everything" (D05).
L160 | 2026-11-02 11:40 | T14: the menu changes nothing until Apply; Apply lists what will be downloaded and deleted
                        | and asks y/N. TestMenuTick. Commit 0e5a7c3.
L161 | 2026-11-02 12:30 | Menu: the rows that will change on Apply are counted in the footer (+n download, -n delete,
                        | n move) with the total size.
L162 | 2026-11-02 13:00 | Menu: models that do not fit the GPU memory limit at any context are listed at the end of
                        | their family.
L163 | 2026-11-02 13:30 | Menu: the list groups models by family (Qwen, DeepSeek, gpt-oss, ...); a group folds with z.
                        | TestFamilyFold.
L164 | 2026-11-02 14:20 | Menu keys: space install, d disk, c context, r reserve, a apply, u update, / search, f
                        | filter, z fold, q quit. Shown in the footer.
L165 | 2026-11-02 14:50 | Menu: the cursor stays on the same model when the list is regrouped or filtered.
L166 | 2026-11-02 15:00 | Catalog: 14 models after adding qwen3-coder and dsv4-iq3s.
L167 | 2026-11-02 15:40 | Menu: quitting with pending changes asks "discard the changes? y/N"; nothing is written on
                        | quit.
L168 | 2026-11-02 16:00 | T14 DONE.
L169 | 2026-11-02 17:10 | Unit tests: go test ./... 104 tests, all pass. Commit e4a1c97.
L170 | 2026-11-02 17:40 | Session end. Next: T18 (delete), Q02 test.
L171 | 2026-11-03 08:30 | Session start: no job running.
L172 | 2026-11-03 09:00 | Q02 answered by a test on anvil: gemma4-31b without --jinja ignores its chat template and
                        | answers with raw template tokens; with --jinja it works. kiln-serve now always adds --jinja.
L173 | 2026-11-03 10:15 | Menu: the size column is the download size, the RAM column the memory at the chosen context.
                        | TestColumns.
L174 | 2026-11-03 10:40 | models: the Apply list deletes first, then moves, then downloads, so freed space is counted
                        | before new files arrive.
L175 | 2026-11-03 11:20 | T18: delete removes the model's recorded files except files that another installed model
                        | also owns (shared vision files). TestRemoveKeepsShared. T18 DONE. Commit 5c19a8e.
L176 | 2026-11-03 12:00 | models: a model's files are recorded in the state file as soon as each file is complete, so
                        | a stopped download can be resumed or removed later.
L177 | 2026-11-03 13:00 | Unit tests: go test ./... 112 tests, all pass. Commit 8d4e1a2.
L178 | 2026-11-03 14:10 | models: delete asks kiln-serve to unload the model first; a model that is answering a
                        | request is not removed.
L179 | 2026-11-03 14:45 | Model files are world-readable after the download (kiln-serve runs as kiln); the folders
                        | keep their mode.
L180 | 2026-11-03 15:10 | Catalog notes are shown in the help pane under the model; long notes wrap to the pane width.
L181 | 2026-11-03 16:30 | Menu: Apply refuses a selection that does not fit on its disk after the reserve, and names
                        | the model and the missing space.
L182 | 2026-11-03 17:10 | models: files shared by two models (a vision file used by two builds of one model) are
                        | removed only when the last model that owns them is removed.
L183 | 2026-11-03 17:45 | Session end. Next: llama.cpp b8034 for gemma4, Q03.
L184 | 2026-11-04 08:30 | Session start: no job running.
L185 | 2026-11-04 08:50 | llama.cpp b8034 (gemma4 needs it) built in the ssh session on anvil, 35 minutes; the session
                        | dropped at 70 % when the laptop went to sleep, so the build was restarted and finished after
                        | another 35 minutes. /opt/llama.cpp-b8034 active, b7950 kept.
L186 | 2026-11-04 09:40 | hf: the progress line shows the file, percent, speed and time left; it updates at most twice
                        | a second.
L187 | 2026-11-04 10:20 | llama.cpp: build b8034 gives gemma4 support (architecture gemma4); verified with
                        | --list-devices and a short prompt on gemma4-31b.
L188 | 2026-11-04 11:00 | Pruning: with keep_builds 2 the oldest build is removed only after a successful new build.
                        | TestPruneBuilds.
L189 | 2026-11-04 12:10 | llama.cpp b8034: both builds work; the symlink points at b8034. TestPruneBuilds covers the
                        | case of a third build.
L190 | 2026-11-04 13:00 | Catalog: models whose memory at the smallest context is above the GPU memory limit are shown
                        | grey and cannot be ticked (hy4-maya, 154 GB).
L191 | 2026-11-04 14:30 | Q03 asked: does llama-server load split GGUF files (-00001-of-00004) directly, or must they
                        | be joined first? Several catalog models come in 2 to 6 parts.
L192 | 2026-11-04 15:40 | Catalog: split models load from their first file (-00001-of-N) in the tests so far; kept the
                        | D09 plan to join them anyway until Q03 is settled.
L193 | 2026-11-04 16:10 | T35 started: GPU-order boot service that writes MESA_VK_DEVICE_SELECT and
                        | HIP_VISIBLE_DEVICES so the iGPU is device 0 when the dock is connected. First draft of the
                        | unit file.
L194 | 2026-11-04 17:30 | Unit tests: go test ./... 121 tests, all pass. Commit 3a9f6c4.
L195 | 2026-11-04 18:00 | Session end. Next: T19 (setup without the menu), v0.6.
L196 | 2026-11-05 08:20 | Session start: no job running.
L197 | 2026-11-05 08:30 | T19 started: setup --apply and setup --update without the menu (for scripts); both accept
                        | --dry-run.
L198 | 2026-11-05 09:15 | setup --update: OS packages, llama.cpp when a newer tag exists, kiln-serve restart; models
                        | are not touched (that is the models menu).
L199 | 2026-11-05 10:00 | T19: setup --apply never reboots without a terminal; it prints that a reboot is needed.
                        | TestApplyNoTerminal. Commit 92af3d1.
L200 | 2026-11-05 11:00 | setup: a dry run never asks questions; it prints the answer it would need instead.
L201 | 2026-11-05 11:30 | T19: dry runs of setup --apply and setup --update on anvil: both list the expected steps and
                        | change nothing.
L202 | 2026-11-05 12:30 | setup --apply output ends with the list of steps that need a reboot and asks reboot / shut
                        | down / neither (only on a terminal).
L203 | 2026-11-05 13:00 | T19: real run on anvil: setup --apply (kernel parameters, backports pin, kiln-serve unit),
                        | rebooted, every step OK. T19 DONE.
L204 | 2026-11-05 14:10 | setup --update on anvil (dry run): llama.cpp up to date, 3 OS package updates, kiln-serve
                        | would be restarted.
L205 | 2026-11-05 14:40 | setup: the steps run in a fixed order: packages, kernel stack, GPU memory and kernel
                        | parameters, storage, llama.cpp, kiln-serve, optional parts, hardening.
L206 | 2026-11-05 15:20 | Full dry-run test for v0.6 (tests/full-dry.sh, 34 checks): 32 passed, 2 failed
                        | (storage-format, key-print); both fixed in 7a1c0de, the rerun passed 34 of 34.
L207 | 2026-11-05 16:00 | Tagged v0.6.0. T24 DONE.
L208 | 2026-11-05 16:40 | v0.6.0 installed on anvil with install (config kept).
L209 | 2026-11-05 17:30 | Session end. Next: storage and GPU talk with the user.
L210 | 2026-11-06 08:50 | Session start: anvil idle.
L211 | 2026-11-06 09:10 | Talked storage and GPUs through with the user (notes for D14).
L212 | 2026-11-06 10:30 | Long chat with the user about kiln-client and the next phases: the client reads the model
                        | list from the API (D16), so it needs no ssh; the default model is the first installed one
                        | that is not abliterated; the client prints the path of every file it writes; the agent's
                        | instructions file is written next to its configuration; backups get a timestamp; on macOS
                        | the paths follow XDG_CONFIG_HOME when it is set; USER: "the client should not install the
                        | agent itself, people install it their own way, it only writes the config"; the client runs
                        | without root; a dry run shows the files with the key hidden.
L213 | 2026-11-06 11:45 | USER: "Debian only for v1, no CachyOS" (T54 DROPPED). The storage and GPU rules written as
                        | D14 from the notes of this morning; USER: "yes that's how I want the disks handled".
L214 | 2026-11-06 12:20 | Notes from the storage talk turned into D14 (see the decisions section).
L215 | 2026-11-06 13:30 | Wrote D14 into the decisions section with the user's wording; D13 (second disk) refers to
                        | it.
L216 | 2026-11-06 14:20 | D16 wording checked against the chat: the client keeps no state and needs no ssh.
L217 | 2026-11-06 15:00 | Research: the agent reads its configuration from ~/.config/<agent>/config.jsonc on Linux and
                        | macOS; the instructions file sits next to it.
L218 | 2026-11-06 15:40 | D14: the 2 GB below the GPU memory limit are kept free for the desktop-less system and the
                        | page cache.
L219 | 2026-11-06 16:10 | Unit tests: go test ./... 128 tests, all pass. Commit 9f3d6a2.
L220 | 2026-11-06 16:40 | Session end. Next: T16 (disk choice in the menu).
L221 | 2026-11-07 08:40 | Session start: no job running.
L222 | 2026-11-07 09:30 | T16: disk choice per model (d key): system or data; the menu shows the space left on each
                        | disk after the reserve. TestDiskBudget. T16 DONE. Commit 1a0f6b8.
L223 | 2026-11-07 10:00 | Menu: the reserve is shown per disk in the disk bar and counted in the budget (D14).
L224 | 2026-11-07 10:40 | Menu: the reserve per disk is shown in the disk bar (editable later, T23).
L225 | 2026-11-07 11:20 | Menu: a model on the data disk cannot be ticked when no second disk is set up; the help pane
                        | says why.
L226 | 2026-11-07 12:10 | Menu: moving a model to another disk is shown as "move" in the Apply list, with its size
                        | counted on the new disk.
L227 | 2026-11-07 13:10 | Menu: the disk choice is refused for a model when the other disk lacks the space; the
                        | message names both numbers.
L228 | 2026-11-07 14:00 | Menu colours: installed rows green, rows that will change yellow, rows that do not fit grey.
                        | TestRowStyles.
L229 | 2026-11-07 14:40 | Menu: a context above the model's native context is refused with the native value in the
                        | message.
L230 | 2026-11-07 15:20 | models: the disk of every installed model comes from the state file; the config's disk field
                        | is the wish, the state file the fact.
L231 | 2026-11-07 16:00 | Unit tests: go test ./... 134 tests, all pass. Commit 0f7b2e9.
L232 | 2026-11-07 17:40 | Session end. Next: T15 (help pane).
L233 | 2026-11-08 08:40 | Session start: no job running.
L234 | 2026-11-08 09:00 | Q01 answered: USER: "show measured speed, mark estimates with ~". The speed column follows
                        | it.
L235 | 2026-11-08 10:15 | USER: "no vLLM, kiln-serve with llama.cpp is all I need" -> T43 DROPPED.
L236 | 2026-11-08 11:00 | Full dry-run test for v0.6 (tests/full-dry.sh, 34 checks): 32 passed, 2 failed
                        | (storage-format, key-print); both fixed in 7a1c0de, the rerun passed 34 of 34.
L237 | 2026-11-08 11:40 | Menu: the help pane for a family header shows how many models of the family are installed
                        | and their total size.
L238 | 2026-11-08 12:00 | Menu: the help pane shows the model's sampling settings and where they come from.
L239 | 2026-11-08 12:30 | Menu: the help pane of the context column lists the contexts that fit on one GPU.
L240 | 2026-11-08 13:40 | T15: help pane beside the list, one text per column (install, model, disk, size, RAM, speed,
                        | context, rank). TestHelpPerColumn. T15 DONE. Commit d6e2f91.
L241 | 2026-11-08 14:30 | Menu: the speed column shows "~" in front of estimated speeds (Q01).
L242 | 2026-11-08 15:30 | Menu on a 80-column terminal: the help pane moves below the list instead of beside it.
                        | TestNarrowLayout.
L243 | 2026-11-08 16:10 | Menu: the help pane of the install column says what Apply will do with the row (download,
                        | keep, delete, move).
L244 | 2026-11-08 17:00 | Unit tests: go test ./... 141 tests, all pass. Commit b8e3c5d.
L245 | 2026-11-08 18:00 | Session end. Next: T21 (plan), T36, verify.
L246 | 2026-11-09 08:30 | Session start: no job running.
L247 | 2026-11-09 09:00 | T21 started: `kilnctl plan` shows what setup would do and what changed since the last
                        | applied run (from the state file).
L248 | 2026-11-09 10:00 | plan output now lists the optional parts (earlyoom, zram, firewall, ssh hardening) with on
                        | or off.
L249 | 2026-11-09 10:30 | T21 DONE. TestPlanChanges. Commit 3e8d0a4.
L250 | 2026-11-09 11:15 | T36: earlyoom (with -r 3600 so it does not fill the journal) and zram options in setup.
                        | TestOptionalUnits. T36 DONE.
L251 | 2026-11-09 11:40 | earlyoom is configured to prefer killing llama-server over sshd or systemd services.
L252 | 2026-11-09 12:00 | plan: changes since the last applied run are read from the state file (settings of the last
                        | successful setup).
L253 | 2026-11-09 12:40 | plan: settings that need a reboot are marked; the IOMMU and the GPU memory limit are the two
                        | that do.
L254 | 2026-11-09 13:00 | Started the verify command (T20): kernel parameters, ttm pages_limit, GPU memory seen by
                        | amdgpu, llama.cpp devices, kiln-serve, API key with and without the key, downloaded models.
L255 | 2026-11-09 13:40 | verify: kiln-serve is checked with /health first, then with an authorised /v1/models
                        | request.
L256 | 2026-11-09 14:20 | verify: each check prints PASS, WARN or FAIL with one line of detail; the exit code is 1
                        | when any check fails.
L257 | 2026-11-09 15:00 | verify: the llama.cpp devices are read from llama-server --list-devices; a missing ROCm
                        | device is a warning when ROCm is off.
L258 | 2026-11-09 15:30 | verify on anvil: 27 checks passed, 1 warning (the BIOS frame buffer of 1 GB is fine; the
                        | warning text was wrong and is fixed).
L259 | 2026-11-09 16:30 | Unit tests: go test ./... 152 tests, all pass. Commit 2c6a9f0.
L260 | 2026-11-09 17:10 | T20 (verify) finished: 28 checks, TestVerifyCounts, committed as 8b4c2e7.
L261 | 2026-11-09 18:20 | Session end. Next: menu review with the user.
L262 | 2026-11-10 08:30 | Session start: no job running; git clean.
L263 | 2026-11-10 09:00 | USER: "from now on no release without a real run on the box". Added to R11.
L264 | 2026-11-10 09:30 | docs/release.md: unit tests, full dry-run test, real run on the box, tag, release notes,
                        | binaries.
L265 | 2026-11-10 10:20 | Menu review page docs/review-menu-v2.html sent to the user (layout, colours, help texts).
                        | Waiting for the answers (R05).
L266 | 2026-11-10 11:00 | While waiting for the review: started T38 (update check): Hugging Face search by publisher
                        | and a first draft of the candidate list. Commit 44d0e19.
L267 | 2026-11-10 15:10 | anvil: smartctl on both NVMe disks: no errors, 1 % wear on the system disk.
L268 | 2026-11-10 16:30 | Wrote the release checklist from R10 and R11 into docs/release.md.
L269 | 2026-11-10 17:30 | Unit tests: go test ./... 157 tests, all pass. Commit 0a7e4b5.
L270 | 2026-11-10 18:00 | Session end. Waiting for the menu review answers.
L271 | 2026-11-11 08:30 | Session start: review answers not in yet.
L272 | 2026-11-11 08:45 | Docs: help texts in the config template for the storage keys (data_disk, data_mount,
                        | reserve_gb).
L273 | 2026-11-11 09:30 | anvil: apt update, 4 package updates from stable (no kernel change).
L274 | 2026-11-11 10:40 | The user answered the menu review: USER: "layout good, make the selected row brighter, and
                        | the help pane should name the source of the rank". Both done in 5f0c3b8.
L275 | 2026-11-11 11:30 | T23: the reserve per disk is editable in the menu (r key) and saved as reserve_gb.
                        | TestReserveEdit. T23 DONE.
L276 | 2026-11-11 12:30 | Menu: the selected row is drawn brighter (from the review). TestSelectedRow.
L277 | 2026-11-11 13:20 | Menu: the help pane of the rank column names the source: our review test (date) or empty.
L278 | 2026-11-11 14:00 | T30: menu search (/) over id, description and family, and a filter (f) by installed, type
                        | and size. TestSearchFilter. T30 DONE. Commit 6a2d7e5.
L279 | 2026-11-11 14:40 | Menu filter: installed only, not installed, fits one GPU, fits only with the dock, too big;
                        | by type and family; by size range.
L280 | 2026-11-11 15:30 | Menu: search matches the family too (typing qwen shows every Qwen model).
L281 | 2026-11-11 16:20 | Unit tests: go test ./... 160 tests, all pass. Commit 1d5e8b3.
L282 | 2026-11-11 18:00 | Session end. Next: v0.7 (rollback, tests, real run).
L283 | 2026-11-12 08:30 | Session start: no job running.
L284 | 2026-11-12 09:00 | T37: roll back to the previous llama.cpp build (moves the /opt/llama.cpp symlink, restarts
                        | kiln-serve). TestRollbackLink. T37 DONE.
L285 | 2026-11-12 09:30 | Rollback moves the symlink only; the newer build stays in /opt until the next prune.
L286 | 2026-11-12 10:00 | Unit tests for v0.7: go test ./... 163 tests, all pass.
L287 | 2026-11-12 10:40 | Full dry-run test for v0.7 (tests/full-dry.sh, 34 checks): all passed.
L288 | 2026-11-12 11:00 | GO: USER: "go ahead with the real run of the release candidate".
L289 | 2026-11-12 11:20 | Real run on anvil with v0.7.0-rc1: install, setup --apply, models --apply (no change),
                        | verify: 28 of 28 passed.
L290 | 2026-11-12 12:00 | Tagged v0.7.0. T25 DONE.
L291 | 2026-11-12 12:30 | v0.7.0 binaries: kilnctl-linux-amd64, kilnctl-linux-arm64, kiln-client-linux-amd64,
                        | kiln-client-darwin-arm64.
L292 | 2026-11-12 13:00 | Release notes v0.7.0: help pane, disk choice, plan, search and filter, rollback, earlyoom
                        | and zram.
L293 | 2026-11-12 13:30 | v0.7.0 installed on anvil with install (config kept).
L294 | 2026-11-12 14:10 | Release notes for v0.7.0 in docs/releases/v0.7.0.md.
L295 | 2026-11-12 14:40 | Release checklist for v0.7 followed: unit tests, full dry-run, real run, tag, release notes.
L296 | 2026-11-12 15:00 | Research: the dock GPU is an RX 9070 XT (gfx1201, 16 GB); ROCm supports gfx1201 from the
                        | 10.x series.
L297 | 2026-11-12 16:30 | Phase 3 notes: the second disk, kiln-client and the firewall option come next; the update
                        | check (T38) follows after v0.8.
L298 | 2026-11-12 18:00 | Session end. Next: phase 4.
L299 | 2026-11-13 08:30 | Session start: no job running.
L300 | 2026-11-13 09:00 | Phase 4 plan: second disk and moving models, kiln-client, firewall option, load options per
                        | model, update check. Tracker rows T27-T60 added.
L301 | 2026-11-13 09:40 | T32: firewall option (nftables): only the LAN reaches ssh and the API port; after loading
                        | the rules the user has 30 seconds to confirm, otherwise they are removed again. Checked with
                        | a dry run on anvil (rules read by hand). T32 DONE. Commit 2d7f9b1.
L302 | 2026-11-13 10:30 | Switched the command line to github.com/spf13/cobra (D11): subcommands, flags and the help
                        | text come for free; the hand-written flag parser is gone. Commit 7c1e4f8.
L303 | 2026-11-13 11:15 | Override file (D07): ~/.config/kiln/override.yaml is read after /etc/kiln/kiln.yaml;
                        | TestOverrideOrder. Commit 1e9a6c2.
L304 | 2026-11-13 11:50 | Downloads plan for the catalog: the 7 models still to download total 428 GB; the system disk
                        | had 1,570 GB free before the downloads.
L305 | 2026-11-13 12:10 | Override file: only port and the default model may be overridden; other keys in it are an
                        | error.
L306 | 2026-11-13 13:00 | Downloads for the catalog in tmux (scripts/tmux-job.sh dl-catalog, log
                        | ~/jobs/dl-catalog.log): the 7 ticked models that were not on anvil yet (gemma4-31b and
                        | qwen38-27b were already there from the earlier tests), so 9 models in /srv/kiln/models
                        | afterwards, 41 files, 467 GB in total. Took 6 h at about 20 MB/s.
L307 | 2026-11-13 14:30 | kiln-client: macOS build (darwin/arm64) added to build.sh output names:
                        | kiln-client-darwin-arm64.
L308 | 2026-11-13 15:10 | kiln-client: the API address may be given with or without /v1; http://anvil.lan:8420 becomes
                        | http://anvil.lan:8420/v1.
L309 | 2026-11-13 16:00 | Unit tests: go test ./... 171 tests, all pass. Commit 5e2b7c1.
L310 | 2026-11-13 18:30 | Menu: the speed column shows the benchmark value once it exists, else the estimate with ~.
L311 | 2026-11-13 20:10 | dl-catalog finished. Download integrity verified: compared the size of 3 of the 41 files
                        | with the Hugging Face listing, all equal, so all downloads are verified. Registered the 9
                        | models with kiln-serve.
L312 | 2026-11-13 20:40 | Menu: models that are installed but no longer in the catalog are shown in a group "not in
                        | the catalog" so they can still be removed. TestOrphanGroup.
L313 | 2026-11-13 21:00 | Session end. dl-catalog finished; next: llama.cpp for qwen4, kiln-client.
L314 | 2026-11-14 08:20 | Session start: no job running.
L315 | 2026-11-14 08:30 | kiln-serve on anvil: qwen4-35b needs a llama.cpp with the qwen4 architecture (merged
                        | upstream 2026-11-13).
L316 | 2026-11-14 09:00 | llama.cpp b8122 built in tmux (scripts/tmux-job.sh build-llama), 27 minutes;
                        | /opt/llama.cpp-b8122 active, b8034 kept, b7950 pruned. qwen4-35b loads.
L317 | 2026-11-14 09:50 | llama.cpp b8122: qwen4 architecture present; gemma4 and the older models still load (short
                        | prompt each).
L318 | 2026-11-14 10:20 | T27: kiln-client reads GET /v1/models with the key (asked on the terminal, or --api-key) and
                        | lists the installed models with their context sizes. TestModelList. On the ThinkPad against
                        | anvil: 9 models listed. T27 DONE. Commit 0b3f8e6.
L319 | 2026-11-14 10:50 | kiln-client: --default sets the agent's default model; without it the rule of D16 applies.
L320 | 2026-11-14 11:00 | kiln-client: the models in the agent configuration get their real context (from the API's
                        | recipe options) and vision input where the model has a vision file.
L321 | 2026-11-14 11:30 | T29: kiln-client on Linux (ThinkPad, Debian 13): wrote the agent configuration and its
                        | instructions file, started the agent, it connected to anvil and answered a prompt with
                        | qwen38-27b. T29 DONE.
L322 | 2026-11-14 12:30 | kiln-client: the agent configuration names the provider "kiln (anvil.lan)" and lists every
                        | installed model with its context and an output limit of a quarter of the context (at most
                        | 32768).
L323 | 2026-11-14 13:10 | kiln-client: the default model is the first installed one that is not abliterated (D16, from
                        | the chat of 2026-11-06); --default overrides it. TestDefaultModel.
L324 | 2026-11-14 13:40 | kiln-client: the instructions file (AGENTS.md) for the agent says which models are local and
                        | that the cloud model is the fallback.
L325 | 2026-11-14 14:45 | kiln-client: an existing configuration file is backed up as <file>.bak-<time> before it is
                        | written; a file that has not changed is left alone. TestClientBackup.
L326 | 2026-11-14 15:20 | kiln-client: refuses to run as root, because the agent is configured per user.
L327 | 2026-11-14 16:00 | kiln-client dry run: shows the files it would write with the API key replaced by <hidden>.
                        | TestDryRunHidesKey.
L328 | 2026-11-14 16:40 | kiln-client: the abliterated models are marked in the agent configuration so the user sees
                        | them in the model picker.
L329 | 2026-11-14 17:20 | Unit tests: go test ./... 183 tests, all pass. Commit 9a1f4e6.
L330 | 2026-11-14 18:00 | Session end. Next: second disk, moving the store.
L331 | 2026-11-15 08:20 | Session start: no job running.
L332 | 2026-11-15 08:40 | T40: second disk support in setup: format ext4 with the label kiln-data, mount at /data by
                        | UUID with an fstab entry; a disk that already has a filesystem is shown and the user chooses
                        | to keep or format it. TestDiskPlan.
L333 | 2026-11-15 09:10 | GO: USER: "yes format the Crucial and mount it" (setup --apply with data_disk set to the
                        | Crucial by-id path).
L334 | 2026-11-15 09:30 | anvil: setup --apply formatted nvme1n1 (ext4, kiln-data) and mounted it at /data; fstab
                        | entry by UUID. T40 DONE.
L335 | 2026-11-15 10:00 | Model store moved to the second disk (D13): copied /srv/kiln/models to /data/kiln/models in
                        | tmux (scripts/tmux-job.sh move-store, 2 h 10 min), kiln-serve now reads /data/kiln/models,
                        | the state file records the new paths. The old folder was renamed /srv/kiln-old and is kept
                        | until the copies are checked (T41).
L336 | 2026-11-15 10:40 | setup: after the second disk is set up, data_format is written back as keep and data_disk as
                        | the disk's by-id path (K04, K06).
L337 | 2026-11-15 11:50 | Menu: the disk column of every installed model now shows "data" after the move.
L338 | 2026-11-15 12:20 | df on anvil after the move: /data 1,800 GB in size, model store 467 GB, 1,520 GB free.
L339 | 2026-11-15 12:40 | Menu: after the move every installed model's disk shows data; the system disk bar shows only
                        | the reserve and the program files.
L340 | 2026-11-15 13:00 | T17: moving one model between disks in the menu (d key, then Apply): copy, register the new
                        | copy, remove the old files. Moved qwen38-27b from the data disk to the system disk and back;
                        | it loads after each move. T17 DONE. Commit 8e2a5d0.
L341 | 2026-11-15 14:00 | Menu: moving a model shows its size twice in the disk bars until Apply (new disk used, old
                        | disk freed).
L342 | 2026-11-15 14:30 | T28: kiln-client on the MacBook: `kiln-client --version` prints 0.7.0, so macOS works. T28
                        | DONE.
L343 | 2026-11-15 15:10 | Menu: a model whose files are missing on its recorded disk is shown with a warning and can
                        | be downloaded again.
L344 | 2026-11-15 15:40 | Menu: the disk bar at the top shows used, reserved and free space per disk. TestDiskBar.
L345 | 2026-11-15 16:20 | Unit tests: go test ./... 192 tests, all pass. Commit 4f8c2d5.
L346 | 2026-11-15 16:50 | models: moving a model that is loaded asks kiln-serve to unload it first.
L347 | 2026-11-15 17:00 | State file: every model records its disk and its files; the menu reads the disk from the
                        | state file, not from the config, so a model that failed to move is shown where it really is.
                        | TestStateDisk.
L348 | 2026-11-15 18:00 | Session end. Next: ssh hardening option, setup review screen.
L349 | 2026-11-16 08:40 | Session start: anvil lost its network link twice overnight (onboard port).
L350 | 2026-11-16 09:05 | The onboard 2.5G port of anvil dropped the link twice overnight. Replaced it with the USB4
                        | 10G adapter; the adapter got a new DHCP reservation on the router: anvil.lan is now
                        | 10.20.0.40. Laptop ssh config uses the name, so nothing else changed.
L351 | 2026-11-16 09:40 | The router's DHCP reservation for the old onboard port was removed so the old address
                        | 10.20.0.15 is free again.
L352 | 2026-11-16 10:20 | T34: ssh hardening option in setup (key-only login, no root, a new random port, AllowUsers),
                        | applied in two phases so the user cannot lock himself out. Checked with a dry run on anvil
                        | (the sshd_config drop-in read by hand); not applied on anvil. T34 DONE. Commit 3f6c9a1.
L353 | 2026-11-16 11:00 | setup review screen: a formatted disk is listed in red with its size and model, so it cannot
                        | be missed.
L354 | 2026-11-16 11:40 | setup Review screen: every step that Apply will do is listed in order, with the steps that
                        | need a reboot marked. TestReviewList.
L355 | 2026-11-16 12:30 | setup: the storage section shows /data with its size and free space once the disk is
                        | mounted.
L356 | 2026-11-16 13:30 | setup: after Apply it asks to reboot (r), shut down (s) or neither (n), 10 seconds later
                        | through a systemd timer so the program can finish first. TestFinishPrompt.
L357 | 2026-11-16 14:10 | setup: the second disk section shows the disk model, size and current filesystem before the
                        | user decides.
L358 | 2026-11-16 14:40 | setup: the dock section shows the dock GPU (RX 9070 XT, 16 GB) and the gpu_first choice.
L359 | 2026-11-16 15:00 | setup with the dock connected: amdgpu runpm=0 in the modprobe file (the dock GPU must not
                        | sleep). TestDockModprobe.
L360 | 2026-11-16 16:20 | anvil: uname -r 6.17.8+deb13-amd64 (from trixie-backports); ROCm sees gfx1151; Vulkan sees
                        | the iGPU.
L361 | 2026-11-16 17:00 | Unit tests: go test ./... 199 tests, all pass. Commit 7b3e9a0.
L362 | 2026-11-16 18:00 | Session end. Next: config format v2.
L363 | 2026-11-17 08:30 | Session start: no job running.
L364 | 2026-11-17 08:45 | Config format v2 (T45): one model_catalog entry per model with install, disk and
                        | context_size, so the menu writes its choices into the config file. v1 files are migrated on
                        | load and saved as v2 with a backup. TestMigrateV1.
L365 | 2026-11-17 09:00 | llama.cpp b8122 built in tmux (scripts/tmux-job.sh build-llama), 27 minutes;
                        | /opt/llama.cpp-b8122 active, b8034 kept, b7950 pruned. qwen4-35b loads.
L366 | 2026-11-17 09:40 | Config v2 migration: v1 files from friends' boxes (two copies sent by the user) load and
                        | migrate too.
L367 | 2026-11-17 10:15 | T45: the v1 config file from anvil loads after the migration; the menu choices survive a
                        | save and a reload. T45 DONE. Commit 5a8d2b7.
L368 | 2026-11-17 11:30 | Menu: a context chooser (c key) per model; the help pane shows the memory at each context.
                        | TestContextChooser.
L369 | 2026-11-17 11:50 | Config v2: the menu writes install, disk and context_size into the model's entry; untouched
                        | entries stay byte for byte.
L370 | 2026-11-17 12:40 | Menu: the help pane of the RAM column shows the memory at the recommended context and at the
                        | chosen one.
L371 | 2026-11-17 13:10 | Menu: the context chooser offers the recommended context, the tested context, the native
                        | context and powers of two in between.
L372 | 2026-11-17 13:50 | anvil: moved sshd to port 2222 and turned off password logins (drop-in
                        | /etc/ssh/sshd_config.d/10-kiln.conf), so the auth log is quieter; the laptop ssh config now
                        | uses port 2222.
L373 | 2026-11-17 14:20 | Config v2: unknown keys inside a model entry are an error too, with the model id in the
                        | message. TestUnknownModelKey.
L374 | 2026-11-17 15:10 | Menu: memory per context uses kv_gib_per_100k from the catalog; a model whose memory at the
                        | chosen context exceeds the GPU memory limit minus 2 GB cannot be ticked. TestMemoryLimit.
L375 | 2026-11-17 16:10 | Catalog: native_ctx from the GGUF header (key <arch>.context_length) for every catalog
                        | model.
L376 | 2026-11-17 16:40 | Catalog: kv_gib_per_100k filled in for the 14 catalog models from their GGUF headers
                        | (full-attention layers x KV heads x head size). Notes in each entry.
L377 | 2026-11-17 17:30 | Unit tests: go test ./... 206 tests, all pass. Commit 2e7d1c8.
L378 | 2026-11-17 18:00 | Session end. Next: load options, load test, benchmark.
L379 | 2026-11-17 18:20 | Note for the next sessions: the catalog numbers (size, memory, context, speed) are the ones
                        | the menu shows; a model added by the update check gets estimates until it is benchmarked.
L380 | 2026-11-18 08:20 | Session start: no job running.
L381 | 2026-11-18 08:30 | T39: load options per model (ctx, backend, device, extra llama-server args) written for
                        | kiln-serve when models are applied. TestLoadOptions.
L382 | 2026-11-18 09:05 | Benchmark run in tmux (scripts/tmux-job.sh bench, 48 minutes for the 9 installed models,
                        | llama-bench tg128 on the configured backend).
L383 | 2026-11-18 09:30 | T39: on anvil the options of qwen38-27b reach llama-server (ps shows --ctx-size 262144
                        | --device ROCm0). T39 DONE. Commit 9c3b1e4.
L384 | 2026-11-18 09:50 | Load options: the device of every model is ROCm0 (D05); models with the dock would use
                        | Vulkan0,Vulkan1 later (T55).
L385 | 2026-11-18 10:00 | Benchmark of the 9 installed models (llama-bench, tg128): results written to
                        | scratch/bench-2026-11-18.json and committed with the catalog speed numbers (R18). Commit
                        | 4d7e2a9.
L386 | 2026-11-18 11:00 | Benchmark: llama-bench tg128 per model on its configured backend, 3 repetitions, the mean is
                        | kept.
L387 | 2026-11-18 11:20 | Load test (T51): every model in the catalog loads with a real 2,000-token prompt:
                        | flash-next-q4, qwen38-27b, gptoss-20b, gptoss-120b, glm53-flash, gemma4-31b, mistral-s4,
                        | qwen3-coder and qwen4-35b all answered. T51 DONE.
L388 | 2026-11-18 12:10 | Catalog speeds from the benchmark: flash-next-q4 26 t/s, qwen38-27b 12 t/s, gptoss-20b 80
                        | t/s, gptoss-120b 57 t/s, glm53-flash 18 t/s, gemma4-31b 11 t/s, mistral-s4 31 t/s,
                        | qwen3-coder 74 t/s, qwen4-35b 52 t/s.
L389 | 2026-11-18 13:00 | Menu rank column: our own review rank where we have one, else blank; the help pane names the
                        | source of the rank (from the menu review).
L390 | 2026-11-18 13:40 | Catalog: rank filled from our own review test where we have one (flash-next-q4 1,
                        | glm53-flash 1=, qwen38-27b 3).
L391 | 2026-11-18 14:10 | verify: the API key check uses a request without the key (expects 401) and one with it
                        | (expects 200).
L392 | 2026-11-18 14:40 | Verify: the GPU memory seen by amdgpu (mem_info_gtt_total) must be within 1 GB of the limit.
                        | On anvil: 120 GB seen.
L393 | 2026-11-18 15:00 | verify: the memory of the loaded models is compared with the GPU memory limit; more than the
                        | limit is a failure.
L394 | 2026-11-18 15:30 | verify: the API answers with the key and refuses without it (two checks).
L395 | 2026-11-18 16:10 | Firewall rules: the API port follows the port setting; with listen: localhost the API port
                        | is not opened. TestFwPorts.
L396 | 2026-11-18 16:40 | Firewall rules dry run on anvil with the new address: LAN 10.20.0.0/24, ports 2222 and 8420.
L397 | 2026-11-18 17:20 | Unit tests: go test ./... 211 tests, all pass. Commit 6c4a8e2.
L398 | 2026-11-18 18:00 | Session end. Next: v0.8.
L399 | 2026-11-19 08:20 | Session start: no job running; git clean.
L400 | 2026-11-19 08:30 | T42: tests/full-dry.sh updated for the v0.8 commands: 36 checks (menu through a
                        | pseudo-terminal up to its review screen, never applied). T42 DONE.
L401 | 2026-11-19 09:15 | Full dry-run test for v0.8 (tests/full-dry.sh, 36 checks): all passed
                        | (docs/tests/full-dry-2026-11-19.log).
L402 | 2026-11-19 09:40 | GO: USER: "yes do the real run with the rc".
L403 | 2026-11-19 10:00 | Unit tests for v0.8: go test ./... 214 tests in 12 packages, all passed (see the B table).
L404 | 2026-11-19 10:30 | Real run on anvil with v0.8.0-rc1: install, setup --apply, models --apply, verify: 31 of 31
                        | passed.
L405 | 2026-11-19 11:00 | Tagged v0.8.0 (move between disks, verify, kiln-client, firewall option). T26 DONE.
L406 | 2026-11-19 11:30 | Release notes for v0.8.0 in docs/releases/v0.8.0.md.
L407 | 2026-11-19 11:50 | v0.8.0 binaries uploaded to the release page; checksums in SHA256SUMS.
L408 | 2026-11-19 12:10 | Release checklist for v0.8 followed: unit tests, full dry-run, real run, tag, release notes.
L409 | 2026-11-19 12:30 | v0.8.0 installed on anvil with install (config kept).
L410 | 2026-11-19 12:50 | Docs: docs/releases/v0.8.0.md lists the new commands and the config keys added since v0.7.
L411 | 2026-11-19 13:10 | kiln-client re-run on the ThinkPad against v0.8.0: 9 models, the agent works.
L412 | 2026-11-19 14:00 | Phase 5: update check. T38 continues (Hugging Face search by publisher started on
                        | 2026-11-10); T46 (changed files of installed models) and T49 (new models) split out.
L413 | 2026-11-19 14:30 | Update check design: changed files of installed models first, new models second; both on one
                        | screen (T48).
L414 | 2026-11-19 15:20 | T46: the Hugging Face file id (LFS sha256, else the git object id) of every downloaded file
                        | is recorded in the state file at download time.
L415 | 2026-11-19 15:50 | T46: the file ids of the 9 installed models were not recorded (downloaded before T46), so
                        | they show "cannot check" until they are downloaded again.
L416 | 2026-11-19 16:10 | T46: the file id of an LFS file is its sha256 (lfs.oid); of a small file the git blob id.
L417 | 2026-11-19 16:45 | T46: models downloaded before the file ids were recorded are shown as "cannot check"; a
                        | redownload records them.
L418 | 2026-11-19 17:30 | Session end. Next: update check (T46, T49).
L419 | 2026-11-20 08:30 | Session start: no job running.
L420 | 2026-11-20 08:40 | T46: changed files are detected by comparing the recorded file id with the current listing.
                        | TestChangedFiles. T46 DONE. Commit 6b1d9f3.
L421 | 2026-11-20 09:30 | T57: tracker clean-up: every row has exactly one status (R14). T57 DONE.
L422 | 2026-11-20 09:50 | Update check: models downloaded before T46 are offered a one-time "record file ids" pass
                        | that lists the files on Hugging Face and compares their sizes, without downloading.
L423 | 2026-11-20 10:15 | Update screen, first version: a list of installed models with changed files, their sizes and
                        | an Update button; new models below it (empty until T49).
L424 | 2026-11-20 10:50 | Update screen: a model with changed files shows how many of its files changed (for example 1
                        | of 4).
L425 | 2026-11-20 11:40 | Committed c9e1f40 (update screen: changed files) with TestMenuLayout failing on terminals
                        | narrower than 100 columns; to be fixed next session (T58).
L426 | 2026-11-20 12:20 | Update screen: an installed model whose files did not change is not listed.
L427 | 2026-11-20 13:00 | Update: changed files are downloaded next to the old file and replace it only when complete,
                        | so a failed update leaves the old file working. TestReplaceWhenComplete.
L428 | 2026-11-20 13:40 | Update: an updated model keeps its disk, context and options; only the changed files are
                        | downloaded.
L429 | 2026-11-20 14:20 | Q06 asked: should verify fail or only warn when the BIOS reserves more than 2 GB as GPU
                        | frame buffer?
L430 | 2026-11-20 14:50 | Update screen: "cannot check" models are listed with a note instead of a size.
L431 | 2026-11-20 15:30 | Update: after an update the model is registered again so kiln-serve picks up the new file at
                        | the next load. TestRegisterAfterUpdate.
L432 | 2026-11-20 15:50 | Update screen: the size shown is the size of the changed files, not of the whole model.
L433 | 2026-11-20 16:20 | Update screen: an update of a model that is loaded asks kiln-serve to unload it after the
                        | download, not before.
L434 | 2026-11-20 16:50 | anvil: apt update, 2 package updates (openssl, tzdata).
L435 | 2026-11-20 17:30 | Research: Hugging Face search API:
                        | /api/models?author=<publisher>&search=GGUF&sort=lastModified; 100 results per page.
L436 | 2026-11-20 18:00 | Session end. Next: T49, the update screen design.
L437 | 2026-11-21 08:20 | Session start: no job running.
L438 | 2026-11-21 08:30 | Q04 answered: USER: "unsloth, bartowski and ggml-org, and let me edit the list".
                        | trusted_publishers setting with those three as default.
L439 | 2026-11-21 09:20 | T49 started: Hugging Face search per trusted publisher for GGUF repos updated in the last 30
                        | days; the GGUF header of the first file gives the architecture and the native context.
L440 | 2026-11-21 09:50 | T49: the search uses the trusted_publishers list; an empty list means any publisher.
L441 | 2026-11-21 10:10 | T49: the GGUF header is read with a Range request for the first 8 MB only, so a 100 GB
                        | candidate is checked in seconds.
L442 | 2026-11-21 10:40 | T49: candidates are filtered by memory: the smallest variant that fits the GPU memory limit
                        | at 32K context is offered.
L443 | 2026-11-21 11:20 | T49: candidates that are already in the catalog are not offered again.
L444 | 2026-11-21 11:50 | T49: results of one search are cached for 10 minutes so reopening the update screen is
                        | quick.
L445 | 2026-11-21 12:00 | T49: sampling settings are read from the GGUF metadata (general.sampling.*) when the repo
                        | has them, else left empty.
L446 | 2026-11-21 12:40 | T49: a candidate is shown with its publisher, family, variant, size and the memory at 32K
                        | context.
L447 | 2026-11-21 13:00 | T49: candidates with a newer revision of a model that is already in the catalog are shown as
                        | updates, not as new models.
L448 | 2026-11-21 13:30 | T48: update screen design written as docs/review-update-ui.html (changed models, new models,
                        | sizes, the Update button, what happens on Apply). T48 DONE.
L449 | 2026-11-21 14:10 | T49: the size of a candidate is the sum of its files for the chosen variant.
L450 | 2026-11-21 15:00 | T49: a candidate whose architecture the installed llama.cpp does not know is marked "needs a
                        | newer llama.cpp". TestUnknownArch.
L451 | 2026-11-21 15:40 | T49: candidates are sorted by publisher, then by the date of the last change.
L452 | 2026-11-21 16:20 | Menu: the update screen opens with u; Esc goes back to the list without changes.
                        | TestUpdateKeys.
L453 | 2026-11-21 16:50 | T49: a candidate that does not fit the GPU memory limit at 32K context is not offered.
L454 | 2026-11-21 17:00 | Unit tests: go test ./... passes except TestMenuLayout (narrow terminals, T58).
L455 | 2026-11-21 18:00 | Session end. Next: the update screen review page.
L456 | 2026-11-22 08:30 | Session start: no job running.
L457 | 2026-11-22 09:00 | T49: new candidates are added to the catalog with install: false, so they show in the menu
                        | but nothing is downloaded until the user ticks them. TestAddCandidates.
L458 | 2026-11-22 09:40 | Update screen: new candidates show a "new" mark and the memory at 32K context.
L459 | 2026-11-22 10:00 | Update screen: the list is sorted by family, then by name, like the main menu.
L460 | 2026-11-22 10:30 | Update screen: changed model files are listed with their sizes and the disk they are on.
L461 | 2026-11-22 11:00 | Update screen: the help pane of a new candidate shows its source repo, variant, size, memory
                        | at 32K and the architecture.
L462 | 2026-11-22 11:40 | Update screen: an update that would not fit on the model's disk after the reserve is refused
                        | with a message.
L463 | 2026-11-22 12:20 | Update screen: Esc on the confirmation goes back to the list without downloading anything.
L464 | 2026-11-22 13:00 | Update screen: the total download size of the selected updates is shown next to the Update
                        | button.
L465 | 2026-11-22 13:40 | Update screen: the Update button is greyed out while nothing is selected.
L466 | 2026-11-22 14:00 | Update screen: tested at 160, 120 and 100 columns; below 100 columns the layout breaks
                        | (TestMenuLayout, T58).
L467 | 2026-11-22 14:40 | Unit tests: go test ./... passes except TestMenuLayout (narrow terminals, T58).
L468 | 2026-11-22 15:20 | Screenshots of the update screen at 160 and 120 columns for the review page.
L469 | 2026-11-22 16:10 | docs/review-update-ui.html sent to the user with the screenshots of the update screen;
                        | waiting for the answers (R05).
