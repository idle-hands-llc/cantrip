#include <metal_stdlib>
using namespace metal;

struct VertexOut {
    float4 position [[position]];
    float2 uv [[user(locn0)]]; // Top-left UV, also consumed by the v1 translated fragment.
};

struct Uniforms {
    float opacity;
    float time;
    float level;
    float radius;      // target window corner radius in logical px
    float style;       // 0=horizon, 1=tally, 2=viewfinder, 3=console, 4=scope, 5=northern, 6=tide, 7=sparks,
                       // 8=orbit, 9=prism, 10=opal, 11=notch, 12=lissajous, 13=orb, 14=spectra, 15=halftone, 16=tesla
    float _pad0;
    float2 resolution; // screen logical resolution in px
    float4 rect;       // target rect (x, y, w, h) in screen-local top-left logical px
    float4 accent;     // live macOS system accent
    float4 secondary;  // harmonious companion color
    float4 highlight;  // luminous highlight color
    float4 warm;       // warm ember color
    float4 bands;      // 4 live voice frequency bands (low, lowMid, hiMid, air) in [0..1]
    float4 extra;      // x=hold (slow release), y=1 in light appearance, z=onset (transient), w=flow (energy phase)
    float4 w0;         // 32-sample zero-crossing-triggered real mic waveform [-1..1]
    float4 w1;
    float4 w2;
    float4 w3;
    float4 w4;
    float4 w5;
    float4 w6;
    float4 w7;
};

vertex VertexOut vertex_fullscreen(uint vid [[vertex_id]]) {
    constexpr float2 positions[4] = {
        float2(-1.0, -1.0),
        float2( 1.0, -1.0),
        float2(-1.0,  1.0),
        float2( 1.0,  1.0)
    };
    constexpr float2 uvs[4] = {
        float2(0.0, 1.0),
        float2(1.0, 1.0),
        float2(0.0, 0.0),
        float2(1.0, 0.0)
    };
    VertexOut out;
    out.position = float4(positions[vid], 0.0, 1.0);
    out.uv = uvs[vid];
    return out;
}

constant float PI_F = 3.14159265;
constant float TAU_F = 6.2831853;

static inline float sdRoundedBox(float2 p, float2 b, float r) {
    float2 q = abs(p) - b + r;
    return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}

static inline float sdSegment(float2 p, float2 a, float2 b) {
    float2 pa = p - a;
    float2 ba = b - a;
    float h = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-5), 0.0, 1.0);
    return length(pa - ba * h);
}

static inline float3 themeTriBlend(float t, float3 c1, float3 c2, float3 c3) {
    float p = fract(t) * 3.0;
    if (p < 1.0) return mix(c1, c2, smoothstep(0.0, 1.0, p));
    if (p < 2.0) return mix(c2, c3, smoothstep(0.0, 1.0, p - 1.0));
    return mix(c3, c1, smoothstep(0.0, 1.0, p - 2.0));
}

static inline float hash1(float n) {
    return fract(sin(n * 127.1 + 19.19) * 43758.5453123);
}

static inline float hash2(float2 p) {
    return fract(sin(dot(p, float2(127.1, 311.7))) * 43758.5453123);
}

static inline float vnoise(float2 p) {
    float2 i = floor(p);
    float2 f = fract(p);
    f = f * f * (3.0 - 2.0 * f);
    return mix(mix(hash2(i), hash2(i + float2(1.0, 0.0)), f.x),
               mix(hash2(i + float2(0.0, 1.0)), hash2(i + float2(1.0, 1.0)), f.x), f.y);
}

static inline float fbm(float2 p) {
    float v = 0.0;
    float a = 0.5;
    float2x2 rot = float2x2(float2(0.80, -0.60), float2(0.60, 0.80));
    for (int i = 0; i < 4; i++) {
        v += a * vnoise(p);
        p = rot * p * 2.03 + float2(17.1, 31.7);
        a *= 0.5;
    }
    return v;
}

static inline float ridgedFbm(float2 p) {
    float v = 0.0;
    float a = 0.55;
    float2x2 rot = float2x2(float2(0.80, -0.60), float2(0.60, 0.80));
    for (int i = 0; i < 4; i++) {
        float n = 1.0 - abs(2.0 * vnoise(p) - 1.0);
        v += a * n * n;
        p = rot * p * 2.15 + float2(11.3, 27.9);
        a *= 0.48;
    }
    return v;
}

static inline float3 oklch(float L, float C, float h) {
    float a = C * cos(h);
    float b = C * sin(h);
    float l_ = L + 0.3963377774 * a + 0.2158037573 * b;
    float m_ = L - 0.1055613458 * a - 0.0638541728 * b;
    float s_ = L - 0.0894841775 * a - 1.2914855480 * b;
    float l = l_ * l_ * l_;
    float m = m_ * m_ * m_;
    float s = s_ * s_ * s_;
    float3 lin = float3( 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
                        -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
                        -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s);
    return pow(clamp(lin, 0.0, 1.0), float3(1.0 / 2.2));
}

static inline float waveAt(int idx, constant Uniforms &u) {
    int c = clamp(idx, 0, 31);
    int g = c / 4;
    int r = c - g * 4;
    float4 v = u.w0;
    if (g == 1) v = u.w1;
    else if (g == 2) v = u.w2;
    else if (g == 3) v = u.w3;
    else if (g == 4) v = u.w4;
    else if (g == 5) v = u.w5;
    else if (g == 6) v = u.w6;
    else if (g == 7) v = u.w7;
    if (r == 0) return v.x;
    if (r == 1) return v.y;
    if (r == 2) return v.z;
    return v.w;
}

static inline float sampleWave(float uPos, constant Uniforms &u) {
    float x = clamp(uPos, 0.0, 1.0) * 31.0;
    int i1 = int(floor(x));
    float f = fract(x);
    float y0 = waveAt(i1 - 1, u);
    float y1 = waveAt(i1, u);
    float y2 = waveAt(i1 + 1, u);
    float y3 = waveAt(i1 + 2, u);
    float f2 = f * f;
    float f3 = f2 * f;
    return 0.5 * ((2.0 * y1)
                + (-y0 + y2) * f
                + (2.0 * y0 - 5.0 * y1 + 4.0 * y2 - y3) * f2
                + (-y0 + 3.0 * y1 - 3.0 * y2 + y3) * f3);
}

static inline float perimeterSym(float2 rel, float2 hf) {
    float hw = max(hf.x, 1.0);
    float hh = max(hf.y, 1.0);
    float halfPerim = hw + 2.0 * hh + hw;
    float ax = abs(rel.x);
    float dx = hw - ax;
    float dTop = hh + rel.y;
    float dBot = hh - rel.y;
    float s;
    if (dBot <= dx && dBot <= dTop) s = ax;
    else if (dx <= dTop)            s = hw + (hh - rel.y);
    else                            s = hw + 2.0 * hh + (hw - ax);
    return clamp(s / halfPerim, 0.0, 1.0);
}

static inline float soundwaveHeight(
    float nx,
    float t,
    float4 bands,
    float level,
    float freqScale,
    float phaseOffset,
    float reachScale
) {
    float windowEnv = pow(max(sin(nx * PI_F), 0.0), 1.35);
    float w0 = sin(nx * TAU_F * (1.25 * freqScale) - t * 2.1 + phaseOffset);
    float w1 = sin(nx * TAU_F * (2.60 * freqScale) + t * 3.2 + phaseOffset * 1.7 + 0.8);
    float w2 = sin(nx * TAU_F * (4.40 * freqScale) - t * 4.5 + phaseOffset * 2.3 + 1.9);
    float w3 = sin(nx * TAU_F * (7.10 * freqScale) + t * 5.8 + phaseOffset * 0.9 + 2.7);
    float idleBreath = (0.55 + 0.45 * sin(nx * TAU_F * 1.5 - t * 1.4 + phaseOffset)) * 10.0;
    float voiceDisp =
        (0.5 + 0.5 * w0) * (14.0 + 46.0 * bands.x) +
        (0.5 + 0.5 * w1) * (10.0 + 52.0 * bands.y) +
        (0.5 + 0.5 * w2) * (6.0  + 42.0 * bands.z) +
        (0.5 + 0.5 * w3) * (4.0  + 30.0 * bands.w);
    float energy = clamp(level * 0.65 + (bands.x + bands.y + bands.z + bands.w) * 0.25, 0.0, 1.0);
    return (idleBreath + voiceDisp * (0.28 + 0.95 * energy)) * windowEnv * reachScale;
}

