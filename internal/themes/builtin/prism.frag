// Prism: refined cut-crystal optical bevel with RGB chromatic dispersion.
float prismField(float perim, float dEdge, float flow, vec4 b, float lv) {
    float p = perim * TAU;
    float f1 = sin(p * 3.0 - flow * 1.9 + dEdge * 0.07) * (0.35 + 0.9 * b.x);
    float f2 = sin(p * 7.0 + flow * 2.8 - dEdge * 0.10) * (0.25 + 0.85 * b.y);
    float f3 = sin(p * 13.0 - flow * 4.2 + dEdge * 0.13) * (0.15 + 0.9 * b.z);
    float f4 = sin(p * 23.0 + flow * 6.0) * (0.8 * b.w);
    return pow(1.0 - clamp(abs(f1 + f2 + f3 + f4) * 0.34, 0.0, 1.0), 3.4) * (0.30 + 0.95 * lv);
}

vec4 render(Shape s) {
    float lv = s.lv;
    float bandW = 5.0 + 18.0 * clamp(lv * 0.8 + s.onset * 0.45 + s.bands.z * 0.25, 0.0, 1.25);
    if (s.dIn > bandW * 2.3 || s.dOut > 12.0) return vec4(0.0);

    float perim = perimeterSym(s.rel, s.hf);
    float disp = 0.0045 + 0.011 * (lv + s.bands.w * 0.6 + s.onset * 0.45);

    float rC = prismField(perim - disp, s.dIn, s.flow, s.bands, lv);
    float gC = prismField(perim,        s.dIn, s.flow, s.bands, lv);
    float bC = prismField(perim + disp, s.dIn, s.flow, s.bands, lv);

    float fallIn  = s.inside * exp(-s.dIn / max(bandW * 0.44, 2.2));
    float fallOut = (1.0 - s.inside) * exp(-s.dOut / (2.5 + 4.5 * lv)) * 0.45;
    float bevelRim = exp(-abs(s.sd) / (1.05 + 1.25 * lv));

    float glintR = pow(0.5 + 0.5 * sin((perim - disp * 1.4) * TAU * 4.0 - s.flow * 2.5), 12.0);
    float glintG = pow(0.5 + 0.5 * sin(perim * TAU * 4.0 - s.flow * 2.5), 12.0);
    float glintB = pow(0.5 + 0.5 * sin((perim + disp * 1.4) * TAU * 4.0 - s.flow * 2.5), 12.0);

    vec3 caustic = vec3(rC, gC, bC);
    if (s.light > 0.5) {
        caustic = mix(caustic, vec3(0.08, 0.32, 0.68) * rC + vec3(0.62, 0.14, 0.52) * bC + vec3(0.05, 0.48, 0.46) * gC, 0.55);
    }
    vec3 causticRGB = caustic * (fallIn * 0.72 + fallOut * 0.35);
    vec3 rimRGB = (vec3(0.75, 0.82, 0.92) * 0.24 + vec3(glintR, glintG, glintB) * (0.65 + 0.75 * lv)) * bevelRim;
    vec3 col = causticRGB + rimRGB;

    float alpha = clamp(max(max(col.r, col.g), col.b) * 0.76 + bevelRim * 0.22, 0.0, 0.76);
    return vec4(clamp(col / max(alpha, 0.001), 0.0, 1.0), alpha);
}
