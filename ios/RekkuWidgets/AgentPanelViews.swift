import RekkuProtocol
import SwiftUI
import WidgetKit

/// The panel on the lock screen: the counts, up to 3 agents, and "+N more".
struct AgentPanelLockScreenView: View {
  let state: PanelState
  let isStale: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      PanelHeader(summary: state.summary, isStale: isStale)
      if !state.rows.isEmpty || state.more > 0 {
        PanelRowList(rows: state.rows, more: state.more)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.horizontal, 16)
    .padding(.vertical, 14)
    .foregroundStyle(Theme.strong)
    .panelStale(isStale)
    // The system cuts off a lock-screen panel above 160 points. A header, 3 rows, and "+N more"
    // fit up to this size.
    .dynamicTypeSize(...DynamicTypeSize.xLarge)
    .widgetURL(state.tapLink.url)
  }
}

/// The Rekku mark and the counts, or a warning when the server sent no update in time.
struct PanelHeader: View {
  let summary: String
  let isStale: Bool

  var body: some View {
    HStack(spacing: 6) {
      RekkuMark(lineWidth: 1.6)
        .frame(width: 26, height: 26)
      Text(isStale ? "No contact with the Mac" : summary)
        .font(.subheadline.weight(.semibold))
        .lineLimit(1)
    }
  }
}

struct PanelRowList: View {
  let rows: [PanelRow]
  let more: Int

  var body: some View {
    VStack(alignment: .leading, spacing: 2) {
      ForEach(rows.enumerated(), id: \.offset) { _, row in
        Link(destination: PanelLink(agent: row.agent).url) {
          PanelRowView(row: row)
        }
      }
      if more > 0 {
        Text("+\(more) more")
          .font(.footnote)
          .foregroundStyle(Theme.muted)
      }
    }
  }
}

/// One agent: status, project, branch, and the time in this status. It shows no title, because
/// anybody can read the lock screen.
struct PanelRowView: View {
  let row: PanelRow

  /// One width for all symbols, so that the project names line up.
  @ScaledMetric(relativeTo: .subheadline) private var symbolWidth = 20.0
  /// Room for the widest time, "59 minutes".
  @ScaledMetric(relativeTo: .footnote) private var timeWidth = 72.0

  var body: some View {
    HStack(alignment: .firstTextBaseline, spacing: 6) {
      Image(systemName: row.status.symbolName)
        .foregroundStyle(row.status.color)
        .frame(width: symbolWidth)
        .accessibilityLabel(row.status.label)
      Text(row.project)
        .fontWeight(row.status == .waiting ? .semibold : .regular)
        .foregroundStyle(Theme.strong)
        .layoutPriority(1)
      Text(row.branch)
        .foregroundStyle(Theme.muted)
        .layoutPriority(1)
      if let since = row.since {
        // A live time text takes all the width that it gets, and it changes its width each
        // minute. So it gets a fixed minimum and the names get the rest.
        Text(
          .currentDate,
          format: .agentRunTime(since: Date(timeIntervalSince1970: TimeInterval(since)))
        )
        .font(.footnote)
        .monospacedDigit()
        .foregroundStyle(row.status == .waiting ? row.status.color : Theme.muted)
        .multilineTextAlignment(.trailing)
        .frame(minWidth: timeWidth, maxWidth: .infinity, alignment: .trailing)
      }
    }
    .font(.subheadline)
    .lineLimit(1)
    .frame(maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }
}

/// Dynamic Island, compact leading: the mark and the waiting count.
struct PanelCompactLeading: View {
  let waiting: Int

  var body: some View {
    HStack(spacing: 4) {
      RekkuMark(lineWidth: 1.5)
        .frame(width: 20, height: 20)
      Text(waiting, format: .number)
        .fontWeight(.semibold)
        .monospacedDigit()
        .foregroundStyle(waiting > 0 ? AgentStatus.waiting.color : Theme.muted)
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(PanelState.needYou(waiting))
  }
}

/// Dynamic Island, compact trailing: the working count.
struct PanelCompactTrailing: View {
  let working: Int

  var body: some View {
    HStack(spacing: 4) {
      Image(systemName: AgentStatus.working.symbolName)
        .foregroundStyle(AgentStatus.working.color)
      Text(working, format: .number)
        .fontWeight(.semibold)
        .monospacedDigit()
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(PanelState.working(working))
  }
}

/// Dynamic Island, minimal: the waiting count, else a working dot, else the mark.
struct PanelMinimal: View {
  let waiting: Int
  let working: Int
  let summary: String

  var body: some View {
    Group {
      if waiting > 0 {
        Text(waiting, format: .number)
          .fontWeight(.semibold)
          .monospacedDigit()
          .foregroundStyle(AgentStatus.waiting.color)
      } else if working > 0 {
        Circle()
          .fill(AgentStatus.working.color)
          .frame(width: 8, height: 8)
      } else {
        RekkuMark(lineWidth: 1.5)
          .frame(width: 20, height: 20)
      }
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(summary)
  }
}

extension View {
  /// Turns the panel grey when the server sent no update before the stale date.
  func panelStale(_ isStale: Bool) -> some View {
    grayscale(isStale ? 1 : 0)
      .opacity(isStale ? 0.6 : 1)
  }
}

extension PanelState {
  /// For example "2 need you · 3 working · 1 done". A count of 0 is left out.
  var summary: String {
    var parts: [String] = []
    if waiting > 0 { parts.append(Self.needYou(waiting)) }
    if working > 0 { parts.append(Self.working(working)) }
    if done > 0 { parts.append("\(done) done") }
    return parts.isEmpty ? "No agents running" : parts.joined(separator: " · ")
  }

  /// Where a tap outside a row goes. The server puts the agent that has waited longest first; a
  /// chat-less row opens the list.
  var tapLink: PanelLink {
    if let first = rows.first, first.status == .waiting {
      return PanelLink(agent: first.agent)
    }
    return .agents
  }

  static func needYou(_ count: Int) -> String {
    "\(count) \(count == 1 ? "needs" : "need") you"
  }

  static func working(_ count: Int) -> String {
    "\(count) working"
  }
}
