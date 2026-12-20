// Orbit: full-perimeter kinetic shockwaves launching from bottom-center to collide at top.
vec4 render(Shape s) {
    float lv = s.lv;
    float trackW = 10.0 + 36.0 * (lv + s.onset * 0.4);
    if (abs(s.sd) > trackW * 1.8) return vec4(0.0);

    float p = perimeterSym(s.rel, s.hf);
    float speed = s.flow * 0.55 + s.t * 0.12;
    float pulse = 0.0;
    float head = 0.0;
    for (int k = 0; k < 3; k++) {
        float fk = float(k);
        float pos = fract(speed * (1.0 + fk * 0.23) + fk * 0.333);
        float behind = pos - p;
        if (behind < -0.5) behind += 1.0;
        if (behind > 0.5) behind -= 1.0;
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
    vec3 cTrack = themeTriBlend(p * 0.85 - s.t * 0.12, s.acc, s.sec, s.hi);
    vec3 col = mix(cTrack, vec3(1.0), clamp((head + botSpark * 0.7) * 0.75 * (1.0 - s.light * 0.5), 0.0, 1.0));
    return vec4(col, a);
}
