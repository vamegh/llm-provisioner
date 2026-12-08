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
      {r11rule}; v0.5 and v0.6 were tagged before it.)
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
D14 | Storage and GPU placement (agreed with the user on 2026-11-06, see {clientchat} and {storagedecision}): models are placed on the disk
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
S01 | v0.8.0 tagged on 2026-11-19 ({v08tag}): models menu with help pane, update check (first part), verify.
S02 | The catalog has 15 models (see the M table).
S03 | NEXT 1: delete the old model store /srv/kiln-old (467 GB) to free the system disk.
S04 | NEXT 2: finish the update check (T38): newer revisions of installed models, new models from trusted publishers.
S05 | NEXT 3: tag v0.9.0 on 2026-11-23.
S06 | Every package has unit tests (see the B table).
S07 | Box: anvil.lan, Debian 13, kernel 6.17.8 from trixie-backports, llama.cpp b8122, second disk mounted at /data.
S08 | Waiting for the user: answers on docs/review-update-ui.html (sent on 2026-11-22, {reviewsent}).
S09 | Last thing that happened (2026-11-22 16:10): docs/review-update-ui.html sent to the user ({reviewsent}).
S10 | Known failing test: TestMenuLayout (narrow terminals, since {failingcommit}). Fix planned in T58.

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
T11 | DONE 2026-10-28 | Release v0.5.0 (install, setup --apply, kiln-serve, key). Checked: full dry-run test passed ({v05dry}).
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
    |                 | on anvil ({setup05real}).
T20 | NOT STARTED     | `kilnctl verify`: kernel parameters, GPU memory, llama.cpp devices, kiln-serve, API key, models.
T21 | DONE 2026-11-09 | `kilnctl plan`: what setup would do, changes since the last applied run. Checked: TestPlanChanges.
T22 | DONE 2026-10-26 | `kilnctl key` prints the API key (root only). Checked: as sam it refuses, with sudo it prints.
T23 | DONE 2026-11-11 | Menu: the reserve per disk is editable (r key) and saved as reserve_gb. Checked: TestReserveEdit.
T24 | DONE 2026-11-05 | Release v0.6.0 (models menu, downloads, delete). Checked: full dry-run test ({v06dry}).
T25 | DONE 2026-11-12 | Release v0.7.0 (help pane, disk choice, plan, search). Checked: unit tests, full dry-run, real run
    |                 | on anvil ({v07dry}, {v07real}).
T26 | DONE 2026-11-19 | Release v0.8.0 (move between disks, verify, client, firewall option). Checked: unit tests ({v08unit}),
    |                 | full dry-run ({v08dry}), real run on anvil ({v08real}).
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
T43 | DROPPED         | vLLM container option (user: not needed, {vllm}).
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
T51 | DONE 2026-11-18 | Load test of the catalog models with a real prompt ({loadtest}).
T52 | NOT STARTED     | Real run on anvil with the v0.9.0 release candidate (install, setup --apply, models --apply, verify).
T53 | NOT STARTED     | Documentation of every config key in the template comments.
T54 | DROPPED         | CachyOS support (user: Debian only for v1, {storagedecision}).
    | 2026-11-06      |
T55 | NOT STARTED     | v1 milestone: model placement on the second GPU (the dock), with memory checks per GPU.
T56 | NOT STARTED     | `kilnctl models --update` without the menu (for cron).
T57 | DONE 2026-11-20 | Tracker clean-up: every row has one status (R14).
T58 | NOT STARTED     | Fix TestMenuLayout on terminals narrower than 100 columns.
T59 | NOT STARTED     | Delete /srv/kiln-old after T41 has passed.
T60 | NOT STARTED     | documentation.md: how to rebuild the box and the tool from scratch.

## Open questions

Q01 | Should the menu show measured speed or estimated speed when both exist? (Answered 2026-11-08 {q01}: measured,
    | with "~" for estimates.)
Q02 | Does llama-server need --jinja for every model? (Answered 2026-11-03 {q02}: yes, kiln-serve always adds it.)
Q03 | Does llama-server load split GGUF files directly, or must they be joined first? (Asked 2026-11-04, {q03}.)
Q04 | Which publishers count as trusted for the update check? (Answered 2026-11-21 {q04}: unsloth, bartowski,
    | ggml-org; the user can edit the list.)
Q05 | Keep the two newest llama.cpp builds or three? (Answered 2026-10-24 {q05}: two.)
Q06 | Should verify fail or only warn when the BIOS reserves more than 2 GB as GPU frame buffer? (Open, asked
    | 2026-11-20 {q06}.)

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

## Test results (last full run, 2026-11-19, {v08unit})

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

