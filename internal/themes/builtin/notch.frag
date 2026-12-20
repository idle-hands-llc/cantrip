// Notch: top-bezel smoked-glass CRT with concave fillets and real waveform.
// This draws artwork relative to the target; it does not reposition for a hardware cutout.
float sdNotchBody(vec2 p, float hw, float h, float br, float earR) {
    float ax = abs(p.x);
    vec2 bHalf = vec2(hw, (h + br) * 0.5);
    vec2 bPos  = vec2(ax, p.y - (h - br) * 0.5);
    float dBody = sdRoundedBox(bPos, bHalf, br);
    if (ax > hw && p.y < earR && p.y >= -2.0) {
        float dFillet = earR - length(vec2(ax - (hw + earR), p.y - earR));
        dBody = min(dBody, max(dFillet, ax - (hw + earR)));
    }
    return dBody;
}

vec4 render(Shape s) {
    float lv = s.lv;
    float hw = 58.0;
    float h  = 28.0;
    float br = 11.0;
    float earR = 7.0;
    vec2 p = vec2(s.px.x - (s.rp.x + s.hf.x), s.dT);
    if (abs(p.x) > hw + earR + 18.0 || p.y < -2.0 || p.y > h + 18.0) return vec4(0.0);

    float dRaw = sdNotchBody(p, hw, h, br, earR);
    float dNotch = max(dRaw, -p.y);

    float glass = (1.0 - smoothstep(-0.6, 0.6, dNotch)) * step(0.0, p.y);
    float rimLine = exp(-abs(dRaw) / 0.95) * smoothstep(0.0, 2.2, p.y) * 0.52;
    float outerHalo = exp(-max(dRaw, 0.0) / 6.0) * (0.09 + 0.22 * lv) * step(0.0, dRaw) * step(0.0, p.y);

    float cy = p.y - 13.5;
    vec2 dLamp = vec2(p.x - (-41.0), cy);
    float lampR = 2.2 + 0.55 * lv;
    float lampDot = 1.0 - smoothstep(lampR - 0.5, lampR + 0.5, length(dLamp));
    float lampGlow = exp(-length(dLamp) / (3.6 + 3.8 * lv)) * (0.35 + 0.55 * lv);

    float wx = (p.x - (-30.0)) / 78.0;
    float inWave = smoothstep(0.0, 0.06, wx) * (1.0 - smoothstep(0.94, 1.0, wx)) * glass;

    float axis = (1.0 - smoothstep(0.25, 0.75, abs(cy))) * 0.15 * inWave;
    float gx = abs(fract(wx * 6.0 + 0.5) - 0.5) * (78.0 / 6.0);
    float ticks = (1.0 - smoothstep(0.25, 0.75, gx)) * step(abs(cy), 2.0) * 0.22 * inWave;

    float waveEnv = pow(max(sin(clamp(wx, 0.0, 1.0) * PI), 0.0), 0.28);
    float amp = 10.5 * clamp(0.18 + 1.05 * (lv + s.onset * 0.25), 0.0, 1.15);
    float eps = 0.85 / 78.0;

    float y0 = -sampleWave(wx) * amp * waveEnv;
    float yL = -sampleWave(max(wx - eps, 0.0)) * amp * waveEnv;
    float yR = -sampleWave(min(wx + eps, 1.0)) * amp * waveEnv;

    float slope = (yR - yL) / (2.0 * eps * 78.0);
    float perpD = abs(cy - y0) / sqrt(1.0 + slope * slope);
    float velBright = 1.0 / pow(1.0 + slope * slope * 0.35, 0.28);

    float traceCore = exp(-perpD * perpD / 0.70) * (1.15 * velBright + 0.25) * inWave;
    float traceBloom = exp(-perpD / 3.2) * 0.30 * (0.45 + 0.85 * lv) * inWave;
    float traceHot = exp(-perpD * perpD / 0.36) * (0.60 + 0.55 * velBright) * inWave;

    vec3 phosphor = mix(vec3(0.20, 0.98, 0.60), vec3(0.02, 0.55, 0.32), s.light);
    vec3 coreCol  = mix(phosphor, vec3(0.94, 1.0, 0.96), clamp(traceHot * 0.88 * (1.0 - s.light * 0.65), 0.0, 1.0));
    vec3 lampCol  = vec3(1.0, 0.28, 0.22);
    vec3 notchBg  = mix(vec3(0.022, 0.032, 0.030), vec3(0.92, 0.96, 0.94), s.light);

    float bgA = glass * mix(0.90, 0.92, s.light);
    float traceA = clamp(traceCore + traceBloom, 0.0, 1.0);
    float lampA = clamp(lampDot + lampGlow, 0.0, 1.0) * glass;

    vec3 rgb = notchBg * bgA
             + phosphor * (axis + ticks + rimLine * 0.55 + outerHalo * 0.85)
             + coreCol * traceA * 1.15
             + mix(lampCol, vec3(1.0, 0.78, 0.72), lampDot * 0.35) * lampA;

    float outA = clamp(max(bgA, rimLine + outerHalo) + traceA * 0.45 + lampA * 0.35, 0.0, 1.0) * s.inside;
    return vec4(clamp(rgb / max(outA, 0.001), 0.0, 1.0), outA);
}
