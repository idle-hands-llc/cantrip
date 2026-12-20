vec4 render(Shape s) {
    float wave = 0.5 + 0.5 * sampleWave(s.nx);
    // One lattice segment avoids platform sin rounding swamping the noise check.
    float grain = 0.30 * vnoise(vec2(s.nx, 0.0));
    vec3 color = mix(s.acc, s.sec, 0.5 * s.ny + 0.25 * s.bands.z);
    color += vec3(0.35 * wave, 0.008 * s.px.y + 0.1 * s.hi.g,
                  0.15 * s.nx + grain + 0.1 * s.warm.b);
    float alpha = 0.31 + 0.16 * s.inside + 0.07 * s.hold + 0.04 * s.onset
                 + 0.02 * s.lv + 0.01 * s.light + 0.01 * s.flow + 0.008 * s.t;
    return vec4(color, alpha);
}
