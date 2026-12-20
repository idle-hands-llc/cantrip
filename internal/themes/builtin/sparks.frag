// Sparks: dense glowing ember bed, tapered teardrop sparks, and warm bokeh orbs.
vec3 forgeRamp(float heat, float light) {
    vec3 cDark = mix(
        mix(vec3(0.76, 0.05, 0.01), vec3(1.0, 0.28, 0.02), smoothstep(0.0, 0.48, heat)),
        mix(vec3(1.0, 0.64, 0.08), vec3(1.0, 0.95, 0.80), smoothstep(0.80, 1.0, heat)),
        smoothstep(0.42, 0.92, heat)
    );
    vec3 cLight = mix(vec3(0.65, 0.06, 0.01), vec3(0.96, 0.36, 0.0), smoothstep(0.0, 0.9, heat));
    return mix(cDark, cLight, light);
}

vec4 render(Shape s) {
    float lv = s.lv;
    if (s.dB < -4.0 || s.dB > 330.0) return vec4(0.0);
    vec3 col = vec3(0.0);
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
                float sway = sin(ph * swayFreq + r4 * TAU + s.t * 0.55) * swayAmp
                           + cos(ph * swayFreq * 1.9 - r2 * TAU + s.t * 0.9) * swayAmp * 0.32;
                float dSway = cos(ph * swayFreq + r4 * TAU + s.t * 0.55) * swayAmp * swayFreq;

                float x0 = s.rp.x + (cell + 0.10 + 0.80 * r2) * cw;
                vec2 pos = vec2(x0 + sway, s.rp.y + s.rs.y - 1.0 - pow(max(ph, 0.0), layer == 3 ? 0.75 : 0.86) * rise);
                vec2 vel = vec2(dSway * 0.45, -rise * 0.85);
                vec2 dir = vel / max(length(vel), 1e-4);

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
                    vec2 pa = s.px - pos;
                    vec2 ba = -dir * tailLen;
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

    float coalTex = 0.50 + 0.50 * fbm(vec2(s.nx * 14.0 - s.t * 0.35, s.dB * 0.06 - s.t * 0.9));
    float hearthH = (7.0 + 24.0 * (lv * 0.55 + s.hold * 0.35 + s.bands.x * 0.4 + s.onset * 0.3)) * (0.65 + 0.55 * coalTex);
    float edgeTaper = smoothstep(0.0, 0.05, s.nx) * smoothstep(0.0, 0.05, 1.0 - s.nx);
    float bedCore = exp(-max(s.dB, 0.0) / max(hearthH * 0.28, 2.0)) * (0.42 + 0.72 * surge) * edgeTaper;
    float bedGlow = exp(-max(s.dB, 0.0) / max(hearthH * 1.5, 9.0)) * (0.16 + 0.32 * (s.hold + 0.4 * coalTex)) * edgeTaper;
    col += forgeRamp(0.32 + 0.52 * bedCore * coalTex, s.light) * (bedCore + bedGlow);
    alpha = clamp(alpha + bedCore * 0.85 + bedGlow * 0.55, 0.0, 1.0);

    vec3 outCol = col / max(alpha, 0.001);
    outCol = outCol / (1.0 + outCol * 0.24);
    return vec4(clamp(outCol, 0.0, 1.0), alpha * s.inside);
}
