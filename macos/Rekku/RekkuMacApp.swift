import AppKit
import SwiftUI

@main
struct RekkuMacApp: App {
  @State private var model: MenuBarModel

  init() {
    Self.terminateOlderInstances()
    let model = MenuBarModel()
    model.startMonitoring()
    _model = State(initialValue: model)
  }

  /// Replaces any earlier menu-bar instance so relaunching never leaves two icons.
  private static func terminateOlderInstances() {
    guard let bundleID = Bundle.main.bundleIdentifier else { return }
    let currentPID = ProcessInfo.processInfo.processIdentifier
    for app in NSRunningApplication.runningApplications(withBundleIdentifier: bundleID)
    where app.processIdentifier != currentPID {
      app.terminate()
    }
  }

  var body: some Scene {
    MenuBarExtra {
      MenuBarContentView(model: model)
    } label: {
      MenuBarLabel(isAwakeActive: model.awake?.active == true)
    }
    .menuBarExtraStyle(.window)
  }
}

private struct MenuBarLabel: View {
  let isAwakeActive: Bool

  private static let idleIcon = makeTerrierMenuBarImage(isAwakeActive: false)
  private static let awakeIcon = makeTerrierMenuBarImage(isAwakeActive: true)

  var body: some View {
    Image(nsImage: isAwakeActive ? Self.awakeIcon : Self.idleIcon)
      .accessibilityLabel(isAwakeActive ? "Rekku, keeping Mac awake" : "Rekku")
  }

  /// Draws Rekku's minimal side-profile Wire Fox Terrier mark as an 18×18 pt menu-bar template
  /// image so it stays crisp at every display scale and adapts to Light/Dark menu bars.
  private static func makeTerrierMenuBarImage(isAwakeActive: Bool) -> NSImage {
    let size = NSSize(width: 18, height: 18)
    let image = NSImage(size: size, flipped: true) { rect in
      // Scale from the 100×100 mark space, zoomed slightly so the silhouette fills the 18 pt bar.
      let scale = rect.width / 72
      let offsetX: CGFloat = -14 * scale
      let offsetY: CGFloat = -15 * scale
      func pt(_ x: CGFloat, _ y: CGFloat) -> NSPoint {
        NSPoint(x: x * scale + offsetX, y: y * scale + offsetY)
      }

      NSColor.black.setStroke()
      NSColor.black.setFill()

      let strokeWidth: CGFloat = 1.65

      // Folded V-ear.
      let ear = NSBezierPath()
      ear.lineWidth = strokeWidth
      ear.lineCapStyle = .round
      ear.lineJoinStyle = .round
      ear.move(to: pt(39, 36))
      ear.curve(to: pt(39, 29), controlPoint1: pt(36, 33), controlPoint2: pt(36, 31))
      ear.line(to: pt(47, 25))
      ear.curve(to: pt(50, 29), controlPoint1: pt(50, 25), controlPoint2: pt(50, 27))
      ear.curve(to: pt(49, 39), controlPoint1: pt(51, 35), controlPoint2: pt(50, 38))
      ear.curve(to: pt(39, 32), controlPoint1: pt(45, 38), controlPoint2: pt(42, 35))
      ear.stroke()

      // Forehead, snout, beard, and cheek.
      let head = NSBezierPath()
      head.lineWidth = strokeWidth
      head.lineCapStyle = .round
      head.lineJoinStyle = .round
      head.move(to: pt(50, 29))
      head.line(to: pt(60, 34))
      head.curve(to: pt(64, 39), controlPoint1: pt(62, 36), controlPoint2: pt(63, 37))
      head.line(to: pt(74, 46))
      head.curve(to: pt(72, 54), controlPoint1: pt(76, 51), controlPoint2: pt(75, 53))
      head.curve(to: pt(65, 61), controlPoint1: pt(69, 57), controlPoint2: pt(67, 59))
      head.line(to: pt(63, 57.5))
      head.line(to: pt(60.5, 60))
      head.curve(to: pt(55, 54), controlPoint1: pt(58, 56), controlPoint2: pt(56, 55))
      head.curve(to: pt(44, 48), controlPoint1: pt(47, 53), controlPoint2: pt(45, 51))
      head.stroke()

      // Back of neck.
      let backNeck = NSBezierPath()
      backNeck.lineWidth = strokeWidth
      backNeck.lineCapStyle = .round
      backNeck.move(to: pt(37, 37))
      backNeck.curve(to: pt(24, 62), controlPoint1: pt(33, 47), controlPoint2: pt(28, 55))
      backNeck.stroke()

      // Front of neck.
      let frontNeck = NSBezierPath()
      frontNeck.lineWidth = strokeWidth
      frontNeck.lineCapStyle = .round
      frontNeck.move(to: pt(51, 53))
      frontNeck.curve(to: pt(50.5, 74), controlPoint1: pt(49, 60), controlPoint2: pt(49.5, 68))
      frontNeck.stroke()

      // Eye.
      let eyeCenter = pt(57.5, 40.5)
      let eyeRadius: CGFloat = 0.9
      NSBezierPath(
        ovalIn: NSRect(
          x: eyeCenter.x - eyeRadius, y: eyeCenter.y - eyeRadius,
          width: eyeRadius * 2, height: eyeRadius * 2)
      ).fill()

      // Nose.
      let noseCenter = pt(73.5, 48.2)
      let noseRadius: CGFloat = 1.2
      NSBezierPath(
        ovalIn: NSRect(
          x: noseCenter.x - noseRadius, y: noseCenter.y - noseRadius,
          width: noseRadius * 2, height: noseRadius * 2)
      ).fill()

      // Subtle top-right dot while keeping the Mac awake.
      if isAwakeActive {
        NSBezierPath(ovalIn: NSRect(x: 13.5, y: 1.5, width: 3.5, height: 3.5)).fill()
      }
      return true
    }
    image.isTemplate = true
    return image
  }
}
