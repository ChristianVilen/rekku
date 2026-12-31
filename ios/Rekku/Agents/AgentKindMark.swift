import RekkuProtocol
import SwiftUI

/// The mark of the agent program: Claude Code or Antigravity.
struct AgentKindMark: View {
  let kind: AgentKind
  /// The width at the default text size.
  var size: CGFloat = 15

  @ScaledMetric(relativeTo: .body) private var scale = 1.0

  var body: some View {
    image
      .resizable()
      .scaledToFit()
      .foregroundStyle(color)
      .frame(width: size * scale, height: size * scale)
      .accessibilityLabel(Text(verbatim: kind.title))
  }

  private var image: Image {
    switch kind {
    case .claude: Image(.agentClaude)
    case .agy: Image(.agentAntigravity)
    case .unknown: Image(systemName: "cpu")
    }
  }

  private var color: Color {
    switch kind {
    case .claude: Theme.claude
    case .agy: Theme.antigravity
    case .unknown: Theme.muted
    }
  }
}

extension AgentKind {
  var displayName: String {
    switch self {
    case .claude: "Claude Code"
    case .agy: "Antigravity"
    case .unknown(let value): value
    }
  }

  fileprivate var title: String {
    switch self {
    case .claude: "Claude"
    case .agy: "Antigravity"
    case .unknown(let value): value
    }
  }
}
