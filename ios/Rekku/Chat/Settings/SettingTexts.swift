import Foundation
import RekkuProtocol

enum EffortName {
  static func text(for effort: String) -> String {
    switch effort {
    case "low": String(localized: "Low")
    case "medium": String(localized: "Medium")
    case "high": String(localized: "High")
    case "xhigh": String(localized: "Extra high")
    case "max": String(localized: "Max")
    default: effort.prefix(1).uppercased() + effort.dropFirst()
    }
  }
}

extension PermissionMode {
  var name: String {
    switch self {
    case .default: String(localized: "Default")
    case .acceptEdits: String(localized: "Accept edits")
    case .plan: String(localized: "Plan")
    case .auto: String(localized: "Auto")
    case .bypass: String(localized: "Bypass permissions")
    case .unknown(let value): value
    }
  }

  /// What the agent does in this mode. `nil` for a mode that the app does not know.
  var explanation: String? {
    switch self {
    case .default: String(localized: "Asks as its own settings say")
    case .acceptEdits: String(localized: "Makes edits without asking")
    case .plan: String(localized: "Changes nothing until you approve its plan")
    case .auto: String(localized: "Claude reviews tool calls and may ask you")
    case .bypass: String(localized: "Runs everything without asking")
    case .unknown: nil
    }
  }
}

extension SettingTime {
  var text: String {
    switch self {
    case .nextTurn, .unknown: String(localized: "From the next turn")
    case .soon: String(localized: "Switching now")
    case .turnEnd: String(localized: "After this turn")
    }
  }
}