static inline float3 forgeRamp(float heat, float light) {
    float3 cDark = mix(
        mix(float3(0.76, 0.05, 0.01), float3(1.0, 0.28, 0.02), smoothstep(0.0, 0.48, heat)),
        mix(float3(1.0, 0.64, 0.08), float3(1.0, 0.95, 0.80), smoothstep(0.80, 1.0, heat)),
        smoothstep(0.42, 0.92, heat)
    );
    float3 cLight = mix(float3(0.65, 0.06, 0.01), float3(0.96, 0.36, 0.0), smoothstep(0.0, 0.9, heat));
    return mix(cDark, cLight, light);
}

static inline float silkyCaustic(float2 uv, float t) {
    float c1 = sin(uv.x * 2.1 + t * 1.15 + sin(uv.y * 1.8 - t * 0.85));
    float c2 = sin(uv.y * 2.3 - t * 1.05 + cos(uv.x * 1.6 + t * 1.25));
    float c3 = sin((uv.x + uv.y) * 1.5 + t * 0.75);
    return pow(1.0 - clamp(abs(c1 + c2 + c3) / 3.0, 0.0, 1.0), 3.8);
}

static inline float prismField(float perim, float dEdge, float flow, float4 b, float lv) {
    float p = perim * TAU_F;
    float f1 = sin(p * 3.0 - flow * 1.9 + dEdge * 0.07) * (0.35 + 0.9 * b.x);
    float f2 = sin(p * 7.0 + flow * 2.8 - dEdge * 0.10) * (0.25 + 0.85 * b.y);
    float f3 = sin(p * 13.0 - flow * 4.2 + dEdge * 0.13) * (0.15 + 0.9 * b.z);
    float f4 = sin(p * 23.0 + flow * 6.0) * (0.8 * b.w);
    return pow(1.0 - clamp(abs(f1 + f2 + f3 + f4) * 0.34, 0.0, 1.0), 3.4) * (0.30 + 0.95 * lv);
}

static inline float sdNotchBody(float2 p, float hw, float h, float br, float earR) {
    float ax = abs(p.x);
    float2 bHalf = float2(hw, (h + br) * 0.5);
    float2 bPos  = float2(ax, p.y - (h - br) * 0.5);
    float dBody = sdRoundedBox(bPos, bHalf, br);
    if (ax > hw && p.y < earR && p.y >= -2.0) {
        float dFillet = earR - length(float2(ax - (hw + earR), p.y - earR));
        dBody = min(dBody, max(dFillet, ax - (hw + earR)));
    }
    return dBody;
}

static inline float2 lissajousPt(float s, float flow, float4 b, float lv, float onset, float R) {
    float wx = 2.0 + floor(b.y * 2.0 + 0.3);
    float wy = 3.0 + floor(b.z * 2.0 + 0.3);
    float phX = flow * 1.65;
    float phY = flow * 2.15 + 1.1 + b.z * 1.4;
    float rMod = 0.24 + 0.72 * clamp(lv * 0.85 + onset * 0.35 + (b.x + b.y) * 0.22, 0.0, 1.1);
    float x = sin(s * wx + phX) * (0.72 + 0.28 * b.x) + 0.28 * sin(s * (wx * 2.0 + 1.0) - phY) * b.z;
    float y = sin(s * wy + phY) * (0.72 + 0.28 * b.y) + 0.26 * cos(s * (wy * 2.0 - 1.0) + phX) * b.w;
    float jitter = sin(s * 23.0 + flow * 18.0) * 0.10 * b.w;
    return float2(x + jitter, y - jitter) * R * rMod * 0.78;
}

struct Shape {
    float2 px;
    float2 rp;
    float2 rs;
    float2 hf;
    float2 rel;
    float sd;
    float inside;
    float nx;
    float dB;
    float dT;
    float dIn;
    float dOut;
    float cr;
    float lv;
    float t;
    float hold;
    float light;
    float onset;
    float flow;
    float room;
    float4 bands;
    float3 acc;
    float3 sec;
    float3 hi;
};

