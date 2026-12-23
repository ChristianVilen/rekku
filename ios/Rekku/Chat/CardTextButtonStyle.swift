import SwiftUI

/// A text button on a small card, with enough room for a finger.
struct CardTextButtonStyle: ButtonStyle {
  @Environment(\.isEnabled) private var isEnabled

  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .font(.subheadline.weight(.semibold))
      .foregroundStyle(Theme.accent)
      .lineLimit(1)
      .padding(.horizontal, 10)
      .frame(minWidth: 44, minHeight: 44)
      .contentShape(.rect)
      .opacity(isEnabled ? (configuration.isPressed ? 0.5 : 1) : 0.4)
  }
}
