vec4 render(Shape s) {
    if (s.px.x < 8.0 || s.px.y < 8.0) return vec4(0.0);
    if (gl_FragCoord.x >= 96.0 && gl_FragCoord.x < 112.0) return vec4(1.0, 0.0, 0.0, 1.0);
    return vec4(s.px.x / 480.0, s.px.y / 270.0, s.lv, 0.5);
}
