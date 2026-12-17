# RunPod Serverless CPU worker for Kokoro-82M TTS.
FROM python:3.11-slim

WORKDIR /app

# espeak-ng is misaki's (Kokoro's G2P engine) fallback phonemizer for
# out-of-vocabulary words -- matches what's installed locally via Homebrew.
RUN apt-get update && apt-get install -y --no-install-recommends \
    espeak-ng \
    && rm -rf /var/lib/apt/lists/*

# CPU-only torch wheel -- the default PyPI wheel bundles CUDA binaries we
# don't need on a CPU-only endpoint and would otherwise bloat the image.
# Pinned: torch 2.16 drops torch.jit.script, which breaks spacy's curated_transformers.
RUN pip install --no-cache-dir torch==2.15.0 --index-url https://download.pytorch.org/whl/cpu

COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir -r requirements.txt

# Pre-download Kokoro's weights (~300MB) into the image at build time. Unlike
# LongCat's 22GB checkpoint, this is small enough that baking it in beats
# mounting a network volume -- no cold-start download at all.
RUN python3 -c "from kokoro import KPipeline; KPipeline(lang_code='a')"

COPY handler.py /app/handler.py

CMD ["python3", "-u", "handler.py"]
