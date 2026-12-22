// Draws the app icon: the rune Ansuz, linked with speech, in a voice wave inside the glow.
// Run from the repository root: swift macos/scripts/make-icon.swift macos/Resources/Cantrip.icns
import AppKit

let space = CGColorSpace(name: CGColorSpace.sRGB)!

func color(_ hex: UInt32, _ alpha: CGFloat = 1) -> CGColor {
    CGColor(colorSpace: space, components: [16, 8, 0].map { CGFloat(hex >> $0 & 255) / 255 } + [alpha])!
}

func gradient(_ colors: [CGColor]) -> CGGradient {
    CGGradient(colorsSpace: space, colors: colors as CFArray, locations: nil)!
}

/// Coordinates are on Apple's 1024-point icon grid. Small sizes drop the outer bars and use thicker strokes.
func draw(pixels: Int) -> CGImage {
    let small = pixels <= 32
    let context = CGContext(data: nil, width: pixels, height: pixels, bitsPerComponent: 8, bytesPerRow: 0, space: space,
                            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    let scale = CGFloat(pixels) / 1024
    context.scaleBy(x: scale, y: scale)
    let tile = CGRect(x: 100, y: 100, width: 824, height: 824)
    let shape = CGPath(roundedRect: tile, cornerWidth: 186, cornerHeight: 186, transform: nil)

    // Shadow sizes are in pixels, not points.
    context.saveGState()
    context.setShadow(offset: CGSize(width: 0, height: -12 * scale), blur: 28 * scale, color: color(0, 0.35))
    context.addPath(shape)
    context.setFillColor(color(0x23252E))
    context.fillPath()
    context.restoreGState()
    context.addPath(shape)
    context.clip()
    context.drawLinearGradient(gradient([color(0x23252E), color(0x0E0F14)]), start: CGPoint(x: 0, y: 924), end: CGPoint(x: 0, y: 100), options: [])

    let inset: CGFloat = small ? 72 : 84
    let ring = CGPath(roundedRect: tile.insetBy(dx: inset, dy: inset), cornerWidth: 202 - inset, cornerHeight: 202 - inset, transform: nil)
    for (width, alpha) in small ? [(CGFloat(40), CGFloat(1))] : [(84, 0.10), (52, 0.18), (28, 0.35), (16, 1)] {
        context.saveGState()
        context.addPath(ring.copy(strokingWithWidth: width, lineCap: .round, lineJoin: .round, miterLimit: 1))
        context.clip()
        context.drawLinearGradient(gradient([color(0xF3EEFF, alpha), color(0xB9A6FF, alpha)]),
                                   start: CGPoint(x: 190, y: 830), end: CGPoint(x: 830, y: 190), options: [])
        context.restoreGState()
    }

    let glyph = CGMutablePath()
    func stroke(_ points: [CGPoint], _ width: CGFloat) {
        let line = CGMutablePath()
        line.addLines(between: points)
        glyph.addPath(line.copy(strokingWithWidth: width, lineCap: .round, lineJoin: .round, miterLimit: 1))
    }
    func rune(x: CGFloat, height: CGFloat, width: CGFloat) {
        let at = { (dx: CGFloat, dy: CGFloat) in CGPoint(x: x + dx * height, y: 512 + (dy - 0.5) * height) }
        stroke([at(0, 0), at(0, 1), at(0.44, 0.72)], width)
        stroke([at(0, 0.70), at(0.44, 0.42)], width)
    }
    if small {
        rune(x: 420, height: 430, width: 84)
    } else {
        for (x, height) in [(292, 74), (369, 172), (660, 172), (732, 74)] as [(CGFloat, CGFloat)] {
            stroke([CGPoint(x: x, y: 512 - height / 2), CGPoint(x: x, y: 512 + height / 2)], 43)
        }
        rune(x: 455, height: 328, width: 49)
        context.setShadow(offset: .zero, blur: 60 * scale, color: color(0xC9B6FF, 0.45))
    }
    context.addPath(glyph)
    context.setFillColor(color(0xFFFFFF))
    context.fillPath()
    return context.makeImage()!
}

func writeIcon(to output: String) throws -> Int32 {
    let iconset = FileManager.default.temporaryDirectory.appendingPathComponent("Cantrip-\(UUID().uuidString).iconset")
    try FileManager.default.createDirectory(at: iconset, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: iconset) }
    for points in [16, 32, 128, 256, 512] {
        for factor in [1, 2] {
            let name = "icon_\(points)x\(points)\(factor == 2 ? "@2x" : "").png"
            let png = NSBitmapImageRep(cgImage: draw(pixels: points * factor)).representation(using: .png, properties: [:])!
            try png.write(to: iconset.appendingPathComponent(name))
        }
    }
    let tool = try Process.run(URL(fileURLWithPath: "/usr/bin/iconutil"), arguments: ["-c", "icns", "-o", output, iconset.path])
    tool.waitUntilExit()
    return tool.terminationStatus
}

exit(try writeIcon(to: CommandLine.arguments[1]))
