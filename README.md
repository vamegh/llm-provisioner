# llm-provisioner

Turns an AMD Ryzen AI Max ("Strix Halo") machine into a local AI server for your home network. One program,
`llm-provision`, sets up the operating system for the GPU, installs [Lemonade](https://github.com/lemonade-sdk/lemonade)
with a llama.cpp build made for your GPUs and the engines you choose (Gufo, Loom, Strata and others), and downloads
and manages your models.

It serves chat, image and video models, each on the GPU you choose, benchmarks them on every backend and engine
that can run them and uses the fastest backend, ranks them with its own tests, and shows what they are doing in a
live status view. Image and video models run on [ComfyUI](https://github.com/comfyanonymous/ComfyUI) or Lemonade's
TheNoise and stable-diffusion.cpp engines. It can also run
[DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness), a coding agent in the browser.

A second program, `llm-client`, sets up [OpenCode](https://opencode.ai) (and Hermes Agent, if installed) on your
laptop or desktop to use the server, its helpers and the image models through MCP.

![The setup menu](docs/images/setup-menu.gif)

## What you get

- **An OpenAI-compatible API** on your LAN (Lemonade, port 13305, protected by an API key), serving the models you
  choose through one name each, whatever engine runs them.
- **Several engines for chat models**, each optional except llama.cpp:
  - **llama.cpp** (built here for your GPUs, ROCm and Vulkan): any GGUF model, on either GPU or split over both.
  - **Lemonade's engines**: Gufo, Loom, Strata, Halogen, DS4, ROCm FPX and two llama.cpp forks (nathanw, Halo Box).
    Gufo, ROCm FPX and the forks run the same GGUF files as an **engine row** next to the llama.cpp model (nothing
    downloaded twice); Loom, Strata, Halogen and DS4 run their own builds. They run on the iGPU.
  - **vLLM** (FP8 models) and the **NPU** (FastFlowLM).
- **Picked by measurement**: the benchmark runs each model on ROCm and Vulkan and on every engine it has a row for;
  the faster of ROCm and Vulkan becomes the model's backend automatically (unless you chose one). Engine rows show
  their own speed and scores next to the model, and you switch engines by making a row the default.
- **The GPU memory set up for large models**: the iGPU can use nearly all of the unified memory (120 GiB of 128).
- **An external GPU** (for example an RX 9070 XT over OcuLink) used next to the iGPU: a model runs on one GPU of
  your choice or is split over both.
- **A models menu** to choose, download, move, update and remove models, with the memory, speed and context each
  needs on this machine, the sampling settings of each model, and its test results.
- **Helpers for each chat model**: a model for session titles, an agent helper for subagent work and session summaries, image input
  for models without vision, voice (text to speech) and speech to text, chosen per model, all through the same API.
- **Image and video models**: ComfyUI with built-in workflows, and Lemonade's TheNoise and stable-diffusion.cpp
  engines, each model on the GPU you choose, available to OpenCode and DeepSeek Harness through MCP.
- **A ranking of your models** from tests with exact answers (reasoning and coding), a separate test of helper
  models, and a speed benchmark per model. The config file comes with results measured on a Ryzen AI Max+ 395, so a
  new install is ranked from the start.
- **A live status view** of the GPUs and what each loaded model is doing, and a **rollback** to earlier llama.cpp
  builds, Lemonade versions and configuration files.
- **Optional extras**: DeepSeek Harness (a coding agent in the browser), a LAN-only firewall, ssh hardening, earlyoom
  and zram.

## Requirements

- An AMD Ryzen AI Max (Strix Halo) machine, for example one with the Ryzen AI Max+ 395 and 128 GB of memory.
- **Debian 13 (trixie)** or **CachyOS / Arch**, installed without a desktop (a desktop works but costs memory).
- A user with `sudo` and an internet connection. A second disk and an external GPU are optional.
- In the BIOS, the GPU frame buffer (UMA) at its minimum: the tool gives the GPU its memory through the kernel.

## Install

Download the programs from the [latest release](../../releases/latest) (`SHA256SUMS` lists their checksums):
`llm-provision-linux-amd64` for the server and `llm-client-<os>-<arch>` for your laptop or desktop (Linux or macOS).
Or build them yourself (needs Go 1.24 or newer): `./build.sh` writes them to `dist/`.

On the server:

```
chmod +x llm-provision-linux-amd64
sudo ./llm-provision-linux-amd64 install   # copies itself to /usr/local/sbin/llm-provision, writes the config file
sudo llm-provision setup                   # sets up the system (a menu); ends by offering a reboot
sudo llm-provision verify                  # after the reboot: checks every part
sudo llm-provision models                  # chooses and installs the models (a menu)
```

With an external GPU, power the machine off instead of rebooting: dock on first, then the PC.

Then, on your laptop or desktop:

```
llm-client --url http://<server>:13305     # asks for the API key: sudo llm-provision key on the server
```

## Commands

| Command | What it does |
|---|---|
| `sudo llm-provision install` | Copies the program to `/usr/local/sbin` and writes `/etc/llm-provision/config.yaml` if there is none. |
| `sudo llm-provision setup` | The setup menu: everything except the models. Run it again to change anything or to update. |
| `sudo llm-provision verify` | Checks the kernel settings, GPUs, ROCm, llama.cpp, Lemonade, the models and every optional part. |
| `sudo llm-provision models` | The models menu. |
| `sudo llm-provision plan` | Shows what setup would do and what changed since the last run. Changes nothing. |
| `sudo llm-provision key` | Prints the Lemonade API key. |
| `sudo llm-provision status` | The live status view (see [Live status](#live-status)). |
| `sudo llm-provision rollback` | A menu to go back to an earlier llama.cpp build, Lemonade version or configuration file (see [Rollback](#rollback)). |
| `sudo llm-provision eval [--quick] [model ...]` | Ranks the installed chat models (see [Ranking](#ranking-your-models)). |
| `sudo llm-provision eval --helper [model ...]` | Tests the helper models on helper jobs (see [The helper bench](#the-helper-bench)). |
| `sudo llm-provision perplexity [--test=hellaswag\|winogrande\|both] [model ...]` | Runs llama.cpp's llama-perplexity on the models (information only). |
| `sudo llm-provision bench [model ...]` | Measures each model's speed through Lemonade's API; for image and video models, seconds per image or clip on each GPU (see [Benchmark](#benchmark)). |
| `sudo llm-provision comfyui gpu igpu\|egpu\|auto` | Sets the GPU ComfyUI starts on (`comfyui_gpu`) and restarts it there. |
| `sudo llm-provision comfyui use igpu\|egpu` | Moves ComfyUI to a GPU for now, until a model asks for the other GPU or the next boot. |
| `sudo llm-provision eval-rescore` | Scores the saved eval answers again (after the answer key changed). |
| `llm-provision version` | Prints the version. |

Every command except `install`, `version` and `help` asks you to run `install` first. `eval`, `perplexity` and
`bench` accept `--dry-run`: they show what they would load and run.

## The setup menu

`sudo llm-provision setup` shows the sections on the left with their state (✓ set up, `*` changed, `↻` needs a
reboot, `!` needs a decision), the fields of the chosen section in the middle, and help for the focused field on the
right, with this machine's numbers.

| Section | What is set there |
|---|---|
| Packages | a newer kernel, Mesa and GPU firmware (Debian: trixie-backports, pinned to those packages); the tools |
| GPU memory, kernel | GPU memory in GiB, the IOMMU mode, edits to the boot loader |
| ROCm | install or not, the version series |
| Lemonade, llama.cpp | listen on the LAN or this machine only, port, API key; llama.cpp built here (version, GPU targets, build jobs); how many old versions rollback keeps |
| Optional | vLLM, Lemonade's engines, ComfyUI and its GPU, TheNoise, stable-diffusion.cpp, DeepSeek Harness, NPU, earlyoom, zram |
| Storage | a second disk: use it or not, keep its filesystem or format it (ext4 / btrfs), mount point; space kept free per disk |
| External GPU | the GPU found, use it or not, which GPU is first |
| Hardening | a LAN-only firewall; ssh hardening (key only, a new port, allowed users) |
| Review and apply | everything Apply will do, in order |

Keys: ↑↓ move between sections or fields, → enters a section and ← goes back, space / Enter changes a field, Tab
reaches the buttons, 1-9 jump to a section, `a` applies, `u` updates, `q` quits.

**Apply** shows the review, asks to proceed, saves the settings in the config file and sets up what the settings
changed and what is missing: packages, kernel and GPU memory, ROCm, Lemonade, llama.cpp, the optional parts, the
second disk, the external GPU and the hardening. Parts that are installed keep their version. **Update** brings
everything to the newest versions: the system packages and kernel, ROCm, Lemonade, llama.cpp (built again when
there is a newer release), Lemonade's engines (at the version the new Lemonade pins), the tools and the optional
parts. The previous llama.cpp build and Lemonade version are kept for `llm-provision rollback`.

## The models menu

![The models menu](docs/images/models-menu.gif)

`sudo llm-provision models` shows the free space per disk and the GPU memory at the top, the models on the left
(grouped by type, family and how they run: llama.cpp (GGUF), vLLM, NPU, Lemonade engines, ComfyUI, TheNoise,
stable-diffusion.cpp or Lemonade's own backends; every group folds), and help for the focused field on the right.

Model ids start with their publisher, the Hugging Face account the model comes from (for example
`unsloth-qwen38-27b`; `lemonade-` for models from Lemonade's own registry, `comfy-org-` for ComfyUI's). Every
model is registered in Lemonade as `user.<id>`; Lemonade's model list and OpenCode show it as the id, and both
names work in requests. The routers keep the `user.` prefix: `user.Default`, `user.Helper`, `user.Agent` and
`user.<id>-Vision`. The models Lemonade downloads from its own registry (Kokoro, Whisper, the NPU model) keep their
registry names.

| Key | Action |
|---|---|
| ↑ ↓, PgUp PgDn | move between models and headings |
| ← →, Tab | move between the fields of a row and the buttons; on a heading, fold or open it |
| space / x / Enter | on INST: `[ ]` → `[x]` install → `[D]` install and make it the default model → `[ ]` remove (Enter changes the focused field) |
| d | move the model to the other disk |
| c | context size: recommended, tested, the largest on one GPU or on both GPUs, the model's maximum, or a number |
| e | the eval screen (ranking, quick eval, helper bench), for several models |
| p | the perplexity screen, for several models |
| b | the benchmark screen, for several models |
| i | move ComfyUI to the other GPU now (restarts it; saved as `comfyui_gpu`) |
| r | the space kept free on each disk |
| a | apply: shows every download, move, deletion and settings change (context, backend, GPU, sampling, helpers), then does them; installed models are not checked for newer files (that is `u`), only missing files are downloaded |
| u | the Update menu: update installed models, browse Hugging Face for new ones, the publisher safe list (below) |
| / | search |
| f | filter: installed or not, where it fits, size, type, family, builds with fewer refusals |
| s | sort: catalog order, rank, size, memory, speed, name |
| z | fold or open every family |
| q | quit (asks when changes are not applied) |
| h | every key of the screen you are on |
| ? | move into the help panel to scroll a long help text (↑↓, `<` `>` page, Esc back) |

The footer shows the keys of the screen you are on. The default model (`[D]`) is loaded after every Lemonade
start (not pinned). OpenCode and DeepSeek Harness start with `user.Default`, a Lemonade router that sends every
request to the default model (image requests to its vision helper when it has no vision), whether it is loaded or
not; apply points it at a new default. The menu refuses a default that does not fit at its context.

Columns: INST, MODEL, BACKEND (ROCm or Vulkan for llama.cpp, `·eGPU` when it is set to the external GPU, the engine
of an engine row, the Lemonade backend of a model Lemonade downloads), HELPER, DISK, SIZE, RAM (memory at the chosen
context with every slot: green fits the iGPU, yellow needs both GPUs, red does not fit), CONTEXT, SLOTS, SAMP,
BENCH, EVAL and PPL. The help panel of each field shows the details. Enter on these fields opens a small menu:

| Field | Shows | Enter |
|---|---|---|
| HELPER | `✓` = a helper model runs next to it, `-` = the model does its helper jobs itself | choose its main helper, agent helper, vision, voice and speech-to-text helpers (below) |
| SLOTS | how many requests the model answers at once (llama.cpp models and engine rows on Gufo or the llama.cpp forks; `-` = none) | choose 1 to 8. Each slot has the full context and its own KV cache, so the context's memory counts once per slot (4 slots of 128k = the KV cache of 512k). Written as Lemonade's `parallel_requests` (`options.slots` in the config file) |
| SAMP | `def` = the maker's sampling, `own` = you changed a value | change temperature, top-p, top-k, min-p, repeat or presence penalty (empty = the maker's value), or reset all; the help shows the maker's value, yours, the one in use and where the recommendation comes from |
| BENCH | writing speed in tokens/s on the backend in use, `R` ROCm or `V` Vulkan, `E` the engine of an engine row or a model Lemonade downloads (grey: not measured here) | run the benchmark; choose the backend (default: the fastest measured); choose the GPU (see [GPU choice](#gpu-choice)); tick engines (adds or removes engine rows) |
| EVAL | the rank; `q` = ranked by a quick eval; a helper model shows its helper score, for example `78h` | run the full eval, the quick eval or the helper bench |
| PPL | the average llama-perplexity score; `failed` when the tests failed (the help shows why) | run HellaSwag, WinoGrande or both |

In the test screens (`e`, `p`, `b`) `a` ticks every model the list shows (search or filter first to narrow it), `n`
none, `t` switches between the full eval, the quick eval and the helper bench, or between the perplexity tests.
One test runs at a time.

Builds with fewer safety refusals are marked: `⚠` **abliterated** (the refusal direction was removed from the
weights without training; `abliterated`, `heretic` or `abl-` in the name), `◇` **uncensored** (`uncensored`,
`decensored` or `unfiltered` in the name: the name does not say whether it was abliterated or fine-tuned, which also
changes how it writes; the model card says which).

The tool downloads each model itself from Hugging Face (resumable; set `HF_TOKEN` for gated models) into
`<disk>/models` and registers it with Lemonade. On automatic GPU choice it picks the smallest set of GPUs that holds
the chosen context: a model too big for the iGPU at that context runs on both GPUs (Vulkan, layer split). Nothing
else fits next to such a model, so a separate helper swaps with it on every helper job; the help panel then advises
the model itself as its main helper. The memory per context (`kv_gib_per_100k`) comes from our tests or from the
GGUF header.

### Engine rows

With Lemonade's chat engines installed (setup, Optional), a GGUF model can also run on an engine with the same
files: tick the engine under BENCH and an **engine row** `<engine>@<id>` appears right under the model (for example
`gufo@unsloth-qwen4-35b`); apply registers it in Lemonade as `user.<engine>@<id>` with the engine's recipe and the
model's files, so nothing is downloaded again. An engine row is a model of its own: its own context, slots, helpers,
sampling, bench and eval results, and it can be the default (`[D]` in INST), so switching engines is making another
row the default. `user.Default`, `llm-helper`, `llm-client` and dsh treat it like any model.

Only the installed engines that can run the model are offered: the llama.cpp forks (nathanw, Halo Box) and ROCm
FPX run any GGUF, Gufo the models it has kernels for (Qwen3.8 27B and Flash-Next, Qwen4 35B-A3B, DeepSeek V4 Flash
and a few others), DS4 only antirez's own GGUFs. Engines run on the iGPU only, so the model must fit the iGPU alone,
and the row gets at most the largest context that fits there (with every slot's KV cache). Unticking the engine (or
the row's INST) removes the row; unticking the model removes its rows too (apply deletes their Lemonade entries
after asking; the files stay with the model). In the config file a row keeps only its own fields:

```yaml
  - id: gufo@unsloth-qwen4-35b
    engine: gufo
    base: unsloth-qwen4-35b
    install: true
    options:
      slots: 2
```

The models only an engine runs (Halogen's `.hgn` builds, DS4's GGUFs, the ROCmFP4 builds, Loom's packages,
Strata's Qwen builds) are separate `lemonade-*` entries, grouped as "Lemonade engines (iGPU)"; the Update menu's
"Lemonade engine models" adds more of them from Lemonade's registry. Loom and Strata get
no engine rows: Lemonade registers a Loom model only as a whole package, and refuses a split GGUF for Strata.

### The Update menu

![The Update menu](docs/images/update-menu.gif)

`u` opens it. Its first screen has:

- **Update installed models:** the installed models with newer files: files changed on Hugging Face, or, for the
  models Lemonade downloaded, a newer version in its registry (Lemonade does not check the NPU model: it is listed
  so it can be pulled again). They come ticked, except the NPU model; Enter downloads the newer files of the ticked
  models and registers them again.
- **New models by kind:** llama.cpp (GGUF), vLLM, speech to text (whisper.cpp files), voice (Kokoro) from Hugging
  Face, and Lemonade engine models (below). Each lists
  the most downloaded models that fit this machine, 100 per page (`<` `>` change the page), up to 1,000. The repos
  of the model's maker (★: the account that published the original model, or Hugging Face and ggml-org) come
  first. ← → move between the fields of a row: Enter on DOWNLOADS, SIZE or UPDATED sorts one way, the other way,
  then back to the default order; Enter on PUBLISHER shows only that publisher's models (Enter again goes
  back); `/` searches. `p` shows the top 100 publishers of the kind.
- **Enter on the checkbox or on MODEL** reads its files and model card: every build that fits this machine with its
  size, and the start of its card. Builds in subfolders are named by their path, for example
  `unsloth/UD-Q4_K_XL`. Enter on a build ticks it (`[x]`; several builds of one model can be ticked, for example
  Q4_K_M and Q8_0); the ticked builds are added to the models menu (not installed) when you leave the Update menu.
- **Split builds with a shared n-gram table** (for example the ISTA-DASLab Qwen4-35B-A3B builds, whose second file
  is one n-gram table in `ngram/` for every build) are offered once per table, at the full size, as
  "IQ3_XXS + n-gram BF16". The table is downloaded once into a folder the repo's builds share and linked in as the
  model's second file. Draft models (DFlash, EAGLE, MTP) are not listed as builds.
- **`[+]`** marks a model that already has a build in the models menu. It stays in the list, so you can add another
  build of it; its builds show `[+] ... in the models menu as <id>` and cannot be added twice. Enter on a `[+]`
  build marks it `[-]`: it is removed from the models menu (and the config file) when you leave the Update menu
  (Enter again keeps it). Only entries that are not installed can be removed (uninstall first: INST `[ ]`, then
  apply), and the models that come with the tool's catalog stay.
- **Lemonade engine models:** the chat models of Lemonade's own registry for the engines installed in setup (Loom
  packages, Halogen's `.hgn` builds, the GGUFs DS4 and Gufo pin, Strata's builds) that fit the iGPU, grouped by
  engine (PUBLISHER is the engine; Enter on it shows one engine's models). Enter shows a model's card; a ticked model
  becomes a `lemonade-*` entry in the models menu, and Lemonade downloads it on apply. The safe list does not apply.
- **The safe list:** on, new models come only from its ticked publishers; off, from every publisher. Its screen
  lists every publisher on it, ticked or not (space ticks or unticks); the empty line at the bottom adds one by
  its Hugging Face name. Saved in the config file (`publisher_safe_list`, `trusted_publishers`,
  `other_publishers`).

vLLM, speech-to-text and voice models are downloaded and run by Lemonade itself; vLLM models need vLLM turned on
in setup.

### Helpers, images, voice and speech to text

- **Helpers, per chat model (HELPER field):** Enter lists its roles: the main helper (session titles), the
  agent helper (subagent and explore work), vision (image requests when the model has no vision), voice and speech
  to text. A role the model has built in is shown as built in. Enter on a role lists only models that run next to it
  without either being unloaded, best place first: the external GPU, the NPU, then the iGPU's memory.
  - The default main helper is the model itself: no extra memory and nothing to swap, but the helper jobs wait
    behind your own requests and are slow on a big model. The recommended helper is Qwen3.5-4B (tested as one:
    small, fast, vision, thinking off); it is listed right after "this model itself" when it fits.
  - The default agent helper is the main helper (no extra memory). Choose a stronger model to do the subagent work
    and session summaries while the main helper keeps the titles.
  - Clients call the helpers by fixed names: `user.Helper` (main helper) and `user.Agent` (agent helper).
    `llm-helper` checks the loaded model every 2 seconds, points both at that model's helpers and keeps its helpers
    loaded (pinned); with no model loaded it uses the default model's helpers. When the helper has no vision, image
    requests to `user.Helper` or `user.Agent` go to the vision helper.
- **Images for models without vision:** for each such model the tool registers a Lemonade router,
  `user.<id>-Vision`, that sends requests with images to its vision helper (`user.Default` does the same for the
  default model).
- **Voice and speech to text:** `kokoro-v1` and `Whisper-Large-v3-Turbo` by default (the HELPER menu picks others),
  run by Lemonade itself in their own slots; `llm-helper` loads the ones of the loaded chat model. Lemonade's MCP
  server (`/mcp`) makes them, and Lemonade's own image models, available to OpenCode and DeepSeek Harness.
- **vLLM and NPU models:** with vLLM or the NPU turned on in setup, their models (for example Qwen3.6 FP8 on vLLM,
  Gemma 4 E4B on the NPU) are chosen in the same menu and answer through the same API.

### Image and video models

The Image and Video groups of the models menu list the models by what runs them. Turn on ComfyUI, TheNoise or
stable-diffusion.cpp in setup (Optional) first.

| Runs on | Models in the catalog | Where the files go |
|---|---|---|
| ComfyUI | Z-Image Turbo (bf16, int8), FLUX.2 [klein] 4B, each also with an abliterated ("heretic") text encoder; Wan 2.2 TI2V 5B (video) | the tool downloads them into ComfyUI's model folders (a file two models share is downloaded once) and installs a tested workflow for each |
| Lemonade TheNoise | Z-Image Turbo, FLUX.2 [klein] 4B, Qwen-Image 2.1 Turbo, Krea 2 Turbo, Wan 2.2 TI2V 5B Turbo (video), LTX 2.5 22B (video with sound) | Lemonade downloads and runs them |
| Lemonade stable-diffusion.cpp | Z-Image Turbo, FLUX.2 [klein] 4B, Qwen-Image 2512 (GGUF) | Lemonade downloads and runs them |

The ComfyUI models are served to clients by the tool's image MCP server (see [Using the server](#using-the-server));
Lemonade's image models by Lemonade's API (`/api/v1/images/generations`) and its MCP server.

When ComfyUI and the helpers share the external GPU and do not both fit, `llm-helper` unloads the helpers while
ComfyUI works (`user.Helper` and `user.Agent` then point at the main model) and loads them again after ComfyUI has
been idle for a minute.

### GPU choice

With an external GPU, BENCH sets the GPU of each model. A model or engine that can use one GPU only shows that GPU
and why.

| What runs the model | GPU choice |
|---|---|
| llama.cpp | per model: automatic (the iGPU; both GPUs when it does not fit; the external GPU for a helper placed there), the iGPU or the external GPU. Apply and the bench use it. |
| ComfyUI | per model. ComfyUI holds one GPU per process, so when a model set to the other GPU is asked for, ComfyUI restarts there (a few seconds, after the running jobs). Automatic = where ComfyUI runs; `comfyui_gpu` (or `i`) sets where it starts. |
| stable-diffusion.cpp | per model. |
| TheNoise | one GPU for all TheNoise models: Lemonade runs one TheNoise build, so setting one model sets them all. Automatic is the external GPU, or the iGPU while a TheNoise model that fits only there is installed (Krea 2, LTX 2.5). For the iGPU the tool downloads TheNoise's gfx1151 build on apply. |
| Gufo, Loom, Strata, the container engines | the iGPU only. Loom: setup puts it there with `HAL_AMD_GPU_ASSIGNMENT` in `/etc/default/lemond` while an external GPU is connected (Lemonade has no device choice for Loom yet). |
| NPU models | the NPU. |

Image and video models bigger than the external GPU's memory are offered on the iGPU only, unless the bench has made
images with them on the external GPU.

### Ranking your models

`e` in the models menu (or `sudo llm-provision eval`) tests each installed chat model and ranks them. The tests have
exact answers, so the score needs no judgement:

| Test | What the model gets | Points |
|---|---|---|
| Ledger | a 50 KB warehouse ledger with 20 planted errors (wrong sums, dates out of order, unknown orders and parts) | 25: found minus wrong |
| Plan | a 100 KB project plan and log with 34 planted issues (contradictions, stale statuses, broken rules, weak checks) | 25: found minus half the wrong lines |
| Coding | 10 Go tasks, each with hidden unit tests (145 cases); a second attempt sees the failing tests | 50: cases passed |

Models also found real faults of the plan that were not planted. These are **bonus** issues (in
`internal/eval/plan/key.md`): a line that finds one is never counted as wrong, and the EVAL help lists the bonus
issues each model found, but they give no points. After a run, the wrong lines are worth a look: a new real fault
becomes a bonus issue and `sudo llm-provision eval-rescore` scores the saved answers again.

The eval screen shows how long each model will take (minutes to hours, depending on the model) and runs the tests
in the background, so you can leave the menu. Each result is saved in the config file, and the EVAL column follows
it. The thinking of reasoning models is capped (80,000 tokens) so a model that loops still finishes. Run the eval
again after you change a model's context, sampling or backend, or to measure your own machine.

The **quick eval** (`eval --quick`, `t` on the eval screen, or Enter on EVAL) runs the ledger and the first 3 Go
tasks with a 16,384-token thinking budget and stops after 2 hours (tests not run count 0). Its score is 50 ledger +
50 coding; the rank shows `q`. It is a rougher measure, meant for sorting many models before a full eval.

### The helper bench

`sudo llm-provision eval --helper` (or the helper bench on the eval screen or under EVAL) tests the installed helper
models (the recommended helper and every model chosen as a main helper), or the models you name, on the jobs a
helper does. Each runs where it runs as a helper (the external GPU when there is one), with its catalog settings:

| Job | Points |
|---|---|
| Explore: three questions on a copy of this tool's source, with list_dir, grep and read_file (3 runs each) | 30 |
| Tools: two tool loops on a small repo (3 runs each) | 20 |
| Vision: a screenshot and a table (models with vision; without vision the rest is scaled to 100) | 20 |
| Code: a question about real code (10) and an off-by-one bug (5) | 15 |
| JSON: fields from a log | 10 |
| Title (a 6-word title) and summary format (5 bullets) | 5 |

The score (0-100) is saved as `helper_eval:` and shows in EVAL as, for example, `78h`; it does not count for the
rank. Thinking gives no points: a helper should answer at once.

### Benchmark

`b` (or `sudo llm-provision bench`) measures through Lemonade's API. For each model it loads every variant in turn
(ROCm and Vulkan on the model's GPU; engine rows, vLLM, NPU and engine models as they are, on their engine;
Lemonade's other models are unloaded first), sends one warm-up request, then streamed chat requests with thinking
off and temperature 0: a 4096-token prompt with 128 written tokens (prompt and writing speed), the same prompt again
(time to the first token with the prompt cached) and a 32,768-token prompt (prompt speed at long context).
llama.cpp's own timings are used when the answer has them. The faster of ROCm and Vulkan, the one that needs less
time for 4096 prompt + 512 written tokens, becomes the model's backend unless you chose one under BENCH; Lemonade
gets the new setting straight away. Results from older versions (measured with llama-bench) keep their meaning
and stay comparable.

For an **image or video model** (`sudo llm-provision bench <id>`, or `b`) the bench makes a first image or clip
(load and compile), then 3 more with fixed prompts and seeds, on each GPU (a TheNoise model that fits only the iGPU:
there), and saves the seconds per image or clip. The images and clips stay in `/var/lib/llm-provision/bench/media/<id>/` so you can judge their
quality; the bench measures speed only. A bench without model ids measures the chat models only.

`p` (or `sudo llm-provision perplexity`) runs llama.cpp's llama-perplexity tool: HellaSwag (common-sense sentence
endings) and WinoGrande (pronoun resolution), 400 tasks each, or one of them (`--test=`). These scores are shown
for information and do not count for the rank: they are useful to compare quantizations of the same model, much
less so between model families. When a test fails, its reason is saved with the result and shown in the PPL help.
Models with the `qwen4exp` architecture are skipped (see [KNOWN_ISSUES.md](KNOWN_ISSUES.md)).

## Live status

![The live status view](docs/images/status.gif)

`sudo llm-provision status` is a live view like `top`, refreshed every 2 seconds: Lemonade's state; each loaded
model with its engine, device, GPU memory, routers and whether it is pinned; its slots (busy or idle, context fill,
prompt cache), tokens/s and speculative-decoding acceptance; each GPU's load, memory, clock, power and temperature;
warnings; and the lemond log. Keys: ↑↓ scroll, space / `b` page, `g` / `G` top and bottom, `m` shows one model's
panels (again: the next model), Esc all models, `p` pauses, `r` resets the graphs, `q` quits.

## Using the server

- **OpenCode:** `llm-client --url http://<server>:13305` installs OpenCode if needed and writes its configuration
  (`~/.config/opencode/`, the old files are backed up): the server's models (`user.Default` is OpenCode's default;
  `--default MODEL` chooses another), the helper agents (the `helper`, `explore` and `general` subagents and the
  session summaries call `user.Agent`, the session titles `user.Helper`; context compaction stays on the chat model;
  a server without `user.Agent` gets `user.Helper` for all), Lemonade's
  MCP server and, when it answers, the image MCP server. Run it again after you change the models. Other flags:
  `--api-key`, `--image-mcp-port` (default 13307; 0 = do not add it), `--no-install`, `--dry-run`.
- **Hermes Agent:** when [Hermes Agent](https://github.com/NousResearch/hermes-agent) is installed (`~/.hermes` or the
  `hermes` command), `llm-client` also sets it up for the server as a custom OpenAI-compatible endpoint: in
  `~/.hermes/config.yaml` the `model` section (`provider: custom`, the server's `/api/v1`, `user.Default`) and, with a
  helper, the title and compression tasks on `user.Helper`; the API key goes to `~/.hermes/.env` (mode 600). Your
  other Hermes settings and comments stay; the old files are backed up. Install Hermes later: run `llm-client` again.
- **Neovim:** [opencode.nvim](https://github.com/nickjvandyke/opencode.nvim) connects Neovim to OpenCode running in
  the same project, so it uses the configuration above. `llm-client` does not change your Neovim configuration; when
  `nvim` is installed it prints the lazy.nvim snippet to add.
- **Any OpenAI-compatible client:** `http://<server>:13305/api/v1` with the key from `sudo llm-provision key`.
- **DeepSeek Harness** (optional): a coding agent with a web UI at `http://<server>:3080`, using the server's models
  and MCP tools (Lemonade's, and the image MCP server when ComfyUI is on). Every models run sets its default model to
  `user.Default` (a model picked in dsh lasts until then). Sign in once with the link in
  `journalctl -u llm-dsh | grep 'dsh web'`. To use the agent helper as dsh's subagent, allow the route `user.Agent`
  in the dsh web UI (Plugins, Subagent).
- **Image MCP server** (with ComfyUI): `http://<server>:13307/mcp` (`image_mcp_port`; on the LAN when Lemonade
  listens there, else on 127.0.0.1) has the tools `list_models`, `generate_image` and `generate_video` for the
  installed ComfyUI models. It takes the Lemonade API key as `Authorization: Bearer <key>`. The images and clips are
  at `http://<server>:13307/files/<name>`, with the same header or `?key=<key>`.
- **ComfyUI** (optional): its own web UI on `127.0.0.1:8188` of the server; from another machine use an ssh tunnel
  (`ssh -L 8188:127.0.0.1:8188 <server>`).

## Optional parts

All are off until you tick them in setup (Optional or Hardening):

| Part | What it installs |
|---|---|
| vLLM | Lemonade's vLLM backend (`vllm:rocm`, about 10 GB): serves Hugging Face models in their own format (FP16, FP8, AWQ). Experimental in Lemonade. |
| NPU | Lemonade's FastFlowLM backend (`flm:npu`) for small, low-power models on the NPU. Sets the IOMMU to `pt` (needs a reboot, then setup again). |
| Chat engines | Lemonade's engines, one tick each (`engines:` in the config file). Container engines, each running a loaded model in its own rootless podman container on the iGPU: `gufo` (Gufo), `halogen` (Halogen), `ds4` (DS4), `rocmfpx` (ROCm FPX), `nathanw` and `halobox` (llama.cpp forks). Experimental native engines: `loom` (AMD's Loom, its own packages) and `strata` (Strata, Lemonade's Qwen3.6-35B-A3B and Qwen3.8-Flash-Next builds only). |
| Image engines | `thenoise` (TheNoise: images, image editing and video) and `sd-cpp` (stable-diffusion.cpp: images), also in `engines:`. |
| ComfyUI | ComfyUI with PyTorch for ROCm and the GGUF node, as a service (`comfyui_gpu`: auto = the external GPU when there is one), and the image MCP server. |
| DeepSeek Harness | Node.js 24 and DeepSeek Harness in `/opt`, as a service under your user; data in `~/dsh`. |
| Firewall | nftables rules: only your LAN reaches ssh, the API, the image MCP server and DeepSeek Harness. |
| ssh hardening | key-only login, no root login, a new port, a list of allowed users; applied in two steps so you cannot lock yourself out. |
| earlyoom, zram | kill the biggest process before memory runs out; a compressed swap in memory. |

Apply installs the ticked engines, Update installs them again at the version the new Lemonade pins, and an unticked
one is removed after asking. Always installed: monitoring tools (amdgpu_top, radeontop, btop, lm-sensors,
smartmontools), the llama.cpp tools on the PATH (`llama-bench`, `llama-cli`, ...), and podman set up for your user.

## Rollback

`sudo llm-provision rollback` lists what the tool kept, newest first, and goes back to the entry you pick (it asks
first; not while an eval, perplexity or bench runs):

- **llama.cpp builds** in `/opt/llama.cpp-<build>`: `/opt/llama.cpp` points at the build again and Lemonade restarts.
- **Lemonade versions**: before setup installs a newer Lemonade it keeps the installed one (its package, downloaded
  again from its GitHub release if needed, and Lemonade's `config.json`, `user_models.json` and
  `recipe_options.json`) in `/var/lib/llm-provision/rollback/lemonade/<version>/`. Going back installs that package
  again and puts its files back. The container engines go back with it: each Lemonade release pins their versions.
- **Configuration files**: the copies made each time the tool writes `config.yaml`, Lemonade's files above or
  `/etc/default/lemond`.

What you replace is kept first, so a rollback can be undone the same way. `rollback_history` (default 5) is how many
of each are kept, the one in use included; the oldest are deleted. The kernel, apt packages and ROCm have no rollback:
apt cannot undo them cleanly.

## Configuration

Everything is in one file, `/etc/llm-provision/config.yaml`, with a comment for every setting and the whole model
catalog. The menus write it for you: only the changed values are replaced, your comments stay, and the previous file
is kept as `config.yaml.bak-llmprov-<time>`. Older config files are converted automatically at the first start of a
new version (a backup is kept). You can also edit the file and apply it without the menus:

```
sudo llm-provision setup --apply [--dry-run]     # set up what the config file changed (no upgrades)
sudo llm-provision setup --update [--dry-run]    # update everything to the newest versions
sudo llm-provision models --apply [--dry-run]    # install, move and remove models as the config file says (no updates)
sudo llm-provision models --update [--dry-run]   # download newer files of installed models
```

`--dry-run` shows what would be done and changes nothing; `--config FILE` uses another config file.

## Files and services

| Path | What it is |
|---|---|
| `/usr/local/sbin/llm-provision` | the program |
| `/etc/llm-provision/config.yaml` | the settings and the model catalog |
| `/var/lib/llm-provision/` | the tool's state (`state.json`), models on the system disk (`models/`), eval results (`eval/`, helper bench `eval/helper/`), bench images (`bench/media/`), TheNoise's iGPU build (`thenoise/`) |
| `<second disk>/models/` | models on the second disk (default mount point `/opt/llm`) |
| `/var/cache/models/comfyui/`, `<second disk>/models/comfyui/` | the ComfyUI model files |
| `/opt/comfyui`, `/var/lib/comfyui/` | ComfyUI's code, and its data (outputs in `output/`, the models' workflows in `api-workflows/`) |
| `/opt/llama.cpp-<build>`, `/opt/llama.cpp` | the llama.cpp builds and the link to the active one |
| `/var/lib/llm-provision/rollback/` | the Lemonade versions kept for `llm-provision rollback` |
| `/etc/default/lemond` | the Lemonade API key (and Loom's GPU with an external GPU) |
| `/etc/modprobe.d/90-llm-provisioner.conf` | the GPU memory settings |
| `/var/log/llm-provisioner.log` | a log of every change the tool made |

Services: `lemond` (Lemonade), `llm-gpu-order` (orders the GPUs at boot for Vulkan and ROCm as `gpu_first` says,
by default the iGPU first; it waits up to 10 s for every GPU to appear), `llm-helper` (loads the default model,
points `user.Helper` and `user.Agent` at the loaded model's helpers and pins them), and when turned on `llm-dsh`,
`comfyui`, `llm-image-mcp` (with ComfyUI), `llm-provisioner-firewall`, `earlyoom`.

## Building

```
./build.sh          # dist/llm-provision-linux-{amd64,arm64}, dist/llm-client-{linux,darwin}-{amd64,arm64}
go test ./...
```

Releases are made by GitHub Actions. `tag.yml` holds the version of the next release: raise it in every pull
request. Each push to a branch runs the checks (go vet, the tests, and a check that no tag with that version
exists yet). A merge into `main` tags the version, builds every binary with it and publishes them with their
checksums as a GitHub release.

The GIFs in `docs/images` are recorded with [vhs](https://github.com/charmbracelet/vhs).

## How it was written

This tool was written with [AWS Kiro](https://kiro.dev) and Claude Opus 5.5: the code, the tests, the eval suite and
this README were generated by the AI, directed and reviewed by a human.