static inline float4 shapeStyle(int style, Shape s, constant Uniforms &u) {
    float lv = s.lv;

    if (style == 1) {
        // tally
        float2 d = s.px - float2(s.rp.x + s.hf.x, s.rp.y + 16.0);
        float r = 4.0 + 2.2 * lv;
        float lamp = 1.0 - smoothstep(r - 0.6, r + 0.6, length(d));
        float halo = exp(-length(d) / (5.0 + 18.0 * lv)) * (0.16 + 0.55 * lv);
        float len = 10.0 + 96.0 * lv;
        float bar = (1.0 - smoothstep(0.6, 1.4, abs(d.y))) * (1.0 - smoothstep(len - 1.0, len + 1.0, abs(d.x)))
                  * step(r + 3.0, abs(d.x)) * (0.3 + 0.65 * lv);
        return float4(mix(float3(1.0, 0.271, 0.227), float3(1.0, 0.6, 0.55), lamp * 0.25), clamp(lamp + halo + bar, 0.0, 1.0));
    }

    if (style == 2) {
        // viewfinder
        float off = s.room >= 14.0 ? 3.0 + 7.0 * lv : -12.0;
        float th = 2.0 + 1.5 * lv;
        float arm = 22.0 + 6.0 * lv;
        float2 q = abs(s.rel) - (s.hf + off);
        float dH = max(abs(q.y) - th * 0.5, max(q.x - th * 0.5, -q.x - arm));
        float dV = max(abs(q.x) - th * 0.5, max(q.y - th * 0.5, -q.y - arm));
        float d = min(dH, dV);
        float fill = 1.0 - smoothstep(-0.5, 0.5, d);
        float edge = (1.0 - smoothstep(0.5, 2.2, d)) * 0.55;
        return float4(mix(float3(0.07, 0.07, 0.09), float3(0.957, 0.945, 0.918), fill), max(fill, edge));
    }

    if (style == 3) {
        // console
        float pitch = 9.0;
        float segH = 6.0;
        float n = floor(min(s.rs.y * 0.62, 260.0) / pitch);
        float xl = s.px.x - s.rp.x;
        float xr = s.rp.x + s.rs.x - s.px.x;
        float side = step(xr, xl);
        float column = 1.0 - smoothstep(0.0, 0.6, abs(min(xl, xr) - 12.0) - 3.0);
        float y = s.dB - 12.0;
        float i = floor(y / pitch);
        float f = y - i * pitch;
        float seg = step(0.0, y) * step(i, n - 1.0) * (1.0 - smoothstep(segH - 0.5, segH + 0.5, f)) * smoothstep(-0.5, 0.5, f);
        float v = mix(clamp(lv * 0.7 + s.bands.x * 0.5, 0.0, 1.0), clamp(lv * 0.7 + s.bands.z * 0.6, 0.0, 1.0), side);
        float frac = (i + 0.5) / n;
        float pk = step(abs(i - min(floor(s.hold * n), n - 1.0)), 0.5) * step(0.05, s.hold);
        float3 c = frac < 0.6 ? float3(0.239, 0.863, 0.518) : (frac < 0.85 ? float3(1.0, 0.714, 0.153) : float3(1.0, 0.302, 0.239));
        return float4(c, column * seg * max(max(step(frac, v), pk) * 0.95, mix(0.10, 0.22, s.light)) * s.inside);
    }

    if (style == 4) {
        // scope: microphone waveform across the window center
        float dy = s.px.y - (s.rp.y + s.hf.y);
        float maxReach = min(s.hf.y * 0.65, 165.0);
        if (abs(dy) > maxReach) return float4(0.0);

        float xMask = smoothstep(0.0, 0.05, s.nx) * smoothstep(0.0, 0.05, 1.0 - s.nx);
        float env = pow(max(sin(s.nx * PI_F), 0.0), 0.42);
        float amp = 3.0 + min(s.hf.y * 0.44, 110.0) * clamp(0.18 + 0.95 * (lv + s.onset * 0.30), 0.0, 1.25);
        float eps = 1.2 / max(s.rs.x, 1.0);

        float tickSp = s.rs.x / 16.0;
        float gx = abs(fract(s.nx * 16.0 + 0.5) - 0.5) * tickSp;
        float major = step(0.49, abs(fract(s.nx * 4.0 + 0.5) - 0.5));
        float ticks = (1.0 - smoothstep(0.3, 0.9, gx)) * step(abs(dy), mix(3.5, 7.0, major)) * 0.14;
        float axis  = (1.0 - smoothstep(0.25, 0.85, abs(dy))) * 0.07;

        float y0 = -sampleWave(s.nx, u) * amp * env;
        float yL = -sampleWave(max(s.nx - eps, 0.0), u) * amp * env;
        float yR = -sampleWave(min(s.nx + eps, 1.0), u) * amp * env;

        float slope = (yR - yL) / (2.0 * eps * max(s.rs.x, 1.0));
        float perpD = abs(dy - y0) / sqrt(1.0 + slope * slope);
        float velBright = 1.0 / pow(1.0 + slope * slope * 0.35, 0.30);

        float yG = -sampleWave(clamp(s.nx - 0.015, 0.0, 1.0), u) * amp * env * 0.85;
        float dG = abs(dy - yG) / sqrt(1.0 + slope * slope * 0.8);

        float core  = exp(-perpD * perpD / 1.45) * (0.22 * velBright + 0.06);
        float bloom = exp(-perpD / (9.0 + 14.0 * lv)) * 0.085 * (0.45 + 0.85 * lv);
        float ghost = exp(-dG * dG / 3.2) * 0.07 + exp(-dG / 10.0) * 0.03;
        float hot   = exp(-perpD * perpD / 0.70) * (0.50 + 0.50 * velBright);

        float totalA = clamp((core + bloom + ghost + ticks * 0.55 + axis * 0.50) * xMask, 0.0, mix(0.24, 0.22, s.light));
        float3 phosphor = mix(float3(1.0, 0.68, 0.16), float3(0.84, 0.40, 0.0), s.light);
        float3 col = mix(phosphor, float3(1.0, 0.96, 0.82), clamp(hot * 0.70 * (1.0 - s.light * 0.65), 0.0, 1.0));
        return float4(col, totalA * s.inside);
    }

    if (style == 5) {
        // northern: three aurora layers displaced by voice bands and waveform
        float maxH = min(s.rs.y * 0.38, 220.0);
        if (s.dT < -2.0 || s.dT > maxH + 45.0) return float4(0.0);

        float3 col = float3(0.0);
        float alpha = 0.0;
        float voice = clamp(lv * 0.85 + s.onset * 0.55, 0.0, 1.35);
        float windT = s.t * 0.045 + s.flow * 0.62;
        float rippleT = s.t * 0.10 + s.flow * 1.55;
        float hemFlutter = sampleWave(s.nx, u) * (10.0 * lv + 8.0 * s.onset) * sin(s.nx * PI_F);

        for (int k = 0; k < 3; k++) {
            float fk = float(k);
            float dirSign = k == 1 ? -1.0 : 1.0;
            float layerSpeed = k == 0 ? 1.0 : (k == 1 ? 0.82 : 0.58);

            float zenithTilt = (s.nx - 0.5) * (0.18 + 0.05 * fk);
            float rx = s.nx - (s.dT / max(s.rs.y, 1.0)) * zenithTilt;

            float tCur = windT * layerSpeed * dirSign;
            float wPhase = rx * (3.8 + fk * 1.3) - tCur * 1.15 + fk * 2.1;
            float gust = 0.14 + 0.24 * clamp(lv * 0.7 + s.bands.y * 0.5 + s.onset * 0.4, 0.0, 1.2);
            float warp = gust * sin(wPhase)
                       + (0.06 + 0.12 * s.bands.z) * sin(wPhase * 2.25 + tCur * 0.85 + fk);
            float uArc = rx + warp;

            float f1 = uArc * (4.6 + fk * 1.6) - tCur * 1.05 + fk * 1.9;
            float f2 = uArc * (9.5 + fk * 2.5) + tCur * 1.45 + fk * 3.7;
            float foldWave = sin(f1) * (18.0 + 16.0 * s.bands.x)
                           + sin(f2) * (9.0 + 16.0 * s.bands.y)
                           + hemFlutter * (k == 0 ? 1.0 : (k == 1 ? 0.55 : 0.25));

            float foldSlope = abs(cos(f1) * 0.65 + cos(f2) * 0.60);
            float edgeOnBoost = 0.72 + 1.05 * pow(clamp(foldSlope, 0.0, 1.25), 1.5);

            float baseH = 56.0 + fk * 22.0 + (26.0 + 10.0 * fk) * clamp(s.hold * 0.6 + lv * 0.4, 0.0, 1.1);
            float skirtY = min(baseH + foldWave, maxH);
            float aboveSkirt = skirtY - s.dT;

            float lowerCut = smoothstep(-8.0, 3.5, aboveSkirt);
            float rayLen = (58.0 + 56.0 * clamp(0.25 + 0.65 * voice + 0.25 * s.bands.x, 0.0, 1.25)) * (0.78 + 0.35 * edgeOnBoost);
            float upwardFade = exp(-max(aboveSkirt, 0.0) / max(rayLen, 1.0));

            float broadPleat = 0.42 + 0.58 * vnoise(float2(uArc * (18.0 + fk * 7.0) - tCur * 0.55, fk * 4.3 + s.dT * 0.004));
            float fineShafts = vnoise(float2(uArc * (56.0 + fk * 22.0) - rippleT * 0.42 * dirSign, fk * 9.1 + s.dT * 0.005));
            float cascade1 = 0.5 + 0.5 * sin(uArc * (14.0 + fk * 5.0) - rippleT * 2.2 * dirSign + sin(uArc * 5.0 - tCur) * 2.2);
            float cascade2 = 0.5 + 0.5 * sin(uArc * (28.0 + fk * 9.0) + rippleT * 3.1 * dirSign + fk * 1.7);
            float pianoKeys = mix(0.50, 1.0, pow(cascade1, 2.0) * (0.55 + 0.45 * cascade2));
            float precip = 0.82 + 0.18 * sin(s.dT * 0.085 - rippleT * 4.2 + uArc * 22.0);

            float rayMask = broadPleat * pow(max(fineShafts, 0.0), 1.10) * pianoKeys * precip * edgeOnBoost;
            float skirtRim = exp(-abs(aboveSkirt) / (3.8 + 3.0 * s.onset))
                           * (0.52 + 0.62 * voice) * (0.55 + 0.65 * pianoKeys) * edgeOnBoost;

            float depthWeight = k == 0 ? 1.0 : (k == 1 ? 0.74 : 0.48);
            float layerA = (lowerCut * upwardFade * rayMask * (0.48 + 0.44 * voice) + skirtRim * (0.45 + 0.55 * fineShafts))
                         * depthWeight;

            float alt = clamp(aboveSkirt / max(rayLen * 0.85, 1.0), 0.0, 1.0);
            float hue = mix(2.58, 5.65, smoothstep(0.06, 0.88, alt) + 0.14 * sin(uArc * 5.0 + fk));
            float L = mix(mix(0.84, 0.58, s.light), mix(0.62, 0.44, s.light), alt);
            float3 cRibbon = oklch(L, mix(0.20, 0.17, alt), hue);
            float3 topRose = mix(float3(0.86, 0.24, 0.62), float3(0.58, 0.12, 0.42), s.light);
            cRibbon = mix(cRibbon, topRose, smoothstep(0.60, 1.0, alt) * clamp(0.28 + 0.62 * (lv + s.bands.z * 0.5), 0.0, 0.85));
            cRibbon = mix(cRibbon, float3(0.78, 1.0, 0.90), clamp(skirtRim * (0.32 + 0.48 * (s.onset + s.bands.w * 0.4)) * (1.0 - s.light), 0.0, 0.85));

            col += cRibbon * layerA;
            alpha += layerA * 0.66;
        }

        float edgeFade = smoothstep(0.0, 0.05, s.nx) * smoothstep(0.0, 0.05, 1.0 - s.nx);
        alpha = clamp(alpha * edgeFade * step(0.0, s.dT), 0.0, mix(0.74, 0.58, s.light)) * s.inside;
        return float4(clamp(col / max(alpha, 0.001), 0.0, 1.0), alpha);
    }

    if (style == 6) {
        // tide: dual-layer silky underwater caustics + smooth optical meniscus crest
        if (s.dB < -2.0 || s.dB > 210.0) return float4(0.0);
        float swell = 12.0 + 72.0 * clamp(s.hold * 0.52 + lv * 0.55 + s.onset * 0.30, 0.0, 1.2);
        float env = 0.42 + 0.58 * sin(s.nx * PI_F);

        float w1 = sin(s.nx * 7.2 - s.flow * 1.7) * (5.0 + 18.0 * s.bands.x);
        float w2 = sin(s.nx * 16.5 + s.flow * 2.6 + 1.2) * (2.5 + 11.5 * s.bands.y);
        float w3 = sin(s.nx * 36.0 - s.flow * 4.4) * (1.0 + 7.0 * (s.bands.z + s.bands.w * 0.6));
        float surf1 = (swell + w1 + w2 + w3) * env;
        float surf2 = (swell * 0.78 + sin(s.nx * 5.2 + s.flow * 1.25 + 2.1) * (6.0 + 14.0 * s.bands.x)) * env;

        float in1 = 1.0 - smoothstep(-0.9, 0.9, s.dB - surf1);
        float in2 = 1.0 - smoothstep(-0.9, 0.9, s.dB - surf2);
        float depth = clamp(s.dB / max(surf1, 1.0), 0.0, 1.0);

        float2 cUV = float2(s.nx * 8.5, s.dB * 0.068);
        float caust = (silkyCaustic(cUV, s.flow * 0.85) * 0.68 + silkyCaustic(cUV * 1.85 + float2(3.1, -1.7), -s.flow * 1.15) * 0.48)
                    * (0.45 + 0.95 * (lv + s.bands.z * 0.55));

        float dCrest1 = abs(s.dB - surf1);
        float meniscus = exp(-dCrest1 / (1.35 + 1.8 * lv));
        float subSheen = exp(-max(surf1 - s.dB, 0.0) / (9.0 + 14.0 * (lv + s.onset))) * in1;
        float backCrest = exp(-abs(s.dB - surf2) / 1.8) * 0.35;

        float3 abyss    = mix(float3(0.015, 0.14, 0.26), float3(0.05, 0.32, 0.42), s.light);
        float3 lagoon   = mix(float3(0.04, 0.58, 0.70),  float3(0.02, 0.48, 0.58), s.light);
        float3 causticC = mix(float3(0.32, 0.95, 0.98),  float3(0.00, 0.56, 0.68), s.light);
        float3 crestC   = mix(float3(0.85, 1.0, 0.99),   float3(0.02, 0.32, 0.40), s.light);

        float3 bodyCol = mix(abyss, lagoon, pow(max(depth, 0.0), 1.45))
                       + causticC * caust * (0.42 + 0.58 * depth) * in1
                       + causticC * subSheen * (0.28 + 0.48 * s.onset);
        float3 col = bodyCol * (in1 * 0.44 + in2 * 0.18) + crestC * meniscus * (0.78 + 0.40 * s.onset) + lagoon * backCrest;
        float alpha = clamp(in1 * (0.14 + 0.22 * depth + caust * 0.24 + subSheen * 0.14) + in2 * 0.10 + meniscus * 0.80 + backCrest * 0.40, 0.0, 0.92);
        return float4(clamp(col / max(alpha, 0.001), 0.0, 1.0), alpha * s.inside * step(0.0, s.dB));
    }

    if (style == 7) {
        // sparks: dense glowing ember bed + tapered teardrop sparks + warm bokeh orbs
        if (s.dB < -4.0 || s.dB > 330.0) return float4(0.0);
        float3 col = float3(0.0);
        float alpha = 0.0;
        float surge = clamp(lv * 0.85 + s.onset * 0.55 + (s.bands.y + s.bands.z) * 0.25, 0.0, 1.35);
        float wind = s.flow * 0.65 + s.t * 0.24;

        for (int layer = 0; layer < 4; layer++) {
            if (layer == 3 && s.dB > 95.0) continue;
            float fl = float(layer);
            float cw = layer == 0 ? 46.0 : (layer == 1 ? 22.0 : (layer == 2 ? 15.0 : 9.0));
            float cx = floor((s.px.x - s.rp.x) / cw);
            int count = layer == 0 ? 2 : (layer == 1 ? 3 : (layer == 2 ? 4 : 5));

            for (int dx = -1; dx <= 1; dx++) {
                float cell = cx + float(dx);
                for (int j = 0; j < 5; j++) {
                    if (j >= count) break;
                    float id = cell * 23.17 + float(j) * 8.41 + fl * 101.3;
                    float r1 = hash1(id);
                    float r2 = hash1(id + 13.7);
                    float r3 = hash1(id + 29.3);
                    float r4 = hash1(id + 53.1);

                    float speed = (layer == 0 ? 0.14 : (layer == 1 ? 0.24 : (layer == 2 ? 0.38 : 0.44))) * (0.65 + 0.7 * r1);
                    float ph = fract(wind * speed + r2);
                    float rise = (layer == 0 ? 115.0 : (layer == 1 ? 185.0 : (layer == 2 ? 235.0 : 58.0)))
                               * (0.30 + 0.70 * r4) * (layer == 3 ? (0.35 + 0.85 * clamp(lv * 0.8 + s.hold * 0.4, 0.0, 1.25))
                                                                  : (0.20 + 0.92 * clamp(s.hold * 0.72 + lv * 0.45 + s.onset * 0.38, 0.0, 1.25)));

                    float swayAmp = (layer == 3 ? (5.0 + 11.0 * r3) : (12.0 + 28.0 * r3)) * (0.35 + 0.85 * ph);
                    float swayFreq = 2.6 + 3.8 * r1;
                    float sway = sin(ph * swayFreq + r4 * TAU_F + s.t * 0.55) * swayAmp
                               + cos(ph * swayFreq * 1.9 - r2 * TAU_F + s.t * 0.9) * swayAmp * 0.32;
                    float dSway = cos(ph * swayFreq + r4 * TAU_F + s.t * 0.55) * swayAmp * swayFreq;

                    float x0 = s.rp.x + (cell + 0.10 + 0.80 * r2) * cw;
                    float2 pos = float2(x0 + sway, s.rp.y + s.rs.y - 1.0 - pow(max(ph, 0.0), layer == 3 ? 0.75 : 0.86) * rise);
                    float2 vel = float2(dSway * 0.45, -rise * 0.85);
                    float2 dir = vel / max(length(vel), 1e-4);

                    float lifeEnv = smoothstep(0.0, 0.06, ph) * pow(max(1.0 - ph, 0.0), layer == 3 ? 1.35 : (layer == 2 ? 1.25 : 1.55));
                    float gate = layer == 3
                        ? smoothstep(r3 * 0.75, r3 * 0.75 + 0.28, surge * 0.85 + 0.42)
                        : smoothstep(r3 * 0.88, r3 * 0.88 + 0.30, surge * 0.95 + 0.16);
                    float twinkle = 0.65 + 0.35 * sin(s.t * (10.0 + 18.0 * r1) + id * 3.0);

                    float core = 0.0;
                    float glow = 0.0;
                    float headHot = 0.0;
                    if (layer == 0) {
                        float d = length(s.px - pos);
                        float rad = 3.8 + 4.8 * r4;
                        core = exp(-d * d / (rad * rad)) * 0.32;
                        glow = exp(-d / (rad * 2.4)) * 0.14;
                    } else if (layer == 1) {
                        float d = length(s.px - pos);
                        float rad = (1.1 + 1.15 * r4) * (1.0 - ph * 0.5);
                        core = exp(-d * d / max(rad * rad, 0.55)) * 1.15;
                        glow = exp(-d / (rad * 4.8 + 2.4)) * 0.38;
                        headHot = exp(-d * d / max(rad * rad * 0.38, 0.25));
                    } else if (layer == 2) {
                        float tailLen = (1.6 + 4.2 * clamp(surge + s.onset * 0.5, 0.0, 1.2)) * (1.0 - ph * 0.7);
                        float2 pa = s.px - pos;
                        float2 ba = -dir * tailLen;
                        float h = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-4), 0.0, 1.0);
                        float dTail = length(pa - ba * h);
                        float dHead = length(pa);
                        float rHead = (0.72 + 0.55 * r4) * (1.0 - ph * 0.42);
                        float rAlong = mix(rHead, rHead * 0.18, h);
                        float tailFade = exp(-h * 3.6);
                        core = exp(-dHead * dHead / max(rHead * rHead, 0.28)) * 1.35
                             + exp(-dTail * dTail / max(rAlong * rAlong, 0.14)) * tailFade * 0.55;
                        glow = exp(-dHead / (rHead * 5.2 + 2.0)) * 0.36;
                        headHot = exp(-dHead * dHead / max(rHead * rHead * 0.45, 0.18));
                    } else {
                        float d = length(s.px - pos);
                        float rad = (0.65 + 1.05 * r4) * (1.0 - ph * 0.55);
                        core = exp(-d * d / max(rad * rad, 0.30)) * 1.10;
                        glow = exp(-d / (rad * 4.2 + 1.8)) * 0.34;
                        headHot = exp(-d * d / max(rad * rad * 0.4, 0.18));
                    }

                    float w = (core + glow) * lifeEnv * gate * twinkle;
                    float heat = clamp((1.0 - ph * 0.85) * 0.68 + headHot * 0.48 + s.onset * 0.12, 0.0, 1.0);
                    col += forgeRamp(heat, s.light) * w;
                    alpha += w * (layer == 0 ? 0.50 : (layer == 3 ? 0.72 : 0.82));
                }
            }
        }

        float coalTex = 0.50 + 0.50 * fbm(float2(s.nx * 14.0 - s.t * 0.35, s.dB * 0.06 - s.t * 0.9));
        float hearthH = (7.0 + 24.0 * (lv * 0.55 + s.hold * 0.35 + s.bands.x * 0.4 + s.onset * 0.3)) * (0.65 + 0.55 * coalTex);
        float edgeTaper = smoothstep(0.0, 0.05, s.nx) * smoothstep(0.0, 0.05, 1.0 - s.nx);
        float bedCore = exp(-max(s.dB, 0.0) / max(hearthH * 0.28, 2.0)) * (0.42 + 0.72 * surge) * edgeTaper;
        float bedGlow = exp(-max(s.dB, 0.0) / max(hearthH * 1.5, 9.0)) * (0.16 + 0.32 * (s.hold + 0.4 * coalTex)) * edgeTaper;
        col += forgeRamp(0.32 + 0.52 * bedCore * coalTex, s.light) * (bedCore + bedGlow);
        alpha = clamp(alpha + bedCore * 0.85 + bedGlow * 0.55, 0.0, 1.0);

        float3 outCol = col / max(alpha, 0.001);
        outCol = outCol / (1.0 + outCol * 0.24);
        return float4(clamp(outCol, 0.0, 1.0), alpha * s.inside);
    }

    if (style == 8) {
        // orbit: full-perimeter kinetic shockwaves launching from bottom-center to collide at top
        float trackW = 10.0 + 36.0 * (lv + s.onset * 0.4);
        if (abs(s.sd) > trackW * 1.8) return float4(0.0);

        float p = perimeterSym(s.rel, s.hf);
        float speed = s.flow * 0.55 + s.t * 0.12;
        float pulse = 0.0;
        float head = 0.0;
        for (int k = 0; k < 3; k++) {
            float fk = float(k);
            float pos = fract(speed * (1.0 + fk * 0.23) + fk * 0.333);
            float behind = pos - p;
            if (behind < -0.5) behind += 1.0;
            if (behind >  0.5) behind -= 1.0;
            float tailLen = 0.06 + 0.24 * clamp(lv * 0.9 + s.hold * 0.35 + s.onset * 0.4, 0.0, 1.2);
            float inTail = behind >= 0.0 ? exp(-behind / tailLen) : exp(behind / 0.012);
            float bandBoost = k == 0 ? (0.4 + s.bands.x * 0.9) : (k == 1 ? (0.25 + s.bands.y * 0.9) : (0.15 + s.bands.z * 0.95));
            pulse += inTail * bandBoost * (0.25 + 0.85 * lv + 0.5 * s.onset);
            head = max(head, exp(-abs(behind) / 0.012) * (0.35 + 0.85 * lv));
        }

        float botSpark = exp(-p / 0.04) * (0.25 + 0.95 * s.onset + 0.45 * lv);
        float topClash = exp(-(1.0 - p) / 0.04) * (0.2 + 0.75 * s.hold);

        float rail = exp(-abs(s.sd) / (1.1 + 1.5 * lv)) * (0.18 + 0.35 * lv);
        float beamCore = exp(-abs(s.sd) / (1.3 + 2.4 * lv)) * pulse;
        float beamBloom = exp(-abs(s.sd) / (7.0 + 18.0 * lv)) * pulse * 0.38;
        float nodeFlare = exp(-abs(s.sd) / (3.0 + 9.0 * lv)) * (botSpark + topClash) * 0.7;

        float a = clamp(rail + beamCore + beamBloom + nodeFlare, 0.0, 1.0);
        float3 cTrack = themeTriBlend(p * 0.85 - s.t * 0.12, s.acc, s.sec, s.hi);
        float3 col = mix(cTrack, float3(1.0), clamp((head + botSpark * 0.7) * 0.75 * (1.0 - s.light * 0.5), 0.0, 1.0));
        return float4(col, a);
    }

    if (style == 9) {
        // prism: refined cut-crystal optical bevel with RGB chromatic dispersion
        float bandW = 5.0 + 18.0 * clamp(lv * 0.8 + s.onset * 0.45 + s.bands.z * 0.25, 0.0, 1.25);
        if (s.dIn > bandW * 2.3 || s.dOut > 12.0) return float4(0.0);

        float perim = perimeterSym(s.rel, s.hf);
        float disp = 0.0045 + 0.011 * (lv + s.bands.w * 0.6 + s.onset * 0.45);

        float rC = prismField(perim - disp, s.dIn, s.flow, s.bands, lv);
        float gC = prismField(perim,        s.dIn, s.flow, s.bands, lv);
        float bC = prismField(perim + disp, s.dIn, s.flow, s.bands, lv);

        float fallIn  = s.inside * exp(-s.dIn / max(bandW * 0.44, 2.2));
        float fallOut = (1.0 - s.inside) * exp(-s.dOut / (2.5 + 4.5 * lv)) * 0.45;
        float bevelRim = exp(-abs(s.sd) / (1.05 + 1.25 * lv));

        float glintR = pow(0.5 + 0.5 * sin((perim - disp * 1.4) * TAU_F * 4.0 - s.flow * 2.5), 12.0);
        float glintG = pow(0.5 + 0.5 * sin(perim * TAU_F * 4.0 - s.flow * 2.5), 12.0);
        float glintB = pow(0.5 + 0.5 * sin((perim + disp * 1.4) * TAU_F * 4.0 - s.flow * 2.5), 12.0);

        float3 caustic = float3(rC, gC, bC);
        if (s.light > 0.5) {
            caustic = mix(caustic, float3(0.08, 0.32, 0.68) * rC + float3(0.62, 0.14, 0.52) * bC + float3(0.05, 0.48, 0.46) * gC, 0.55);
        }
        float3 causticRGB = caustic * (fallIn * 0.72 + fallOut * 0.35);
        float3 rimRGB = (float3(0.75, 0.82, 0.92) * 0.24 + float3(glintR, glintG, glintB) * (0.65 + 0.75 * lv)) * bevelRim;
        float3 col = causticRGB + rimRGB;

        float alpha = clamp(max(max(col.r, col.g), col.b) * 0.76 + bevelRim * 0.22, 0.0, 0.76);
        return float4(clamp(col / max(alpha, 0.001), 0.0, 1.0), alpha);
    }

    if (style == 10) {
        // opal: thin-film liquid pearl / anodized titanium optical interference bezel
        float bandW = 10.0 + 34.0 * clamp(lv * 0.85 + s.onset * 0.45, 0.0, 1.3);
        const float outerLimit = 18.0;
        if (s.dIn > bandW * 2.2 || s.dOut > outerLimit) return float4(0.0);

        float p = perimeterSym(s.rel, s.hf);
        float film = 2.4 * p + s.flow * 0.45
                   + 0.85 * sin(p * TAU_F * 2.0 - s.flow * 1.4) * (0.3 + s.bands.x)
                   + 0.65 * sin(p * TAU_F * 5.0 + s.flow * 2.2) * (0.2 + s.bands.y)
                   + 0.50 * sin(p * TAU_F * 9.0 - s.flow * 3.1) * s.bands.z
                   + s.dIn * 0.055;

        float3 irid = 0.56 + 0.44 * cos(film * 2.6 + float3(0.0, 2.094, 4.188));
        float spec = pow(0.5 + 0.5 * sin(p * TAU_F * 3.0 - s.flow * 2.1 + s.bands.w * 2.5), 6.0);
        float3 pearl = mix(irid, float3(0.98, 0.97, 1.0), (0.28 + 0.45 * spec) * (1.0 - s.light * 0.55));
        if (s.light > 0.5) pearl = mix(pearl, pearl * 0.72, 0.45);

        float rim = exp(-abs(s.sd) / (1.5 + 2.2 * lv));
        float innerWash = s.inside * exp(-s.dIn / max(bandW * 0.42, 3.0)) * (0.24 + 0.62 * (lv + s.onset * 0.45));
        float outerWash = (1.0 - s.inside) * exp(-s.dOut / (4.5 + 7.5 * lv)) * (0.20 + 0.45 * lv);
        float outerFade = 1.0 - smoothstep(outerLimit - 6.0, outerLimit, s.dOut);
        return float4(pearl, clamp(rim * (0.72 + 0.28 * s.onset) + innerWash + outerWash, 0.0, 0.95) * outerFade);
    }

    if (style == 11) {
        // notch: flush top-bezel smoked-glass CRT notch with concave fillets + real waveform
        float hw = 58.0;
        float h  = 28.0;
        float br = 11.0;
        float earR = 7.0;
        float2 p = float2(s.px.x - (s.rp.x + s.hf.x), s.dT);
        if (abs(p.x) > hw + earR + 18.0 || p.y < -2.0 || p.y > h + 18.0) return float4(0.0);

        float dRaw = sdNotchBody(p, hw, h, br, earR);
        float dNotch = max(dRaw, -p.y);

        float glass = (1.0 - smoothstep(-0.6, 0.6, dNotch)) * step(0.0, p.y);
        float rimLine = exp(-abs(dRaw) / 0.95) * smoothstep(0.0, 2.2, p.y) * 0.52;
        float outerHalo = exp(-max(dRaw, 0.0) / 6.0) * (0.09 + 0.22 * lv) * step(0.0, dRaw) * step(0.0, p.y);

        float cy = p.y - 13.5;
        float2 dLamp = float2(p.x - (-41.0), cy);
        float lampR = 2.2 + 0.55 * lv;
        float lampDot = 1.0 - smoothstep(lampR - 0.5, lampR + 0.5, length(dLamp));
        float lampGlow = exp(-length(dLamp) / (3.6 + 3.8 * lv)) * (0.35 + 0.55 * lv);

        float wx = (p.x - (-30.0)) / 78.0;
        float inWave = smoothstep(0.0, 0.06, wx) * (1.0 - smoothstep(0.94, 1.0, wx)) * glass;

        float axis = (1.0 - smoothstep(0.25, 0.75, abs(cy))) * 0.15 * inWave;
        float gx = abs(fract(wx * 6.0 + 0.5) - 0.5) * (78.0 / 6.0);
        float ticks = (1.0 - smoothstep(0.25, 0.75, gx)) * step(abs(cy), 2.0) * 0.22 * inWave;

        float waveEnv = pow(max(sin(clamp(wx, 0.0, 1.0) * PI_F), 0.0), 0.28);
        float amp = 10.5 * clamp(0.18 + 1.05 * (lv + s.onset * 0.25), 0.0, 1.15);
        float eps = 0.85 / 78.0;

        float y0 = -sampleWave(wx, u) * amp * waveEnv;
        float yL = -sampleWave(max(wx - eps, 0.0), u) * amp * waveEnv;
        float yR = -sampleWave(min(wx + eps, 1.0), u) * amp * waveEnv;

        float slope = (yR - yL) / (2.0 * eps * 78.0);
        float perpD = abs(cy - y0) / sqrt(1.0 + slope * slope);
        float velBright = 1.0 / pow(1.0 + slope * slope * 0.35, 0.28);

        float traceCore = exp(-perpD * perpD / 0.70) * (1.15 * velBright + 0.25) * inWave;
        float traceBloom = exp(-perpD / 3.2) * 0.30 * (0.45 + 0.85 * lv) * inWave;
        float traceHot = exp(-perpD * perpD / 0.36) * (0.60 + 0.55 * velBright) * inWave;

        float3 phosphor = mix(float3(0.20, 0.98, 0.60), float3(0.02, 0.55, 0.32), s.light);
        float3 coreCol  = mix(phosphor, float3(0.94, 1.0, 0.96), clamp(traceHot * 0.88 * (1.0 - s.light * 0.65), 0.0, 1.0));
        float3 lampCol  = float3(1.0, 0.28, 0.22);
        float3 notchBg  = mix(float3(0.022, 0.032, 0.030), float3(0.92, 0.96, 0.94), s.light);

        float bgA = glass * mix(0.90, 0.92, s.light);
        float traceA = clamp(traceCore + traceBloom, 0.0, 1.0);
        float lampA = clamp(lampDot + lampGlow, 0.0, 1.0) * glass;

        float3 rgb = notchBg * bgA
                   + phosphor * (axis + ticks + rimLine * 0.55 + outerHalo * 0.85)
                   + coreCol * traceA * 1.15
                   + mix(lampCol, float3(1.0, 0.78, 0.72), lampDot * 0.35) * lampA;

        float outA = clamp(max(bgA, rimLine + outerHalo) + traceA * 0.45 + lampA * 0.35, 0.0, 1.0) * s.inside;
        return float4(clamp(rgb / max(outA, 0.001), 0.0, 1.0), outA);
    }

    if (style == 12) {
        // lissajous: compact corner X-Y cathode-ray phase portrait
        float boxR = 54.0;
        float2 center = float2(s.rp.x + s.rs.x - boxR - 18.0, s.rp.y + s.rs.y - boxR - 18.0);
        float2 p = s.px - center;
        float rDist = length(p);
        if (rDist > boxR + 18.0) return float4(0.0);

        float disc = 1.0 - smoothstep(boxR - 0.8, boxR + 0.8, rDist);
        float bezel = exp(-abs(rDist - boxR) / 1.1) * 0.42;
        float innerRing = exp(-abs(rDist - boxR * 0.55) / 0.8) * 0.12 * disc;
        float crossX = (1.0 - smoothstep(0.3, 0.9, abs(p.y))) * step(abs(p.x), boxR - 4.0) * 0.12;
        float crossY = (1.0 - smoothstep(0.3, 0.9, abs(p.x))) * step(abs(p.y), boxR - 4.0) * 0.12;

        float minD = 999.0;
        float accum = 0.0;
        float2 prev = lissajousPt(0.0, s.flow, s.bands, lv, s.onset, boxR - 6.0);
        for (int i = 1; i <= 44; i++) {
            float st = TAU_F * float(i) / 44.0;
            float2 cur = lissajousPt(st, s.flow, s.bands, lv, s.onset, boxR - 6.0);
            float d = sdSegment(p, prev, cur);
            float velBoost = clamp(6.0 / max(length(cur - prev), 1.2), 0.45, 1.8);
            minD = min(minD, d);
            accum += (exp(-d * d / 1.35) * 0.55 * velBoost + exp(-d / 5.5) * 0.055) * (0.55 + 0.45 * float(i) / 44.0);
            prev = cur;
        }

        float core = exp(-minD * minD / 0.85);
        float traceA = clamp(accum * (0.90 + 0.10 * sin(p.y * PI_F)), 0.0, 1.0) * disc;
        float3 phosphor = mix(float3(0.22, 0.98, 0.62), float3(0.02, 0.56, 0.34), s.light);
        float3 coreCol  = mix(phosphor, float3(0.90, 1.0, 0.94), core * 0.85 * (1.0 - s.light * 0.65));
        float3 lensBg   = mix(float3(0.03, 0.05, 0.045), float3(0.92, 0.95, 0.94), s.light);

        float bgA = disc * mix(0.62, 0.72, s.light);
        float gridA = bezel + innerRing + crossX + crossY;
        float3 rgb = lensBg * bgA + phosphor * gridA * 0.75 + coreCol * traceA * 1.15;
        float outA = clamp(max(bgA, gridA) + traceA * 0.65, 0.0, 1.0) * s.inside;
        return float4(clamp(rgb / max(outA, 0.001), 0.0, 1.0), outA);
    }

    if (style == 13) {
        // orb: corner sphere with three rotating audio ribbons
        float baseR = 20.0 + 3.0 * clamp(lv * 0.65 + s.onset * 0.35, 0.0, 1.1);
        float2 center = float2(s.rp.x + s.rs.x - 36.0, s.rp.y + s.rs.y - 36.0);
        float2 p = s.px - center;
        float r = length(p);
        const float outerLimit = 20.0;
        if (r > baseR + outerLimit) return float4(0.0);

        float d = r - baseR;
        float sphere = 1.0 - smoothstep(-0.65, 0.65, d);
        float rimLine = exp(-abs(d) / 1.0) * 0.55;
        float halo = exp(-max(d, 0.0) / (5.0 + 9.0 * lv)) * (0.14 + 0.38 * lv);

        float2 uv = p / max(baseR, 1.0);
        float nz = sqrt(max(0.0, 1.0 - dot(uv, uv)));
        float3 N = normalize(float3(uv.x, -uv.y, nz));
        float fresnel = pow(max(1.0 - nz, 0.0), 2.8);

        float3 ribbons = float3(0.0);
        for (int k = 0; k < 3; k++) {
            float fk = float(k);
            float ang = s.flow * (0.45 + 0.18 * fk) * (k == 1 ? -1.0 : 1.0) + fk * 1.05;
            float2x2 rot = float2x2(float2(cos(ang), -sin(ang)), float2(sin(ang), cos(ang)));
            float2 q = rot * uv;
            float band = k == 0 ? s.bands.x : (k == 1 ? s.bands.y : (s.bands.z * 0.7 + s.bands.w * 0.5));
            float waveY = sin(q.x * (2.6 + fk * 1.2) - s.flow * (1.8 + fk * 0.7))
                        * (0.16 + 0.44 * clamp(band + lv * 0.35, 0.0, 1.1)) * (1.0 - q.x * q.x * 0.65);
            float dist = abs(q.y - waveY);
            float w = exp(-dist * dist / (0.018 + 0.025 * lv)) * (0.55 + 0.65 * (lv + band * 0.5))
                    + exp(-dist / 0.24) * 0.28 * (0.35 + lv);
            float3 rCol = k == 0 ? s.acc : (k == 1 ? s.sec : s.hi);
            ribbons += rCol * w;
        }

        float3 glassBg = mix(float3(0.03, 0.035, 0.055), float3(0.92, 0.94, 0.97), s.light);
        float specTop = pow(max(dot(N, normalize(float3(-0.38, 0.66, 0.64))), 0.0), 38.0);
        float3 rimCol = mix(s.acc, float3(1.0), 0.52);

        float3 orbCol = glassBg + ribbons * 0.95 + rimCol * fresnel * (0.52 + 0.35 * lv) + float3(1.0) * specTop * 0.95;
        orbCol = orbCol / (1.0 + orbCol * 0.28);

        float3 col = orbCol * sphere + rimCol * (rimLine * 0.7 + halo);
        float a = clamp(max(sphere * 0.92, rimLine) + halo, 0.0, 1.0) * s.inside;
        float outerFade = 1.0 - smoothstep(outerLimit - 6.0, outerLimit, d);
        return float4(clamp(col / max(a, 0.001), 0.0, 1.0), a * outerFade);
    }

    if (style == 14) {
        // spectra: bottom-edge level bars with peak-hold dots
        // Cubic waveform overshoot can put the dot's outer antialiasing edge at 64.722 points.
        if (s.dB < -1.0 || s.dB > 65.0) return float4(0.0);
        float pitch = 5.0;
        float localX = s.px.x - s.rp.x;
        float idx = floor(localX / pitch);
        float fx = localX - idx * pitch;
        float pin = smoothstep(0.6, 1.2, fx) * (1.0 - smoothstep(2.4, 3.0, fx));
        if (pin < 0.01) return float4(0.0);

        float uPos = clamp((idx + 0.5) * pitch / max(s.rs.x, 1.0), 0.0, 1.0);
        float distCenter = abs(uPos - 0.5) * 2.0;
        float bEnergy;
        if (distCenter < 0.30)      bEnergy = mix(s.bands.x, s.bands.y, distCenter / 0.30);
        else if (distCenter < 0.62) bEnergy = mix(s.bands.y, s.bands.z, (distCenter - 0.30) / 0.32);
        else                        bEnergy = mix(s.bands.z, s.bands.w, (distCenter - 0.62) / 0.38);

        float fineMod = 0.65 + 0.35 * abs(sampleWave(uPos, u)) + 0.22 * sin(idx * 0.9 - s.flow * 3.5);
        float env = smoothstep(0.0, 0.06, uPos) * smoothstep(0.0, 0.06, 1.0 - uPos) * (1.0 - 0.25 * distCenter);
        float barH = (2.5 + (28.0 * bEnergy + 10.0 * s.onset) * fineMod * clamp(0.25 + lv * 0.95, 0.0, 1.2)) * env;
        float holdH = (3.5 + 31.0 * clamp(s.hold * 0.8 + bEnergy * 0.35, 0.0, 1.1) * (0.7 + 0.3 * sin(idx * 0.7))) * env;
        holdH = max(holdH, barH + 1.5);

        float inBar = (1.0 - smoothstep(barH - 0.6, barH + 0.6, s.dB)) * step(1.5, s.dB);
        float peakDot = (1.0 - smoothstep(0.4, 1.1, abs(s.dB - holdH))) * step(0.06, s.hold);

        float yFrac = clamp(s.dB / max(barH, 1.0), 0.0, 1.0);
        float3 baseCol = mix(s.sec, s.acc, yFrac);
        float3 tipCol  = mix(s.hi, float3(1.0), 0.35 * (1.0 - s.light));
        float3 col = mix(baseCol, tipCol, smoothstep(0.65, 1.0, yFrac));
        col = mix(col, tipCol, peakDot);

        float a = pin * clamp(inBar * (0.35 + 0.58 * yFrac) + peakDot * 0.85, 0.0, 0.95) * s.inside;
        return float4(col, a);
    }

    if (style == 15) {
        // halftone: tight inside-window architectural dot-matrix rim
        float pitch = 6.5;
        float2 local = s.px - s.rp;
        float2 cell = floor(local / pitch);
        float2 center = (cell + 0.5) * pitch;
        float2 cellPx = s.rp + center;

        float2 cellRel = cellPx - (s.rp + s.hf);
        float cellSd = sdRoundedBox(cellRel, s.hf, s.cr);
        float dInCell = -cellSd;
        float maxReach = 6.0 + 18.0 * clamp(lv * 0.85 + s.onset * 0.45, 0.0, 1.2);
        if (dInCell < 2.0 || dInCell > maxReach + 8.0) return float4(0.0);

        float perim = perimeterSym(cellRel, s.hf);
        float wave = 0.50
            + 0.28 * sin(perim * TAU_F * 3.0 - s.flow * 2.6) * (0.25 + s.bands.x)
            + 0.24 * sin(perim * TAU_F * 7.0 + s.flow * 3.8) * (0.20 + s.bands.y)
            + 0.20 * sin(perim * TAU_F * 13.0 - s.flow * 5.4) * s.bands.z
            + 0.14 * sin(perim * TAU_F * 21.0 + s.flow * 7.2) * s.bands.w;
        float reach = 4.5 + maxReach * clamp(wave, 0.18, 1.25);
        float intensity = (1.0 - smoothstep(2.0, reach + 4.5, dInCell)) * (0.25 + 0.75 * clamp(lv * 0.9 + s.onset * 0.4, 0.0, 1.1));
        if (intensity < 0.04) return float4(0.0);

        float r = mix(0.42, 1.65, pow(max(intensity, 0.0), 0.95));
        float dotMask = 1.0 - smoothstep(r - 0.48, r + 0.42, length(local - center));
        float hot = smoothstep(0.55, 0.80, intensity + s.onset * 0.22);
        float3 ink = mix(float3(0.78, 0.82, 0.90), float3(0.14, 0.16, 0.20), s.light);
        float3 punch = mix(float3(1.0, 0.36, 0.14), s.acc, 0.45);
        float3 col = mix(ink, punch, hot);

        float alpha = dotMask * mix(0.12, 0.66, pow(max(intensity, 0.0), 0.75));
        return float4(col, alpha * s.inside);
    }

    // style == 16: tesla: forked Lichtenberg plasma filaments around the window perimeter
    float maxJump = 10.0 + 48.0 * clamp(lv * 0.85 + s.onset * 0.75 + s.bands.w * 0.4, 0.0, 1.4);
    if (abs(s.sd) > maxJump * 1.9 + 18.0) return float4(0.0);

    float perim = perimeterSym(s.rel, s.hf);
    float snapT = floor(s.t * 18.0) * 0.17 + s.flow * 0.35;
    float smoothT = s.flow * 1.4;

    float arcA = 0.0;
    float coreHot = 0.0;
    for (int k = 0; k < 3; k++) {
        float fk = float(k);
        float freq = k == 0 ? 11.0 : (k == 1 ? 21.0 : 38.0);
        float tk = k == 2 ? snapT * 1.7 : mix(smoothT, snapT, 0.55);
        float n = ridgedFbm(float2(perim * freq + fk * 7.3, tk + fk * 3.1));
        float signedDisp = (n - 0.55) * 2.2;
        float amp = (k == 2 ? (4.0 + 34.0 * (s.bands.w + s.onset)) : (2.5 + maxJump * (k == 0 ? 0.95 : 0.65)));
        float targetSd = -abs(signedDisp) * amp + (signedDisp > 0.45 ? signedDisp * amp * 0.35 : 0.0);
        float d = abs(s.sd - targetSd);

        float vis = k == 0 ? (0.35 + 0.95 * lv + 0.6 * s.onset)
                  : (k == 1 ? (0.15 + 0.85 * (s.bands.y + s.bands.z) * 0.6 + 0.5 * s.onset)
                            : clamp(s.bands.w * 1.1 + s.onset * 0.9 - 0.12, 0.0, 1.2));

        float core = exp(-d * d / (k == 2 ? 0.65 : 1.1)) * vis;
        float glow = exp(-d / (4.5 + 8.0 * lv)) * 0.28 * vis;
        arcA += core + glow;
        coreHot = max(coreHot, core);
    }

    float ozone = exp(-abs(s.sd) / (2.0 + 5.0 * lv)) * (0.22 + 0.42 * lv);
    float totalA = clamp(arcA + ozone, 0.0, 1.0);
    float3 violet = mix(float3(0.45, 0.32, 1.0), float3(0.28, 0.14, 0.78), s.light);
    float3 cyan   = mix(float3(0.32, 0.88, 1.0), float3(0.05, 0.48, 0.85), s.light);
    float3 col = mix(violet, cyan, clamp(arcA * 0.7, 0.0, 1.0));
    col = mix(col, float3(0.96, 0.99, 1.0), clamp(coreHot * 0.88 * (1.0 - s.light * 0.6), 0.0, 1.0));
    return float4(col, totalA);
}

