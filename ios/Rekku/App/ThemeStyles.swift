import SwiftUI

extension View {
  /// The look of a small card that floats over other content.
  func floatingCard(border: Color = Theme.border, cornerRadius: CGFloat = 12) -> some View {
    background(Theme.panel, in: .rect(cornerRadius: cornerRadius))
      .overlay {
        RoundedRectangle(cornerRadius: cornerRadius)
          .strokeBorder(border, lineWidth: 1)
          .allowsHitTesting(false)
      }
      .shadow(color: Theme.shade.opacity(0.25), radius: 8, y: 3)
  }

  /// The colours of a form or a list in a sheet. Put it on the `Form` or the `List`, and
  /// `themedRows` on its rows.
  func themedForm() -> some View {
    scrollContentBackground(.hidden)
      .background(Theme.panel, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
  }

  func themedRows() -> some View {
    listRowBackground(Theme.background)
      .listRowSeparatorTint(Theme.border)
      .buttonStyle(FormButtonStyle())
      .labeledContentStyle(MutedValueStyle())
  }
}

/// The system button of a form row. The text colour of `themedForm` would hide what is a button.
private struct FormButtonStyle: PrimitiveButtonStyle {
  func makeBody(configuration: Configuration) -> some View {
    FormButton(configuration: configuration)
  }
}

private struct FormButton: View {
  let configuration: PrimitiveButtonStyleConfiguration

  @Environment(\.isEnabled) private var isEnabled

  var body: some View {
    Button(configuration)
      .foregroundStyle(configuration.role == .destructive ? Theme.failure : Theme.accent)
      .opacity(isEnabled ? 1 : 0.4)
  }
}

private struct MutedValueStyle: LabeledContentStyle {
  func makeBody(configuration: Configuration) -> some View {
    LabeledContent {
      configuration.content
        .foregroundStyle(Theme.muted)
    } label: {
      configuration.label
    }
  }
}
