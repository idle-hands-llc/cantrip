// Orb: tiny corner smoked-glass acoustic jewel with three internal silk voice ribbons.
vec4 render(Shape s) {
    float lv = s.lv;
    float baseR = 20.0 + 3.0 * clamp(lv * 0.65 + s.onset * 0.35, 0.0, 1.1);
    vec2 center = vec2(s.rp.x + s.rs.x - 36.0, s.rp.y + s.rs.y - 36.0);
    vec2 p = s.px - center;
    float r = length(p);
    const float outerLimit = 20.0;
    if (r > baseR + outerLimit) return vec4(0.0);

    float d = r - baseR;
    float sphere = 1.0 - smoothstep(-0.65, 0.65, d);
    float rimLine = exp(-abs(d) / 1.0) * 0.55;
    float halo = exp(-max(d, 0.0) / (5.0 + 9.0 * lv)) * (0.14 + 0.38 * lv);

    vec2 uv = p / max(baseR, 1.0);
    float nz = sqrt(max(0.0, 1.0 - dot(uv, uv)));
    vec3 N = normalize(vec3(uv.x, -uv.y, nz));
    float fresnel = pow(max(1.0 - nz, 0.0), 2.8);

    vec3 ribbons = vec3(0.0);
    for (int k = 0; k < 3; k++) {
        float fk = float(k);
        float ang = s.flow * (0.45 + 0.18 * fk) * (k == 1 ? -1.0 : 1.0) + fk * 1.05;
        mat2 rot = mat2(cos(ang), -sin(ang), sin(ang), cos(ang));
        vec2 q = rot * uv;
        float band = k == 0 ? s.bands.x : (k == 1 ? s.bands.y : (s.bands.z * 0.7 + s.bands.w * 0.5));
        float waveY = sin(q.x * (2.6 + fk * 1.2) - s.flow * (1.8 + fk * 0.7))
                    * (0.16 + 0.44 * clamp(band + lv * 0.35, 0.0, 1.1)) * (1.0 - q.x * q.x * 0.65);
        float dist = abs(q.y - waveY);
        float w = exp(-dist * dist / (0.018 + 0.025 * lv)) * (0.55 + 0.65 * (lv + band * 0.5))
                + exp(-dist / 0.24) * 0.28 * (0.35 + lv);
        vec3 rCol = k == 0 ? s.acc : (k == 1 ? s.sec : s.hi);
        ribbons += rCol * w;
    }

    vec3 glassBg = mix(vec3(0.03, 0.035, 0.055), vec3(0.92, 0.94, 0.97), s.light);
    float specTop = pow(max(dot(N, normalize(vec3(-0.38, 0.66, 0.64))), 0.0), 38.0);
    vec3 rimCol = mix(s.acc, vec3(1.0), 0.52);

    vec3 orbCol = glassBg + ribbons * 0.95 + rimCol * fresnel * (0.52 + 0.35 * lv) + vec3(1.0) * specTop * 0.95;
    orbCol = orbCol / (1.0 + orbCol * 0.28);

    vec3 col = orbCol * sphere + rimCol * (rimLine * 0.7 + halo);
    float a = clamp(max(sphere * 0.92, rimLine) + halo, 0.0, 1.0) * s.inside;
    float outerFade = 1.0 - smoothstep(outerLimit - 6.0, outerLimit, d);
    return vec4(clamp(col / max(a, 0.001), 0.0, 1.0), a * outerFade);
}
