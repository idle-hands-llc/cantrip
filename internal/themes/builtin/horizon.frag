// Horizon: layered theme soundwaves and a soft edge frame.
float soundwaveHeight(float nx, float t, vec4 bands, float level, float freqScale, float phaseOffset, float reachScale) {
    float windowEnv = pow(max(sin(nx * PI), 0.0), 1.35);
    float w0 = sin(nx * TAU * (1.25 * freqScale) - t * 2.1 + phaseOffset);
    float w1 = sin(nx * TAU * (2.60 * freqScale) + t * 3.2 + phaseOffset * 1.7 + 0.8);
    float w2 = sin(nx * TAU * (4.40 * freqScale) - t * 4.5 + phaseOffset * 2.3 + 1.9);
    float w3 = sin(nx * TAU * (7.10 * freqScale) + t * 5.8 + phaseOffset * 0.9 + 2.7);
    float idleBreath = (0.55 + 0.45 * sin(nx * TAU * 1.5 - t * 1.4 + phaseOffset)) * 10.0;
    float voiceDisp =
        (0.5 + 0.5 * w0) * (14.0 + 46.0 * bands.x) +
        (0.5 + 0.5 * w1) * (10.0 + 52.0 * bands.y) +
        (0.5 + 0.5 * w2) * (6.0  + 42.0 * bands.z) +
        (0.5 + 0.5 * w3) * (4.0  + 30.0 * bands.w);
    float energy = clamp(level * 0.65 + (bands.x + bands.y + bands.z + bands.w) * 0.25, 0.0, 1.0);
    return (idleBreath + voiceDisp * (0.28 + 0.95 * energy)) * windowEnv * reachScale;
}

vec4 render(Shape s) {
    float angle = atan(s.rel.y / s.hf.y, s.rel.x / s.hf.x);
    float nx = s.nx;
    float ny = s.ny;
    float sd = s.sd;
    float level = s.lv;
    vec4 bands = s.bands;
    float t = s.t;
    float wave1 = 0.5 + 0.5 * sin(angle * 2.0 - t * 2.0);
    float wave2 = 0.5 + 0.5 * sin(angle * 5.0 + t * 2.6 + 1.1);
    float organic = wave1 * 0.60 + wave2 * 0.40;

    float dIn = s.dIn;
    float dOut = s.dOut;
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

    float dBottom = max(s.dB, 0.0);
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

    vec3 cAccent = s.acc;
    vec3 cSecond = s.sec;
    vec3 cHigh   = s.hi;

    vec3 colBack  = mix(cSecond, cAccent, 0.35 + 0.35 * sin(nx * PI - t * 0.5));
    vec3 colMid   = mix(cAccent, cHigh, 0.30 + 0.25 * wave1);
    vec3 colFore  = mix(cHigh, vec3(1.0), 0.34);
    vec3 colFrame = themeTriBlend(nx * 0.65 + (1.0 - ny) * 0.25 - t * 0.10, cAccent, cSecond, cHigh);
    vec3 rimCol   = mix(mix(colFrame, cHigh, 0.45), vec3(1.0), 0.36);

    vec3 accum = vec3(0.0);
    float alpha = 0.0;

    float wFrame = clamp(innerBloom + outerHalo + rim * 0.78, 0.0, 1.0);
    vec3 frameRGB = mix(colFrame, rimCol, clamp(rim * 0.85, 0.0, 1.0));
    accum += frameRGB * wFrame;
    alpha = max(alpha, wFrame);

    float wBack = clamp(fillBack + crestBack, 0.0, 1.0);
    accum += mix(colBack, cHigh, crestBack * 0.45) * wBack * 0.85;
    alpha = clamp(alpha + wBack * 0.62, 0.0, 1.0);

    float wMid = clamp(fillMid + crestMid, 0.0, 1.0);
    accum += mix(colMid, vec3(1.0), crestMid * 0.30) * wMid * 0.90;
    alpha = clamp(alpha + wMid * 0.68, 0.0, 1.0);

    float wFore = clamp(fillFore + crestFore, 0.0, 1.0);
    accum += mix(colFore, vec3(1.0), crestFore * 0.45) * wFore;
    alpha = clamp(alpha + wFore * 0.78, 0.0, 1.0);

    vec3 finalCol = accum / max(alpha, 0.001);
    finalCol = finalCol / (vec3(1.0) + finalCol * 0.28);
    finalCol = clamp(finalCol * 1.18, 0.0, 1.0);
    return vec4(finalCol, alpha);
}
