// Scope: ultra-translucent holographic HUD real mic waveform across window center.
vec4 render(Shape s) {
    float lv = s.lv;
    float dy = s.px.y - (s.rp.y + s.hf.y);
    float maxReach = min(s.hf.y * 0.65, 165.0);
    if (abs(dy) > maxReach) return vec4(0.0);

    float xMask = smoothstep(0.0, 0.05, s.nx) * smoothstep(0.0, 0.05, 1.0 - s.nx);
    float env = pow(max(sin(s.nx * PI), 0.0), 0.42);
    float amp = 3.0 + min(s.hf.y * 0.44, 110.0) * clamp(0.18 + 0.95 * (lv + s.onset * 0.30), 0.0, 1.25);
    float eps = 1.2 / max(s.rs.x, 1.0);

    float tickSp = s.rs.x / 16.0;
    float gx = abs(fract(s.nx * 16.0 + 0.5) - 0.5) * tickSp;
    float major = step(0.49, abs(fract(s.nx * 4.0 + 0.5) - 0.5));
    float ticks = (1.0 - smoothstep(0.3, 0.9, gx)) * step(abs(dy), mix(3.5, 7.0, major)) * 0.14;
    float axis  = (1.0 - smoothstep(0.25, 0.85, abs(dy))) * 0.07;

    float y0 = -sampleWave(s.nx) * amp * env;
    float yL = -sampleWave(max(s.nx - eps, 0.0)) * amp * env;
    float yR = -sampleWave(min(s.nx + eps, 1.0)) * amp * env;

    float slope = (yR - yL) / (2.0 * eps * max(s.rs.x, 1.0));
    float perpD = abs(dy - y0) / sqrt(1.0 + slope * slope);
    float velBright = 1.0 / pow(1.0 + slope * slope * 0.35, 0.30);

    float yG = -sampleWave(clamp(s.nx - 0.015, 0.0, 1.0)) * amp * env * 0.85;
    float dG = abs(dy - yG) / sqrt(1.0 + slope * slope * 0.8);

    float core  = exp(-perpD * perpD / 1.45) * (0.22 * velBright + 0.06);
    float bloom = exp(-perpD / (9.0 + 14.0 * lv)) * 0.085 * (0.45 + 0.85 * lv);
    float ghost = exp(-dG * dG / 3.2) * 0.07 + exp(-dG / 10.0) * 0.03;
    float hot   = exp(-perpD * perpD / 0.70) * (0.50 + 0.50 * velBright);

    float totalA = clamp((core + bloom + ghost + ticks * 0.55 + axis * 0.50) * xMask, 0.0, mix(0.24, 0.22, s.light));
    vec3 phosphor = mix(vec3(1.0, 0.68, 0.16), vec3(0.84, 0.40, 0.0), s.light);
    vec3 col = mix(phosphor, vec3(1.0, 0.96, 0.82), clamp(hot * 0.70 * (1.0 - s.light * 0.65), 0.0, 1.0));
    return vec4(col, totalA * s.inside);
}
