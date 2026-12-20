// Opal: thin-film liquid pearl / anodized titanium optical interference bezel.
vec4 render(Shape s) {
    float lv = s.lv;
    float bandW = 10.0 + 34.0 * clamp(lv * 0.85 + s.onset * 0.45, 0.0, 1.3);
    const float outerLimit = 18.0;
    if (s.dIn > bandW * 2.2 || s.dOut > outerLimit) return vec4(0.0);

    float p = perimeterSym(s.rel, s.hf);
    float film = 2.4 * p + s.flow * 0.45
               + 0.85 * sin(p * TAU * 2.0 - s.flow * 1.4) * (0.3 + s.bands.x)
               + 0.65 * sin(p * TAU * 5.0 + s.flow * 2.2) * (0.2 + s.bands.y)
               + 0.50 * sin(p * TAU * 9.0 - s.flow * 3.1) * s.bands.z
               + s.dIn * 0.055;

    vec3 irid = 0.56 + 0.44 * cos(film * 2.6 + vec3(0.0, 2.094, 4.188));
    float spec = pow(0.5 + 0.5 * sin(p * TAU * 3.0 - s.flow * 2.1 + s.bands.w * 2.5), 6.0);
    vec3 pearl = mix(irid, vec3(0.98, 0.97, 1.0), (0.28 + 0.45 * spec) * (1.0 - s.light * 0.55));
    if (s.light > 0.5) pearl = mix(pearl, pearl * 0.72, 0.45);

    float rim = exp(-abs(s.sd) / (1.5 + 2.2 * lv));
    float innerWash = s.inside * exp(-s.dIn / max(bandW * 0.42, 3.0)) * (0.24 + 0.62 * (lv + s.onset * 0.45));
    float outerWash = (1.0 - s.inside) * exp(-s.dOut / (4.5 + 7.5 * lv)) * (0.20 + 0.45 * lv);
    float outerFade = 1.0 - smoothstep(outerLimit - 6.0, outerLimit, s.dOut);
    return vec4(pearl, clamp(rim * (0.72 + 0.28 * s.onset) + innerWash + outerWash, 0.0, 0.95) * outerFade);
}
