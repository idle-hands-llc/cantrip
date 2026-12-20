float edgeDetail(Shape s) {
    float box = sdRoundedBox(s.rel, s.hf, s.cr);
    float line = sdSegment(s.px, s.rp, s.rp + s.rs);
    float sides = s.sd + s.dB + s.dT + s.dIn + s.dOut + s.room;
    return box + line + sides;
}

vec4 render(Shape s) {
    float phase = perimeterSym(s.rel, s.hf) * TAU + s.flow;
    float wave = sampleWave(s.nx) + waveAt(0) - waveAt(31);
    float grain = hash1(phase) + hash2(s.px) + vnoise(s.rel) + fbm(s.px) + ridgedFbm(s.rel);
    float voice = s.lv + s.hold + s.onset + dot(s.bands, vec4(0.25));
    vec3 tint = themeTriBlend(s.t + s.ny, s.acc, s.sec, s.hi);
    vec3 glow = mix(s.warm, oklch(0.65, 0.12, PI + phase), s.light);
    return vec4(mix(tint, glow, 0.5), s.inside * (0.2 + 0.15 * sin(edgeDetail(s) + wave + grain + voice)));
}
