import QtQuick

ShaderEffect {
  anchors.fill: parent
  readonly property bool shaderLoaded: status === ShaderEffect.Compiled
  readonly property bool shaderRejected: status === ShaderEffect.Error

  property real u_time
  property real u_level
  property real u_radius
  property real u_style
  property vector2d u_resolution: Qt.vector2d(width, height)
  property vector4d u_rect
  property color u_accent
  property color u_secondary
  property color u_highlight
  property color u_warm
  property vector4d u_bands
  property vector4d u_extra
  property vector4d u_w0
  property vector4d u_w1
  property vector4d u_w2
  property vector4d u_w3
  property vector4d u_w4
  property vector4d u_w5
  property vector4d u_w6
  property vector4d u_w7
}
