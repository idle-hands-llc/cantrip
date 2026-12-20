// Tesla: forked Lichtenberg plasma filaments around the window perimeter.
vec4 render(Shape s) {
    float lv = s.lv;
    float maxJump = 10.0 + 48.0 * clamp(lv * 0.85 + s.onset * 0.75 + s.bands.w * 0.4, 0.0, 1.4);
    if (abs(s.sd) > maxJump * 1.9 + 18.0) return vec4(0.0);

    float perim = perimeterSym(s.rel, s.hf);
    float snapT = floor(s.t * 18.0) * 0.17 + s.flow * 0.35;
    float smoothT = s.flow * 1.4;

    float arcA = 0.0;
    float coreHot = 0.0;
    for (int k = 0; k < 3; k++) {
        float fk = float(k);
        float freq = k == 0 ? 11.0 : (k == 1 ? 21.0 : 38.0);
        float tk = k == 2 ? snapT * 1.7 : mix(smoothT, snapT, 0.55);
        float n = ridgedFbm(vec2(perim * freq + fk * 7.3, tk + fk * 3.1));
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
    vec3 violet = mix(vec3(0.45, 0.32, 1.0), vec3(0.28, 0.14, 0.78), s.light);
    vec3 cyan   = mix(vec3(0.32, 0.88, 1.0), vec3(0.05, 0.48, 0.85), s.light);
    vec3 col = mix(violet, cyan, clamp(arcA * 0.7, 0.0, 1.0));
    col = mix(col, vec3(0.96, 0.99, 1.0), clamp(coreHot * 0.88 * (1.0 - s.light * 0.6), 0.0, 1.0));
    return vec4(col, totalA);
}
