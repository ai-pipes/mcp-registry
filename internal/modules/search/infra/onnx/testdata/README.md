# Test data of the local embedder

| File             | What                                                                                                                                                                                                                                                                                                                                                                                       |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `reference.json` | 1287 texts (292 curated: the compat suite's passages and queries plus adversarial strings; 36 targeted Unicode strings; a seeded fuzz sample of 959 out of 5751), each with the expected output of the normaliser (`JSNormalize`) and the expected token ids. Read by `TestJSNormalizeMatchesTheReference` (no tag) and `TestTokenIDsMatchTheReference` (tag `onnx`, `make go-test-onnx`). |
| `pooling.json`   | fixed float32 hidden states (5 lengths x 384) with the pooled and normalised vector expected from them; base64 little-endian float32. Read by `TestPoolingMatchesTheReferenceArithmetic`.                                                                                                                                                                                                  |

Both files are frozen expectations. They were made once by the 1.x TypeScript server's libraries
(transformers.js 4.3.2, @huggingface/tokenizers 0.2.0, Node 22, Unicode 17.0; the header of
`reference.json` names them), which the Go embedder was proven to equal; 1.x is no longer
supported and nothing regenerates them. They do not depend on the CPU. A test that fails on them
means the normaliser, the tokenizer, the pooling or the Unicode tables of `golang.org/x/text`
changed, which changes stored vectors (a reindex): either undo the change, or take it on purpose,
update the affected entries in the files, review every changed entry, and say so in `CHANGELOG.md`.
