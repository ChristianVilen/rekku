import RekkuProtocol
import SwiftUI

/// How the agent list and the Live Activity panel show a status. Each status has its own symbol,
/// so the status does not depend on colour alone.
extension AgentStatus {
  var symbolName: String {
    switch self {
    case .waiting: "exclamationmark.circle.fill"
    case .working: "circle.dashed"
    case .done: "checkmark.circle"
    case .idle: "circle"
    case .unknown: "questionmark.circle"
    }
  }

  var color: Color {
    switch self {
    case .waiting: Theme.waiting
    case .working: Theme.working
    case .done: Theme.done
    case .idle, .unknown: Theme.faint
    }
  }

  var label: Text {
    switch self {
    case .waiting: Text("Waiting for you")
    case .working: Text("Working")
    case .done: Text("Done")
    case .idle: Text("Idle")
    case .unknown(let value): Text("Status \(value)")
    }
  }
}

extension PanelRow {
  var panelSymbolName: String { panelVisuals.symbolName }
  var panelColor: Color { panelVisuals.color }
  var panelTag: LocalizedStringResource? { panelVisuals.tag }
  var panelAccessibilityLabel: Text { panelVisuals.accessibilityLabel }

  var hasProgress: Bool {
    (added ?? 0) > 0 || (deleted ?? 0) > 0 || (subagents ?? 0) > 0
  }

  private var panelVisuals: PanelRowVisuals {
    guard status == .waiting else {
      return PanelRowVisuals(
        symbolName: status.symbolName,
        color: status.color,
        tag: nil,
        accessibilityLabel: status.label)
    }
    if automation {
      switch reason {
      case .turnFailed:
        return PanelRowVisuals(
          symbolName: "exclamationmark.triangle.fill",
          color: Theme.failure,
          tag: "Auto",
          accessibilityLabel: Text("Automation failed"))
      case .approval:
        return PanelRowVisuals(
          symbolName: "bolt.circle.fill",
          color: Theme.waiting,
          tag: "Approve",
          accessibilityLabel: Text("Automation needs approval"))
      case .question:
        return PanelRowVisuals(
          symbolName: "bolt.circle.fill",
          color: Theme.waiting,
          tag: "Question",
          accessibilityLabel: Text("Automation has a question"))
      default:
        return PanelRowVisuals(
          symbolName: "bolt.circle.fill",
          color: Theme.waiting,
          tag: "Auto",
          accessibilityLabel: Text("Automation needs you"))
      }
    }
    switch reason {
    case .approval:
      return PanelRowVisuals(
        symbolName: "hand.raised.fill",
        color: Theme.waiting,
        tag: "Approve",
        accessibilityLabel: Text("Needs approval"))
    case .question:
      return PanelRowVisuals(
        symbolName: "questionmark.circle.fill",
        color: Theme.waiting,
        tag: "Question",
        accessibilityLabel: Text("Has a question"))
    case .turnFailed:
      return PanelRowVisuals(
        symbolName: "exclamationmark.triangle.fill",
        color: Theme.failure,
        tag: "Failed",
        accessibilityLabel: Text("Turn failed"))
    case .runLost:
      return PanelRowVisuals(
        symbolName: "xmark.circle.fill",
        color: Theme.failure,
        tag: "Stopped",
        accessibilityLabel: Text("Stopped unexpectedly"))
    case .setupStopped:
      return PanelRowVisuals(
        symbolName: "wrench.and.screwdriver.fill",
        color: Theme.failure,
        tag: "Setup",
        accessibilityLabel: Text("Setup stopped"))
    case .signedOut:
      return PanelRowVisuals(
        symbolName: "person.crop.circle.badge.exclamationmark",
        color: Theme.waiting,
        tag: "Sign in",
        accessibilityLabel: Text("Needs sign-in"))
    case .rateLimited:
      return PanelRowVisuals(
        symbolName: "clock.badge.exclamationmark",
        color: Theme.waiting,
        tag: "Limit",
        accessibilityLabel: Text("Rate limit reached"))
    case .other, .unknown, nil:
      return PanelRowVisuals(
        symbolName: AgentStatus.waiting.symbolName,
        color: Theme.waiting,
        tag: nil,
        accessibilityLabel: AgentStatus.waiting.label)
    }
  }
}

private struct PanelRowVisuals {
  let symbolName: String
  let color: Color
  let tag: LocalizedStringResource?
  let accessibilityLabel: Text
}

extension DiscreteFormatStyle where Self == SystemFormatStyle.DateOffset {
  /// The time since `since` in its largest unit only, for example "50 min". The system updates
  /// a `Text` with this format, so the view needs no timer.
  static func agentRunTime(since: Date) -> Self {
    SystemFormatStyle.DateOffset(
      to: since, allowedFields: [.day, .hour, .minute, .second], maxFieldCount: 1, sign: .never)
  }
}
