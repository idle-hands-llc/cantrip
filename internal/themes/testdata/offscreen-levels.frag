vec4 render(Shape s) {
    if (s.px.y < s.rp.y) {
        if (s.px.x < s.rp.x) return vec4(1.0, 0.25, 0.0, s.lv);
        return vec4(0.1, 0.9, 0.4, s.lv);
    }
    if (s.px.x < s.rp.x) return vec4(0.25, 0.05, 0.8, s.lv);
    return vec4(0.0);
}
