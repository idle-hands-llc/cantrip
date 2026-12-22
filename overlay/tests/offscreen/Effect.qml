import QtQuick

ShaderEffect {
  required property url shader
  readonly property bool shaderLoaded: status === ShaderEffect.Compiled

  anchors.fill: parent
  opacity: 0.75
  property real u_time: 1.75
  property real u_level: 0.5
  property real u_radius: 4
  property real u_style: 0
  property vector2d u_resolution: Qt.vector2d(width, height)
  property vector4d u_rect: Qt.vector4d(31, 24, 44, 26)
  fragmentShader: shader
}
