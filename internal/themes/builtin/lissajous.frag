// Lissajous: compact corner X-Y cathode-ray phase portrait.
vec2 lissajousPt(float s, float flow, vec4 b, float lv, float onset, float R) {
    float wx = 2.0 + floor(b.y * 2.0 + 0.3);
    float wy = 3.0 + floor(b.z * 2.0 + 0.3);
    float phX = flow * 1.65;
    float phY = flow * 2.15 + 1.1 + b.z * 1.4;
    float rMod = 0.24 + 0.72 * clamp(lv * 0.85 + onset * 0.35 + (b.x + b.y) * 0.22, 0.0, 1.1);
    float x = sin(s * wx + phX) * (0.72 + 0.28 * b.x) + 0.28 * sin(s * (wx * 2.0 + 1.0) - phY) * b.z;
    float y = sin(s * wy + phY) * (0.72 + 0.28 * b.y) + 0.26 * cos(s * (wy * 2.0 - 1.0) + phX) * b.w;
    float jitter = sin(s * 23.0 + flow * 18.0) * 0.10 * b.w;
    return vec2(x + jitter, y - jitter) * R * rMod * 0.78;
}

vec4 render(Shape s) {
    float lv = s.lv;
    float boxR = 54.0;
    vec2 center = vec2(s.rp.x + s.rs.x - boxR - 18.0, s.rp.y + s.rs.y - boxR - 18.0);
    vec2 p = s.px - center;
    float rDist = length(p);
    if (rDist > boxR + 18.0) return vec4(0.0);

    float disc = 1.0 - smoothstep(boxR - 0.8, boxR + 0.8, rDist);
    float bezel = exp(-abs(rDist - boxR) / 1.1) * 0.42;
    float innerRing = exp(-abs(rDist - boxR * 0.55) / 0.8) * 0.12 * disc;
    float crossX = (1.0 - smoothstep(0.3, 0.9, abs(p.y))) * step(abs(p.x), boxR - 4.0) * 0.12;
    float crossY = (1.0 - smoothstep(0.3, 0.9, abs(p.x))) * step(abs(p.y), boxR - 4.0) * 0.12;

    float minD = 999.0;
    float accum = 0.0;
    vec2 prev = lissajousPt(0.0, s.flow, s.bands, lv, s.onset, boxR - 6.0);
    for (int i = 1; i <= 44; i++) {
        float st = TAU * float(i) / 44.0;
        vec2 cur = lissajousPt(st, s.flow, s.bands, lv, s.onset, boxR - 6.0);
        float d = sdSegment(p, prev, cur);
        float velBoost = clamp(6.0 / max(length(cur - prev), 1.2), 0.45, 1.8);
        minD = min(minD, d);
        accum += (exp(-d * d / 1.35) * 0.55 * velBoost + exp(-d / 5.5) * 0.055) * (0.55 + 0.45 * float(i) / 44.0);
        prev = cur;
    }

    float core = exp(-minD * minD / 0.85);
    float traceA = clamp(accum * (0.90 + 0.10 * sin(p.y * PI)), 0.0, 1.0) * disc;
    vec3 phosphor = mix(vec3(0.22, 0.98, 0.62), vec3(0.02, 0.56, 0.34), s.light);
    vec3 coreCol  = mix(phosphor, vec3(0.90, 1.0, 0.94), core * 0.85 * (1.0 - s.light * 0.65));
    vec3 lensBg   = mix(vec3(0.03, 0.05, 0.045), vec3(0.92, 0.95, 0.94), s.light);

    float bgA = disc * mix(0.62, 0.72, s.light);
    float gridA = bezel + innerRing + crossX + crossY;
    vec3 rgb = lensBg * bgA + phosphor * gridA * 0.75 + coreCol * traceA * 1.15;
    float outA = clamp(max(bgA, gridA) + traceA * 0.65, 0.0, 1.0) * s.inside;
    return vec4(clamp(rgb / max(outA, 0.001), 0.0, 1.0), outA);
}
