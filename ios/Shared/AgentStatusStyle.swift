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

extension DiscreteFormatStyle where Self == SystemFormatStyle.DateOffset {
  /// The time since `since` in its largest unit only, for example "50 min". The system updates
  /// a `Text` with this format, so the view needs no timer.
  static func agentRunTime(since: Date) -> Self {
    SystemFormatStyle.DateOffset(
      to: since, allowedFields: [.day, .hour, .minute, .second], maxFieldCount: 1, sign: .never)
  }
}
