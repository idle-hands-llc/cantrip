layout(location = 0) in vec2 qt_TexCoord0;
layout(location = 0) out vec4 fragColor;

// Metal uses binding 0 (272 bytes). Qt prepends its 64-byte matrix (336 bytes).
// Offsets below are Metal / Qt; preserve the Qt names and append new fields.
layout(std140, binding = 0) uniform buf {
#ifndef CANTRIP_METAL
    mat4 qt_Matrix;
#endif
    float qt_Opacity;    //   0 /  64
    float u_time;        //   4 /  68
    float u_level;       //   8 /  72
    float u_radius;      //  12 /  76
    float u_style;       //  16 /  80
    vec2 u_resolution;   //  24 /  88
    vec4 u_rect;         //  32 /  96
    vec4 u_accent;       //  48 / 112
    vec4 u_secondary;    //  64 / 128
    vec4 u_highlight;    //  80 / 144
    vec4 u_warm;         //  96 / 160
    vec4 u_bands;        // 112 / 176
    vec4 u_extra;        // 128 / 192
    vec4 u_w0;           // 144 / 208
    vec4 u_w1;
    vec4 u_w2;
    vec4 u_w3;
    vec4 u_w4;
    vec4 u_w5;
    vec4 u_w6;
    vec4 u_w7;           // 256 / 320
};
