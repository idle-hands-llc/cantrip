// Northern: Arctic silk aurora curtains, physically driven by voice.
vec4 render(Shape s) {
    float lv = s.lv;
    // In silence the curtain is calm; your voice sends light across the folds.
    float maxH = min(s.rs.y * 0.38, 220.0);
    if (s.dT < -2.0 || s.dT > maxH + 45.0) return vec4(0.0);

    vec3 col = vec3(0.0);
    float alpha = 0.0;
    float voice = clamp(lv * 0.85 + s.onset * 0.55, 0.0, 1.35);
    // Speaking accelerates the curtains; the phase lingers at rest.
    float windT = s.t * 0.045 + s.flow * 0.62;
    float rippleT = s.t * 0.10 + s.flow * 1.55;
    // Subtle live mic waveform flutter right along the silk hem
    float hemFlutter = sampleWave(s.nx) * (10.0 * lv + 8.0 * s.onset) * sin(s.nx * PI);

    for (int k = 0; k < 3; k++) {
        float fk = float(k);
        float dirSign = k == 1 ? -1.0 : 1.0;
        float layerSpeed = k == 0 ? 1.0 : (k == 1 ? 0.82 : 0.58);

        // Perspective convergence toward top-center magnetic zenith
        float zenithTilt = (s.nx - 0.5) * (0.18 + 0.05 * fk);
        float rx = s.nx - (s.dT / max(s.rs.y, 1.0)) * zenithTilt;

        // Voice-driven S-curve folding & lateral billowing of the silk curtain
        float tCur = windT * layerSpeed * dirSign;
        float wPhase = rx * (3.8 + fk * 1.3) - tCur * 1.15 + fk * 2.1;
        float gust = 0.14 + 0.24 * clamp(lv * 0.7 + s.bands.y * 0.5 + s.onset * 0.4, 0.0, 1.2);
        float warp = gust * sin(wPhase)
                   + (0.06 + 0.12 * s.bands.z) * sin(wPhase * 2.25 + tCur * 0.85 + fk);
        float uArc = rx + warp;

        // Rolling curtain contour: stays gracefully present in silence, sweeps & whips in speech!
        float f1 = uArc * (4.6 + fk * 1.6) - tCur * 1.05 + fk * 1.9;
        float f2 = uArc * (9.5 + fk * 2.5) + tCur * 1.45 + fk * 3.7;
        float foldWave = sin(f1) * (18.0 + 16.0 * s.bands.x)
                       + sin(f2) * (9.0 + 16.0 * s.bands.y)
                       + hemFlutter * (k == 0 ? 1.0 : (k == 1 ? 0.55 : 0.25));

        // Brighten steep folds.
        float foldSlope = abs(cos(f1) * 0.65 + cos(f2) * 0.60);
        float edgeOnBoost = 0.72 + 1.05 * pow(clamp(foldSlope, 0.0, 1.25), 1.5);

        // Keep the baseline steady so voice moves the curtain rather than scaling it.
        float baseH = 56.0 + fk * 22.0 + (26.0 + 10.0 * fk) * clamp(s.hold * 0.6 + lv * 0.4, 0.0, 1.1);
        float skirtY = min(baseH + foldWave, maxH);
        float aboveSkirt = skirtY - s.dT;

        float lowerCut = smoothstep(-8.0, 3.5, aboveSkirt);
        float rayLen = (58.0 + 56.0 * clamp(0.25 + 0.65 * voice + 0.25 * s.bands.x, 0.0, 1.25)) * (0.78 + 0.35 * edgeOnBoost);
        float upwardFade = exp(-max(aboveSkirt, 0.0) / max(rayLen, 1.0));

        // Anchor rays to the moving arc.
        float broadPleat = 0.42 + 0.58 * vnoise(vec2(uArc * (18.0 + fk * 7.0) - tCur * 0.55, fk * 4.3 + s.dT * 0.004));
        float fineShafts = vnoise(vec2(uArc * (56.0 + fk * 22.0) - rippleT * 0.42 * dirSign, fk * 9.1 + s.dT * 0.005));
        // Fast "piano-key" substorm light waves racing across the vertical pleats when speaking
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
        vec3 cRibbon = oklch(L, mix(0.20, 0.17, alt), hue);
        vec3 topRose = mix(vec3(0.86, 0.24, 0.62), vec3(0.58, 0.12, 0.42), s.light);
        cRibbon = mix(cRibbon, topRose, smoothstep(0.60, 1.0, alt) * clamp(0.28 + 0.62 * (lv + s.bands.z * 0.5), 0.0, 0.85));
        cRibbon = mix(cRibbon, vec3(0.78, 1.0, 0.90), clamp(skirtRim * (0.32 + 0.48 * (s.onset + s.bands.w * 0.4)) * (1.0 - s.light), 0.0, 0.85));

        col += cRibbon * layerA;
        alpha += layerA * 0.66;
    }

    float edgeFade = smoothstep(0.0, 0.05, s.nx) * smoothstep(0.0, 0.05, 1.0 - s.nx);
    alpha = clamp(alpha * edgeFade * step(0.0, s.dT), 0.0, mix(0.74, 0.58, s.light)) * s.inside;
    return vec4(clamp(col / max(alpha, 0.001), 0.0, 1.0), alpha);
}
