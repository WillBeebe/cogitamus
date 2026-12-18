"""Prepare the local voice models on explicit request. No model downloads during a conversation."""
import argparse
import hashlib
import os
from pathlib import Path
import tempfile
from urllib.request import urlopen

CACHE = Path(os.getenv("COGITAMUS_VOICE_DIR", "~/.cache/cogitamus/voice-v1")).expanduser()
ASR = ('https://huggingface.co/csukuangfj/sherpa-onnx-streaming-zipformer-en-2023-06-26/'
       'resolve/672fbf1b30579d6585301139bb363f42a0ad4a24/')
VOICE = 'https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.1/'
SOURCES = {
    'encoder.onnx': (ASR + 'encoder-epoch-99-avg-1-chunk-16-left-128.int8.onnx',
                     '563fde436d16cf7607cf408cd6b30909819d03162652ef389c2450ced3f45ac1'),
    'decoder.onnx': (ASR + 'decoder-epoch-99-avg-1-chunk-16-left-128.onnx',
                     '7bf787f90b194b307e5a4ad6a34fadb4e748304c35f78a8d66358a05b13ee6ef'),
    'joiner.onnx': (ASR + 'joiner-epoch-99-avg-1-chunk-16-left-128.onnx',
                    '210591f72b3c56b8364f85f345dca240bc2b4c00632848f4aa923630d5639d3b'),
    'tokens.txt': (ASR + 'tokens.txt',
                   '49e3c2646595fd907228b3c6787069658f67b17377c60aeb8619c4551b2316fb'),
    'kokoro.onnx': (VOICE + 'kokoro-v1.0.fp16.onnx',
                    'f3a290d384fbb27966d462905c71a46cef9e5fd00516b40df32a0b4afe77ac96'),
    'voices.bin': (VOICE + 'voices-v1.0.bin',
                   'bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d'),
}


def checked(path, expected):
    if not path.is_file():
        return False
    digest = hashlib.sha256()
    with path.open('rb') as src:
        for chunk in iter(lambda: src.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest() == expected


def prepare(download=False):
    if download:
        CACHE.mkdir(parents=True, exist_ok=True)
    for name, (url, expected) in SOURCES.items():
        path = CACHE/name
        if checked(path, expected):
            continue
        if not download:
            raise SystemExit(f'Missing or mismatched {name}. Run ./run.sh setup first.')
        print(f'Fetching {name}…', flush=True)
        with tempfile.TemporaryDirectory(dir=CACHE) as tmp:
            target = Path(tmp)/name
            with urlopen(url, timeout=120) as src, target.open('wb') as dst:
                for chunk in iter(lambda: src.read(1 << 20), b''):
                    dst.write(chunk)
                    if dst.tell() > 200_000_000:
                        raise ValueError(f'Oversized {name}')
            if not checked(target, expected):
                raise ValueError(f'Checksum failed for {name}')
            target.replace(path)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--download', action='store_true')
    prepare(parser.parse_args().download)
