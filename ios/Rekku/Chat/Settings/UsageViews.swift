import RekkuProtocol
import SwiftUI

/// How full a limit of a plan is.
enum UsageLevel {
  case normal, near, full

  /// Chasm warns from the same percentage.
  private static let nearLimit = 90

  init(used: Int) {
    self = used >= 100 ? .full : used >= Self.nearLimit ? .near : .normal
  }

  var color: Color {
    switch self {
    case .normal: Theme.accent
    case .near: Theme.waiting
    case .full: Theme.failure
    }
  }

  /// `nil` while there is nothing to warn about.
  var warning: String? {
    switch self {
    case .normal: nil
    case .near: String(localized: "Near the limit")
    case .full: String(localized: "Limit reached")
    }
  }
}

extension UsageSpan {
  /// `nil` for a value that the app does not know.
  var name: String? {
    switch self {
    case .fiveHours: String(localized: "5 hours")
    case .sevenDays: String(localized: "7 days")
    case .unknown: nil
    }
  }

  fileprivate var shortName: String {
    switch self {
    case .fiveHours: String(localized: "5h")
    case .sevenDays: String(localized: "7d")
    case .unknown(let value): value
    }
  }
}

extension UsageWindow {
  fileprivate var level: UsageLevel { UsageLevel(used: used) }

  fileprivate var percent: String { (Double(used) / 100).formatted(.percent) }

  fileprivate var spokenValue: String {
    [span.name, String(localized: "\(percent) used"), level.warning]
      .compactMap(\.self).joined(separator: ", ")
  }
}

extension PlanUsage {
  /// One window for each span: the one for all models, else the fullest.
  fileprivate var mainWindows: [UsageWindow] {
    [UsageSpan.fiveHours, .sevenDays].compactMap { span in
      let candidates = windows.filter { $0.span == span }
      return candidates.first { $0.group == nil } ?? candidates.max { $0.used < $1.used }
    }
  }

  fileprivate var fullestMainWindow: UsageWindow? {
    mainWindows.max { $0.used < $1.used }
  }

  /// Picks the fullest main window from the preferred kind's plan, falling back to the fullest
  /// main window across all plans when that kind has no active usage.
  static func highlighted(
    in plans: [PlanUsage], preferring preferredKind: AgentKind?
  ) -> (plan: PlanUsage, window: UsageWindow)? {
    if let preferredKind,
      let plan = plans.first(where: { $0.kind == preferredKind }),
      let window = plan.fullestMainWindow
    {
      return (plan, window)
    }
    return plans.compactMap { plan in plan.fullestMainWindow.map { (plan, $0) } }
      .max { $0.1.used < $1.1.used }
  }
}

/// The used parts of the plan in the navigation bar of a chat, for example "5h 42% · 7d 18%".
struct UsageSummary: View {
  let plan: PlanUsage
  let onOpen: () -> Void

  var body: some View {
    Button(action: onOpen) {
      HStack(spacing: 5) {
        ForEach(plan.mainWindows, id: \.span) { window in
          if window.span != plan.mainWindows.first?.span {
            Text(verbatim: "·")
              .foregroundStyle(Theme.muted)
          }
          UsageFigure(window: window)
        }
      }
      .font(.caption)
      .monospacedDigit()
      .lineLimit(1)
      .fixedSize()
      .frame(minHeight: 44)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    // As in `ChatHeader`.
    .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    .accessibilityLabel("Plan usage")
    .accessibilityValue(Text(verbatim: spokenValue))
    .accessibilityHint("Opens the limits in the agent settings")
  }

  private var spokenValue: String {
    plan.mainWindows.map(\.spokenValue).joined(separator: "; ")
  }
}

private struct UsageFigure: View {
  let window: UsageWindow

  var body: some View {
    HStack(spacing: 3) {
      UsageWarningMark(level: window.level)
      window.spanText
      window.percentText
    }
  }
}

private struct UsageWarningMark: View {
  let level: UsageLevel

  var body: some View {
    if level.warning != nil {
      Image(systemName: "exclamationmark.triangle.fill")
        .imageScale(.small)
        .foregroundStyle(level.color)
    }
  }
}

extension UsageWindow {
  fileprivate var spanText: Text {
    Text(verbatim: span.shortName).foregroundStyle(Theme.muted)
  }

  fileprivate var percentText: Text {
    Text(verbatim: percent)
      .fontWeight(.semibold)
      .foregroundStyle(level == .normal ? Theme.soft : level.color)
  }
}

/// The fullest main window of a plan, for example “7d 18% used”.
struct FullestUsage: View {
  let plan: PlanUsage

