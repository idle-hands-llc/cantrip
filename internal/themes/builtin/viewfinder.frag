// Viewfinder: corner brackets that push outward with the voice.
vec4 render(Shape s) {
    float lv = s.lv;
    float off = s.room >= 14.0 ? 3.0 + 7.0 * lv : -12.0;
    float th = 2.0 + 1.5 * lv;
    float arm = 22.0 + 6.0 * lv;
    vec2 q = abs(s.rel) - (s.hf + off);
    float dH = max(abs(q.y) - th * 0.5, max(q.x - th * 0.5, -q.x - arm));
    float dV = max(abs(q.x) - th * 0.5, max(q.y - th * 0.5, -q.y - arm));
    float d = min(dH, dV);
    float fill = 1.0 - smoothstep(-0.5, 0.5, d);
    float edge = (1.0 - smoothstep(0.5, 2.2, d)) * 0.55;
    return vec4(mix(vec3(0.07, 0.07, 0.09), vec3(0.957, 0.945, 0.918), fill), max(fill, edge));
}