fragment float4 fragment_edge_glow(VertexOut in [[stage_in]], constant Uniforms &u [[buffer(0)]]) {
    float2 res = max(u.resolution, float2(1.0));
    float2 px = in.uv * res;

    bool hasRect = u.rect.z > 16.0 && u.rect.w > 16.0;
    float2 rectPos = hasRect ? u.rect.xy : float2(0.0);
    float2 rectSize = hasRect ? u.rect.zw : res;
    float2 rectHalf = max(rectSize * 0.5, float2(1.0));
    float2 rel = px - (rectPos + rectHalf);

    float cornerR = clamp(u.radius, 0.0, min(rectHalf.x, rectHalf.y) * 0.25);
    float sd = sdRoundedBox(rel, rectHalf, cornerR);

    float nx = clamp((px.x - rectPos.x) / max(rectSize.x, 1.0), 0.0, 1.0);
    float ny = clamp((px.y - rectPos.y) / max(rectSize.y, 1.0), 0.0, 1.0);

    float angle = atan2(rel.y / rectHalf.y, rel.x / rectHalf.x);
    float level = clamp(u.level, 0.0, 1.0);
    float4 bands = clamp(u.bands, float4(0.0), float4(1.0));
    float t = u.time;

    int style = int(floor(u.style + 0.5));
    if (style >= 1) {
        Shape s;
        s.px = px; s.rp = rectPos; s.rs = rectSize; s.hf = rectHalf; s.rel = rel;
        s.sd = sd;
        s.inside = 1.0 - smoothstep(-0.5, 0.5, sd);
        s.nx = nx;
        s.dB = (rectPos.y + rectSize.y) - px.y;
        s.dT = px.y - rectPos.y;
        s.dIn = max(-sd, 0.0);
        s.dOut = max(sd, 0.0);
        s.cr = cornerR;
        s.lv = level; s.t = t;
        s.hold = clamp(u.extra.x, 0.0, 1.0);
        s.light = u.extra.y;
        s.onset = clamp(u.extra.z, 0.0, 1.0);
        s.flow = u.extra.w;
        float2 gap = min(rectPos, res - rectPos - rectSize);
        s.room = min(gap.x, gap.y);
        s.bands = bands;
        s.acc = u.accent.rgb;
        s.sec = u.secondary.rgb;
        s.hi = u.highlight.rgb;
        float4 c = shapeStyle(style, s, u);
        float a = clamp(c.a, 0.0, 1.0) * u.opacity;
        return float4(clamp(c.rgb, 0.0, 1.0) * a, a);
    }

    float wave1 = 0.5 + 0.5 * sin(angle * 2.0 - t * 2.0);
    float wave2 = 0.5 + 0.5 * sin(angle * 5.0 + t * 2.6 + 1.1);
    float organic = wave1 * 0.60 + wave2 * 0.40;

    float dIn = max(-sd, 0.0);
    float dOut = max(sd, 0.0);
    float insideMask = step(sd, 0.0);
    float outsideMask = 1.0 - insideMask;

    float vertWeight = mix(0.38, 1.85, pow(max(ny, 0.0), 1.7));
    float innerBase = mix(18.0, 52.0, level) * vertWeight;
    float outerBase = mix(8.0, 18.0, level) * mix(0.55, 1.30, ny);

    float innerWidth = innerBase * (0.72 + 0.42 * organic);
    float outerWidth = outerBase * (0.78 + 0.30 * wave1);

    float innerBloom = insideMask
        * exp(-dIn / max(innerWidth * 0.40, 1.0))
        * (1.0 - smoothstep(0.0, innerWidth * 2.2, dIn))
        * 0.58;

    float outerHalo = outsideMask
        * exp(-dOut / max(outerWidth * 0.45, 1.0))
        * (1.0 - smoothstep(0.0, outerWidth * 1.85, dOut))
        * 0.62;

    float rimSpread = mix(2.0, 3.8, level);
    float rimWeight = mix(0.45, 1.10, pow(max(ny, 0.0), 1.25));
    float rim = exp(-abs(sd) / rimSpread) * (0.82 + 0.18 * wave2) * rimWeight;

    float dBottom = max((rectPos.y + rectSize.y) - px.y, 0.0);
    float reachScale = 1.15;

    float hBack = soundwaveHeight(nx, t * 0.92, bands, level, 0.85, 0.0, reachScale * 1.08);
    float hMid  = soundwaveHeight(nx, t * 1.12, bands, level, 1.18, 2.1, reachScale * 0.88);
    float hFore = soundwaveHeight(nx, t * 1.34, bands, level, 1.55, 4.3, reachScale * 0.68);

    float crestBack = insideMask * exp(-abs(dBottom - hBack) / mix(3.2, 5.2, level)) * 0.55;
    float fillBack  = insideMask * (1.0 - smoothstep(max(hBack * 0.25, 0.0), hBack + 14.0, dBottom)) * exp(-dBottom / max(hBack * 0.85, 18.0)) * 0.42;

    float crestMid  = insideMask * exp(-abs(dBottom - hMid) / mix(2.4, 4.0, level)) * 0.78;
    float fillMid   = insideMask * (1.0 - smoothstep(max(hMid * 0.20, 0.0), hMid + 10.0, dBottom)) * exp(-dBottom / max(hMid * 0.75, 14.0)) * 0.45;

    float crestFore = insideMask * exp(-abs(dBottom - hFore) / mix(1.8, 3.0, level)) * 0.95;
    float fillFore  = insideMask * (1.0 - smoothstep(0.0, hFore + 7.0, dBottom)) * exp(-dBottom / max(hFore * 0.65, 10.0)) * 0.40;

    float3 cAccent = u.accent.rgb;
    float3 cSecond = u.secondary.rgb;
    float3 cHigh   = u.highlight.rgb;

    float3 colBack  = mix(cSecond, cAccent, 0.35 + 0.35 * sin(nx * PI_F - t * 0.5));
    float3 colMid   = mix(cAccent, cHigh, 0.30 + 0.25 * wave1);
    float3 colFore  = mix(cHigh, float3(1.0), 0.34);
    float3 colFrame = themeTriBlend(nx * 0.65 + (1.0 - ny) * 0.25 - t * 0.10, cAccent, cSecond, cHigh);
    float3 rimCol   = mix(mix(colFrame, cHigh, 0.45), float3(1.0), 0.36);

    float3 accum = float3(0.0);
    float alpha = 0.0;

    float wFrame = clamp(innerBloom + outerHalo + rim * 0.78, 0.0, 1.0);
    float3 frameRGB = mix(colFrame, rimCol, clamp(rim * 0.85, 0.0, 1.0));
    accum += frameRGB * wFrame;
    alpha = max(alpha, wFrame);

    float wBack = clamp(fillBack + crestBack, 0.0, 1.0);
    accum += mix(colBack, cHigh, crestBack * 0.45) * wBack * 0.85;
    alpha = clamp(alpha + wBack * 0.62, 0.0, 1.0);

    float wMid = clamp(fillMid + crestMid, 0.0, 1.0);
    accum += mix(colMid, float3(1.0), crestMid * 0.30) * wMid * 0.90;
    alpha = clamp(alpha + wMid * 0.68, 0.0, 1.0);

    float wFore = clamp(fillFore + crestFore, 0.0, 1.0);
    accum += mix(colFore, float3(1.0), crestFore * 0.45) * wFore;
    alpha = clamp(alpha + wFore * 0.78, 0.0, 1.0);

    float3 finalCol = accum / max(alpha, 0.001);
    finalCol = finalCol / (float3(1.0) + finalCol * 0.28);
    finalCol = clamp(finalCol * 1.18, 0.0, 1.0);

    float outAlpha = clamp(alpha, 0.0, 1.0) * u.opacity;
    return float4(finalCol * outAlpha, outAlpha);
}
