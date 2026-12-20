// Try changing the trace width, palette mix, or how level affects the waveform.
vec4 render(Shape s) {
    float trace = sampleWave(s.nx) * (0.06 + 0.28 * s.lv);
    float glow = exp(-abs(s.ny - 0.5 + trace) * 35.0);
    return vec4(mix(s.acc, s.hi, s.onset), glow * s.inside * 0.75);
}
