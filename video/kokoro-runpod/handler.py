"""
RunPod Serverless handler for Kokoro-82M TTS. Runs on a CPU pool -- Kokoro is
small enough (82M params) that no GPU is needed, unlike the LongCat avatar step.

Job input:
{
    "text": "<narration script>"
}

Job output:
{
    "audio_b64": "<base64 WAV, 24kHz mono>"
}

Unlike LongCat's handler, weights are baked into the image at build time (see
Dockerfile) rather than mounted from a network volume -- Kokoro's checkpoint
is ~300MB, small enough that there's no cold-start download tax worth avoiding
with a volume.
"""
import base64
import io
import warnings

# Kokoro's own internals call deprecated torch APIs (weight_norm, jit.script);
# harmless with the pinned torch version, so silence the noise here.
warnings.filterwarnings("ignore", category=FutureWarning)
warnings.filterwarnings("ignore", category=UserWarning)

import numpy as np
import runpod
import soundfile as sf
from kokoro import KPipeline

VOICE = "af_heart"
SAMPLE_RATE = 24000

# Loaded once per worker at import time and reused across invocations on a
# warm worker, rather than reloading per job -- avoids paying Kokoro's model
# load cost on every call (the same amortization lever discussed for LongCat,
# but actually applied here since Kokoro's load is cheap enough to keep warm).
_pipeline = KPipeline(lang_code="a")


def handler(job):
    text = job["input"].get("text")
    if not text:
        return {"error": "job input must include 'text'"}

    chunks = [audio for _, _, audio in _pipeline(text, voice=VOICE)]
    audio = np.concatenate(chunks)

    buf = io.BytesIO()
    sf.write(buf, audio, SAMPLE_RATE, format="WAV")
    audio_b64 = base64.b64encode(buf.getvalue()).decode("utf-8")

    return {"audio_b64": audio_b64}


runpod.serverless.start({"handler": handler})
