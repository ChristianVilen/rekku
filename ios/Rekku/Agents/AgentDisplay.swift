import Foundation
import RekkuProtocol

extension Agent {
  /// The git branch, or the worktree name when the agent has no branch.
  var branchTitle: String {
    if let branch, !branch.isEmpty { return branch }
    return worktree.isEmpty ? project : worktree
  }

  /// The title of the chat, or the branch when the chat has no title.
  var chatTitle: String {
    let title = title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return title.isEmpty ? branchTitle : title
  }

  /// Why a waiting agent needs the owner. `nil` when the agent does not wait.
  var reasonText: String? {
    guard status == .waiting else { return nil }
    return switch reason {
    case .approval: "Wants approval"
    case .question: "Asked a question"
    case .turnFailed: "The last turn failed"
    case .runLost: "The agent stopped"
    case .rateLimited: "Rate limit reached"
    case .signedOut: "Sign in again on the Mac"
    case .setupStopped: "Setup stopped"
    case .other, .unknown, nil: "Needs you on the Mac"
    }
  }

  /// Why the owner cannot archive the agent now, as in Chasm. The server can still refuse it for
  /// another reason.
  var archiveBlocker: String? {
    switch (status, reason) {
    case (.working, _): "The agent works"
    case (.waiting, .approval), (.waiting, .question): "It waits for you"
    default: nil
    }
  }

  /// When a snoozed agent wakes, for example "until 9:00".
  var snoozeText: String {
    if snoozedUntilWoken { return String(localized: "until you wake it") }
    guard let until = snoozedUntilDate else { return String(localized: "until needed") }
    return String(localized: "until \(SnoozeChoice.timeText(until, now: .now, calendar: .current))")
  }
}
