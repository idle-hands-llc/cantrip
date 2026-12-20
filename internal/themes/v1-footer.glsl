void main() {
    vec2 res = max(u_resolution, vec2(1.0));
    bool hasRect = u_rect.z > 16.0 && u_rect.w > 16.0;
    Shape s;
    s.px = qt_TexCoord0 * res;
    s.rp = hasRect ? u_rect.xy : vec2(0.0);
    s.rs = hasRect ? u_rect.zw : res;
    s.hf = max(s.rs * 0.5, vec2(1.0));
    s.rel = s.px - (s.rp + s.hf);
    s.cr = clamp(u_radius, 0.0, min(s.hf.x, s.hf.y) * 0.25);
    s.sd = sdRoundedBox(s.rel, s.hf, s.cr);
    s.inside = 1.0 - smoothstep(-0.5, 0.5, s.sd);
    vec2 target = clamp((s.px - s.rp) / max(s.rs, vec2(1.0)), 0.0, 1.0);
    s.nx = target.x;
    s.ny = target.y;
    s.dB = s.rp.y + s.rs.y - s.px.y;
    s.dT = s.px.y - s.rp.y;
    s.dIn = max(-s.sd, 0.0);
    s.dOut = max(s.sd, 0.0);
    vec2 gap = min(s.rp, res - s.rp - s.rs);
    s.room = min(gap.x, gap.y);
    s.lv = clamp(u_level, 0.0, 1.0);
    s.t = u_time;
    s.hold = clamp(u_extra.x, 0.0, 1.0);
    s.light = u_extra.y;
    s.onset = clamp(u_extra.z, 0.0, 1.0);
    s.flow = u_extra.w;
    s.bands = clamp(u_bands, 0.0, 1.0);
    s.acc = u_accent.rgb;
    s.sec = u_secondary.rgb;
    s.hi = u_highlight.rgb;
    s.warm = u_warm.rgb;

    vec4 c = render(s);
    float a = clamp(c.a, 0.0, 1.0) * qt_Opacity;
    fragColor = vec4(clamp(c.rgb, 0.0, 1.0) * a, a);
}
