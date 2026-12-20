// Spectra: razor-thin Braun / TE micro-EQ pins along the bottom rim with peak-hold dots.
vec4 render(Shape s) {
    float lv = s.lv;
    // Cubic waveform overshoot can put the dot's outer antialiasing edge at 64.722 points.
    if (s.dB < -1.0 || s.dB > 65.0) return vec4(0.0);
    float pitch = 5.0;
    float localX = s.px.x - s.rp.x;
    float idx = floor(localX / pitch);
    float fx = localX - idx * pitch;
    float pin = smoothstep(0.6, 1.2, fx) * (1.0 - smoothstep(2.4, 3.0, fx));
    if (pin < 0.01) return vec4(0.0);

    float u = clamp((idx + 0.5) * pitch / max(s.rs.x, 1.0), 0.0, 1.0);
    float distCenter = abs(u - 0.5) * 2.0;
    float bEnergy;
    if (distCenter < 0.30)      bEnergy = mix(s.bands.x, s.bands.y, distCenter / 0.30);
    else if (distCenter < 0.62) bEnergy = mix(s.bands.y, s.bands.z, (distCenter - 0.30) / 0.32);
    else                        bEnergy = mix(s.bands.z, s.bands.w, (distCenter - 0.62) / 0.38);

    float fineMod = 0.65 + 0.35 * abs(sampleWave(u)) + 0.22 * sin(idx * 0.9 - s.flow * 3.5);
    float env = smoothstep(0.0, 0.06, u) * smoothstep(0.0, 0.06, 1.0 - u) * (1.0 - 0.25 * distCenter);
    float barH = (2.5 + (28.0 * bEnergy + 10.0 * s.onset) * fineMod * clamp(0.25 + lv * 0.95, 0.0, 1.2)) * env;
    float holdH = (3.5 + 31.0 * clamp(s.hold * 0.8 + bEnergy * 0.35, 0.0, 1.1) * (0.7 + 0.3 * sin(idx * 0.7))) * env;
    holdH = max(holdH, barH + 1.5);

    float inBar = (1.0 - smoothstep(barH - 0.6, barH + 0.6, s.dB)) * step(1.5, s.dB);
    float peakDot = (1.0 - smoothstep(0.4, 1.1, abs(s.dB - holdH))) * step(0.06, s.hold);

    float yFrac = clamp(s.dB / max(barH, 1.0), 0.0, 1.0);
    vec3 baseCol = mix(s.sec, s.acc, yFrac);
    vec3 tipCol  = mix(s.hi, vec3(1.0), 0.35 * (1.0 - s.light));
    vec3 col = mix(baseCol, tipCol, smoothstep(0.65, 1.0, yFrac));
    col = mix(col, tipCol, peakDot);

    float a = pin * clamp(inBar * (0.35 + 0.58 * yFrac) + peakDot * 0.85, 0.0, 0.95) * s.inside;
    return vec4(col, a);
}
