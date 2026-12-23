import RekkuProtocol
import SwiftUI

/// Tells the owner that the server has no connection to Chasm, so the agents and the chat can be
/// old. Shows nothing while the server is connected.
struct ChasmBanner: View {
  let chasm: Chasm?

  var body: some View {
    if let chasm, let message = chasm.ownerMessage {
      Label {
        Text(message)
          .frame(maxWidth: .infinity, alignment: .leading)
      } icon: {
        if chasm.state == .connecting {
          ProgressView()
            .controlSize(.small)
        } else {
          Image(systemName: "exclamationmark.triangle.fill")
            .foregroundStyle(Theme.waiting)
        }
      }
      .font(.footnote)
      .padding(.horizontal, 14)
      .padding(.vertical, 10)
      .floatingCard()
      .padding(.horizontal, 16)
      .padding(.vertical, 6)
      .accessibilityElement(children: .combine)
    }
  }
}

extension Chasm {
  /// The message to show, or `nil` while the server is connected to Chasm. The server writes
  /// commands in Markdown code marks.
  var ownerMessage: AttributedString? {
    guard state != .connected else { return nil }
    let text =
      message
      ?? (state == .connecting
        ? "The Mac connects to Chasm. The agents can be old."
        : "The Mac has no connection to Chasm. The agents can be old.")
    return (try? AttributedString(markdown: text)) ?? AttributedString(text)
  }
}
