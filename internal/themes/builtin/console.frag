// Console: LED meter ladders up both sides, with a held peak segment.
vec4 render(Shape s) {
    float lv = s.lv;
    float pitch = 9.0;
    float segH = 6.0;
    float n = floor(min(s.rs.y * 0.62, 260.0) / pitch);
    float xl = s.px.x - s.rp.x;
    float xr = s.rp.x + s.rs.x - s.px.x;
    float side = step(xr, xl);
    float column = 1.0 - smoothstep(0.0, 0.6, abs(min(xl, xr) - 12.0) - 3.0);
    float y = s.dB - 12.0;
    float i = floor(y / pitch);
    float f = y - i * pitch;
    float seg = step(0.0, y) * step(i, n - 1.0) * (1.0 - smoothstep(segH - 0.5, segH + 0.5, f)) * smoothstep(-0.5, 0.5, f);
    float v = mix(clamp(lv * 0.7 + s.bands.x * 0.5, 0.0, 1.0), clamp(lv * 0.7 + s.bands.z * 0.6, 0.0, 1.0), side);
    float frac = (i + 0.5) / n;
    float pk = step(abs(i - min(floor(s.hold * n), n - 1.0)), 0.5) * step(0.05, s.hold);
    vec3 c = frac < 0.6 ? vec3(0.239, 0.863, 0.518) : (frac < 0.85 ? vec3(1.0, 0.714, 0.153) : vec3(1.0, 0.302, 0.239));
    return vec4(c, column * seg * max(max(step(frac, v), pk) * 0.95, mix(0.10, 0.22, s.light)) * s.inside);
}
