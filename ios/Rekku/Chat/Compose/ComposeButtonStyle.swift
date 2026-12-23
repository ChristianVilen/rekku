import SwiftUI

/// A flat button in the row under the text of the compose box.
struct ComposeButtonStyle: ButtonStyle {
  enum Look {
    case plain
    /// Turned on, for example while its chips show.
    case selected
    case prominent
    case recording
  }

  var look = Look.plain

  func makeBody(configuration: Configuration) -> some View {
    ComposeButtonBody(look: look, isPressed: configuration.isPressed) { configuration.label }
  }
}

private struct ComposeButtonBody<Label: View>: View {
  let look: ComposeButtonStyle.Look
  let isPressed: Bool
  @ViewBuilder let label: Label

  @Environment(\.isEnabled) private var isEnabled

  private static var shape: RoundedRectangle { RoundedRectangle(cornerRadius: 10) }

  var body: some View {
    label
      .labelStyle(.iconOnly)
      .font(.subheadline.weight(.semibold))
      .foregroundStyle(textColor)
      .lineLimit(1)
      .padding(.horizontal, 12)
      .frame(minWidth: 44, minHeight: 36)
      .background(fill, in: Self.shape)
      .overlay { Self.shape.strokeBorder(border, lineWidth: 1) }
      // 44 points high for the finger.
      .padding(.vertical, 4)
      .contentShape(.rect)
      .padding(.vertical, -4)
      .opacity(isEnabled ? (isPressed ? 0.7 : 1) : 0.4)
  }

  private var fill: Color {
    switch look {
    case .plain, .selected: Theme.raised
    case .prominent: Theme.accent
    case .recording: Theme.failure
    }
  }

  private var textColor: Color {
    switch look {
    case .plain, .selected: Theme.text
    case .prominent, .recording: Theme.onAccent
    }
  }

  private var border: Color {
    switch look {
    case .plain: Theme.border
    case .selected: Theme.accent
    case .prominent, .recording: .clear
    }
  }
}
