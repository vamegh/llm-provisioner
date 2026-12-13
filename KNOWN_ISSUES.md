# Known issues

## Builds whose second file is stored in another folder are listed incomplete

Some repos split a build into two files and keep the second file once, in its own folder, for every build. For
example, the ISTA-DASLab builds of Qwen4-35B-A3B (`ISTA-DASLab/Qwen4-35B-A3B-GSQ-RCO-GGUF`, and the copies in
`huihui-ai/Huihui-Qwen4-35B-A3B-abliterated-GGUF`) are named `...-00001-of-00002.gguf`; file 2 is a shared n-gram
table in `ngram/` (41 GB at BF16 or 21.8 GB at Q8_0), which their README says to link next to the model.

- The Update menu lists such a build at the size of its first file only (13 to 17 GB instead of 34 to 58 GB) and
  downloads only that file, so the model does not load.
- In `ISTA-DASLab/Qwen4-35B-A3B-GSQ-RCO-GGUF` itself, the two `ngram/` files are listed as builds.

Workaround: do not add these builds; use a build that has both of its files in one folder (for example the
`unsloth/` builds of the same repos).

## llama-perplexity fails on Qwen4 and Qwen3.8-Flash-Next models

`llm-provision perplexity` (HellaSwag and WinoGrande) aborts on every model with the `qwen4exp` architecture
(Qwen4-35B-A3B, Qwen3.8-Flash-Next): llama.cpp stops with
`GGML_ASSERT(... "PLE n-gram embeddings do not support tokens shared by multiple sequences")`. The tests send the
shared start of a question once for all its answers, and this architecture cannot look up its n-gram embeddings
for a token shared by several sequences. This is a llama.cpp limitation, not specific to a GPU; it is reported in
[ggml-org/llama.cpp#27780](https://github.com/ggml-org/llama.cpp/issues/27780) (closed without a fix).

The tool saves the reason with the result: the PPL column shows `failed` and its help shows why. The eval (the
ranking) and the benchmark are not affected.

## Hy4-Flash Maya-L does not load on current llama.cpp

`peasantsmith-hy4-maya-l` (Hy4-Flash Maya-L IQ4_XS) does not load on llama.cpp b12818 or newer: a tensor of the
file has no weight scale, which newer builds require. Upstream:
[ggml-org/llama.cpp#33297](https://github.com/ggml-org/llama.cpp/issues/33297) (open). Its eval result is therefore
incomplete and it has no rank.

## Models added before the KV figure: unknown memory for some architectures

Models added by the Update menu get `kv_gib_per_100k` from their GGUF header, and installed ones get it from their
file at the first start of this version. The estimate does not cover caches with an indexer or compressed layers
(DeepSeek-V4 `deepseek4`, GLM-5.3 `glm5-next`) or a sliding window without its layer pattern. Such a model keeps a
fixed memory figure; the menu warns when its context is set above the recommended one, because the memory there is
unknown.

## dsh sessions started before the rename

Model names changed to `user.<id>` in this version. A dsh session started earlier keeps the old name in its log,
which Lemonade no longer has (dsh: `UNKNOWN_MODEL`). Pick a model in the session's model picker, or start a new
session (new sessions start with `user.Default`).