  var body: some View {
    if let window = plan.fullestMainWindow {
      HStack(spacing: 3) {
        UsageWarningMark(level: window.level)
        Text("\(window.spanText) \(window.percentText) used")
          .foregroundStyle(Theme.muted)
      }
      .monospacedDigit()
      .accessibilityElement(children: .ignore)
      .accessibilityLabel("\(plan.kind.displayName) plan usage")
      .accessibilityValue(Text(verbatim: window.spokenValue))
    }
  }
}

/// The open agent's plan usage when available, else the fullest main window across all plans,
/// sized for a navigation bar.
struct PlanUsageToolbarButton: View {
  let plans: [PlanUsage]
  var preferredKind: AgentKind? = nil
  let onOpen: () -> Void

  var body: some View {
    if let highlighted = PlanUsage.highlighted(in: plans, preferring: preferredKind) {
      Button(action: onOpen) {
        HStack(spacing: 4) {
          AgentKindMark(kind: highlighted.plan.kind, size: 11)
            .accessibilityHidden(true)
          UsageFigure(window: highlighted.window)
        }
        .font(.caption)
        .monospacedDigit()
        .lineLimit(1)
        .fixedSize()
      }
      // A navigation bar does not grow with the text.
      .dynamicTypeSize(...DynamicTypeSize.xxLarge)
      .accessibilityLabel("\(highlighted.plan.kind.displayName) plan usage")
      .accessibilityValue(Text(verbatim: highlighted.window.spokenValue))
      .accessibilityHint("Opens plan usage details")
    }
  }
}

/// All active plan limits across the owner's agent kinds.
struct PlanUsageSheet: View {
  let plans: [PlanUsage]

  @Environment(\.dismiss) private var dismiss

  var body: some View {
    NavigationStack {
      Group {
        if plans.isEmpty {
          ContentUnavailableView(
            "No plan usage",
            systemImage: "chart.bar",
            description: Text("Usage appears after an agent reports its limits.")
          )
          .frame(maxWidth: .infinity, maxHeight: .infinity)
          .background(Theme.panel, ignoresSafeAreaEdges: .all)
        } else {
          List {
            ForEach(plans, id: \.kind) { plan in
              UsageSection(plan: plan, title: plan.kind.displayName)
            }
          }
          .listStyle(.insetGrouped)
          .themedForm()
        }
      }
      .navigationTitle("Plan usage")
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
      }
    }
    .presentationDetents([.medium, .large])
    .presentationDragIndicator(.visible)
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
  }
}

/// The limits of the plan in the settings of an agent or the plan usage sheet.
struct UsageSection: View {
  let plan: PlanUsage
  var title: String? = nil

  var body: some View {
    Section {
      // The protocol gives a window no ID, and an agent could report two for the same models.
      ForEach(plan.windows.enumerated(), id: \.offset) { _, window in
        UsageRow(window: window)
      }
    } header: {
      if let title {
        Text(verbatim: title)
      } else {
        Text("Plan usage")
      }
    } footer: {
      let age = Text(.currentDate, format: ShortAge(start: plan.atDate))
      Text("Last report: \(age). The numbers change only while an agent works.")
    }
    .themedRows()
  }
}

private struct UsageRow: View {
  let window: UsageWindow

  var body: some View {
    let level = window.level
    let name = [window.span.name, window.group].compactMap(\.self).joined(separator: " · ")
    VStack(alignment: .leading, spacing: 6) {
      HStack(alignment: .firstTextBaseline) {
        Text(verbatim: name)
          .foregroundStyle(Theme.strong)
          .frame(maxWidth: .infinity, alignment: .leading)
        Text("\(window.percent) used")
          .monospacedDigit()
          .foregroundStyle(level == .normal ? Theme.soft : level.color)
          .fixedSize()
      }
      UsageBar(fraction: Double(window.used) / 100, color: level.color)
      VStack(alignment: .leading, spacing: 2) {
        if let warning = level.warning {
          // A `Label` would move the separator of the row to its title.
          HStack(spacing: 5) {
            Image(systemName: "exclamationmark.triangle.fill")
              .accessibilityHidden(true)
            Text(verbatim: warning)
          }
          .foregroundStyle(level.color)
        }
        Text("Resets \(resetTime)")
          .foregroundStyle(Theme.muted)
      }
      .font(.footnote)
    }
    .padding(.vertical, 2)
    .accessibilityElement(children: .combine)
  }

  private var resetTime: String {
    SnoozeChoice.timeText(window.endsDate, now: .now, calendar: .current)
  }
}

private struct UsageBar: View {
  let fraction: Double
  let color: Color

  var body: some View {
    GeometryReader { geometry in
      Capsule()
        .fill(color)
        .frame(width: geometry.size.width * min(max(fraction, 0), 1))
    }
    .frame(height: 6)
    .background(Theme.raised, in: .capsule)
    .accessibilityHidden(true)
  }
}
