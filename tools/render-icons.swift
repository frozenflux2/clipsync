// Renders an SVG to square PNGs with macOS's own SVG support, which handles
// strokes and rounded corners that Fyne's renderer does not.
//
//   swift tools/render-icons.swift assets/icon.svg build/icons icon 16 32 ... 1024
import AppKit

let args = CommandLine.arguments
guard args.count >= 5, let image = NSImage(contentsOfFile: args[1]) else {
    FileHandle.standardError.write("usage: render-icons SVG OUTDIR PREFIX SIZE...\n(or the SVG could not be read)\n".data(using: .utf8)!)
    exit(1)
}
let outDir = URL(fileURLWithPath: args[2])
try FileManager.default.createDirectory(at: outDir, withIntermediateDirectories: true)
for sizeArg in args[4...] {
    let size = Int(sizeArg)!
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: size, pixelsHigh: size,
                               bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                               colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    rep.size = NSSize(width: size, height: size)
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    NSGraphicsContext.current?.imageInterpolation = .high
    image.draw(in: NSRect(x: 0, y: 0, width: size, height: size))
    NSGraphicsContext.restoreGraphicsState()
    let png = rep.representation(using: .png, properties: [:])!
    try png.write(to: outDir.appendingPathComponent("\(args[3])_\(size).png"))
}
