import SwiftUI

/// Fades the chat out behind the controls under it.
struct ControlsBackdrop: View {
  var body: some View {
    VStack(spacing: 0) {
      LinearGradient(
        colors: [Theme.background.opacity(0), Theme.background],
        startPoint: .top, endPoint: .bottom
      )
      .frame(height: 24)
      Theme.background
    }
    .padding(.top, -16)
    .ignoresSafeArea()
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }
}

/// A short red border around the chat when the owner taps Stop.
struct InterruptFlashOverlay: View {
  let trigger: Int

  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var isFlashing = false

  var body: some View {
    Rectangle()
      .strokeBorder(Theme.failure.opacity(isFlashing ? 0.7 : 0), lineWidth: 3)
      .ignoresSafeArea()
      .allowsHitTesting(false)
      .accessibilityHidden(true)
      .task(id: trigger) {
        guard trigger > 0 else { return }
        withAnimation(.easeOut(duration: reduceMotion ? 0.08 : 0.05)) {
          isFlashing = true
        }
        try? await Task.sleep(for: .milliseconds(90))
        guard !Task.isCancelled else { return }
        withAnimation(.easeOut(duration: 0.24)) {
          isFlashing = false
        }
      }
  }
}
