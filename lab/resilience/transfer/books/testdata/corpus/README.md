# Rebuild the 10,000-book input

Run from the Memoria root. Choose a directory outside the checkout with at
least 7 GB free. The one-time extractor uses curl and PyArrow. Go replay
does not import Python or contact the dataset host.

```sh
python3 -m venv /tmp/memoria-books-env
/tmp/memoria-books-env/bin/python -m pip install pyarrow==26.0.0
/tmp/memoria-books-env/bin/python cogito/books/corpus/acquire.py "$HOME/.memoria-books"
```

The reference run used Python 3.14.4. The extractor downloads the first
nine training shards of
[PG-19 on Hugging Face](https://huggingface.co/datasets/fla-hub/pg19/tree/217f9837c7bc0f95e57984ffbfead40939abc451/data)
at a fixed revision, 2,589,976,251 bytes total. It checks each shard's
SHA-256 before extracting any books. Already downloaded shards can be reused.
The output directory must have no catalog or existing texts.

## Selection

Read shards in numeric order and rows in file order. Keep the first 10,000
qualifying records. IDs 1, 1,000 and 10,000 therefore mark nested collections.

* Require a PG-19 publication year before 1919, a nonempty short title,
  and at least 16 KiB of text encoded as UTF-8.
* Match the Gutenberg ID at the end of each source URL against the
  [Project Gutenberg catalog](https://www.gutenberg.org/cache/epub/feeds/pg_catalog.csv.gz).
  Keep only entries labeled `Type=Text` and `Language=en`. The helper freezes
  the 17 excluded IDs across these shards so changes to the live catalog
  do not alter the selection. The compressed catalog used for the check had
  SHA-256 `e33e83b15ddd77a83557796384b6d4b1720827c4581c9b8b35cfa7f37cd125ea`.
* Skip repeated URLs, titles after case folding and collapsing whitespace,
  and byte-identical text. Different editions can still share passages.
  A Gutenberg record can be a volume, a play or an issue of a periodical.

The extractor keeps every byte of the PG-19 text field in UTF-8, including
any front matter. [PG-19's authors](https://github.com/google-deepmind/pg19)
describe their earlier removal of boilerplate and replacement of some words
with placeholders. These files reproduce that edition of the benchmark.

As a separate check, all 10,000 selected Gutenberg IDs matched the
`dcterms:rights` label “Public domain in the USA.” in Gutenberg's
[RDF catalog](https://www.gutenberg.org/cache/epub/feeds/rdf-files.tar.zip).
The catalog archive used for this audit had SHA-256
`1e6027c00f69de3a60a54675d486591e3760da544388f8de16e4d9ce60807074`.

## Output checks

The extractor writes `texts/00001.txt` through `texts/10000.txt` and
`catalog.jsonl` in ID order. Each catalog row has `id`, `title` and `url`.
The helper checks the catalog digest and the SHA-256 of the concatenated
binary SHA-256 digests of the texts in ID order. Both expected values are
in `acquire.py`.

| Books | Cumulative UTF-8 bytes |
| ---: | ---: |
| 1 | 4,332,639 |
| 1,000 | 403,053,939 |
| 10,000 | 3,804,780,513 |

All 10,000 records passed `predict.Study.Add` in the reference run. Each
had at least 36 Unicode letter runs on each side of the predictor's split.
This check removed no books. Keep the downloaded shards and generated data
outside Git.
