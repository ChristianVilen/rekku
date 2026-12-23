import RekkuProtocol
import SwiftUI

/// The status of an agent as a circle, like in Chasm. Each status has its own symbol, so the mark
/// does not depend on colour alone.
struct StatusMark: View {
  let status: AgentStatus
  /// A question gets its own symbol.
  var reason: AgentReason? = nil
  /// The diameter at the default text size.
  var size: CGFloat = 17

  @ScaledMetric(relativeTo: .body) private var scale = 1.0

  var body: some View {
    ZStack {
      if status == .working {
        WorkingRing()
      } else {
        Image(systemName: symbolName)
          .resizable()
          .symbolRenderingMode(.palette)
          .foregroundStyle(status == .waiting ? Theme.onAccent : status.color, status.color)
          .fontWeight(.semibold)
      }
    }
    .frame(width: size * scale, height: size * scale)
    .accessibilityElement()
    .accessibilityLabel(status.label)
  }

  private var symbolName: String {
    status == .waiting && reason == .question ? "questionmark.circle.fill" : status.symbolName
  }
}

/// A part of a circle that turns while something runs.
struct WorkingRing: View {
  @State private var isTurning = false
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    GeometryReader { geometry in
      let lineWidth = max(geometry.size.width * 0.13, 1.5)
      Circle()
        .inset(by: lineWidth / 2)
        .trim(from: 0.12, to: 0.88)
        .stroke(Theme.working, style: StrokeStyle(lineWidth: lineWidth, lineCap: .round))
    }
    // Only the rotation. With `animation(_:value:)` the ring also moves for ever between two places
    // when the layout around it changes at the start.
    .animation(reduceMotion ? nil : .linear(duration: 1.15).repeatForever(autoreverses: false)) {
      $0.rotationEffect(.degrees(isTurning ? 360 : 0))
    }
    .geometryGroup()
    .onAppear { isTurning = !reduceMotion }
    .onDisappear { isTurning = false }
    .accessibilityHidden(true)
  }
}
