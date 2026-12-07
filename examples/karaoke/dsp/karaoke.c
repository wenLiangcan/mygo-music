// A causal, REPET-SIM-inspired background model. The mid channel carries the
// foreground estimate. Stereo difference is retained sample-for-sample.
#include <stdint.h>

enum { HOP = 1024, N = HOP * 2, BINS = HOP + 1, HISTORY = 128, BANDS = 32 };
static float pcm[N * 2], real[N], imag[N], window[N], cosine[HOP], sine[HOP];
static float overlap[HOP], power[BINS], side_power[BINS], history[HISTORY][BINS];
static float features[HISTORY][BANDS], descriptor[BANDS], emphasis[BINS];
static int reversed[N], cursor, available, first;
static unsigned hops;
static float sqrtf32(float x) { return __builtin_sqrtf(x); }

// Sine on [-pi/2, pi/2], used only to initialize window and FFT tables.
static float sin_small(float x) {
    float x2 = x * x;
    return x * (1 + x2 * (-1.0f / 6 + x2 * (1.0f / 120 + x2 * (-1.0f / 5040 + x2 / 362880))));
}
uint32_t buffer(void) { return (uint32_t)(uintptr_t)pcm; }

void reset(int rate) {
    const float pi = 3.14159265359f;
    for (int i = 0; i < N; i++) {
        int r = 0;
        for (int j = 1; j < N; j *= 2)
            r = 2 * r + ((i / j) & 1);
        reversed[i] = r;
        window[i] = sin_small(pi * (i < HOP ? i : N - i) / N);
    }
    for (int i = 0; i < HOP; i++) {
        sine[i] = sin_small(pi * (i < HOP / 2 ? i : HOP - i) / HOP);
        cosine[i] = sin_small(pi * (0.5f - (float)i / HOP));
        overlap[i] = 0;
    }
    for (int k = 0; k < BINS; k++) {
        float hz = (float)k * rate / N;
        float low = __builtin_fminf(1, __builtin_fmaxf(0, (hz - 65) / 100));
        emphasis[k] = low * __builtin_fminf(1, 7500 / (hz + 1));
    }
    cursor = available = hops = 0;
    first = 1;
}

static void fft(int inverse) {
    for (int i = 0; i < N; i++) {
        int j = reversed[i];
        if (i < j) {
            float a = real[i], b = imag[i];
            real[i] = real[j];
            imag[i] = imag[j];
            real[j] = a;
            imag[j] = b;
        }
    }
    for (int len = 2; len <= N; len *= 2) {
        for (int start = 0; start < N; start += len) {
            for (int i = start, k = 0; i < start + len / 2; i++, k += N / len) {
                int j = i + len / 2;
                float s = inverse ? sine[k] : -sine[k], c = cosine[k];
                float a = real[j] * c - imag[j] * s, b = real[j] * s + imag[j] * c;
                real[j] = real[i] - a;
                imag[j] = imag[i] - b;
                real[i] += a;
                imag[i] += b;
            }
        }
    }
}

// Estimate the backing power from the three most similar historical spectra.
// Exclude the last four snapshots so a sustained syllable is less likely to
// be selected as its own backing. Store one snapshot every four hops.
static void separate(int warmup) {
    for (int i = 0; i < N; i++) {
        int pos = warmup ? i - HOP : i;
        real[i] = pos < 0 ? 0 : window[i] * 0.5f * (pcm[2 * pos] + pcm[2 * pos + 1]);
        imag[i] = pos < 0 ? 0 : window[i] * 0.5f * (pcm[2 * pos] - pcm[2 * pos + 1]);
    }
    // Pack two real transforms into one complex FFT. Side energy is a lower
    // bound on backing in bins dominated by panned instruments.
    fft(0);
    for (int k = 0; k < BINS; k++) {
        int mirror = (N - k) % N;
        float mr = 0.5f * (real[k] + real[mirror]);
        float mi = 0.5f * (imag[k] - imag[mirror]);
        float sr = 0.5f * (imag[k] + imag[mirror]);
        float si = 0.5f * (real[mirror] - real[k]);
        side_power[k] = sr * sr + si * si;
        real[k] = real[mirror] = mr;
        imag[k] = mi;
        imag[mirror] = -mi;
    }
    for (int b = 0; b < BANDS; b++)
        descriptor[b] = 0;
    for (int k = 0; k < BINS; k++) {
        power[k] = real[k] * real[k] + imag[k] * imag[k];
        int band = (int)sqrtf32((float)k * (BANDS - 1) * (BANDS - 1) / HOP);
        descriptor[band] += sqrtf32(power[k]);
    }
    float norm = 1e-16f;
    for (int b = 0; b < BANDS; b++)
        norm += descriptor[b] * descriptor[b];
    norm = 1 / sqrtf32(norm);
    for (int b = 0; b < BANDS; b++)
        descriptor[b] *= norm;
    int best[3] = {-1, -1, -1};
    float score[3] = {0, 0, 0};
    for (int age = 5; age <= available; age++) {
        int index = (cursor + HISTORY - age) % HISTORY;
        float sim = 0;
        for (int b = 0; b < BANDS; b++)
            sim += features[index][b] * descriptor[b];
        for (int j = 0; j < 3; j++) {
            if (sim <= score[j])
                continue;
            for (int m = 2; m > j; m--) {
                score[m] = score[m - 1];
                best[m] = best[m - 1];
            }
            best[j] = index;
            score[j] = sim;
            break;
        }
    }
    for (int k = 0; k < BINS; k++) {
        float backing = 0;
        if (best[2] >= 0) {
            float a = history[best[0]][k], b = history[best[1]][k], c = history[best[2]][k];
            backing = __builtin_fmaxf(__builtin_fminf(a, b),
                                      __builtin_fminf(__builtin_fmaxf(a, b), c));
        }
        float ratio = __builtin_fminf(1, backing / (power[k] + 1e-12f));
        float stereo = __builtin_fminf(1, side_power[k] / (power[k] + 1e-12f));
        float gain = 1 - emphasis[k] * (1 - stereo) * (0.90f - 0.66f * ratio * score[2]);
        real[k] *= gain;
        imag[k] *= gain;
        if (k > 0 && k < HOP) {
            real[N - k] *= gain;
            imag[N - k] *= gain;
        }
    }
    if (!warmup && (hops++ % 4) == 0) {
        for (int k = 0; k < BINS; k++)
            history[cursor][k] = power[k];
        for (int b = 0; b < BANDS; b++)
            features[cursor][b] = descriptor[b];
        cursor = (cursor + 1) % HISTORY;
        if (available < HISTORY)
            available++;
    }
    fft(1);
}

void process(void) {
    if (first) {
        separate(1);
        for (int i = 0; i < HOP; i++)
            overlap[i] = real[i + HOP] * window[i + HOP] / N;
        first = 0;
    }
    separate(0);
    for (int i = 0; i < HOP; i++) {
        float mid = overlap[i] + real[i] * window[i] / N;
        float side = 0.5f * (pcm[2 * i] - pcm[2 * i + 1]);
        pcm[2 * i] = mid + side;
        pcm[2 * i + 1] = mid - side;
        overlap[i] = real[i + HOP] * window[i + HOP] / N;
    }
}
