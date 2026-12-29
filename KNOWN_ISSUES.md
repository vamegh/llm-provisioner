# Known issues

## llama-perplexity cannot test Qwen4 and Qwen3.8-Flash-Next models

llama.cpp's llama-perplexity (HellaSwag and WinoGrande) aborts on every model with the `qwen4exp` architecture
(Qwen4-35B-A3B, Qwen3.8-Flash-Next) with
`GGML_ASSERT(... "PLE n-gram embeddings do not support tokens shared by multiple sequences")`. The tests send the
shared start of a question once for all its answers, and this architecture cannot look up its n-gram embeddings for
a token shared by several sequences. It is a llama.cpp limitation on every GPU, reported in
[ggml-org/llama.cpp#27780](https://github.com/ggml-org/llama.cpp/issues/27780) (closed without a fix).

`llm-provision perplexity` skips these models (it reads the architecture from the GGUF header) and saves the
reason: PPL shows `failed` and its help says why. The eval and the benchmark are not affected.

## Hy4-Flash Maya-L does not load on current llama.cpp

`peasantsmith-hy4-maya-l` (Hy4-Flash Maya-L IQ4_XS) does not load on llama.cpp b12818 or newer: a tensor of the
file has no weight scale, which newer builds require. Upstream:
[ggml-org/llama.cpp#33297](https://github.com/ggml-org/llama.cpp/issues/33297) (open). Its eval result is therefore
incomplete and it has no rank.

## Unknown KV memory for some architectures

The memory per context (`kv_gib_per_100k`) of a model added by the Update menu comes from its GGUF header. The
estimate does not cover caches with an indexer or compressed layers (DeepSeek-V4 `deepseek4`, GLM-5.3 `glm5-next`)
or a sliding window without its layer pattern. Such a model keeps a fixed memory figure; the menu warns when its
context is set above the recommended one, because the memory there is unknown.

## Loom runs on the iGPU only

Lemonade 2026.52 starts Loom on the first GPU for every Loom model, and has no device option for it. With an
external GPU that is the external GPU, where the Qwen4 Loom packages have no RDNA4 kernels and the LFM2.5 package
needs more than 16 GB. While Loom is ticked and an external GPU is connected, setup therefore writes
`HAL_AMD_GPU_ASSIGNMENT` (the iGPU) into `/etc/default/lemond`, so every Loom model runs on the iGPU. This stays
until Lemonade releases its own device choice for Loom
([lemonade-sdk/lemonade#4548](https://github.com/lemonade-sdk/lemonade/issues/4548)). A Loom model's context is set
by its package: Loom takes no context size.

## Gufo and the container engines run on the iGPU only

Gufo has kernels for the iGPU (gfx1151) only, and Lemonade runs its container engines (Halogen, DS4, ROCm FPX, the
llama.cpp forks) on the iGPU only. An engine row therefore needs the model to fit the iGPU alone, and the GPU choice
under BENCH shows the iGPU only. With the external GPU connected:

- `nathanw` and `rocmfpx` cannot load Qwen4 models: the images Lemonade 2026.52 pins are older than Qwen4 support
  (`unknown pre-tokenizer type: 'qwen4'`). Older model families load.
- `halobox` finds no GPU in its container ("no ROCm-capable device").

## Strata with the external GPU connected

Lemonade picks the discrete GPU for Strata: it installs Strata's RX 9070 build and sizes Strata's models for that
card's 16 GB, so it lists no Strata model while the external GPU is connected (Qwen3.6-35B-A3B needs 32 GB,
Qwen3.8-Flash-Next 48 GB). Without the external GPU Strata gets its Strix Halo build and the iGPU's memory.

Strata cannot use the catalog's Flash-Next files: Lemonade refuses a split GGUF registered for Strata, so its
models are downloaded again into Lemonade's cache. The first load prepares a pack there and, for Flash-Next,
downloads a 5.2 GB draft model.

## TheNoise runs one build for all its models

Lemonade installs one TheNoise build (with the external GPU connected, the build for that GPU, which has no iGPU
kernels), and TheNoise has no build with kernels for both GPUs. All TheNoise models therefore share one GPU: setting
one model's GPU sets them all, and the tool downloads TheNoise's gfx1151 build for the iGPU. On automatic they run on
the iGPU while a TheNoise model that fits only there (Krea 2, LTX 2.5) is installed. If you set the TheNoise models
to the external GPU, the ones that need more than its memory cannot run. The Wan 2.2 TheNoise model runs out of
memory on a 16 GB external GPU; the ComfyUI Wan 2.2 model fits there.

## ComfyUI runs on one GPU at a time

ComfyUI holds one GPU per process. When a model set to the other GPU is asked for (through the image MCP server or
the bench), ComfyUI restarts on that GPU after its running jobs: a few seconds, and jobs for the first GPU wait for
the next move back.

## Engine speeds without token counts

Lemonade adds token counts for llama.cpp, Gufo and Loom; other engines, such as Strata, pass on what their server
sends. An answer without counts is measured from the clock, the prompt's size and the text chunks, so its writing
speed reads low when a chunk holds several drafted tokens. The result's notes say so.

## dsh sessions from before v0.5

Model names became `user.<id>` in v0.5.0. A dsh session started with an older version keeps the old name in its
log, which Lemonade no longer has (dsh: `UNKNOWN_MODEL`). Pick a model in the session's model picker, or start a new
session (new sessions start with `user.Default`).
