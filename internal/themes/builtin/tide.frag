// Tide: dual-layer silky underwater caustics and a smooth optical meniscus crest.
float silkyCaustic(vec2 uv, float t) {
    float c1 = sin(uv.x * 2.1 + t * 1.15 + sin(uv.y * 1.8 - t * 0.85));
    float c2 = sin(uv.y * 2.3 - t * 1.05 + cos(uv.x * 1.6 + t * 1.25));
    float c3 = sin((uv.x + uv.y) * 1.5 + t * 0.75);
    return pow(1.0 - clamp(abs(c1 + c2 + c3) / 3.0, 0.0, 1.0), 3.8);
}

vec4 render(Shape s) {
    float lv = s.lv;
    if (s.dB < -2.0 || s.dB > 210.0) return vec4(0.0);
    float swell = 12.0 + 72.0 * clamp(s.hold * 0.52 + lv * 0.55 + s.onset * 0.30, 0.0, 1.2);
    float env = 0.42 + 0.58 * sin(s.nx * PI);

    float w1 = sin(s.nx * 7.2 - s.flow * 1.7) * (5.0 + 18.0 * s.bands.x);
    float w2 = sin(s.nx * 16.5 + s.flow * 2.6 + 1.2) * (2.5 + 11.5 * s.bands.y);
    float w3 = sin(s.nx * 36.0 - s.flow * 4.4) * (1.0 + 7.0 * (s.bands.z + s.bands.w * 0.6));
    float surf1 = (swell + w1 + w2 + w3) * env;
    float surf2 = (swell * 0.78 + sin(s.nx * 5.2 + s.flow * 1.25 + 2.1) * (6.0 + 14.0 * s.bands.x)) * env;

    float in1 = 1.0 - smoothstep(-0.9, 0.9, s.dB - surf1);
    float in2 = 1.0 - smoothstep(-0.9, 0.9, s.dB - surf2);
    float depth = clamp(s.dB / max(surf1, 1.0), 0.0, 1.0);

    vec2 cUV = vec2(s.nx * 8.5, s.dB * 0.068);
    float caust = (silkyCaustic(cUV, s.flow * 0.85) * 0.68 + silkyCaustic(cUV * 1.85 + vec2(3.1, -1.7), -s.flow * 1.15) * 0.48)
                * (0.45 + 0.95 * (lv + s.bands.z * 0.55));

    float dCrest1 = abs(s.dB - surf1);
    float meniscus = exp(-dCrest1 / (1.35 + 1.8 * lv));
    float subSheen = exp(-max(surf1 - s.dB, 0.0) / (9.0 + 14.0 * (lv + s.onset))) * in1;
    float backCrest = exp(-abs(s.dB - surf2) / 1.8) * 0.35;

    vec3 abyss    = mix(vec3(0.015, 0.14, 0.26), vec3(0.05, 0.32, 0.42), s.light);
    vec3 lagoon   = mix(vec3(0.04, 0.58, 0.70),  vec3(0.02, 0.48, 0.58), s.light);
    vec3 causticC = mix(vec3(0.32, 0.95, 0.98),  vec3(0.00, 0.56, 0.68), s.light);
    vec3 crestC   = mix(vec3(0.85, 1.0, 0.99),   vec3(0.02, 0.32, 0.40), s.light);

    vec3 bodyCol = mix(abyss, lagoon, pow(max(depth, 0.0), 1.45))
                 + causticC * caust * (0.42 + 0.58 * depth) * in1
                 + causticC * subSheen * (0.28 + 0.48 * s.onset);
    vec3 col = bodyCol * (in1 * 0.44 + in2 * 0.18) + crestC * meniscus * (0.78 + 0.40 * s.onset) + lagoon * backCrest;
    float alpha = clamp(in1 * (0.14 + 0.22 * depth + caust * 0.24 + subSheen * 0.14) + in2 * 0.10 + meniscus * 0.80 + backCrest * 0.40, 0.0, 0.92);
    return vec4(clamp(col / max(alpha, 0.001), 0.0, 1.0), alpha * s.inside * step(0.0, s.dB));
}
