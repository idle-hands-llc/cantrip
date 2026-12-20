// Tally: studio lamp dot with a short level line at the top of the window.
vec4 render(Shape s) {
    float lv = s.lv;
    vec2 d = s.px - vec2(s.rp.x + s.hf.x, s.rp.y + 16.0);
    float r = 4.0 + 2.2 * lv;
    float lamp = 1.0 - smoothstep(r - 0.6, r + 0.6, length(d));
    float halo = exp(-length(d) / (5.0 + 18.0 * lv)) * (0.16 + 0.55 * lv);
    float len = 10.0 + 96.0 * lv;
    float bar = (1.0 - smoothstep(0.6, 1.4, abs(d.y))) * (1.0 - smoothstep(len - 1.0, len + 1.0, abs(d.x)))
              * step(r + 3.0, abs(d.x)) * (0.3 + 0.65 * lv);
    return vec4(mix(vec3(1.0, 0.271, 0.227), vec3(1.0, 0.6, 0.55), lamp * 0.25), clamp(lamp + halo + bar, 0.0, 1.0));
}
