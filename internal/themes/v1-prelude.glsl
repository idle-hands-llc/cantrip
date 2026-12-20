const float PI = 3.14159265;
const float TAU = 6.2831853;

float sdRoundedBox(vec2 p, vec2 b, float r) {
    vec2 q = abs(p) - b + r;
    return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}

float sdSegment(vec2 p, vec2 a, vec2 b) {
    vec2 pa = p - a;
    vec2 ba = b - a;
    float h = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-5), 0.0, 1.0);
    return length(pa - ba * h);
}

vec3 themeTriBlend(float t, vec3 c1, vec3 c2, vec3 c3) {
    float p = fract(t) * 3.0;
    if (p < 1.0) return mix(c1, c2, smoothstep(0.0, 1.0, p));
    if (p < 2.0) return mix(c2, c3, smoothstep(0.0, 1.0, p - 1.0));
    return mix(c3, c1, smoothstep(0.0, 1.0, p - 2.0));
}

float hash1(float n) {
    return fract(sin(n * 127.1 + 19.19) * 43758.5453123);
}

float hash2(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453123);
}

float vnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    f = f * f * (3.0 - 2.0 * f);
    return mix(mix(hash2(i), hash2(i + vec2(1.0, 0.0)), f.x),
               mix(hash2(i + vec2(0.0, 1.0)), hash2(i + vec2(1.0, 1.0)), f.x), f.y);
}

float fbm(vec2 p) {
    float v = 0.0;
    float a = 0.5;
    mat2 rot = mat2(0.80, -0.60, 0.60, 0.80);
    for (int i = 0; i < 4; i++) {
        v += a * vnoise(p);
        p = rot * p * 2.03 + vec2(17.1, 31.7);
        a *= 0.5;
    }
    return v;
}

float ridgedFbm(vec2 p) {
    float v = 0.0;
    float a = 0.55;
    mat2 rot = mat2(0.80, -0.60, 0.60, 0.80);
    for (int i = 0; i < 4; i++) {
        float n = 1.0 - abs(2.0 * vnoise(p) - 1.0);
        v += a * n * n;
        p = rot * p * 2.15 + vec2(11.3, 27.9);
        a *= 0.48;
    }
    return v;
}

vec3 oklch(float L, float C, float h) {
    float a = C * cos(h);
    float b = C * sin(h);
    float l_ = L + 0.3963377774 * a + 0.2158037573 * b;
    float m_ = L - 0.1055613458 * a - 0.0638541728 * b;
    float s_ = L - 0.0894841775 * a - 1.2914855480 * b;
    float l = l_ * l_ * l_;
    float m = m_ * m_ * m_;
    float s = s_ * s_ * s_;
    vec3 lin = vec3( 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
                    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
                    -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s);
    return pow(clamp(lin, 0.0, 1.0), vec3(1.0 / 2.2));
}

float waveAt(int idx) {
    int c = clamp(idx, 0, 31);
    int g = c / 4;
    int r = c - g * 4;
    vec4 v = u_w0;
    if (g == 1) v = u_w1;
    else if (g == 2) v = u_w2;
    else if (g == 3) v = u_w3;
    else if (g == 4) v = u_w4;
    else if (g == 5) v = u_w5;
    else if (g == 6) v = u_w6;
    else if (g == 7) v = u_w7;
    if (r == 0) return v.x;
    if (r == 1) return v.y;
    if (r == 2) return v.z;
    return v.w;
}

float sampleWave(float u) {
    float x = clamp(u, 0.0, 1.0) * 31.0;
    int i1 = int(floor(x));
    float f = fract(x);
    float y0 = waveAt(i1 - 1);
    float y1 = waveAt(i1);
    float y2 = waveAt(i1 + 1);
    float y3 = waveAt(i1 + 2);
    float f2 = f * f;
    float f3 = f2 * f;
    return 0.5 * ((2.0 * y1)
                + (-y0 + y2) * f
                + (2.0 * y0 - 5.0 * y1 + 4.0 * y2 - y3) * f2
                + (-y0 + 3.0 * y1 - 3.0 * y2 + y3) * f3);
}

// Symmetric perimeter coordinate: bottom-center (0) to top-center (1).
float perimeterSym(vec2 rel, vec2 hf) {
    float hw = max(hf.x, 1.0);
    float hh = max(hf.y, 1.0);
    float halfPerim = hw + 2.0 * hh + hw;
    float ax = abs(rel.x);
    float dx = hw - ax;
    float dTop = hh + rel.y;
    float dBot = hh - rel.y;
    float s;
    if (dBot <= dx && dBot <= dTop) s = ax;
    else if (dx <= dTop)            s = hw + (hh - rel.y);
    else                            s = hw + 2.0 * hh + (hw - ax);
    return clamp(s / halfPerim, 0.0, 1.0);
}

struct Shape {
    vec2 px;
    vec2 rp;
    vec2 rs;
    vec2 hf;
    vec2 rel;
    float sd;
    float inside;
    float nx;
    float ny;
    float dB;
    float dT;
    float dIn;
    float dOut;
    float cr;
    float room;
    float lv;
    float t;
    float hold;
    float light;
    float onset;
    float flow;
    vec4 bands;
    vec3 acc;
    vec3 sec;
    vec3 hi;
    vec3 warm;
};
