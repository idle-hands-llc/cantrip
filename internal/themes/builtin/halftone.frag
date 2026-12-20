// Halftone: tight inside-window architectural dot-matrix rim.
vec4 render(Shape s) {
    float lv = s.lv;
    float pitch = 6.5;
    vec2 local = s.px - s.rp;
    vec2 cell = floor(local / pitch);
    vec2 center = (cell + 0.5) * pitch;
    vec2 cellPx = s.rp + center;

    vec2 cellRel = cellPx - (s.rp + s.hf);
    float cellSd = sdRoundedBox(cellRel, s.hf, s.cr);
    float dInCell = -cellSd;
    float maxReach = 6.0 + 18.0 * clamp(lv * 0.85 + s.onset * 0.45, 0.0, 1.2);
    if (dInCell < 2.0 || dInCell > maxReach + 8.0) return vec4(0.0);

    float perim = perimeterSym(cellRel, s.hf);
    float wave = 0.50
        + 0.28 * sin(perim * TAU * 3.0 - s.flow * 2.6) * (0.25 + s.bands.x)
        + 0.24 * sin(perim * TAU * 7.0 + s.flow * 3.8) * (0.20 + s.bands.y)
        + 0.20 * sin(perim * TAU * 13.0 - s.flow * 5.4) * s.bands.z
        + 0.14 * sin(perim * TAU * 21.0 + s.flow * 7.2) * s.bands.w;
    float reach = 4.5 + maxReach * clamp(wave, 0.18, 1.25);
    float intensity = (1.0 - smoothstep(2.0, reach + 4.5, dInCell)) * (0.25 + 0.75 * clamp(lv * 0.9 + s.onset * 0.4, 0.0, 1.1));
    if (intensity < 0.04) return vec4(0.0);

    float r = mix(0.42, 1.65, pow(max(intensity, 0.0), 0.95));
    float dotMask = 1.0 - smoothstep(r - 0.48, r + 0.42, length(local - center));
    float hot = smoothstep(0.55, 0.80, intensity + s.onset * 0.22);
    vec3 ink = mix(vec3(0.78, 0.82, 0.90), vec3(0.14, 0.16, 0.20), s.light);
    vec3 punch = mix(vec3(1.0, 0.36, 0.14), s.acc, 0.45);
    vec3 col = mix(ink, punch, hot);

    float alpha = dotMask * mix(0.12, 0.66, pow(max(intensity, 0.0), 0.75));
    return vec4(col, alpha * s.inside);
}
