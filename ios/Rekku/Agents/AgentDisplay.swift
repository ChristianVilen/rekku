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
    reasonText(now: .now)
  }

  func reasonText(now: Date, calendar: Calendar = .current) -> String? {
    guard status == .waiting else { return nil }
    if let open = openRequest?.trimmingCharacters(in: .whitespacesAndNewlines), !open.isEmpty {
      return open
    }
    return switch reason {
    case .approval: "Wants approval"
    case .question: "Asked a question"
    case .turnFailed: "The last turn failed"
    case .runLost: "The agent stopped"
    case .rateLimited: usageLimitRowText(now: now, calendar: calendar) ?? "Usage limit"
    case .signedOut: "Sign in again on the Mac"
    case .setupStopped: "Setup stopped"
    case .other, .unknown, nil: "Needs you on the Mac"
    }
  }

  /// `true` when a usage limit stopped the agent. It stays `true` after the reset, until the agent
  /// works again.
  var isAtUsageLimit: Bool {
    switch status {
    case .waiting: reason == .rateLimited
    case .working: false
    case .done, .idle, .unknown: usageLimit != nil
    }
  }

  func usageLimitRowText(now: Date, calendar: Calendar = .current) -> String? {
    guard isAtUsageLimit else { return nil }
    let isRateLimitedWaiting = status == .waiting
    guard let resetsAt = usageLimit?.resetsAtDate else { return "Usage limit" }
    if resetsAt > now {
      return
        "Usage limit · resets \(Self.usageLimitTimeText(resetsAt, now: now, calendar: calendar))"
    }
    if isRateLimitedWaiting {
      return "Usage limit reset · send a message to continue"
    }
    return usageLimit?.continues == true ? "Usage limit reset · continuing" : "Usage limit reset"
  }

  /// The schedule for `TimelineView(.explicit(_:))`: `now` for the initial render, midnight of
  /// `resetsAt`'s day (when `resetsAt` is on a later day), and `resetsAt` itself. Empty once
  /// `resetsAt` has passed.
  func usageLimitRefreshDates(now: Date, calendar: Calendar = .current) -> [Date] {
    guard let resetsAt = usageLimit?.resetsAtDate, resetsAt > now else { return [] }
    let resetDayStart = calendar.startOfDay(for: resetsAt)
    var dates = [now]
    if !calendar.isDate(resetsAt, inSameDayAs: now), resetDayStart > now, resetDayStart < resetsAt {
      dates.append(resetDayStart)
    }
    dates.append(resetsAt)
    return dates
  }

  func usageLimitBannerText(now: Date, calendar: Calendar = .current) -> String? {
    guard let text = usageLimitRowText(now: now, calendar: calendar) else { return nil }
    if let limit = usageLimit, limit.continues, let resetsAt = limit.resetsAtDate, resetsAt > now {
      return "\(text), then continues by itself"
    }
    return text
  }

  static func usageLimitTimeText(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
    let time = Date.FormatStyle(calendar: calendar, timeZone: calendar.timeZone).hour().minute()
    if calendar.isDate(date, inSameDayAs: now) {
      return date.formatted(time)
    }
    return date.formatted(time.month(.abbreviated).day())
  }

  /// Why the owner cannot archive the agent or hand it over now, as in Chasm. The server can still
  /// refuse it for another reason.
  var archiveBlocker: String? {
    switch (status, reason) {
    case (.working, _): "The agent works"
    case (.waiting, .approval), (.waiting, .question): "It waits for you"
    default: nil
    }
  }

  var stuckPromptsText: String? {
    guard let count = stuckPrompts, count > 0 else { return nil }
    return count == 1
      ? String(localized: "1 prompt not sent") : String(localized: "\(count) prompts not sent")
  }

  /// The unsent text of the chat on one line. `nil` when there is none.
  var draftPreview: String? {
    let text = draft?.split(whereSeparator: \.isWhitespace).joined(separator: " ") ?? ""
    return text.isEmpty ? nil : text
  }

  /// When a snoozed agent wakes, for example "until 9:00".
  var snoozeText: String {
    if snoozedUntilWoken { return String(localized: "until you wake it") }
    guard let until = snoozedUntilDate else { return String(localized: "until needed") }
    return String(localized: "until \(SnoozeChoice.timeText(until, now: .now, calendar: .current))")
  }
}
