# Learning a vocabulary for Fari compiler tests

This small Cogito learns token frequencies and which names tend to follow one another. The generator in Fari uses the frozen model to build typed programs. Only public `.fari` files under `examples/` enter training. Compiler sources, tests, diagnostics, traces and search results stay outside the corpus.

## Rebuild

From Cogitamus with a sibling Fari checkout, run the verification script to test the trainer, check the pinned Memoria profile, and compare a fresh fit byte for byte with the model used by `faridiff`. Set `FARI_ROOT` to override the sibling Fari checkout path.

```sh
./lab/synthesis/verify.sh
```

To run the training comparison directly:

```sh
go test -race -count=1 ./lab/synthesis/...
go run -mod=readonly ./lab/synthesis/train -examples ../fari/examples \
    -manifest lab/synthesis/train/examples-v1.txt -pool lab/synthesis/memoria |
    cmp - ../fari/wire/cmd/faridiff/cogito.model
```

The [trainer](model.go) walks files in stable path order, skipping symlinks. Verification uses the [66 original example paths](train/examples-v1.txt) so new examples, including Fari 5 conversations, stay outside this training run. Missing or repeated paths fail the run. The corpus digest covers each relative path and file content, each prefixed by its decimal byte length and a colon. The byte comparison with the frozen model detects changes to those files. Omit both `-manifest` and `-pool` to train on all current examples without requiring the original profile.

## What it learned

The 66 examples yielded 375 distinct lowercase words, 1,456 distinct ordered word pairs, 147 plain UTF-8 strings of up to 48 bytes, 25 unsigned integers and nine operators. The model stores raw counts. Divide a count by its class total for the empirical probability. For a known previous word the corresponding `next` row gives the conditional counts. The word sequence includes keywords and skips intervening punctuation and literals. Each file starts with empty context.

The [Memoria snapshot](memoria/fari-name-context-v1) records four measured bits per word. In each direction, does it have multiple distinct neighbors, and does any pair occur repeatedly? Of 375 words, 294 have multiple followers and 183 have a repeated follower. These 1,500 observations fill 125 packets. Only the aggregated counts enter the room. The reader verifies the matching snapshot when given `-pool`. A fresh publication needs an empty local pool, a complete number of twelve-event packets and `-publish /path/to/memoria`.

The lightweight tokenizer spans several Fari editions. It omits escaped strings and quantities with units, normalizes unsigned integers to decimal, and can count type brackets as comparison operators. A high frequency says nothing about validity in a particular context. The compiler checks the generated programs.
