import SwiftUI

/// Minimal side-profile Wire Fox Terrier line mark matching Rekku's app icon.
struct RekkuMark: View {
  var lineWidth: CGFloat = 2.6

  var body: some View {
    GeometryReader { geometry in
      let side = min(geometry.size.width, geometry.size.height)
      let scale = side / 100
      let stroke = StrokeStyle(lineWidth: lineWidth, lineCap: .round, lineJoin: .round)

      ZStack {
        // Folded V-ear.
        Path { p in
          p.move(to: pt(39, 36, scale))
          p.addQuadCurve(to: pt(39, 29, scale), control: pt(36, 33, scale))
          p.addLine(to: pt(47, 25, scale))
          p.addQuadCurve(to: pt(50, 29, scale), control: pt(50, 25, scale))
          p.addQuadCurve(to: pt(49, 39, scale), control: pt(51, 35, scale))
          p.addQuadCurve(to: pt(39, 32, scale), control: pt(45, 38, scale))
        }
        .stroke(.primary, style: stroke)

        // Forehead, snout, two-tuft beard, and cheek curve.
        Path { p in
          p.move(to: pt(50, 29, scale))
          p.addLine(to: pt(60, 34, scale))
          p.addQuadCurve(to: pt(64, 39, scale), control: pt(62, 36, scale))
          p.addLine(to: pt(74, 46, scale))
          p.addQuadCurve(to: pt(72, 54, scale), control: pt(76, 51, scale))
          p.addQuadCurve(to: pt(65, 61, scale), control: pt(69, 57, scale))
          p.addLine(to: pt(63, 57.5, scale))
          p.addLine(to: pt(60.5, 60, scale))
          p.addQuadCurve(to: pt(55, 54, scale), control: pt(58, 56, scale))
          p.addQuadCurve(to: pt(44, 48, scale), control: pt(47, 53, scale))
        }
        .stroke(.primary, style: stroke)

        // Back of neck.
        Path { p in
          p.move(to: pt(37, 37, scale))
          p.addQuadCurve(to: pt(24, 62, scale), control: pt(31, 51, scale))
        }
        .stroke(.primary, style: stroke)

        // Front of neck.
        Path { p in
          p.move(to: pt(51, 53, scale))
          p.addQuadCurve(to: pt(50.5, 74, scale), control: pt(48.5, 63, scale))
        }
        .stroke(.primary, style: stroke)

        // Eye.
        Circle()
          .fill(.primary)
          .frame(width: 4.5 * scale, height: 4.5 * scale)
          .position(pt(57.5, 40.5, scale))

        // Nose.
        Ellipse()
          .fill(.primary)
          .frame(width: 6.2 * scale, height: 5.5 * scale)
          .rotationEffect(.degrees(22))
          .position(pt(73.5, 48.2, scale))
      }
      .frame(width: side, height: side)
      .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
    .aspectRatio(1, contentMode: .fit)
    .accessibilityHidden(true)
  }

  private func pt(_ x: CGFloat, _ y: CGFloat, _ scale: CGFloat) -> CGPoint {
    CGPoint(x: x * scale, y: y * scale)
  }
}

#if DEBUG
  #Preview("RekkuMark") {
    VStack(spacing: 24) {
      RekkuMark(lineWidth: 3.5)
        .frame(width: 96, height: 96)
        .foregroundStyle(.tint)
      RekkuMark(lineWidth: 2.2)
        .frame(width: 44, height: 44)
        .foregroundStyle(.secondary)
    }
    .padding()
  }
#endif
