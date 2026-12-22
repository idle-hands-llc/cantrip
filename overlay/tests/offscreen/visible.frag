#version 440
layout(location = 0) in vec2 qt_TexCoord0;
layout(location = 0) out vec4 color;
layout(std140, binding = 0) uniform buf {
    mat4 qt_Matrix;
    float qt_Opacity;
    float u_time;
    float u_level;
    float u_radius;
    float u_style;
    vec2 u_resolution;
    vec4 u_rect;
};
void main() {
    vec2 pixel = qt_TexCoord0 * u_resolution;
    bool left = pixel.x < u_rect.x;
    bool top = pixel.y < u_rect.y;
    vec3 rgb = top ? (left ? vec3(1, 0, 0) : vec3(0, 0.5, 0))
                   : (left ? vec3(0, 0, 0.75) : vec3(1, 0.5, 0.75));
    color = vec4(rgb, 1) * qt_Opacity * u_level;
}
