#version 440
layout(location = 0) out vec4 color;
layout(std140, binding = 0) uniform buf { mat4 qt_Matrix; float qt_Opacity; };
void main() { color = vec4(0); }
