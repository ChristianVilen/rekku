import SwiftUI

/// A large button as wide as its card.
struct CardButtonStyle: ButtonStyle {
  enum Look {
    case prominent
    case plain
    case destructive
    case destructiveProminent
  }

  var look = Look.plain

  func makeBody(configuration: Configuration) -> some View {
    CardButtonBody(look: look, isPressed: configuration.isPressed) { configuration.label }
  }
}

private struct CardButtonBody<Label: View>: View {
  let look: CardButtonStyle.Look
  let isPressed: Bool
  @ViewBuilder let label: Label

  @Environment(\.isEnabled) private var isEnabled

  var body: some View {
    label
      .fontWeight(.semibold)
      .multilineTextAlignment(.center)
      .foregroundStyle(textColor)
      .padding(.horizontal, 14)
      .padding(.vertical, 12)
      .frame(maxWidth: .infinity, minHeight: 50)
      .background(fill, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(look == .destructive ? Theme.border : .clear, lineWidth: 1)
      }
      .contentShape(.rect(cornerRadius: 12))
      .opacity(isEnabled ? (isPressed ? 0.7 : 1) : 0.4)
  }

  private var textColor: Color {
    switch look {
    case .prominent, .destructiveProminent: Theme.onAccent
    case .plain: Theme.strong
    case .destructive: Theme.failure
    }
  }

  private var fill: Color {
    switch look {
    case .prominent: Theme.accent
    case .destructiveProminent: Theme.failure
    case .plain: Theme.raised
    // Red text has too little contrast on `raised`.
    case .destructive: Theme.background
    }
  }
}
